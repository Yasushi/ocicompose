//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

// TestComposeBuild は、build だけを書いたサービスで、docker compose がビルドしたイメージを使うことを確かめる
// （docs/compose.md の「build だけを書いたサービス」）。
//
// e2e/testdata/compose-build を、名前に nameSuffix を含むディレクトリに写してから使う。
// プロジェクト名の既定はディレクトリ名なので、同時に複数の make e2e を実行しても、docker compose が作るイメージの名前が衝突しないようにするためである。
// docker compose が作ったイメージは、テストの終了時に消す。
func TestComposeBuild(t *testing.T) {
	// dirProject は、ディレクトリ名から決まるプロジェクト名である。ディレクトリ名は正規化しても変わらない文字だけで作る。
	dirProject := "ocicompose-e2e-compose-build-" + nameSuffix
	dir := filepath.Join(t.TempDir(), dirProject)
	copyDir(t, filepath.Join(repoRoot, "e2e", "testdata", "compose-build"), dir)
	composeFile := filepath.Join(dir, "compose.yml")

	// プロジェクト名の既定は、compose ファイルのディレクトリの名前である。
	// 統合イメージを起動し、docker compose がビルドした app のイメージでヘルスチェックが通ることまで確かめる。
	t.Run("ディレクトリ名", func(t *testing.T) {
		composeBuild(t, nil, dirProject, "-f", composeFile, "build")
		image, build := buildImageWithLog(t, composeFile, "compose-build")
		checkBuildLog(t, build, builtLog(dirProject)...)
		if r := runContainer(t, image, privilegedRunArgs, "", "true"); r.code != 0 {
			t.Errorf("統合イメージの起動が終了コード 0 で終わらなかった\n%s", r)
		}
	})

	// -p で変えたプロジェクト名は、docker compose と ocicompose の両方に同じ値を渡せば、同じイメージを指す。
	t.Run("-p", func(t *testing.T) {
		project := "ocicompose-e2e-compose-build-p-" + nameSuffix
		composeBuild(t, nil, project, "-f", composeFile, "-p", project, "build")
		checkBuildLog(t, succeedBuild(t, nil, composeFile, "-p", project), builtLog(project)...)
	})

	// COMPOSE_PROJECT_NAME で変えたプロジェクト名も同じである。--interpolate なしでも、シェルの環境変数は使う。
	t.Run("COMPOSE_PROJECT_NAME", func(t *testing.T) {
		project := "ocicompose-e2e-compose-build-env-" + nameSuffix
		env := []string{"COMPOSE_PROJECT_NAME=" + project}
		composeBuild(t, env, project, "-f", composeFile, "build")
		checkBuildLog(t, succeedBuild(t, env, composeFile), builtLog(project)...)
	})

	// docker compose でビルドしていないプロジェクト名では、既定の --pull missing でもレジストリに取りに行かず、
	// プロジェクト名の出どころと docker compose build の案内を添えたエラーで終わる。
	// 補った名前は Docker Hub の docker.io/library/<名前> と解釈され、無関係のイメージを取得しうるためである。
	t.Run("ローカルにない", func(t *testing.T) {
		project := "ocicompose-e2e-compose-build-missing-" + nameSuffix
		r := failBuild(t, nil, composeFile, "-p", project, "--pull", "missing")
		checkBuildError(t, r,
			`fetch image "`+project+`-app": not found in the local Docker`,
			`from the project name "`+project+`", which comes from -p`,
			"docker compose build app")
		checkNotInStderr(t, r, "registry")
	})
}

// builtLog は、プロジェクト project で docker compose がビルドした app のイメージを読んだときの、ビルドのログの行を返す。
func builtLog(project string) []string {
	what := "image " + project + "-app for service app (built by docker compose for project " + project + ")"
	return []string{"fetching " + what, "fetched " + what + " from the local Docker"}
}

// composeBuild は、環境変数 env を加えて docker compose を args で実行し、成功したことを確かめる。
// project は、docker compose がイメージ名に使うプロジェクト名である。作った app のイメージは、テストの終了時に消す。
func composeBuild(t *testing.T, env []string, project string, args ...string) {
	t.Helper()
	image := project + "-app"
	t.Cleanup(func() {
		if out, err := dockerOutput("image", "rm", "-f", image); err != nil {
			t.Logf("イメージ %s を消せなかった: %v\n%s", image, err, out)
		}
	})
	if r := commandEnv(t, env, "docker", append([]string{"compose"}, args...)...); r.code != 0 {
		t.Fatalf("docker compose %v が失敗した\n%s", args, r)
	}
}

// copyDir は、ディレクトリ src の直下のファイルを、dst を作ってそこに写す。サブディレクトリは写さない。
func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(dst, 0o750); err != nil {
		t.Fatalf("ディレクトリ %s を作れない: %v", dst, err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatalf("ディレクトリ %s を読めない: %v", src, err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(src, e.Name())) //nolint:gosec // G304: リポジトリの中のテストデータを読む。
		if err != nil {
			t.Fatalf("%s を読めない: %v", e.Name(), err)
		}
		if err = os.WriteFile(filepath.Join(dst, e.Name()), data, 0o600); err != nil { //nolint:gosec // G703: dst は t.TempDir() の下のパスである。
			t.Fatalf("%s を書けない: %v", e.Name(), err)
		}
	}
}
