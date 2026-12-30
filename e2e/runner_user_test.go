//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

const (
	// userScript は、テストコマンドのユーザーと権限の状態を "<項目>: <値>" の行で出すシェルの断片である。parseItems で照合する。
	// id -un は、名前を引けないと標準出力に uid を書いて失敗するので、出力ではなく終了コードで名前の有無を判定する。
	userScript = `echo "uid: $(id -u)"; echo "gid: $(id -g)"; name=$(id -un 2>/dev/null) || name=none; echo "name: $name"; echo "home: $HOME"
echo "CapEff: $(sed -n 's/^CapEff:[[:space:]]*//p' /proc/self/status)"
echo "NoNewPrivs: $(sed -n 's/^NoNewPrivs:[[:space:]]*//p' /proc/self/status)"
`
	// noCaps は、ケーパビリティを 1 つも持たないときの CapEff の値である。
	noCaps = "0000000000000000"
	// runnerHome は、uid が /etc/passwd にないときのホームディレクトリである。
	runnerHome = "/run/ocicompose/home"
)

// withUser は、OCICOMPOSE_USER に v を渡して統合イメージを起動する docker run のオプションを返す。
func withUser(v string, extra ...string) []string {
	return slices.Concat(privilegedRunArgs, []string{"-e", "OCICOMPOSE_USER=" + v}, extra)
}

// checkItems は、テストコマンドが終了コード 0 で終わり、userScript の出力の項目が want と一致することを確かめる。
func checkItems(t *testing.T, r result, want map[string]string) {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("テストコマンドが終了コード 0 で終わらなかった\n%s", r)
	}
	got := parseItems(r.stdout)
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %q、期待する値は %q\n%s", key, got[key], value, r)
		}
	}
}

// checkLog は、init のログに want を含むことを確かめる。
func checkLog(t *testing.T, r result, want string) {
	t.Helper()
	if !strings.Contains(r.stderr, want) {
		t.Errorf("init のログに %q がない\n%s", want, r)
	}
}

