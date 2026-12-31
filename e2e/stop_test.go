//go:build e2e

package e2e

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	// dockerStopGrace は、docker stop -t で明示する猶予である。これを過ぎると Docker がコンテナに SIGKILL を送る。
	// Docker Engine の既定の猶予（10 秒）に合わせる。init の既定の待ち時間（8 秒）がその中に収まることを確かめるためである。
	// -t を省かずに明示するのは、Docker Desktop が既定の猶予を 10 秒より短く設定することがあり、省くとこれを確かめられないためである。
	dockerStopGrace = 10 * time.Second
	// defaultStopTimeout は、init が SIGKILL に切り替えるまでの既定の待ち時間（OCICOMPOSE_STOP_TIMEOUT の既定値）である。
	defaultStopTimeout = 8 * time.Second
	// dockerKilledExitCode は、Docker が SIGKILL でコンテナを強制終了したときの終了コード（128 + 9）である。
	dockerKilledExitCode = 137
	// sigtermExitCode は、テストコマンドを指定して SIGTERM で停止したときの init の終了コード（128 + 15）である。
	sigtermExitCode = 143
)

// trapCommand は、SIGTERM を受け取ったら GOT TERM を出して終了コード 0 で終わるテストコマンドである。
// プロセスグループへの SIGTERM で sleep が終わり、シェルが trap を実行する。
var trapCommand = []string{"sh", "-c", `trap "echo GOT TERM; exit 0" TERM; while :; do sleep 1; done`}

// stopResult は、docker stop でコンテナを止めた結果である。
type stopResult struct {
	// elapsed は、docker stop にかかった時間である。
	elapsed time.Duration
	// code は、コンテナの終了コード（docker inspect の State.ExitCode）である。
	code int
	// logs は、docker logs の結果である。標準出力はテストコマンドとサービスの出力、標準エラー出力は init のログである。
	logs result
}

// String は、失敗したときのログに使うため、結果をまとめた文字列を返す。
func (r stopResult) String() string {
	return "docker stop の所要時間: " + r.elapsed.String() + "\nコンテナの終了コード: " + strconv.Itoa(r.code) + "\n" + r.logs.String()
}

// startReady は、統合イメージを docker run -d で起動し、準備完了を待ってから、コンテナの名前を返す。
// コンテナは、テストの終了時に docker rm -f で消す。
func startReady(t *testing.T, image string, runArgs []string, testCommand ...string) string {
	t.Helper()
	container := containerName(t)
	args := []string{"run", "-d", "--name", container}
	args = append(args, runArgs...)
	args = append(args, image)
	args = append(args, testCommand...)
	if r := command(t, "docker", args...); r.code != 0 {
		t.Fatalf("コンテナを起動できなかった\n%s", r)
	}
	if r := command(t, "docker", "exec", container, "/.ocicompose/ocicompose", "wait", "--timeout", "3m"); r.code != 0 {
		logs := command(t, "docker", "logs", container)
		t.Fatalf("準備完了にならなかった\n%s\n--- コンテナのログ ---\n%s", r, logs)
	}
	return container
}

// startAndStop は統合イメージを startReady で起動し、準備完了を待ってから docker stop で止める。猶予は dockerStopGrace にする。
// コンテナは、テストの終了時に docker rm -f で消す。
func startAndStop(t *testing.T, image string, runArgs []string, testCommand ...string) stopResult {
	t.Helper()
	container := startReady(t, image, runArgs, testCommand...)
	start := time.Now()
	if r := command(t, "docker", "stop", "-t", strconv.Itoa(int(dockerStopGrace/time.Second)), container); r.code != 0 {
		t.Fatalf("docker stop が失敗した\n%s", r)
	}
	elapsed := time.Since(start)
	inspect := command(t, "docker", "inspect", "--format", "{{.State.ExitCode}}", container)
	if inspect.code != 0 {
		t.Fatalf("docker inspect が失敗した\n%s", inspect)
	}
	code, err := strconv.Atoi(strings.TrimSpace(inspect.stdout))
	if err != nil {
		t.Fatalf("コンテナの終了コード %q を解析できない: %v", inspect.stdout, err)
	}
	return stopResult{elapsed: elapsed, code: code, logs: command(t, "docker", "logs", container)}
}

// lineIndex は、out の中で want を含む最初の行の番号（0 始まり）を返す。なければ -1 を返す。
func lineIndex(out, want string) int {
	i := 0
	for line := range strings.Lines(out) {
		if strings.Contains(line, want) {
			return i
		}
		i++
	}
	return -1
}

