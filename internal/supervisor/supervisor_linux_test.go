package supervisor

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// TestHandleExitsSimultaneous は、テストコマンドとサービスが同時に終わり、1 回の reap でまとめて回収したときの処理を確かめる。
// 停止の処理に入る理由になった終了のあとに残った終了も、状態に反映しなければならない。
// 反映しないと、停止の処理が終わったサービスを動いているとみなし、期限まで待ったうえで回収済みの pgid にシグナルを送る。
// 本物の子プロセスを 2 つ起動し、両方が終わってから reap を 1 回だけ呼ぶことで、この状況を作る。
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
		b, err := os.ReadFile(path) //nolint:gosec // G304: 読むのは、テストが起動した子プロセスの /proc の stat である。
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