// TestRunnerUser は、docker run -e OCICOMPOSE_USER でテストコマンドのユーザーを上書きできることを確かめる
// （docs/design.md の「実行時にユーザーを変える」）。
func TestRunnerUser(t *testing.T) {
	image := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "runner-user", "compose.yml"), "runner-user")

	// 指定しない場合と空文字列の場合は、runner イメージの USER（runner）で実行する。
	fromImage := map[string]string{"uid": "1000", "gid": "1000", "name": "runner", "home": "/home/runner"}
	t.Run("指定なし", func(t *testing.T) {
		r := runContainer(t, image, privilegedRunArgs, "", "sh", "-c", userScript)
		checkItems(t, r, fromImage)
		checkLog(t, r, `runner user "runner" from the image: uid 1000, gid 1000`)
	})
	t.Run("空文字列", func(t *testing.T) {
		r := runContainer(t, image, withUser(""), "", "sh", "-c", userScript)
		checkItems(t, r, fromImage)
		checkLog(t, r, `runner user "runner" from the image: uid 1000, gid 1000`)
	})

	// /etc/passwd にない uid では、init がエントリーを加え、書き込めるホームディレクトリを用意する。
	// uid と gid に別の値を使い、取り違えがないことも確かめる。
	t.Run("/etc/passwd にない uid", func(t *testing.T) {
		script := userScript + `echo "stat: $(stat -c '%u %g %a' "$HOME")"
touch "$HOME/x" && echo "touch: ok"
grep '^ocicompose:' /etc/passwd
`
		r := runContainer(t, image, withUser("4242:4343"), "", "sh", "-c", script)
		checkItems(t, r, map[string]string{
			"uid": "4242", "gid": "4343", "name": "ocicompose", "home": runnerHome,
			"CapEff": noCaps, "NoNewPrivs": "1",
			"stat": "4242 4343 700", "touch": "ok",
		})
		if want := "ocicompose:x:4242:4343:ocicompose runtime user:/run/ocicompose/home:/bin/sh"; !hasLine(r.stdout, want) {
			t.Errorf("/etc/passwd に %q の行がない\n%s", want, r)
		}
		checkLog(t, r, "runner user: added /etc/passwd entry ocicompose for uid 4242 with home /run/ocicompose/home")
	})

	t.Run("名前", func(t *testing.T) {
		r := runContainer(t, image, withUser("runner"), "", "sh", "-c", userScript)
		checkItems(t, r, map[string]string{"uid": "1000", "home": "/home/runner"})
		checkLog(t, r, `runner user "runner" from OCICOMPOSE_USER: uid 1000, gid 1000`)
	})

	// root を指定しても、x-ocicompose.privileged が false なら、ケーパビリティを持たない。
	t.Run("root", func(t *testing.T) {
		r := runContainer(t, image, withUser("root"), "", "sh", "-c", userScript)
		checkItems(t, r, map[string]string{"uid": "0", "CapEff": noCaps, "NoNewPrivs": "1"})
	})

	// OCICOMPOSE_USER の主な用途である。bind mount したディレクトリの生成物の所有者を、ホストのユーザーに揃える。
	t.Run("ホストの uid で bind mount", func(t *testing.T) {
		work := t.TempDir()
		r := runContainer(t, image, withUser(fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())), work, "touch", "/work/out")
		if r.code != 0 {
			t.Fatalf("bind mount したディレクトリにファイルを作れなかった\n%s", r)
		}
		fi, err := os.Stat(filepath.Join(work, "out"))
		if err != nil {
			t.Fatalf("テストコマンドが作ったファイルをホストから見られない: %v", err)
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatalf("ファイルの所有者を取れない: %T", fi.Sys())
		}
		if runtime.GOOS != "linux" {
			// macOS では、Docker のファイル共有が所有者を変換するので、照合しない。
			t.Logf("ホストから見た所有者は uid %d、gid %d である", st.Uid, st.Gid)
			return
		}
		if int(st.Uid) != os.Getuid() || int(st.Gid) != os.Getgid() {
			t.Errorf("所有者が uid %d、gid %d で、ホストのユーザー（uid %d、gid %d）と一致しない", st.Uid, st.Gid, os.Getuid(), os.Getgid())
		}
	})

	// ホストの /etc/passwd を bind mount した場合は、書き換えずに警告して続ける。
	t.Run("書き込めない /etc/passwd", func(t *testing.T) {
		const content = "root:x:0:0:root:/root:/bin/bash\nrunner:x:1000:1000::/home/runner:/bin/sh\n"
		passwd := filepath.Join(t.TempDir(), "passwd")
		if err := os.WriteFile(passwd, []byte(content), 0o644); err != nil { //nolint:gosec // G306: コンテナの中の一般ユーザーが読めなければならない
			t.Fatalf("passwd を書けない: %v", err)
		}
		r := runContainer(t, image, withUser("4242:4242", "-v", passwd+":/etc/passwd:ro"), "", "sh", "-c", userScript)
		checkItems(t, r, map[string]string{"uid": "4242", "name": "none", "home": runnerHome})
		checkLog(t, r, "cannot add uid 4242 to /etc/passwd")
		got, err := os.ReadFile(passwd) //nolint:gosec // G304: passwd は t.TempDir() の下のパスである。
		if err != nil || string(got) != content {
			t.Errorf("ホストの passwd が %q に変わった（err: %v）", got, err)
		}
	})

	// 値の誤りは、サービスを起動する前に終了コード 2 で知らせる。
	for _, tt := range []struct{ name, value, wantLog string }{
		{name: "不正な名前", value: "nosuch", wantLog: `OCICOMPOSE_USER: user "nosuch" not found in /etc/passwd`},
		{name: "使えない uid", value: "4294967295", wantLog: `OCICOMPOSE_USER: invalid user spec "4294967295"`},
		{name: "不正な書式", value: "a:b:c", wantLog: `OCICOMPOSE_USER: invalid user spec "a:b:c"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := runContainer(t, image, withUser(tt.value), "", "true")
			if r.code != 2 {
				t.Errorf("終了コードが 2 でない\n%s", r)
			}
			checkLog(t, r, tt.wantLog)
			if strings.Contains(r.stderr, "box: started") {
				t.Errorf("誤りを知らせる前にサービスを起動した\n%s", r)
			}
		})
	}

	// 権限を落としたテストコマンドが OCICOMPOSE_USER を書き換えて run を呼び直しても、root にはなれない。
	t.Run("テストコマンドから呼び直す", func(t *testing.T) {
		r := runContainer(t, image, withUser("4242:4242"), "", "sh", "-c",
			`OCICOMPOSE_USER=0 /.ocicompose/ocicompose run --no-wait -- id -u; echo "rerun: $?"`)
		checkItems(t, r, map[string]string{"rerun": "126"})
		if hasLine(r.stdout, "0") {
			t.Errorf("呼び直した run が root でコマンドを実行した\n%s", r)
		}
	})

	// docker exec の run は、init が決めたユーザーに切り替える。docker exec -e の値は使わず、警告する。
	t.Run("docker exec から run", func(t *testing.T) {
		container := startReady(t, image, withUser("4242:4242"))
		r := command(t, "docker", "exec", "-e", "OCICOMPOSE_USER=0", container, "/.ocicompose/ocicompose", "run", "--", "id", "-u")
		if r.code != 0 || strings.TrimSpace(r.stdout) != "4242" {
			t.Errorf("run が uid 4242 でコマンドを実行しなかった\n%s", r)
		}
		if !strings.Contains(r.stderr, "OCICOMPOSE_USER=0 is ignored") {
			t.Errorf("OCICOMPOSE_USER を使わないことの警告がない\n%s", r)
		}
		// 一般ユーザーが書き換えられないように、root だけが書き込める。
		r = command(t, "docker", "exec", container, "stat", "-c", "%U %a", "/run/ocicompose/runner.json")
		if strings.TrimSpace(r.stdout) != "root 644" {
			t.Errorf("runner.json の所有者とパーミッションが root 644 でない\n%s", r)
		}
		r = command(t, "docker", "exec", container, "cat", "/run/ocicompose/runner.json")
		if !strings.Contains(r.stdout, `"source": "OCICOMPOSE_USER"`) {
			t.Errorf("runner.json の source が OCICOMPOSE_USER でない\n%s", r)
		}
	})
}

// TestRunnerUserPrivileged は、x-ocicompose.privileged が true の統合イメージで、
// OCICOMPOSE_USER がユーザーだけを変え、privileged を変えないことを確かめる。
// no_new_privs は privileged のときに立てないので、NoNewPrivs が 0 であることが、privileged のままである根拠になる。
func TestRunnerUserPrivileged(t *testing.T) {
	image := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "runner-user-privileged", "compose.yml"), "runner-user-privileged")

	// uid が 0 でなければ、カーネルが setuid でケーパビリティを消す。
	t.Run("uid 4242", func(t *testing.T) {
		r := runContainer(t, image, withUser("4242:4242"), "", "sh", "-c", userScript)
		checkItems(t, r, map[string]string{"uid": "4242", "CapEff": noCaps, "NoNewPrivs": "0"})
		checkLog(t, r, "x-ocicompose.privileged is set")
	})
	t.Run("root", func(t *testing.T) {
		r := runContainer(t, image, withUser("0"), "", "sh", "-c", userScript)
		checkItems(t, r, map[string]string{"uid": "0", "NoNewPrivs": "0"})
		if got := parseItems(r.stdout)["CapEff"]; got == "" || got == noCaps {
			t.Errorf("CapEff = %q で、ケーパビリティを持っていない\n%s", got, r)
		}
	})
}

// TestRunnerUserHome は、uid が /etc/passwd にないときのホームディレクトリに mount した場合と、
// docker commit で焼き込んだイメージに前回のホームディレクトリが残っている場合を確かめる。
func TestRunnerUserHome(t *testing.T) {
	image := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "runner-user", "compose.yml"), "runner-user-home")

	// Docker は、mount の位置までの途中のディレクトリ（.cache）を root の所有で作る。
	// init がその所有者を変えるので、テストコマンドは .cache の下にほかのディレクトリを作れる。
	// mount した cache はホストのディレクトリなので、所有者を変えない。
	t.Run("途中のディレクトリ", func(t *testing.T) {
		cache := t.TempDir()
		before, err := os.Stat(cache)
		if err != nil {
			t.Fatalf("mount するディレクトリの情報を取れない: %v", err)
		}
		r := runContainer(t, image, withUser("4242:4343", "-v", cache+":"+runnerHome+"/.cache/go-build"), "",
			"sh", "-c", `mkdir "$HOME/.cache/pip" && echo "mkdir: ok"; echo "stat: $(stat -c '%u %g' "$HOME/.cache")"`)
		checkItems(t, r, map[string]string{"mkdir": "ok", "stat": "4242 4343"})
		after, err := os.Stat(cache)
		if err != nil {
			t.Fatalf("mount したディレクトリの情報を取れない: %v", err)
		}
		b, okBefore := before.Sys().(*syscall.Stat_t)
		a, okAfter := after.Sys().(*syscall.Stat_t)
		if !okBefore || !okAfter || a.Uid != b.Uid || a.Gid != b.Gid {
			t.Errorf("mount したホストのディレクトリの所有者が変わった\n%s", r)
		}
	})

	// 所有者を変えられなくても、警告して続ける。
	t.Run("読み込み専用のホーム", func(t *testing.T) {
		r := runContainer(t, image, withUser("4242:4343", "-v", t.TempDir()+":"+runnerHome+":ro"), "", "sh", "-c", userScript)
		checkItems(t, r, map[string]string{"uid": "4242", "name": "ocicompose", "home": runnerHome})
		checkLog(t, r, "runner user: cannot change the owner of files in /run/ocicompose/home to 4242:4343")
	})

	// uid 4242 のコンテナを docker commit し、別の uid で起動する。前回のホームディレクトリの中身も使える。
	// docker commit は -e の値もイメージの Env に引き継ぐ。--change で空にすると、指定なしの起動は runner イメージの USER に戻る。
	t.Run("docker commit したイメージ", func(t *testing.T) {
		container := startReady(t, image, withUser("4242:4242"))
		if r := command(t, "docker", "exec", container, "/oc", "run", "--", "sh", "-c", `mkdir -m 700 "$HOME/.cache" && touch "$HOME/.cache/old"`); r.code != 0 {
			t.Fatalf("前回のファイルを作れなかった\n%s", r)
		}
		committed := fmt.Sprintf("ocicompose-e2e/runner-user-committed:%s", nameSuffix)
		t.Cleanup(func() {
			if out, err := cleanupDocker("image", "rm", "-f", committed); err != nil {
				t.Logf("イメージ %s を消せなかった: %v\n%s", committed, err, out)
			}
		})
		if r := command(t, "docker", "commit", "--change", "ENV OCICOMPOSE_USER=", container, committed); r.code != 0 {
			t.Fatalf("docker commit が失敗した\n%s", r)
		}
		r := runContainer(t, committed, withUser("5000:5001"), "", "sh", "-c",
			userScript+`echo x >"$HOME/.cache/old" && echo "write: ok"; echo "entries: $(grep -c '^ocicompose:' /etc/passwd)"`)
		checkItems(t, r, map[string]string{"uid": "5000", "gid": "5001", "name": "ocicompose", "write": "ok", "entries": "1"})
		r = runContainer(t, committed, privilegedRunArgs, "", "sh", "-c", userScript)
		checkItems(t, r, map[string]string{"uid": "1000", "name": "runner", "home": "/home/runner"})
	})
}
