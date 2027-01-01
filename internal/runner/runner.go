// Package runner は、イメージ内用バイナリの run、wait、exec サブコマンドを実装する。
//
// run は、テストコマンドを runner の rootfs（統合イメージの /）で実行する。
// 実行の前に、ケーパビリティを落とし、no_new_privs を立て、init が起動時に決めて spec.RunnerUserPath に書いたユーザーに切り替える。
// 環境変数 OCICOMPOSE_USER ではユーザーを変えず、値が使われない場合に警告する。
// runner.privileged が true なら、ケーパビリティを落とさず no_new_privs も立てない。
// wait は、init が準備完了のファイルを作るまで待つ。
// exec は、サービスの rootfs に chroot して、root のままケーパビリティを保ってコマンドを実行する。
// 環境変数は、init がサービスごとに書いたファイル（起動時のコンテナの環境変数を適用した値）から読む。
// exec はデバッグ用であり、テストコマンドの実行に使ってはならない。
//
// 権限を落とす処理は誤った設定を防ぐためのものであり、安全性を保証しない（docs/design.md の「権限と安全性」）。
// docker exec で起動したプロセスは run を通さず、特権を持ったまま動けるためである。
//
// 引数の解析、準備完了を待つ処理、終了コードの決定、OCICOMPOSE_USER の警告の判定、環境変数の置き換え、サービスの検索、exec の環境変数の選択は OS に依存しない。
// これらはビルドタグのないファイルに置き、macOS でもテストできるようにしている。
// ケーパビリティ、no_new_privs、ユーザーの切り替え、chroot、exec は runner_linux.go に置く。
// Linux 以外では、run と exec は終了コード 1 で終わる。
package runner

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Yasushi/ocicompose/internal/rootfs"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// 終了コードは docs/design.md の「終了コード」の表に従う。
const (
	// ExitOK は正常終了を示す。
	ExitOK = 0
	// ExitFailure は、準備完了を待つ時間を超えたことと、準備完了のファイルの有無を確かめられなかったことと、
	// Linux 以外で run か exec を実行したことを示す。
	ExitFailure = 1
	// ExitUsage は、引数の誤りと、exec に渡したサービスが存在しないことを示す。
	ExitUsage = 2
	// ExitCannotExecute は、コマンドを exec するまでの処理（services.json と runner.json の読み込み、
	// 権限を落とす処理、ユーザーの切り替え、exec の環境変数の選択、コマンドの探索）の失敗と、exec の ENOENT 以外の失敗を示す。
	ExitCannotExecute = 126
	// ExitNotFound は、コマンドが見つからないことを示す。
	ExitNotFound = 127
)

// pollInterval は、準備完了のファイルの有無を確かめる間隔である。
const pollInterval = 200 * time.Millisecond

// 各サブコマンドの使い方である。引数の誤りのときと、ヘルプを求められたときに標準エラー出力に書く。
// --timeout の既定値は、フラグの既定値と一致させるために spec.DefaultReadyTimeout から組み立てる。
var (
	runUsage  = "usage: ocicompose run [--no-wait] [--timeout " + shortDuration(spec.DefaultReadyTimeout) + "] -- cmd..."
	waitUsage = "usage: ocicompose wait [--timeout " + shortDuration(spec.DefaultReadyTimeout) + "]"
	execUsage = "usage: ocicompose exec <service> cmd... (debug only: runs as root with all capabilities; do not use for test commands)"
)

// shortDuration は、d を time.Duration.String の書式から、末尾の 0 の分と 0 の秒を除いた形で返す。
// 3m0s は 3m、1h0m0s は 1h、1h30m0s は 1h30m になる。使い方に書く既定値を、利用者が --timeout に書く形に近づけるためである。
// time.ParseDuration は、除いた後の形もそのまま解析できる。
func shortDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// errUsage は、引数の誤りを表す。解析の関数はこれを包んだエラーを返す。
var errUsage = errors.New("invalid arguments")

// errHelp は、-h か --help でヘルプを求められたことを表す。
var errHelp = errors.New("help requested")

// ExecError は、syscall.Exec の失敗を表す。
// 終了コードを決めるときに、exec の ENOENT とそれ以外の処理の ENOENT（services.json がないなど）を区別するために使う。
type ExecError struct {
	Path string // exec したパス
	Err  error  // syscall.Exec が返したエラー
}

