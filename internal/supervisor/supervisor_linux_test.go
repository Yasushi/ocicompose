package supervisor

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// TestHandleExitsSimultaneous は、テストコマンドとサービスが同時に終わり、1 回の reap でまとめて回収したときの処理を確かめる。
// 停止の処理に入る理由になった終了のあとに残った終了も、状態に反映しなければならない。
// 反映しないと、停止の処理が終わったサービスを動いているとみなし、期限まで待ったうえで回収済みの pgid にシグナルを送る。
// 本物の子プロセスを 2 つ起動し、両方が終わってから reap を 1 回だけ呼んで、この状況を作る。
func TestHandleExitsSimultaneous(t *testing.T) {
	var log bytes.Buffer
	st := &serviceState{svc: &spec.Service{Name: "db"}, started: true}
	sv := &supervisor{
		log:        &logger{w: &log},
		states:     []*serviceState{st},
		procs:      procTable{procs: map[int]*proc{}},
		cmdRunning: true,
	}

	// テストコマンドは終了コード 3、サービスは終了コード 4 で、起動してすぐに終わる。
	cmdPID := spawnExit(t, sv, &proc{kind: kindCommand}, 3)
	svcPID := spawnExit(t, sv, &proc{kind: kindService, st: st}, 4)
	sv.cmdPID = cmdPID
	st.pid = svcPID
	waitZombie(t, cmdPID)
	waitZombie(t, svcPID)

	rs := sv.procs.reap()
	if len(rs) != 2 {
		t.Fatalf("1 回の reap で回収したプロセスが %d 個、期待値は 2 個", len(rs))
	}
	// wait4 が返す順は決まっていないので、先に処理した終了から期待する終了コードを決める。
	// テストコマンドが先ならその終了コード、サービスが先なら ExitFailure で停止の処理に入る。
	want := ExitFailure
	if rs[0].p.kind == kindCommand {
		want = 3
	}

	code, stop := sv.handleExits(rs)
	if !stop {
		t.Fatalf("停止の処理に入らなかった")
	}
	if code != want {
		t.Errorf("終了コードが %d、期待値は %d", code, want)
	}
	if !st.exited {
		t.Errorf("同時に終わったサービスを終わったと記録しなかった。ログ:\n%s", log.String())
	}
	if sv.cmdRunning {
		t.Errorf("同時に終わったテストコマンドを終わったと記録しなかった。ログ:\n%s", log.String())
	}
	if running := sv.runningServices(); len(running) != 0 {
		t.Errorf("動いているとみなすサービスが残っている: %v", running)
	}
}

// spawnExit は、終了コード code ですぐに終わる子プロセスを sv の表に p として登録して起動し、pid を返す。
func spawnExit(t *testing.T, sv *supervisor, p *proc, code int) int {
	t.Helper()
	argv := []string{"sh", "-c", "exit " + strconv.Itoa(code)}
	attr := &syscall.ProcAttr{Files: []uintptr{os.Stdin.Fd(), os.Stdout.Fd(), os.Stderr.Fd()}}
	pid, err := sv.procs.spawn(p, func() (int, error) {
		return syscall.ForkExec("/bin/sh", argv, attr) //nolint:gosec // G204: テストが組み立てた固定のコマンドを起動する。
	})
	if err != nil {
		t.Fatalf("子プロセスの起動に失敗した: %v", err)
	}
	return pid
}

// waitZombie は、pid の子プロセスが終わり、回収を待つ状態（ゾンビ）になるまで待つ。
// 回収はしないので、そのあとの reap がこの子プロセスを回収する。
func waitZombie(t *testing.T, pid int) {
	t.Helper()
	path := "/proc/" + strconv.Itoa(pid) + "/stat"
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path) //nolint:gosec // G304: テストが起動した子プロセスの /proc の stat を読む。
		if err != nil {
			t.Fatalf("%s の読み取りに失敗した: %v", path, err)
		}
		// stat の 3 つ目の欄がプロセスの状態である。2 つ目の欄（コマンド名）は括弧で囲まれ、空白を含みうるので、最後の ) の後ろを読む。
		rest := string(b[strings.LastIndexByte(string(b), ')')+1:])
		if fields := strings.Fields(rest); len(fields) > 0 && fields[0] == "Z" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pid %d の子プロセスが 10 秒以内に終わらなかった", pid)
}

// skipWithoutMknod は、このテストのプロセスが文字デバイスを作れなければテストを飛ばす。
// 代替モードの mknod には CAP_MKNOD が要り、一般ユーザーで実行するテストでは作れないためである。
func skipWithoutMknod(t *testing.T) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "probe")
	if err := unix.Mknod(p, unix.S_IFCHR|0o600, int(unix.Mkdev(1, 3))); err != nil { //nolint:gosec // G115: デバイス番号は 1 と 3 の定数で、int に収まる
		t.Skipf("文字デバイスを作れないので飛ばす: %v", err)
	}
}

