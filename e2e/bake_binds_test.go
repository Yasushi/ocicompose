//go:build e2e

package e2e

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBakeBinds は、--bake-binds で焼き込んだ bind を、統合イメージの中のサービスが使えることを確かめる（docs/design.md の「bind の焼き込み」）。
//
// e2e/testdata/bake-binds の db は公式の mysql の初期化スクリプトのディレクトリを、probe は /etc/apt のディレクトリと 1 つのファイルを bind する。
// 初期化スクリプトが入れた行を runner の mysql クライアントで読めることで、焼き込んだスクリプトを mysql のユーザーが読んで実行できたことを確かめる。
func TestBakeBinds(t *testing.T) {
	src := copyBakeBindsInput(t)
	image, build := buildImageWithLog(t, filepath.Join(src, "compose.yml"), "bake-binds", "--bake-binds")

	t.Run("ビルドのログ", func(t *testing.T) {
		for _, want := range []string{
			`":ro" is ignored when baking`,
			"service db: baked directory " + filepath.Join(src, "initdb") + " into /docker-entrypoint-initdb.d (2 entries, ",
			"service probe: baked directory " + filepath.Join(src, "apt") + " into /etc/apt (2 entries, ",
			"service probe: baked file " + filepath.Join(src, "files", "marker.txt") + " into /opt/ocicompose/marker.txt (7 bytes)",
		} {
			if !strings.Contains(build.stderr, want) {
				t.Errorf("ビルドのログに %q がない\n%s", want, build)
			}
		}
	})

	container := startReady(t, image, privilegedRunArgs)
	// probe は、コンテナの中で ocicompose exec probe を実行した結果を返す。
	probe := func(t *testing.T, args ...string) result {
		t.Helper()
		return command(t, "docker", append([]string{"exec", container, "/.ocicompose/ocicompose", "exec", "probe"}, args...)...)
	}

	t.Run("初期化スクリプト", func(t *testing.T) {
		r := command(t, "docker", "exec", container, "/.ocicompose/ocicompose", "run", "--",
			"mysql", "--skip-ssl-verify-server-cert", "-h", "db", "-u", "app", "-papp", "app", "-N", "-B",
			"-e", "SELECT name FROM bake_items ORDER BY id")
		if r.code != 0 {
			logs := command(t, "docker", "logs", container)
			t.Fatalf("初期化スクリプトが作った表を読めなかった\n%s\n--- コンテナのログ ---\n%s", r, logs)
		}
		if got := strings.Fields(r.stdout); strings.Join(got, ",") != "schema,script" {
			t.Errorf("初期化スクリプトが入れた行が schema と script ではない: %q\n%s", got, r)
		}
	})

	// runner-debian のもとの /etc/apt の中身（sources.list.d など）は、opaque whiteout で隠れる。
	t.Run("ディレクトリの中身の置き換え", func(t *testing.T) {
		r := probe(t, "ls", "-A", "/etc/apt")
		if r.code != 0 || strings.Join(strings.Fields(r.stdout), ",") != "baked.txt,link" {
			t.Errorf("/etc/apt の中身が baked.txt と link だけではない\n%s", r)
		}
	})

	// イメージにない /opt/ocicompose は 0755 で作り、焼き込んだファイルの所有者は root にする。
	t.Run("作ったディレクトリと所有者", func(t *testing.T) {
		r := probe(t, "stat", "-c", "%a %u %g", "/opt/ocicompose", "/opt/ocicompose/marker.txt")
		if r.code != 0 || !hasLine(r.stdout, "755 0 0") || !hasLine(r.stdout, "644 0 0") {
			t.Errorf("パーミッションと所有者が 755 0 0 と 644 0 0 ではない\n%s", r)
		}
	})

	t.Run("シンボリックリンク", func(t *testing.T) {
		r := probe(t, "readlink", "/etc/apt/link")
		if r.code != 0 || strings.TrimSpace(r.stdout) != "baked.txt" {
			t.Errorf("/etc/apt/link のリンク先が baked.txt ではない\n%s", r)
		}
	})
}

// copyBakeBindsInput は、e2e/testdata/bake-binds を t.TempDir() に複製し、そのディレクトリを返す。
//
// ディレクトリを 0755、ファイルを 0644（initdb/02-insert.sh は 0755）に設定する。
// リポジトリを取得したときの umask によって、mysql のユーザーが初期化スクリプトを読めなくなるのを避けるためである。
// apt/link -> baked.txt のシンボリックリンクも、複製のあとに作る。リポジトリにシンボリックリンクを置かないためである。
func copyBakeBindsInput(t *testing.T) string {
	t.Helper()
	from := filepath.Join(repoRoot, "e2e", "testdata", "bake-binds")
	to := t.TempDir()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			if err = os.MkdirAll(dst, 0o755); err != nil { //nolint:gosec // G301: mysql のユーザーが初期化スクリプトを読めるようにするため。
				return err
			}
			return os.Chmod(dst, 0o755) //nolint:gosec // G302: 同上。
		}
		b, err := os.ReadFile(p) //nolint:gosec // G304: リポジトリの中の決まったディレクトリのファイルを読む。
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if filepath.ToSlash(rel) == "initdb/02-insert.sh" {
			mode = 0o755
		}
		if err = os.WriteFile(dst, b, mode); err != nil { //nolint:gosec // G703: dst は t.TempDir() の下に、リポジトリの中のファイルの相対パスをつないだパスである。
			return err
		}
		return os.Chmod(dst, mode)
	})
	if err != nil {
		t.Fatalf("e2e/testdata/bake-binds を複製できなかった: %v", err)
	}
	if err := os.Symlink("baked.txt", filepath.Join(to, "apt", "link")); err != nil {
		t.Fatalf("apt/link を作れなかった: %v", err)
	}
	return to
}
