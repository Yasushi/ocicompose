// Package supervisor は、イメージ内用バイナリの init サブコマンドを実装する。
//
// init は統合イメージの PID 1 として動く。
// services.json を読み、テストコマンドのユーザーを決めて spec.RunnerUserPath に書き、各サービスの rootfs を用意し、depends_on の条件が満たされたサービスから順に chroot して起動する。
// 全サービスがヘルスチェックに成功したら準備完了のファイルを作り、テストコマンドを run --no-wait 経由で実行する。
// テストコマンドが終わるか、シグナルを受け取るか、サービスが終わったら、サービスを止めて終了コードを返す。
//
// 引数の解析、OCICOMPOSE_READY_TIMEOUT と OCICOMPOSE_STOP_TIMEOUT の解析、依存の検査、起動できるサービスと止められるサービスの選択、
// /etc/hosts に書く内容の生成、
// 終了ステータスから終了コードへの変換、サービスの出力への接頭辞の付与、rootfs の中のディレクトリとファイルの用意、
// 起動時のコンテナの環境変数の適用、テストコマンドのユーザーの決定、/etc/passwd の書き換え、
// 前回の実行で作ったファイルの削除、/proc/self/mountinfo の解析、ホームディレクトリの所有者の変更は OS に依存しない。
// これらはビルドタグのないファイルに置き、macOS でもテストできるようにしている。
// プロセスの起動、chroot、mount、mknod、ゾンビプロセスの回収、シグナルの受信は supervisor_linux.go に置く。
// Linux 以外では、init は終了コード 1 で終わる。
package supervisor

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Yasushi/ocicompose/internal/rootfs"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// 終了コードは docs/design.md の「終了コード」の表に従う。
const (
	// ExitOK は、テストコマンドを指定せずに SIGTERM か SIGINT で停止したことを示す。
	ExitOK = 0
	// ExitFailure は ExitUsage になる誤り以外で init が失敗したことを示す。
	// たとえば services.json の読み込みや起動の準備の失敗、サービスのプロセスが終わったことや unhealthy になったこと、
	// 準備完了の待ち時間を過ぎたこと、Linux 以外で実行したことである。
	ExitFailure = 1
	// ExitUsage は、OCICOMPOSE_READY_TIMEOUT か OCICOMPOSE_STOP_TIMEOUT が解析できないか 0 以下であることと、
	// OCICOMPOSE_USER のユーザーを解決できないことを示す。
	ExitUsage = 2
)

// ReadyTimeoutEnv は、準備完了を待つ時間を指定する環境変数の名前である。
const ReadyTimeoutEnv = "OCICOMPOSE_READY_TIMEOUT"

// StopTimeoutEnv は、停止の処理を始めてから SIGKILL に切り替えるまでの待ち時間を指定する環境変数の名前である。
const StopTimeoutEnv = "OCICOMPOSE_STOP_TIMEOUT"

// DefaultStopTimeout は、StopTimeoutEnv が未設定か空文字列のときの待ち時間である。
// docker stop の既定の猶予（10 秒）より短くする。
// 長いと、init が SIGKILL を送る前に Docker がコンテナごと強制終了し、停止の処理が最後まで動かないためである。
const DefaultStopTimeout = 8 * time.Second

// prefixWidth は、サービスの出力の接頭辞で、サービス名を左詰めにする幅である。
const prefixWidth = 8

// logPrefix は、init のログの各行の先頭に付ける文字列である。
const logPrefix = "[ocicompose] "

// errUsage は、引数か環境変数の誤りを表す。
var errUsage = errors.New("invalid arguments")

// logger は、init のログを 1 行ずつ書く。
// 複数のゴルーチンから呼ばれても、行が混ざらないように 1 行を 1 回の Write で書く。
type logger struct {
	mu sync.Mutex
	w  io.Writer
}

// Printf は、logPrefix と改行を付けて 1 行のログを書く。書き込みの失敗は無視する。
func (l *logger) Printf(format string, a ...any) {
	line := logPrefix + fmt.Sprintf(format, a...) + "\n"
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = io.WriteString(l.w, line)
}

