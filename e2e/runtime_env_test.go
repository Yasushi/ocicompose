//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestRuntimeEnv は、compose に値なしで書いた environment を、docker run -e で渡した起動時の値から
// サービス、ヘルスチェック、exec に渡すことを確かめる（docs/design.md の「起動時の環境変数」）。
//
// e2e/testdata/runtime-env の app は、値なしの変数 E2E_SECRET、E2E_EMPTY、E2E_UNSET を持つ。
// コンテナには E2E_SECRET=from-run と、空文字列の E2E_EMPTY を渡し、E2E_UNSET は渡さない。
// テストコマンドを指定せずに起動し、準備完了を待ってから docker exec で状態を確かめる。
func TestRuntimeEnv(t *testing.T) {
	image := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "runtime-env", "compose.yml"), "runtime-env")

	// 起動時に渡すべき変数の一覧は、コンテナを起動せずに docker image inspect で確かめられる。
	// 値なしの変数を持たない plain には、ラベルを付けない。
	t.Run("一覧のラベル", func(t *testing.T) {
		r := command(t, "docker", "image", "inspect", "--format", `{{json .Config.Labels}}`, image)
		if r.code != 0 {
			t.Fatalf("docker image inspect が失敗した\n%s", r)
		}
		if want := `"io.ocicompose.runtime-env.app":"E2E_SECRET,E2E_EMPTY,E2E_UNSET"`; !strings.Contains(r.stdout, want) {
			t.Errorf("ラベルに %s がない\n%s", want, r)
		}
		if strings.Contains(r.stdout, "io.ocicompose.runtime-env.plain") {
			t.Errorf("値なしの変数を持たない plain にラベルが付いている\n%s", r)
		}
	})

	// ヘルスチェックは E2E_SECRET が from-run のときだけ成功するので、準備完了になったことが、ヘルスチェックが起動時の値を受け取った根拠になる。
	runArgs := append([]string{"-e", "E2E_SECRET=from-run", "-e", "E2E_EMPTY="}, privilegedRunArgs...)
	container := startReady(t, image, runArgs)

	// execIn は、コンテナの中で ocicompose exec を実行した結果を返す。
	execIn := func(t *testing.T, args ...string) result {
		t.Helper()
		return command(t, "docker", append([]string{"exec", container, "/.ocicompose/ocicompose", "exec"}, args...)...)
	}

	// サービスのプロセスが受け取った環境変数は、サービスのコマンドが /tmp/service.env に書いたものを exec で読んで確かめる。
	t.Run("サービスのプロセス", func(t *testing.T) {
		r := execIn(t, "app", "cat", "/tmp/service.env")
		if r.code != 0 {
			t.Fatalf("サービスが書いた環境変数を読めなかった\n%s", r)
		}
		for _, want := range []string{"E2E_SECRET=from-run", "E2E_EMPTY="} {
			if !hasLine(r.stdout, want) {
				t.Errorf("サービスの環境変数に %s の行がない\n%s", want, r)
			}
		}
		// 起動時に定義しなかった変数は、サービスに渡らない。
		if strings.Contains(r.stdout, "E2E_UNSET") {
			t.Errorf("定義しなかった E2E_UNSET がサービスに渡った\n%s", r)
		}
	})

	t.Run("ヘルスチェック", func(t *testing.T) {
		logs := command(t, "docker", "logs", container)
		if !strings.Contains(logs.stderr, "app: healthy") {
			t.Errorf("init のログに app: healthy がない\n%s", logs)
		}
	})

	// exec は、init が書いたファイルから、サービスと同じ起動時の値を使う。
	t.Run("exec", func(t *testing.T) {
		r := execIn(t, "app", "printenv", "E2E_SECRET")
		if r.code != 0 || strings.TrimSpace(r.stdout) != "from-run" {
			t.Errorf("exec で E2E_SECRET が from-run にならなかった\n%s", r)
		}
		// printenv は、定義されていない変数で終了コード 1 を返す。
		if r := execIn(t, "app", "printenv", "E2E_UNSET"); r.code != 1 {
			t.Errorf("exec で定義しなかった E2E_UNSET が定義されている\n%s", r)
		}
	})

	// 決まった環境変数のファイルは、パスワードを含みうるので、root 所有で 0600 にする。ディレクトリは 0700 にする。
	// 値なしの変数を持たない plain のファイルも書く。
	// docker exec はケーパビリティを持った root で動くので、0700 のディレクトリの中も stat できる。
	t.Run("ファイルの所有者とパーミッション", func(t *testing.T) {
		r := command(t, "docker", "exec", container, "stat", "-c", "%n %U %a",
			"/run/ocicompose/env", "/run/ocicompose/env/app.json", "/run/ocicompose/env/plain.json")
		if r.code != 0 {
			t.Fatalf("stat が失敗した\n%s", r)
		}
		for _, want := range []string{
			"/run/ocicompose/env root 700",
			"/run/ocicompose/env/app.json root 600",
			"/run/ocicompose/env/plain.json root 600",
		} {
			if !hasLine(r.stdout, want) {
				t.Errorf("stat の出力に %q の行がない\n%s", want, r)
			}
		}
	})

	// init のログには、変数の名前だけを出し、値は出さない。
	t.Run("init のログ", func(t *testing.T) {
		logs := command(t, "docker", "logs", container)
		for _, want := range []string{
			"app: environment variables from the container: E2E_SECRET, E2E_EMPTY",
			"app: E2E_UNSET is not set in the container environment",
		} {
			if !strings.Contains(logs.stderr, want) {
				t.Errorf("init のログに %q がない\n%s", want, logs)
			}
		}
		if strings.Contains(logs.stderr, "from-run") {
			t.Errorf("init のログに E2E_SECRET の値が出ている\n%s", logs)
		}
	})
}
