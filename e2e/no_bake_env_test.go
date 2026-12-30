//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestNoBakeEnv は、--no-bake-env でビルドした統合イメージが、compose ファイルと env_file の値を持たず、
// docker run -e で渡した値だけをサービスに渡すことを確かめる（docs/design.md の「起動時の環境変数」）。
//
// e2e/testdata/no-bake-env の app の変数は、どれも baked- で始まる値を持つ。
// コンテナには E2E_NOT_PASSED 以外の 3 つを from-run の値で渡す。
func TestNoBakeEnv(t *testing.T) {
	image, _ := buildImageWithLog(t, filepath.Join(repoRoot, "e2e", "testdata", "no-bake-env", "compose.yml"), "no-bake-env", "--no-bake-env")

	// 起動時に渡すべき変数は、値を書いた変数も含めて、ラベルで確かめられる。並びは、env_file、environment の順に最初に現れた順である。
	label := command(t, "docker", "image", "inspect", "--format", `{{index .Config.Labels "io.ocicompose.runtime-env.app"}}`, image)
	if want := "E2E_FROM_ENV_FILE,E2E_OVERRIDE,E2E_NOT_PASSED,E2E_FROM_ENVIRONMENT"; label.code != 0 || strings.TrimSpace(label.stdout) != want {
		t.Errorf("一覧のラベルが %s でない\n%s", want, label)
	}

	passed := []string{"E2E_FROM_ENV_FILE=from-run", "E2E_FROM_ENVIRONMENT=from-run", "E2E_OVERRIDE=from-run"}
	var runArgs []string
	for _, kv := range passed {
		runArgs = append(runArgs, "-e", kv)
	}
	container := startReady(t, image, append(runArgs, privilegedRunArgs...))

	// サービスのプロセスが受け取った環境変数は、サービスのコマンドが /tmp/service.env に書いたものを読んで確かめる。
	env := command(t, "docker", "exec", container, "/.ocicompose/ocicompose", "exec", "app", "cat", "/tmp/service.env")
	if env.code != 0 {
		t.Fatalf("サービスが書いた環境変数を読めなかった\n%s", env)
	}
	for _, want := range passed {
		if !hasLine(env.stdout, want) {
			t.Errorf("サービスの環境変数に %s の行がない\n%s", want, env)
		}
	}
	// 渡さなかった変数は、compose ファイルに値があってもサービスに渡らない。
	for _, unwanted := range []string{"E2E_NOT_PASSED", "baked-"} {
		if strings.Contains(env.stdout, unwanted) {
			t.Errorf("サービスの環境変数に %s がある\n%s", unwanted, env)
		}
	}
}