// Error は、exec したパスとエラーを含むメッセージを返す。
func (e *ExecError) Error() string {
	return fmt.Sprintf("exec %s: %v", e.Path, e.Err)
}

// Unwrap は、syscall.Exec が返したエラーを返す。
func (e *ExecError) Unwrap() error {
	return e.Err
}

// runOptions は、run の引数を解析した結果である。
type runOptions struct {
	noWait  bool
	timeout time.Duration
	cmd     []string
}

// waitOptions は、wait の引数を解析した結果である。
type waitOptions struct {
	timeout time.Duration
}

// execOptions は、exec の引数を解析した結果である。
type execOptions struct {
	service string
	cmd     []string
}

// newFlagSet は、エラーを出力せずに返すフラグの集合を作る。
// エラーメッセージは、呼び出し側がサブコマンド名を付けて書く。
func newFlagSet(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

// parseFlags は、flags で args を解析し、flag のエラーを errUsage か errHelp に包んで返す。
func parseFlags(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return errHelp
		}
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	return nil
}

// checkTimeout は、待つ時間が正の値であることを確かめる。
func checkTimeout(d time.Duration) error {
	if d <= 0 {
		return fmt.Errorf("%w: --timeout must be positive: %s", errUsage, d)
	}
	return nil
}

// parseRunArgs は、run の引数を解析する。
// コマンドは、フラグの解析で残った引数である。flag は -- か最初のフラグでない引数で解析を止めるので、
// run -- ls -la と run ls -la はどちらも ls -la をコマンドとする。
func parseRunArgs(args []string) (runOptions, error) {
	var opts runOptions
	flags := newFlagSet("run")
	flags.BoolVar(&opts.noWait, "no-wait", false, "do not wait for services to be ready")
	flags.DurationVar(&opts.timeout, "timeout", spec.DefaultReadyTimeout, "time to wait for services to be ready")
	if err := parseFlags(flags, args); err != nil {
		return runOptions{}, err
	}
	if err := checkTimeout(opts.timeout); err != nil {
		return runOptions{}, err
	}
	opts.cmd = flags.Args()
	if len(opts.cmd) == 0 {
		return runOptions{}, fmt.Errorf("%w: no command specified", errUsage)
	}
	return opts, nil
}

// parseWaitArgs は、wait の引数を解析する。フラグの後に引数があれば、引数の誤りとする。
func parseWaitArgs(args []string) (waitOptions, error) {
	var opts waitOptions
	flags := newFlagSet("wait")
	flags.DurationVar(&opts.timeout, "timeout", spec.DefaultReadyTimeout, "time to wait for services to be ready")
	if err := parseFlags(flags, args); err != nil {
		return waitOptions{}, err
	}
	if err := checkTimeout(opts.timeout); err != nil {
		return waitOptions{}, err
	}
	if flags.NArg() > 0 {
		return waitOptions{}, fmt.Errorf("%w: unexpected arguments: %q", errUsage, flags.Args())
	}
	return opts, nil
}

// parseExecArgs は、exec の引数を解析する。
// フラグは受け付けず、最初の引数をサービス名、残りをコマンドとする。コマンドがフラグの形の引数を含んでもよいようにするためである。
func parseExecArgs(args []string) (execOptions, error) {
	if len(args) < 2 {
		return execOptions{}, fmt.Errorf("%w: service and command are required", errUsage)
	}
	return execOptions{service: args[0], cmd: args[1:]}, nil
}

// waitReady は、path のファイルができるまで interval ごとに確かめて待つ。
// 最初の確認は待たずに行う。timeout を超えてもファイルがなければ、エラーを返す。
// ない以外の理由でファイルの有無を確かめられなければ（権限がないなど）、待たずにそのエラーを返す。
// 待ち続けても確かめられるようにはならず、待つ時間を使い切ってから原因の分からないエラーを返すことになるためである。
func waitReady(path string, timeout, interval time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		_, err := os.Stat(path)
		if err == nil {
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("services not ready after %s", timeout)
		}
		// 最後の待ちは期限までに縮め、期限を大きく超えて待たないようにする。
		time.Sleep(min(interval, remaining))
	}
}