// Run は init サブコマンドを実行し、終了コードを返す。args はサブコマンド名を除いた引数である。
// サービスの出力は stdout に、init のログは stderr に書く。
func Run(args []string, stdout, stderr io.Writer) int {
	log := &logger{w: stderr}
	cmd := parseArgs(args)
	// 環境変数の誤りは、サービスを起動する前に知らせる。
	readyTimeout, err := parseReadyTimeout(os.Getenv(ReadyTimeoutEnv))
	if err != nil {
		log.Printf("%v", err)
		return ExitUsage
	}
	stopTimeout, err := parseStopTimeout(os.Getenv(StopTimeoutEnv))
	if err != nil {
		log.Printf("%v", err)
		return ExitUsage
	}
	if !supported {
		log.Printf("init is only supported on linux")
		return ExitFailure
	}
	return run(cmd, readyTimeout, stopTimeout, stdout, log)
}

// parseArgs は、init の引数からテストコマンドを取り出す。
// 先頭が -- なら、それを 1 つだけ取り除く。init はオプションを受け付けないので、残りをすべてテストコマンドとする。
// テストコマンドがなければ nil を返す。
func parseArgs(args []string) []string {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return nil
	}
	return slices.Clone(args)
}

// parseReadyTimeout は、ReadyTimeoutEnv の値から準備完了を待つ時間を決める。
// 規則は parseTimeout のとおりで、空文字列なら spec.DefaultReadyTimeout を返す。
func parseReadyTimeout(v string) (time.Duration, error) {
	return parseTimeout(ReadyTimeoutEnv, v, spec.DefaultReadyTimeout)
}

// parseStopTimeout は、StopTimeoutEnv の値から、停止の処理を始めてから SIGKILL に切り替えるまでの待ち時間を決める。
// 規則は parseTimeout のとおりで、空文字列なら DefaultStopTimeout を返す。
func parseStopTimeout(v string) (time.Duration, error) {
	return parseTimeout(StopTimeoutEnv, v, DefaultStopTimeout)
}

// parseTimeout は、環境変数 name の値 v を time.ParseDuration の書式で解析する。
// 空文字列なら def を返す。解析できない値と、0 以下の値は、errUsage を包んだエラーにする。
func parseTimeout(name, v string, def time.Duration) (time.Duration, error) {
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%w: %s: %w", errUsage, name, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%w: %s must be positive: %s", errUsage, name, v)
	}
	return d, nil
}