// newFallbackRoot は、/dev の下に、文字デバイスでない null（通常のファイル）と zero（rootfs の外のファイルを指すシンボリックリンク）を持つ rootfs を作る。
// rootfs のパスと、zero が指す rootfs の外のファイルのパスを返す。
func newFallbackRoot(t *testing.T) (root, outside string) {
	t.Helper()
	root = t.TempDir()
	dev := filepath.Join(root, "dev")
	if err := os.Mkdir(dev, 0o750); err != nil {
		t.Fatalf("/dev の作成に失敗した: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dev, "null"), []byte("image\n"), 0o600); err != nil {
		t.Fatalf("/dev/null の作成に失敗した: %v", err)
	}
	outside = filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside\n"), 0o600); err != nil {
		t.Fatalf("rootfs の外のファイルの作成に失敗した: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(dev, "zero")); err != nil {
		t.Fatalf("/dev/zero のシンボリックリンクの作成に失敗した: %v", err)
	}
	return root, outside
}

// TestFallbackDevReplace は、代替モードで、文字デバイスでないものを消して文字デバイスを作ることを確かめる。
// シンボリックリンクはリンク自身を消し、リンク先（rootfs の外）を変えないことも確かめる。
func TestFallbackDevReplace(t *testing.T) {
	skipWithoutMknod(t)
	root, outside := newFallbackRoot(t)
	var buf bytes.Buffer
	svc := &spec.Service{Name: "db", Root: root}
	if err := fallbackDev(svc, filepath.Join(root, "dev"), true, &logger{w: &buf}); err != nil {
		t.Fatalf("代替モードの /dev の用意に失敗した: %v", err)
	}
	for _, d := range fallbackDevices {
		fi, err := os.Lstat(filepath.Join(root, "dev", d.name))
		if err != nil {
			t.Errorf("/dev/%s の情報を取れなかった: %v", d.name, err)
			continue
		}
		if fi.Mode()&fs.ModeCharDevice == 0 {
			t.Errorf("/dev/%s の種類が %s、文字デバイスを期待した", d.name, fi.Mode())
		}
	}
	data, err := os.ReadFile(outside) //nolint:gosec // G304: outside は t.TempDir() の下のパスである。
	if err != nil || string(data) != "outside\n" {
		t.Errorf("rootfs の外のファイルが %q（%v）、元の内容 %q のままであることを期待した", data, err, "outside\n")
	}
	// /dev/fd は、ないので /proc/self/fd へのシンボリックリンクとして作る。
	if target, err := os.Readlink(filepath.Join(root, "dev", "fd")); err != nil || target != "/proc/self/fd" {
		t.Errorf("/dev/fd のリンク先が %q（%v）、期待値は %q", target, err, "/proc/self/fd")
	}
	if buf.Len() != 0 {
		t.Errorf("ログが %q、何も出ないことを期待した", buf.String())
	}
}

// TestFallbackDevKeep は、コンテナの /dev の bind mount を外せなかった場合（replace が false）に、
// 文字デバイスでないものを消さずに残し、その旨をログに出すことを確かめる。
// dev がコンテナの /dev を指しているときに、コンテナの /dev のものを消さないためである。
func TestFallbackDevKeep(t *testing.T) {
	skipWithoutMknod(t)
	root, outside := newFallbackRoot(t)
	var buf bytes.Buffer
	svc := &spec.Service{Name: "db", Root: root}
	if err := fallbackDev(svc, filepath.Join(root, "dev"), false, &logger{w: &buf}); err != nil {
		t.Fatalf("代替モードの /dev の用意に失敗した: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "dev", "null")) //nolint:gosec // G304: root は t.TempDir() で作ったディレクトリである。
	if err != nil || string(data) != "image\n" {
		t.Errorf("/dev/null の内容が %q（%v）、元の内容 %q のままであることを期待した", data, err, "image\n")
	}
	if target, lerr := os.Readlink(filepath.Join(root, "dev", "zero")); lerr != nil || target != outside {
		t.Errorf("/dev/zero のリンク先が %q（%v）、元のリンク先 %q のままであることを期待した", target, lerr, outside)
	}
	for _, name := range []string{"null", "zero"} {
		want := "[ocicompose] db: /dev/" + name + " exists and is not a character device; not replaced because /dev of the container is still mounted\n"
		if !strings.Contains(buf.String(), want) {
			t.Errorf("ログが %q、%q を含むことを期待した", buf.String(), want)
		}
	}
	// ほかのデバイスは、ないので作る。
	fi, err := os.Lstat(filepath.Join(root, "dev", "full"))
	if err != nil || fi.Mode()&fs.ModeCharDevice == 0 {
		t.Errorf("/dev/full が文字デバイスとして作られていない: %v", err)
	}
}

// TestFallbackDevNonEmptyDir は、文字デバイスの名前に中身のあるディレクトリがあれば、消さずに、消せなかったことをログに出して続けることを確かめる。
func TestFallbackDevNonEmptyDir(t *testing.T) {
	skipWithoutMknod(t)
	root := t.TempDir()
	dir := filepath.Join(root, "dev", "tty")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("/dev/tty のディレクトリの作成に失敗した: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep"), nil, 0o600); err != nil {
		t.Fatalf("/dev/tty の中のファイルの作成に失敗した: %v", err)
	}
	var buf bytes.Buffer
	svc := &spec.Service{Name: "db", Root: root}
	if err := fallbackDev(svc, filepath.Join(root, "dev"), true, &logger{w: &buf}); err != nil {
		t.Fatalf("代替モードの /dev の用意に失敗した: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "keep")); err != nil {
		t.Errorf("ディレクトリの中のファイルが消えた: %v", err)
	}
	if want := "[ocicompose] db: remove /dev/tty: "; !strings.Contains(buf.String(), want) {
		t.Errorf("ログが %q、%q を含むことを期待した", buf.String(), want)
	}
	if _, err := os.Lstat(filepath.Join(root, "dev", "null")); errors.Is(err, fs.ErrNotExist) {
		t.Error("ほかのデバイスを作らずに止まった")
	}
}
