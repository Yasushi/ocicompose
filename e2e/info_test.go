//go:build e2e

package e2e

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// checkNoLeak は、info の出力に、利用者を特定しうる値 secret が含まれないことを確かめる。
func checkNoLeak(t *testing.T, r result, label, secret string) {
	t.Helper()
	if secret != "" && strings.Contains(r.stdout+r.stderr, secret) {
		t.Errorf("info の出力に%s（%q）が含まれている\n%s", label, secret, r)
	}
}

// dockerValue は、docker CLI の 1 行の出力を返す。
func dockerValue(t *testing.T, args ...string) string {
	t.Helper()
	r := command(t, "docker", args...)
	if r.code != 0 {
		t.Fatalf("docker %s が失敗した\n%s", strings.Join(args, " "), r)
	}
	return strings.TrimSpace(r.stdout)
}

// TestInfo は、info が手元の Docker の情報を書き、利用者を特定しうる値を書かないことと、
// デーモンに接続できない場合も、集められた情報を書いて終了コード 0 で終わることを確かめる。
func TestInfo(t *testing.T) {
	t.Run("デーモンに接続できる", func(t *testing.T) {
		r := command(t, ocicomposeBin, "info")
		if r.code != 0 || r.stderr != "" {
			t.Fatalf("info が失敗したか、標準エラー出力に書いた\n%s", r)
		}
		t.Logf("info の出力:\n%s", r.stdout)
		for _, want := range []string{
			"- server version: " + dockerValue(t, "version", "--format", "{{.Server.Version}}") + "\n",
			"- operating system: " + dockerValue(t, "info", "--format", "{{.OperatingSystem}}") + "\n",
			"- docker context: " + dockerValue(t, "context", "show") + "\n",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("info の出力に %q がない\n%s", want, r)
			}
		}
		// デーモンに接続できれば、集められない項目はない。
		if strings.Contains(r.stdout, "docker command") {
			t.Errorf("docker CLI の失敗が書かれている\n%s", r)
		}

		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatalf("ホームディレクトリを得られない: %v", err)
		}
		checkNoLeak(t, r, "ホームディレクトリ", home)
		checkNoLeak(t, r, "デーモンの ID", dockerValue(t, "info", "--format", "{{.ID}}"))
		hostname, err := os.Hostname()
		if err != nil {
			t.Fatalf("ホスト名を得られない: %v", err)
		}
		for label, name := range map[string]string{"ホスト名": hostname, "デーモンのホスト名": dockerValue(t, "info", "--format", "{{.Name}}")} {
			// 短いホスト名は、ほかの語の一部と区別できない。
			if len(name) <= 3 {
				t.Logf("%s %q は 3 文字以下なので、出力に含まれないことの確認を省く", label, name)
				continue
			}
			checkNoLeak(t, r, label, name)
		}
	})

	// 接続できないソケットのパスは、docker CLI の標準エラー出力に入る。info はそれを書かない。
	t.Run("デーモンに接続できない", func(t *testing.T) {
		const socket = "/nonexistent/docker.sock"
		r := commandEnv(t, []string{"DOCKER_HOST=unix://" + socket}, ocicomposeBin, "info")
		if r.code != 0 {
			t.Fatalf("info が終了コード 0 で終わらない\n%s", r)
		}
		for _, want := range []string{
			"- detected: unknown\n",
			"- DOCKER_HOST: set\n",
			"- server version: unavailable (docker command exited with status 1;",
			// クライアントの版は、デーモンに接続できなくても載せ、その下に理由を書く。
			"### docker version\n```text\nClient:",
			"\n```\n\nunavailable (docker command exited with status 1;",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("info の出力に %q がない\n%s", want, r)
			}
		}
		checkNoLeak(t, r, "ソケットのパス", socket)
	})

	// 接続を受け付けて何も返さないソケットで、応答しないデーモンの状況を作る。
	// docker CLI の呼び出しを 2 回打ち切るので、20 秒ほどかかる。
	// 1 回目の docker version が打ち切られると、2 回目の docker version は呼ばない。
	t.Run("デーモンが応答しない", func(t *testing.T) {
		// Unix ドメインソケットのパスには長さの上限があるので、t.TempDir より短いパスを使う。
		dir, err := os.MkdirTemp("/tmp", "ocicompose-e2e")
		if err != nil {
			t.Fatalf("一時ディレクトリを作れない: %v", err)
		}
		t.Cleanup(func() {
			if rerr := os.RemoveAll(dir); rerr != nil {
				t.Logf("一時ディレクトリ %s を消せなかった: %v", dir, rerr)
			}
		})
		socket := filepath.Join(dir, "docker.sock")
		// 接続は、Accept を呼ばなくてもカーネルの待ち行列に入って成立する。
		l, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatalf("ソケットを作れない: %v", err)
		}
		defer l.Close()

		r := commandEnv(t, []string{"DOCKER_HOST=unix://" + socket}, ocicomposeBin, "info")
		if r.code != 0 {
			t.Fatalf("info が終了コード 0 で終わらない\n%s", r)
		}
		for _, want := range []string{
			"- server version: unavailable (docker command timed out after 10s)\n",
			"### docker version\nunavailable (skipped because an earlier docker version timed out)\n",
		} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("info の出力に %q がない\n%s", want, r)
			}
		}
		checkNoLeak(t, r, "ソケットのパス", socket)
	})
}