// checkDeps は、サービス名の重複、依存先が存在しない依存、循環する依存を検査する。
// spec.Load はこれらを検査しない。検査しないまま起動すると、依存が満たされないサービスを待ち続け、準備完了の待ち時間を使い切るためである。
// 循環は、services の順に深さ優先でたどって最初に見つけたものを、a -> b -> a の形でエラーに含める。
func checkDeps(services []spec.Service) error {
	index := make(map[string]int, len(services))
	for i, s := range services {
		if _, dup := index[s.Name]; dup {
			return fmt.Errorf("duplicate service name %s", s.Name)
		}
		index[s.Name] = i
	}
	for _, s := range services {
		for _, dep := range sortedDeps(s) {
			if _, ok := index[dep]; !ok {
				return fmt.Errorf("service %s depends on unknown service %s", s.Name, dep)
			}
		}
	}

	// state は、深さ優先探索での各サービスの状態である。0 は未訪問、1 は探索中、2 は探索済みを表す。
	state := make([]int, len(services))
	// stack は、探索中のサービス名の並びである。循環を見つけたときに経路を示すために使う。
	var stack []string
	var visit func(i int) error
	visit = func(i int) error {
		switch state[i] {
		case 1:
			name := services[i].Name
			start := slices.Index(stack, name)
			cycle := append(slices.Clone(stack[start:]), name)
			return fmt.Errorf("dependency cycle: %s", strings.Join(cycle, " -> "))
		case 2:
			return nil
		}
		state[i] = 1
		stack = append(stack, services[i].Name)
		for _, dep := range sortedDeps(services[i]) {
			if err := visit(index[dep]); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		state[i] = 2
		return nil
	}
	for i := range services {
		if err := visit(i); err != nil {
			return err
		}
	}
	return nil
}

// sortedDeps は、s の依存先の名前を辞書順に並べて返す。
// マップの反復順は一定でないので、エラーメッセージを決定的にするために並べる。
func sortedDeps(s spec.Service) []string {
	deps := make([]string, 0, len(s.DependsOn))
	for name := range s.DependsOn {
		deps = append(deps, name)
	}
	slices.Sort(deps)
	return deps
}

// startable は、まだ起動していないサービスのうち、すべての依存の条件が満たされたものの名前を services の順に返す。
// 条件は、spec.ConditionStarted なら依存先が started に含まれること、spec.ConditionHealthy なら依存先が healthy に含まれることである。
func startable(services []spec.Service, started, healthy map[string]bool) []string {
	var names []string
	for _, s := range services {
		if started[s.Name] {
			continue
		}
		ok := true
		for dep, cond := range s.DependsOn {
			switch cond {
			case spec.ConditionStarted:
				ok = ok && started[dep]
			case spec.ConditionHealthy:
				ok = ok && healthy[dep]
			default:
				// spec.Load は未知の条件を拒否するので、ここには来ない。来た場合は満たされない条件として扱う。
				ok = false
			}
		}
		if ok {
			names = append(names, s.Name)
		}
	}
	return names
}

// stoppable は、running に含まれるサービスのうち、running に含まれるほかのどのサービスの DependsOn にも現れないものの名前を、
// services の順に返す。停止の処理で、依存する側を先に止め、依存される側を後に止めるために使う。
//
// DependsOn の条件（service_started と service_healthy）は、止める順序に影響しない。
// 依存の循環は checkDeps が起動の前に拒否するので、ここでは扱わない。
func stoppable(services []spec.Service, running map[string]bool) []string {
	// 動いているサービスから依存されているサービスの集合である。
	needed := make(map[string]bool, len(services))
	for _, s := range services {
		if !running[s.Name] {
			continue
		}
		for dep := range s.DependsOn {
			needed[dep] = true
		}
	}
	var names []string
	for _, s := range services {
		if running[s.Name] && !needed[s.Name] {
			names = append(names, s.Name)
		}
	}
	return names
}

// healthFailures は、1 つのサービスについて、ヘルスチェックが続けて失敗した回数を数え、サービスを unhealthy とするかどうかを判定する。
// 判定は Docker Engine（moby の daemon/health.go の handleProbeResult）に合わせる。
//
// サービスを起動してから startPeriod が経つ前に起動したヘルスチェックは、失敗しても数えない。
// 判定には、ヘルスチェックが終了した時刻ではなく起動した時刻を使う。Docker Engine も起動した時刻で判定する。
//
// ヘルスチェックが一度成功すると、init はそのサービスのヘルスチェックをそれ以上実行しない。そのため、回数を 0 に戻す操作は持たない。
// 時刻を引数で受け取るので、Linux 以外でも単体テストで判定を確かめられる。
type healthFailures struct {
	startPeriod time.Duration // サービスを起動した直後の、失敗を数えない期間の長さ
	retries     int           // 何回続けて失敗したら unhealthy とするか。0 なら unhealthy にしない
	streak      int           // これまでに続けて失敗した回数。数えなかった失敗は含まない
}

// newHealthFailures は、h の StartPeriod と Retries に従って失敗を数える healthFailures を返す。
func newHealthFailures(h *spec.Health) healthFailures {
	return healthFailures{startPeriod: time.Duration(h.StartPeriod), retries: h.Retries}
}

// fail は、ヘルスチェックの失敗を 1 回記録する。
// serviceStart はサービスを起動した時刻、probeStart は失敗したヘルスチェックを起動した時刻である。
// 続けて失敗した回数が retries に達したら true を返す。retries が 0 なら常に false を返す。
// probeStart が serviceStart からちょうど startPeriod が経った時刻であれば、その失敗は数える。
func (f *healthFailures) fail(serviceStart, probeStart time.Time) bool {
	if probeStart.Sub(serviceStart) < f.startPeriod {
		return false
	}
	f.streak++
	return f.retries > 0 && f.streak >= f.retries
}

// serviceNames は、services のサービス名を順に返す。
func serviceNames(services []spec.Service) []string {
	names := make([]string, len(services))
	for i, s := range services {
		names[i] = s.Name
	}
	return names
}

// containerHostsLine は、コンテナの /etc/hosts に追記する行を、改行を含めずに返す。
// names が空なら空文字列を返す。
func containerHostsLine(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "127.0.0.1\t" + strings.Join(names, " ")
}

// hostsAppendix は、/etc/hosts の現在の内容 current に line を追記するために書く文字列を返す。
// current に line と同じ行がすでにあるか、line が空なら、空文字列を返す。
// current が改行で終わっていなければ、先に改行を書く。
func hostsAppendix(current []byte, line string) string {
	if line == "" {
		return ""
	}
	for l := range strings.Lines(string(current)) {
		if strings.TrimRight(l, "\r\n") == line {
			return ""
		}
	}
	if len(current) > 0 && current[len(current)-1] != '\n' {
		return "\n" + line + "\n"
	}
	return line + "\n"
}

// serviceHosts は、サービスの rootfs に置く /etc/hosts の内容を返す。
func serviceHosts(names []string) string {
	return "127.0.0.1\tlocalhost " + strings.Join(names, " ") + "\n" +
		"::1\tlocalhost ip6-localhost ip6-loopback\n"
}

// statusExitCode は、プロセスの終了ステータスを終了コードに変換する。
// 通常の終了ならその終了コードを、シグナルによる終了なら 128 + シグナル番号を返す。
func statusExitCode(ws syscall.WaitStatus) int {
	if ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ws.ExitStatus()
}

// stopExitCode は、SIGTERM か SIGINT の sig で停止したときの終了コードを返す。
// テストコマンドを指定していれば、それが終わる前に停止したことを示すために 128 + シグナル番号を返す。
// テストコマンドを指定していなければ、docker stop は通常の終わり方なので ExitOK を返す。
func stopExitCode(hasCommand bool, sig syscall.Signal) int {
	if hasCommand {
		return 128 + int(sig)
	}
	return ExitOK
}

// signalName は、停止のログに出すシグナルの名前を返す。
func signalName(sig syscall.Signal) string {
	switch sig {
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGINT:
		return "SIGINT"
	default:
		return fmt.Sprintf("signal %d", int(sig))
	}
}

// outputPrefix は、サービス name の出力の各行に付ける接頭辞を返す。
// サービス名を prefixWidth 文字に左詰めし、"| " を続ける。prefixWidth より長い名前は切り詰めない。
func outputPrefix(name string) string {
	return fmt.Sprintf("%-*s| ", prefixWidth, name)
}

// copyLines は、r から読んだ内容を、各行の先頭に prefix を付けて dst に書く。
// 1 行は mu を取ってから 1 回の Write で書く。複数のサービスの出力が 1 行の中で混ざらないようにするためである。
// maxLen バイトを超える行は、maxLen バイトごとに分けて別の行として書く。長い行でも読み取りを止めず、パイプを詰まらせないためである。
// 最後の行に改行がなければ、改行を補って書く。r が EOF になったら nil を返す。dst への書き込みの失敗は無視して読み続ける。
// maxLen は 16 以上を渡す。bufio.NewReaderSize は 16 より小さい大きさを 16 にするので、それより小さいと maxLen バイトごとに分けられないためである。
func copyLines(dst io.Writer, mu sync.Locker, prefix string, r io.Reader, maxLen int) error {
	br := bufio.NewReaderSize(r, maxLen)
	write := func(chunk []byte) {
		line := make([]byte, 0, len(prefix)+len(chunk)+1)
		line = append(line, prefix...)
		line = append(line, chunk...)
		if len(chunk) == 0 || chunk[len(chunk)-1] != '\n' {
			line = append(line, '\n')
		}
		mu.Lock()
		defer mu.Unlock()
		_, _ = dst.Write(line)
	}
	// split は、直前に maxLen バイトで行を分けたかどうかである。
	// 分けた直後に改行だけが続く場合は、空の行を書かない。分けた行の末尾にはすでに改行を補っているためである。
	split := false
	for {
		chunk, err := br.ReadSlice('\n')
		switch {
		case err == nil:
			if !split || len(chunk) > 1 {
				write(chunk)
			}
			split = false
		case errors.Is(err, bufio.ErrBufferFull):
			// maxLen が 16 以上ならバッファの大きさは maxLen なので、chunk は maxLen バイトである。
			write(chunk)
			split = true
		case errors.Is(err, io.EOF):
			if len(chunk) > 0 {
				write(chunk)
			}
			return nil
		default:
			if len(chunk) > 0 {
				write(chunk)
			}
			return err
		}
	}
}

// applyRuntimeEnv は、サービスの環境変数 env に、起動時のコンテナの環境変数 container のうち名前が runtimeEnv にあるものを適用した結果を返す。
// docs/design.md の「起動時の環境変数」の init の動作にあたる。
//
// runtimeEnv の名前ごとに、次のとおりに扱う。
//   - container から名前を探す。同じ名前が複数あれば、spec.LookupEnv と同じく最初のものを使う。
//   - 値が空文字列の変数も、定義されている変数として扱う。docker run -e NAME= で空文字列を渡せるようにするためである。
//   - 定義されている変数は、env に同じ名前があればその位置で値を置き換え、なければ末尾に加える。
//     env に同じ名前が複数あれば、最後のものを置き換える。build がイメージの ENV に compose の変数を重ねるときと同じ規則である。
//   - 定義されていない変数は加えない。env に同じ名前があれば、その値が残る。
//
// out は適用した結果であり、env を変えずに新しいスライスとして返す。
// set は定義されていた変数の名前、unset は定義されていなかった変数の名前で、どちらも runtimeEnv の順に並べる。
// container の変数のうち、名前が runtimeEnv にないものは out に加えない。
func applyRuntimeEnv(env, runtimeEnv, container []string) (out, set, unset []string) {
	out = slices.Clone(env)
	// index は、変数名から out の中の位置への対応である。同じ名前が複数あれば、最後の位置を持つ。
	index := make(map[string]int, len(out))
	for i, kv := range out {
		name, _, _ := strings.Cut(kv, "=")
		index[name] = i
	}
	for _, name := range runtimeEnv {
		v, ok := spec.LookupEnv(container, name)
		if !ok {
			unset = append(unset, name)
			continue
		}
		set = append(set, name)
		kv := name + "=" + v
		if i, ok := index[name]; ok {
			out[i] = kv
			continue
		}
		index[name] = len(out)
		out = append(out, kv)
	}
	return out, set, unset
}

// withHome は、env に HOME がなく home が空でなければ、HOME=<home> を末尾に加えた写しを返す。
// それ以外は env の写しをそのまま返す。
func withHome(env []string, home string) []string {
	out := slices.Clone(env)
	if _, ok := spec.LookupEnv(env, "HOME"); ok || home == "" {
		return out
	}
	return append(out, "HOME="+home)
}

// mountHint は、mount の失敗 err に対して、利用者に付けるよう案内する docker run のオプションを返す。
// 案内できるものがなければ空文字列を返す。
//
// EACCES は AppArmor と SELinux のどちらによる拒否でも返り、errno からは区別できない。
// そのため、両方のオプションをそれぞれの対象とともに案内する。
func mountHint(err error) string {
	switch {
	case errors.Is(err, syscall.EPERM):
		return "add --cap-add SYS_ADMIN to docker run"
	case errors.Is(err, syscall.EACCES):
		return "add --security-opt apparmor=unconfined (AppArmor) or --security-opt label=disable (SELinux) to docker run"
	default:
		return ""
	}
}

// hostPath は、root の中の絶対パス p に対応するホストのパスを返す。
func hostPath(root, p string) string {
	return filepath.Join(root, filepath.FromSlash(p))
}

// ensureDir は、root の中のパス p にディレクトリを用意し、そのホストのパスを返す。
//
// 親のディレクトリは rootfs.Resolve で root の中で解決する。
// p の最後の要素がなければ perm で作る。作った後に perm を設定し直し、umask で権限が狭まらないようにする。
// 最後の要素がシンボリックリンクなら、root の中で解決した先がディレクトリであればそれを使い、
// 解決できなければシンボリックリンクを消してディレクトリを作る。
// サービスのイメージにある絶対パスのシンボリックリンク（例：/proc が /proc を指す）をホストの側でたどると、
// コンテナの /proc などに mount や書き込みをしてしまうためである。
// 最後の要素がディレクトリ以外（解決した先を含む）であれば、エラーを返す。
func ensureDir(root, p string, perm fs.FileMode) (string, error) {
	parent, err := rootfs.Resolve(root, path.Dir(p))
	if err != nil {
		return "", err
	}
	inner := path.Join(parent, path.Base(p))
	host := hostPath(root, inner)
	fi, err := os.Lstat(host)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return host, mkdir(host, perm)
	case err != nil:
		return "", err
	case fi.IsDir():
		return host, nil
	case fi.Mode()&fs.ModeSymlink != 0:
		resolved, rerr := rootfs.Resolve(root, inner)
		if rerr != nil {
			// 存在しない先を指すか、循環するシンボリックリンクである。root の中のリンクだけを消して作り直す。
			if err = os.Remove(host); err != nil {
				return "", err
			}
			return host, mkdir(host, perm)
		}
		target := hostPath(root, resolved)
		tfi, serr := os.Lstat(target)
		if serr != nil {
			return "", serr
		}
		if !tfi.IsDir() {
			return "", fmt.Errorf("%s in %s: not a directory", p, root)
		}
		return target, nil
	default:
		return "", fmt.Errorf("%s in %s: not a directory", p, root)
	}
}

