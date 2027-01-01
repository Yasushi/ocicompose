package supervisor

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Yasushi/ocicompose/internal/rootfs"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// このファイルはテストコマンドのユーザーの決定、/etc/passwd へのエントリーの追加、前回の実行で作ったファイルの削除、
// ホームディレクトリの所有者の変更と、そのための /proc/self/mountinfo の解析を行う（docs/design.md の「実行時にユーザーを変える」）。
// / を対象にした呼び出しと、ホームディレクトリの作成は supervisor_linux.go に置く。

const (
	// runtimeUserName は、解決した uid が /etc/passwd にないときに加えるエントリーの名前である。
	runtimeUserName = "ocicompose"
	// runtimeUserMark は、init が加えたエントリーの目印として GECOS のフィールドに書く文字列である。
	runtimeUserMark = "ocicompose runtime user"
	// passwdTempName は、/etc/passwd を置き換えるときに、同じディレクトリに作る一時ファイルの名前である。
	passwdTempName = ".passwd.ocicompose" //nolint:gosec // G101: ファイル名であり、認証情報ではない
)

// /etc/passwd の行のフィールドの数と、参照するフィールドの位置（0 始まり）である。
const (
	passwdFields = 7
	passwdName   = 0
	passwdUID    = 2
	passwdGECOS  = 4
)

// selectRunnerUser は、テストコマンドのユーザーの指定と、その出所を選ぶ。
// env はコンテナの環境変数 OCICOMPOSE_USER の値、image は services.json の runner.user の値である。
// 空文字列は、指定がないものとして扱う。前後の空白は取り除かない。
func selectRunnerUser(env, image string) (source, userSpec string) {
	switch {
	case env != "":
		return spec.RunnerSourceEnv, env
	case image != "":
		return spec.RunnerSourceImage, image
	default:
		return spec.RunnerSourceDefault, ""
	}
}

// resolveRunnerUser は、指定 userSpec を /etc/passwd と /etc/group の内容で解決する。
// 解決できなければ、出所 source を持つ *userSpecError を返す。
//
// 前回の起動で init が加えたエントリーは、除いてから解決する。
// 初期状態を docker commit で焼き込んだイメージでは、そのエントリーが残っているためである。
//
// needEntry は、/etc/passwd にエントリーを加える必要があるかどうかである。
// uid が /etc/passwd になく、0 でない場合に true になり、Home は spec.RunnerHomePath になる。
// uid 0 を除くのは、root に別の名前を付けると、root を前提とするツールを混乱させるためである。
func resolveRunnerUser(source, userSpec string, passwd, group []byte) (u spec.RunnerUser, needEntry bool, err error) {
	r, err := rootfs.ParseUser(userSpec, removeRuntimeEntry(passwd), group)
	if err != nil {
		return spec.RunnerUser{}, false, &userSpecError{source: source, err: err}
	}
	u = spec.RunnerUser{
		Source: source,
		Spec:   userSpec,
		UID:    r.UID,
		GID:    r.GID,
		Groups: r.Groups,
		Name:   r.Name,
		Home:   r.Home,
	}
	needEntry = r.Name == "" && r.UID != 0
	if needEntry {
		u.Home = spec.RunnerHomePath
	}
	return u, needEntry, nil
}

// userSpecError は、テストコマンドのユーザーの指定を解決できなかったことを、指定の出所とともに表す。
// runnerUserFailure が、出所から終了コードを決めるのに使う。
type userSpecError struct {
	source string // 指定の出所。spec.RunnerSourceEnv などである
	err    error  // rootfs.ParseUser が返したエラー
}

// Error は、解決の失敗の理由を返す。出所は含めない。出所はログの接頭辞で示すためである。
func (e *userSpecError) Error() string {
	return e.err.Error()
}

// Unwrap は、rootfs.ParseUser が返したエラーを返す。
func (e *userSpecError) Unwrap() error {
	return e.err
}

// runnerUserFailure は、decideRunnerUser の失敗 err について、ログの文言と終了コードを返す。
// OCICOMPOSE_USER の指定を解決できなかった場合は、利用者が docker run に渡した値の誤りなので ExitUsage にする。
// それ以外（services.json の runner.user を解決できない場合と、/etc/passwd か /etc/group を読めない場合）は、
// 統合イメージの設定か中身の誤りなので ExitFailure にする。
func runnerUserFailure(err error) (msg string, code int) {
	var se *userSpecError
	if errors.As(err, &se) && se.source == spec.RunnerSourceEnv {
		return fmt.Sprintf("%s: %v", spec.RunnerUserEnv, err), ExitUsage
	}
	return fmt.Sprintf("runner user: %v", err), ExitFailure
}