// assertBefore は、init のログで、first を含む行が second を含む行より前にあることを確かめる。
func assertBefore(t *testing.T, r stopResult, first, second string) {
	t.Helper()
	i, j := lineIndex(r.logs.stderr, first), lineIndex(r.logs.stderr, second)
	switch {
	case i < 0:
		t.Errorf("init のログに %q がない\n%s", first, r)
	case j < 0:
		t.Errorf("init のログに %q がない\n%s", second, r)
	case i >= j:
		t.Errorf("init のログで、%q が %q より前にない\n%s", first, second, r)
	}
}

// TestStop は、docker stop での停止の処理（テストコマンドへの SIGTERM、依存の逆順、SIGKILL に切り替えるまでの待ち時間）を確かめる。
// 公式イメージの停止は、統合イメージを作り直さないように TestMySQLRedis で確かめる。
func TestStop(t *testing.T) {
	stopImage := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "stop", "compose.yml"), "stop")
	killImage := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "stop-kill", "compose.yml"), "stop-kill")

	// テストコマンドとサービスが SIGTERM で終わり、docker stop の猶予の中でコンテナが止まる。
	// 依存の逆順は、同じコンテナのログで確かめる。
	t.Run("SIGTERM での停止と依存の逆順", func(t *testing.T) {
		r := startAndStop(t, stopImage, privilegedRunArgs, trapCommand...)
		// テストコマンドを指定して SIGTERM で止めたので、テストコマンドの終了コードによらず 128 + 15 になる。
		// Docker が強制終了した場合は 137 になる。
		if r.code != sigtermExitCode {
			t.Errorf("コンテナの終了コードが %d でない\n%s", sigtermExitCode, r)
		}
		if !hasLine(r.logs.stdout, "GOT TERM") {
			t.Errorf("テストコマンドが SIGTERM を受け取っていない（標準出力に GOT TERM がない）\n%s", r)
		}
		if strings.Contains(r.logs.stderr, "SIGKILL") {
			t.Errorf("init が SIGKILL を送った\n%s", r)
		}
		if r.elapsed >= dockerStopGrace {
			t.Errorf("docker stop が %s 以内に終わらなかった\n%s", dockerStopGrace, r)
		}
		// テストコマンドが終わってから、依存する側の app に SIGTERM を送る。
		assertBefore(t, r, "command: SIGTERM", "command: stopped")
		assertBefore(t, r, "command: stopped", "app: SIGTERM")
		// app が終わってから、app が依存する base に SIGTERM を送る。
		assertBefore(t, r, "app: stopped", "base: SIGTERM")
	})

	// SIGTERM を無視するサービスがあっても、既定の 8 秒で init が SIGKILL を送り、docker stop の猶予より先に終わる。
	t.Run("既定の待ち時間", func(t *testing.T) {
		r := startAndStop(t, killImage, privilegedRunArgs)
		// テストコマンドを指定せずに SIGTERM で止めたので 0 になる。Docker が強制終了した場合は 137 になる。
		if r.code != 0 {
			t.Errorf("コンテナの終了コードが %d で、0 でない（%d なら Docker が強制終了した）\n%s", r.code, dockerKilledExitCode, r)
		}
		if lineIndex(r.logs.stderr, "stubborn: SIGKILL") < 0 {
			t.Errorf("init のログに stubborn: SIGKILL がない\n%s", r)
		}
		// 下限は、init が既定の待ち時間だけ待ってから SIGKILL を送ることを確かめる。
		// 上限は docker stop の猶予である。猶予が過ぎると Docker が SIGKILL でコンテナを強制終了するので、
		// 上限に達したなら、init の既定の待ち時間が Docker Engine の既定の猶予の中に収まっていない。
		// 2 つの差の 2 秒は、init が SIGKILL を送ってからサービスを回収して終わり、docker stop が戻るまでの時間に充てる。
		if r.elapsed < defaultStopTimeout || r.elapsed >= dockerStopGrace {
			t.Errorf("docker stop の所要時間が %s 以上 %s 未満でない\n%s", defaultStopTimeout, dockerStopGrace, r)
		}
	})

	// OCICOMPOSE_STOP_TIMEOUT で、SIGKILL に切り替えるまでの待ち時間を短くできる。
	t.Run("OCICOMPOSE_STOP_TIMEOUT", func(t *testing.T) {
		runArgs := append([]string{"-e", "OCICOMPOSE_STOP_TIMEOUT=2s"}, privilegedRunArgs...)
		r := startAndStop(t, killImage, runArgs)
		if r.code != 0 {
			t.Errorf("コンテナの終了コードが 0 でない\n%s", r)
		}
		if lineIndex(r.logs.stderr, "stubborn: SIGKILL") < 0 {
			t.Errorf("init のログに stubborn: SIGKILL がない\n%s", r)
		}
		if r.elapsed >= defaultStopTimeout {
			t.Errorf("docker stop が既定の待ち時間 %s より前に終わらなかった\n%s", defaultStopTimeout, r)
		}
	})
}