// exitCode は、コマンドを exec するまでの処理か exec が返したエラーから、終了コードを決める。
//
// コマンドの探索で見つからなかった場合（rootfs.ErrNotFound）と、exec が ENOENT を返した場合は 127 にする。
// / を含むコマンド名は rootfs.LookPath が存在を確かめずに返すので、見つからないことが exec の時点で分かるためである。
// ENOENT でも exec 以外の処理が返したもの（services.json がないなど）は、ほかの失敗と同じく 126 にする。
func exitCode(err error) int {
	if errors.Is(err, rootfs.ErrNotFound) {
		return ExitNotFound
	}
	var ee *ExecError
	if errors.As(err, &ee) && errors.Is(ee.Err, syscall.ENOENT) {
		return ExitNotFound
	}
	return ExitCannotExecute
}

// replaceHome は、uid が 0 でなく home が空でなければ、env の HOME を home に置き換えた環境変数を返す。
// runner イメージの HOME（多くは /root）は、一般ユーザーには書き込めないことが多いためである。
// HOME がなければ末尾に加える。HOME が複数あれば、最初のものを置き換え、残りを除く。
// uid が 0 か home が空なら、env の写しをそのまま返す。
func replaceHome(env []string, uid uint32, home string) []string {
	if uid == 0 || home == "" {
		return slices.Clone(env)
	}
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		if !strings.HasPrefix(kv, "HOME=") {
			out = append(out, kv)
			continue
		}
		if !replaced {
			out = append(out, "HOME="+home)
			replaced = true
		}
	}
	if !replaced {
		out = append(out, "HOME="+home)
	}
	return out
}

// loadRunnerUser は、init が決めたテストコマンドのユーザーを path から読む。
//
// ファイルがなければ、init がまだ書いていない旨のエラーを返す。services.json の runner.user では代用しない。
// OCICOMPOSE_USER を指定した起動で、init が書く前の run --no-wait が、別のユーザーでコマンドを実行しないようにするためである。
func loadRunnerUser(path string) (spec.RunnerUser, error) {
	u, err := spec.LoadRunnerUser(path)
	if errors.Is(err, fs.ErrNotExist) {
		return spec.RunnerUser{}, fmt.Errorf("test command user is not prepared by init (%s not found)", path)
	}
	return u, err
}

// ignoredUserWarning は、環境変数 OCICOMPOSE_USER の値 env が使われない場合に、その旨の警告を返す。警告が要らなければ空文字列を返す。
// u は、init が決めたユーザーである。
//
// docker exec -e OCICOMPOSE_USER=... でユーザーが変わると誤解した利用者に知らせるための警告である。
// init がこの環境変数からユーザーを決め、run が同じ値を受け継いだ場合は、値が使われているので警告しない。
func ignoredUserWarning(env string, u spec.RunnerUser) string {
	if env == "" || (u.Source == spec.RunnerSourceEnv && u.Spec == env) {
		return ""
	}
	return fmt.Sprintf("%s=%s is ignored: the test command user is decided by init at startup (uid %d, gid %d)",
		spec.RunnerUserEnv, env, u.UID, u.GID)
}

// findService は、s の中から名前が name のサービスを探す。
func findService(s *spec.Spec, name string) (*spec.Service, bool) {
	for i := range s.Services {
		if s.Services[i].Name == name {
			return &s.Services[i], true
		}
	}
	return nil, false
}

// execEnv は、exec がサービス svc のコマンドに渡す環境変数を決める。
// fileEnv と fileErr は、init が書いたサービスの環境変数のファイル（spec.ServiceEnvPath）を spec.LoadServiceEnv で読んだ結果である。
//
//   - ファイルを読めたら、その値を使う。起動時のコンテナの環境変数を適用した、サービスと同じ値である。
//   - ファイルがなく、svc.RuntimeEnv が空なら、services.json の Env を使う。起動時の値を補う変数がないので、Env は init がファイルに書く値と一致する。
//   - ファイルがなく、svc.RuntimeEnv が空でなければ、エラーを返す。値なしの変数を欠いたままコマンドを実行しないためである。
//   - ファイルがあるのに読めなければ、そのエラーを返す。
//
// どのエラーも、Exec は ExitCannotExecute にする。
func execEnv(svc *spec.Service, fileEnv []string, fileErr error) ([]string, error) {
	switch {
	case fileErr == nil:
		return fileEnv, nil
	case !errors.Is(fileErr, fs.ErrNotExist):
		return nil, fileErr
	case len(svc.RuntimeEnv) == 0:
		return svc.Env, nil
	default:
		return nil, fmt.Errorf("environment of service %s is not prepared by init", svc.Name)
	}
}