// logRunnerUser は、決めたユーザーとその出所をログに書く。
// privileged が true なら、ケーパビリティを落とさないことも書く。
// OCICOMPOSE_USER で root にしたときに、ケーパビリティを持つことをログから分かるようにするためである。
func logRunnerUser(u spec.RunnerUser, privileged bool, log *logger) {
	name, from := fmt.Sprintf("%q", u.Spec), u.Source
	switch u.Source {
	case spec.RunnerSourceEnv:
		// 出所の値は環境変数の名前と同じ文字列だが、ログに書くのは環境変数の名前であることを明示する。
		from = spec.RunnerUserEnv
	case spec.RunnerSourceImage:
		from = "the image"
	case spec.RunnerSourceDefault:
		name = "root"
	}
	log.Printf("runner user %s from %s: uid %d, gid %d", name, from, u.UID, u.GID)
	if privileged {
		log.Printf("runner user: x-ocicompose.privileged is set; capabilities are not dropped and no_new_privs is not set")
	}
}

// readOptional は、path のファイルを読む。ファイルがなければ nil を返す。
func readOptional(path string) ([]byte, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: 読むのは、呼び出し側が渡すコンテナの /etc/passwd と /etc/group である
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// removeStale は、前回の実行で作ったファイルとディレクトリ paths を順に消す。ディレクトリは中身ごと消す。ないものは無視する。
// コンテナを再起動した場合と、初期状態を docker commit で焼き込んだイメージを起動した場合に、ファイルが残っている。
// os.RemoveAll はシンボリックリンクをたどらず、リンク自身を消す。
func removeStale(paths ...string) error {
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

// mountPoints は、/proc/self/mountinfo の内容から、mount の位置の集合を返す。
// 位置は各行の 5 番目のフィールドであり、空白、タブ、改行、\ は 3 桁の 8 進数（\040 など）で書かれている。
func mountPoints(mountinfo []byte) map[string]bool {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	points := make(map[string]bool)
	for line := range strings.Lines(string(mountinfo)) {
		if f := strings.Fields(line); len(f) > 4 {
			points[unescape.Replace(f[4])] = true
		}
	}
	return points
}

// chownHome は、home とその中身の所有者を uid と gid にする。
//
// 中身も変えるのは、テストコマンドが書き込めないものが次の場合に残るためである。
//   - 利用者が home/.cache/x に mount すると、Docker が途中の home/.cache を root の所有で作る。
//   - docker commit で焼き込んだイメージを別の uid で起動すると、前回の uid のファイルが残っている。
//
// ホストのファイルの所有者を変えないように、mount の位置（mounts）とその中身は変えない。
// home 自身が mount の位置なら、home だけを変え、中身は変えない。
// 所有者がすでに一致しているものには、何もしない。読み込み専用の mount でも失敗しないようにするためである。
// 失敗しても残りを続け、最初のエラーを返す。
func chownHome(home string, uid, gid uint32, mounts map[string]bool) error {
	var first error
	record := func(err error) {
		if first == nil {
			first = err
		}
	}
	// WalkDir はシンボリックリンクをたどらない。
	_ = filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			record(err)
			return nil
		}
		mounted := mounts[p]
		if p == home || !mounted {
			if err = chownIfNeeded(p, d, uid, gid); err != nil {
				record(err)
			}
		}
		if mounted && d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return first
}

// chownIfNeeded は、p の所有者が uid と gid でなければ変える。p がシンボリックリンクなら、リンク自身の所有者を変える。
func chownIfNeeded(p string, d fs.DirEntry, uid, gid uint32) error {
	fi, err := d.Info()
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid == uid && st.Gid == gid {
		return nil
	}
	return os.Lchown(p, int(uid), int(gid))
}

// removeRuntimeEntry は、passwd から init が加えたエントリーの行を除いた内容を返す。
// 名前が runtimeUserName で、GECOS が runtimeUserMark の行だけを除く。runner イメージが持つ同じ名前のユーザーは残す。
func removeRuntimeEntry(passwd []byte) []byte {
	var out []byte
	for line := range bytes.Lines(passwd) {
		if f, ok := splitPasswdLine(line); ok && f[passwdName] == runtimeUserName && f[passwdGECOS] == runtimeUserMark {
			continue
		}
		out = append(out, line...)
	}
	return out
}

// splitPasswdLine は、/etc/passwd の 1 行 line を、末尾の改行を除いて : で分けたフィールドを返す。
// フィールドが passwdFields 個より少なければ、エントリーの行ではないものとして ok を false にする。
// 多い行はエントリーの行として扱う。ユーザーの解決に使う rootfs.ParseUser が、フィールドが passwdFields 個以上の行をエントリーとして読むので、
// 同じ行をユーザーとして扱うためである。
func splitPasswdLine(line []byte) (fields []string, ok bool) {
	fields = strings.Split(strings.TrimRight(string(line), "\r\n"), ":")
	return fields, len(fields) >= passwdFields
}

// runtimeEntry は、uid と gid を持つエントリーの行を、改行を含めずに返す。
// ホームディレクトリを HOME と同じにするのは、ssh などが HOME ではなく getpwuid のホームディレクトリを使うためである。
// シェルを /bin/sh にするのは、nologin にすると、ユーザーのシェルでコマンドを実行するツールが失敗するためである。
func runtimeEntry(uid, gid uint32) string {
	return fmt.Sprintf("%s:x:%d:%d:%s:%s:/bin/sh", runtimeUserName, uid, gid, runtimeUserMark, spec.RunnerHomePath)
}

// addRuntimeEntry は、passwd の末尾に uid と gid のエントリーを加えた内容を返す。
// passwd は、removeRuntimeEntry で init のエントリーを除いた内容である。
// 同じ名前のユーザーがすでにいれば、エラーを返す。
func addRuntimeEntry(passwd []byte, uid, gid uint32) ([]byte, error) {
	for line := range bytes.Lines(passwd) {
		if f, ok := splitPasswdLine(line); ok && f[passwdName] == runtimeUserName {
			return nil, fmt.Errorf("user name %q is already used by uid %s", runtimeUserName, f[passwdUID])
		}
	}
	out := bytes.Clone(passwd)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, runtimeEntry(uid, gid)+"\n"...), nil
}