// mkdir は、host にディレクトリを作り、umask に関係なく perm を設定する。
func mkdir(host string, perm fs.FileMode) error {
	if err := os.Mkdir(host, perm); err != nil {
		return err
	}
	return os.Chmod(host, perm)
}

// replaceFile は、root の中のパス p のファイルを消してから、data を内容として perm で作り直す。
// 親のディレクトリは rootfs.Resolve で root の中で解決する。
// 消してから作るのは、イメージの中で p が存在しない先を指すシンボリックリンクになっていることがあり、
// そのまま開くとリンク先（root の外を含む）に書き込むためである。作るときは O_EXCL でシンボリックリンクをたどらない。
func replaceFile(root, p string, data []byte, perm fs.FileMode) error {
	parent, err := rootfs.Resolve(root, path.Dir(p))
	if err != nil {
		return err
	}
	host := hostPath(root, path.Join(parent, path.Base(p)))
	if err = os.Remove(host); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(host, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) //nolint:gosec // G304: host は親のディレクトリを root の中で解決したパスであり、O_EXCL でシンボリックリンクをたどらない。
	if err != nil {
		return err
	}
	// 作るときの権限は umask で狭まるので、設定し直す。
	return writeAndClose(f, data, func() error { return f.Chmod(perm) })
}

// writeAndClose は、f に data を書き、続けて steps を順に行ってから f を閉じる。
// 書き込みか steps のどれかが失敗したら、残りを行わずに f を閉じ、そのエラーを返す。
// このとき閉じたときのエラーは捨てる。先に失敗した操作のエラーのほうが原因を表すためである。
// すべて成功したら、閉じたときのエラーを返す。書き込みの失敗が、閉じるときに初めて分かることがあるためである。
func writeAndClose(f *os.File, data []byte, steps ...func() error) error {
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	for _, step := range steps {
		if err := step(); err != nil {
			_ = f.Close()
			return err
		}
	}
	return f.Close()
}