// usageError は、解析のエラーを標準エラー出力に書き、終了コードを返す。
// ヘルプを求められた場合は使い方を書いて ExitOK を、それ以外は ExitUsage を返す。
func usageError(stderr io.Writer, name, usage string, err error) int {
	if errors.Is(err, errHelp) {
		fmt.Fprintln(stderr, usage)
		return ExitOK
	}
	fmt.Fprintf(stderr, "ocicompose %s: %v\n", name, err)
	fmt.Fprintln(stderr, usage)
	return ExitUsage
}

// fail は、エラーを標準エラー出力に書き、code を返す。
func fail(stderr io.Writer, name string, code int, err error) int {
	fmt.Fprintf(stderr, "ocicompose %s: %v\n", name, err)
	return code
}

// unsupported は、Linux 以外で run か exec を実行した旨を標準エラー出力に書き、ExitFailure を返す。
func unsupported(stderr io.Writer, name string) int {
	fmt.Fprintf(stderr, "ocicompose %s: %s is only supported on linux\n", name, name)
	return ExitFailure
}

// Run は run サブコマンドを実行する。args はサブコマンド名を除いた引数である。
// コマンドを exec すればこのプロセスは置き換わるので、Run が返るのは失敗したときだけである。
func Run(args []string, stderr io.Writer) int {
	opts, err := parseRunArgs(args)
	if err != nil {
		return usageError(stderr, "run", runUsage, err)
	}
	if !supported {
		return unsupported(stderr, "run")
	}
	s, err := spec.Load(spec.SpecPath)
	if err != nil {
		return fail(stderr, "run", ExitCannotExecute, err)
	}
	if !opts.noWait {
		if err = waitReady(spec.ReadyPath, opts.timeout, pollInterval); err != nil {
			return fail(stderr, "run", ExitFailure, err)
		}
	}
	// 準備完了を待ったあとに読む。init は、準備完了のファイルより前にこのファイルを書く。
	u, err := loadRunnerUser(spec.RunnerUserPath)
	if err != nil {
		return fail(stderr, "run", exitCode(err), err)
	}
	if msg := ignoredUserWarning(os.Getenv(spec.RunnerUserEnv), u); msg != "" {
		fmt.Fprintf(stderr, "ocicompose run: %s\n", msg)
	}
	err = runCommand(u, s.Runner.Privileged, opts.cmd)
	return fail(stderr, "run", exitCode(err), err)
}

// Wait は wait サブコマンドを実行する。args はサブコマンド名を除いた引数である。
// 準備完了なら ExitOK を、待つ時間を超えたか、準備完了のファイルの有無を確かめられなければ ExitFailure を返す。
func Wait(args []string, stderr io.Writer) int {
	opts, err := parseWaitArgs(args)
	if err != nil {
		return usageError(stderr, "wait", waitUsage, err)
	}
	if err = waitReady(spec.ReadyPath, opts.timeout, pollInterval); err != nil {
		return fail(stderr, "wait", ExitFailure, err)
	}
	return ExitOK
}

// Exec は exec サブコマンドを実行する。args はサブコマンド名を除いた引数である。
// コマンドを exec すればこのプロセスは置き換わるので、Exec が返るのは失敗したときだけである。
func Exec(args []string, stderr io.Writer) int {
	opts, err := parseExecArgs(args)
	if err != nil {
		return usageError(stderr, "exec", execUsage, err)
	}
	if !supported {
		return unsupported(stderr, "exec")
	}
	s, err := spec.Load(spec.SpecPath)
	if err != nil {
		return fail(stderr, "exec", ExitCannotExecute, err)
	}
	svc, ok := findService(s, opts.service)
	if !ok {
		return fail(stderr, "exec", ExitUsage, fmt.Errorf("unknown service %s", opts.service))
	}
	fileEnv, fileErr := spec.LoadServiceEnv(spec.ServiceEnvPath(svc.Name))
	env, err := execEnv(svc, fileEnv, fileErr)
	if err != nil {
		return fail(stderr, "exec", ExitCannotExecute, err)
	}
	err = execInService(svc, env, opts.cmd)
	return fail(stderr, "exec", exitCode(err), err)
}