// updatePasswd は、path（/etc/passwd）から前回の起動で加えたエントリーを除き、needEntry なら u のエントリーを加える。
// current は、path の現在の内容である。内容が変わらなければ書き換えない。
//
// エントリーがある状態にできたら u.Name を runtimeUserName にする。
// 書き換えられない場合は、警告をログに書いて続ける。
// テストコマンドはユーザー名なしで動くが、生成物の所有者を揃えるという目的は果たせるためである。
func updatePasswd(path string, current []byte, u *spec.RunnerUser, needEntry bool, log *logger) {
	next := removeRuntimeEntry(current)
	if !needEntry {
		if bytes.Equal(next, current) {
			return
		}
		if err := replacePasswd(path, next); err != nil {
			log.Printf("runner user: cannot remove the previous %s entry from %s: %v", runtimeUserName, path, err)
		}
		return
	}
	next, err := addRuntimeEntry(next, u.UID, u.GID)
	if err == nil && !bytes.Equal(next, current) {
		if err = replacePasswd(path, next); err == nil {
			log.Printf("runner user: added %s entry %s for uid %d with home %s", path, runtimeUserName, u.UID, u.Home)
		}
	}
	if err != nil {
		log.Printf("runner user: cannot add uid %d to %s: %v; the test command runs without a user name", u.UID, path, err)
		return
	}
	u.Name = runtimeUserName
}

// replacePasswd は、path のファイルの内容を data に置き換える。
//
// 同じディレクトリの一時ファイルに書いてから、rename で置き換える。その場で書き換えないのは、
// docker run -v でホストのファイルを bind mount している場合に、ホストのファイルを書き換えないためである。
// bind mount したファイルへの rename は EBUSY で失敗する。
// パーミッションと所有者は元のファイルに合わせる。元のファイルがなければ、0644 で作る。親のディレクトリがなければ 0755 で作る。
// path がシンボリックリンクなら、runner イメージの構成を変えないように、置き換えずにエラーを返す。
func replacePasswd(path string, data []byte) (err error) {
	perm := fs.FileMode(0o644)
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err = mkdir(filepath.Dir(path), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	case err != nil:
		return err
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%s is a symbolic link", path)
	default:
		perm = fi.Mode().Perm()
	}

	tmp := filepath.Join(filepath.Dir(path), passwdTempName)
	// 前回の書き込みが途中で止まると、一時ファイルが残る。O_EXCL で作れるように消しておく。
	if err = os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: 呼び出し側が渡す /etc/passwd と同じディレクトリの決まった名前である
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	var steps []func() error
	if fi != nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			steps = append(steps, func() error { return f.Chown(int(st.Uid), int(st.Gid)) })
		}
	}
	// 作るときのパーミッションは umask で狭まるので、設定し直す。
	steps = append(steps, func() error { return f.Chmod(perm) })
	if err = writeAndClose(f, data, steps...); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
