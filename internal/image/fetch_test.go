package image

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
)

// writeArchive は img を docker save 形式の tar として dir/file に書き出し、そのパスを返す。
func writeArchive(t *testing.T, dir, file string, img v1.Image) string {
	t.Helper()
	tag, err := name.NewTag("example.test/ocicompose/test:latest")
	if err != nil {
		t.Fatalf("テスト用のタグを作れなかった: %v", err)
	}
	p := filepath.Join(dir, file)
	if err := tarball.WriteToFile(p, tag, img); err != nil {
		t.Fatalf("テスト用イメージを %s に書き出せなかった: %v", p, err)
	}
	return p
}

// assertDiffIDs は、取得したイメージのレイヤーの DiffID が、書き出したイメージのものと一致することを確かめる。
func assertDiffIDs(t *testing.T, got, want v1.Image) {
	t.Helper()
	g, err := got.ConfigFile()
	if err != nil {
		t.Fatalf("取得したイメージの設定ファイルを読めなかった: %v", err)
	}
	w, err := want.ConfigFile()
	if err != nil {
		t.Fatalf("書き出したイメージの設定ファイルを読めなかった: %v", err)
	}
	if len(g.RootFS.DiffIDs) != len(w.RootFS.DiffIDs) {
		t.Fatalf("レイヤーの数が一致しない: got %d, want %d", len(g.RootFS.DiffIDs), len(w.RootFS.DiffIDs))
	}
	for i := range g.RootFS.DiffIDs {
		if g.RootFS.DiffIDs[i] != w.RootFS.DiffIDs[i] {
			t.Errorf("レイヤー %d の DiffID が一致しない: got %s, want %s", i, g.RootFS.DiffIDs[i], w.RootFS.DiffIDs[i])
		}
	}
}

// TestFetchArchive は、docker-archive: の絶対パスと、BaseDir を起点にした相対パスでイメージを読めることを確かめる。
func TestFetchArchive(t *testing.T) {
	baseDir := t.TempDir()
	img := makeImage(t, linuxAmd64, makeLayer(t, file("a", "a")))
	abs := writeArchive(t, baseDir, "image.tar", img)
	f := &Fetcher{Platform: linuxAmd64, WorkDir: t.TempDir(), BaseDir: baseDir}

	t.Run("絶対パス", func(t *testing.T) {
		got, err := f.Fetch(context.Background(), ArchivePrefix+abs)
		if err != nil {
			t.Fatalf("絶対パスの docker-archive: を読めなかった: %v", err)
		}
		assertDiffIDs(t, got.Image, img)
	})
	t.Run("BaseDir を起点にした相対パス", func(t *testing.T) {
		// カレントディレクトリは BaseDir と異なるので、カレントディレクトリを起点にすると読めない。
		got, err := f.Fetch(context.Background(), ArchivePrefix+"image.tar")
		if err != nil {
			t.Fatalf("相対パスの docker-archive: を読めなかった: %v", err)
		}
		assertDiffIDs(t, got.Image, img)
	})
}

// TestFetchArchiveMultipleImages は、docker-archive: の tar に複数のイメージがある場合にエラーにすることを確かめる。
func TestFetchArchiveMultipleImages(t *testing.T) {
	dir := t.TempDir()
	img1 := makeImage(t, linuxAmd64, makeLayer(t, file("a", "1")))
	img2 := makeImage(t, linuxAmd64, makeLayer(t, file("a", "2")))
	tag1, err := name.NewTag("example.test/ocicompose/one:latest")
	if err != nil {
		t.Fatalf("テスト用のタグを作れなかった: %v", err)
	}
	tag2, err := name.NewTag("example.test/ocicompose/two:latest")
	if err != nil {
		t.Fatalf("テスト用のタグを作れなかった: %v", err)
	}
	p := filepath.Join(dir, "multi.tar")
	if err = tarball.MultiWriteToFile(p, map[name.Tag]v1.Image{tag1: img1, tag2: img2}); err != nil {
		t.Fatalf("複数のイメージを含む tar を書き出せなかった: %v", err)
	}

	f := &Fetcher{Platform: linuxAmd64, WorkDir: t.TempDir(), BaseDir: dir}
	ref := ArchivePrefix + p
	_, err = f.Fetch(context.Background(), ref)
	if err == nil {
		t.Fatal("複数のイメージを含む tar がエラーにならなかった")
	}
	if !strings.Contains(err.Error(), "single image") || !strings.Contains(err.Error(), ref) {
		t.Errorf("エラーメッセージに、イメージが 1 つでないことと参照が含まれない: %v", err)
	}
}

// TestFetchPlatform は、取得したイメージの os と architecture を対象のプラットフォームと比べることを確かめる。
// variant は比べない。
func TestFetchPlatform(t *testing.T) {
	linuxArm64 := v1.Platform{OS: "linux", Architecture: "arm64"}
	cases := []struct {
		// name はテストケースの説明である。
		name string
		// image はイメージの設定ファイルのプラットフォームである。
		image v1.Platform
		// target は Fetcher の対象のプラットフォームである。
		target v1.Platform
		// want はエラーメッセージに含まれるべき文字列である。空ならエラーにならないことを期待する。
		want string
	}{
		{name: "一致", image: linuxAmd64, target: linuxAmd64},
		{
			name:   "variant だけが違う",
			image:  v1.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"},
			target: linuxArm64,
		},
		{
			name:   "architecture の不一致",
			image:  linuxArm64,
			target: linuxAmd64,
			want:   "image platform is linux/arm64, but the target platform is linux/amd64",
		},
		{
			name:   "os の不一致",
			image:  v1.Platform{OS: "windows", Architecture: "amd64"},
			target: linuxAmd64,
			want:   "image platform is windows/amd64, but the target platform is linux/amd64",
		},
		{
			name:   "architecture が空",
			image:  v1.Platform{OS: "linux"},
			target: linuxAmd64,
			want:   "no os or architecture",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := writeArchive(t, dir, "image.tar", makeImage(t, tc.image, makeLayer(t, file("a", "a"))))
			f := &Fetcher{Platform: tc.target, WorkDir: t.TempDir(), BaseDir: dir}
			ref := ArchivePrefix + p
			_, err := f.Fetch(context.Background(), ref)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("エラーにならないことを期待したが、エラーになった: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("エラーにならなかった。%q を含むエラーを期待した", tc.want)
			}
			// エラーメッセージには、参照、イメージと対象のプラットフォーム、取り直す方法を含める。
			for _, s := range []string{tc.want, ref, "docker pull --platform " + tc.target.OS + "/" + tc.target.Architecture} {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("エラーメッセージに %q が含まれない: %v", s, err)
				}
			}
		})
	}
}

// TestFetchDaemonDockerNotFound は、PATH に docker がないときに、docker-daemon: の取得が
// docker が見つからないことを示すエラーになることを確かめる。
// PATH を書き換えるので、並列には実行しない。
func TestFetchDaemonDockerNotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	workDir := t.TempDir()
	f := &Fetcher{Platform: linuxAmd64, WorkDir: workDir, BaseDir: t.TempDir()}
	ref := DaemonPrefix + "example.test/ocicompose/test:latest"
	_, err := f.Fetch(context.Background(), ref)
	if err == nil {
		t.Fatal("docker がない環境でエラーにならなかった")
	}
	if !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("exec.ErrNotFound を包んだエラーではない: %v", err)
	}
	if !strings.Contains(err.Error(), "docker command not found") || !strings.Contains(err.Error(), ref) {
		t.Errorf("エラーメッセージに、docker が見つからないことと参照が含まれない: %v", err)
	}
	// docker save の書き出し先として作った一時ファイルを、失敗したときに消す。
	ents, err := os.ReadDir(workDir)
	if err != nil {
		t.Fatalf("作業ディレクトリを読めなかった: %v", err)
	}
	if len(ents) != 0 {
		t.Errorf("失敗した docker save の一時ファイルが作業ディレクトリに残っている: %v", ents)
	}
}

// TestFetchInvalidReference は、解析できない参照と空の参照をエラーにすることを確かめる。
// いずれもネットワークや docker に接続する前にエラーになる。
func TestFetchInvalidReference(t *testing.T) {
	cases := []struct {
		// ref は Fetch に渡す参照である。
		ref string
		// want はエラーメッセージに含まれるべき文字列である。
		want string
	}{
		{ref: "Invalid Reference!!", want: "parse reference"},
		{ref: "mysql:", want: "parse reference"},
		{ref: DaemonPrefix, want: "empty docker-daemon reference"},
		{ref: ArchivePrefix, want: "empty docker-archive path"},
	}
	f := &Fetcher{Platform: linuxAmd64, WorkDir: t.TempDir(), BaseDir: t.TempDir()}
	for _, tc := range cases {
		t.Run(tc.ref, func(t *testing.T) {
			_, err := f.Fetch(context.Background(), tc.ref)
			if err == nil {
				t.Fatalf("参照 %q がエラーにならなかった", tc.ref)
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), tc.ref) {
				t.Errorf("エラーメッセージに %q と参照が含まれない: %v", tc.want, err)
			}
		})
	}
}

// TestAPIVersionBefore は、docker save に --platform を付けるかを決める、Docker API の版の比較を確かめる。
// 古い API を使うデーモンでの取得は、E2E テストの TestOldDockerAPI で確かめる。
func TestAPIVersionBefore(t *testing.T) {
	cases := map[string]bool{
		// podman の Docker 互換 API の版（5.7 までと 5.8 以降）。
		"1.41": true,
		"1.44": true,
		// 境界の前後。
		"1.47": true,
		"1.48": false,
		"1.57": false,
		// 文字列として比べると、1.48 より古いと判定してしまう版。
		"1.100": false,
		"2.0":   false,
		"0.99":  true,
		// 解析できない版は古くないとみなし、--platform を付ける。
		"":       false,
		"1":      false,
		"1.x":    false,
		"x.1":    false,
		"1.44.0": false,
	}
	for version, want := range cases {
		if got := apiVersionBefore(version, savePlatformAPIMajor, savePlatformAPIMinor); got != want {
			t.Errorf("%q の判定が %t、期待値は %t", version, got, want)
		}
	}
}

// TestFetchLocalDockerNotFound は、PATH に docker がないときに、FetchLocal が --pull によらず
// レジストリに切り替えず、docker CLI が要ることを示すエラーになることを確かめる。
// FetchLocal は docker compose がビルドしたイメージを読むのに使うので、--pull never の文言も --pull always の案内も含めない。
// docker CLI がある場合の動作（ローカルにない場合とプラットフォームがない場合）は、E2E テストの TestComposeBuild で確かめる。
// PATH を書き換えるので、並列には実行しない。
func TestFetchLocalDockerNotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, pull := range []PullPolicy{PullMissing, PullAlways, PullNever} {
		t.Run(pull.String(), func(t *testing.T) {
			workDir := t.TempDir()
			f := &Fetcher{Platform: linuxAmd64, WorkDir: workDir, BaseDir: t.TempDir(), Pull: pull}
			// 補った名前と同じ形の参照である。レジストリに取りに行けば closedPortRef と違って Docker Hub に接続しうるが、
			// FetchLocal はレジストリに接続しないので、ネットワークには触れない。
			const ref = "myproj-web"
			_, err := f.FetchLocal(context.Background(), ref)
			if err == nil {
				t.Fatal("docker がない環境でエラーにならなかった")
			}
			if !errors.Is(err, exec.ErrNotFound) {
				t.Errorf("exec.ErrNotFound を包んだエラーではない: %v", err)
			}
			// ローカルにないこととプラットフォームがないことは、docker CLI がなければ分からないので、どちらのエラーとも見分けない。
			if errors.Is(err, ErrNotInLocalDocker) || errors.Is(err, ErrPlatformNotInLocalDocker) {
				t.Errorf("ローカルにないことを表すエラーになっている: %v", err)
			}
			for _, s := range []string{ref, "docker command not found in PATH", "reading an image built by docker compose needs the docker CLI"} {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("エラーメッセージに %q が含まれない: %v", s, err)
				}
			}
			for _, s := range []string{"pull from registry", "--pull"} {
				if strings.Contains(err.Error(), s) {
					t.Errorf("エラーメッセージに %q が含まれる: %v", s, err)
				}
			}
			assertEmptyDir(t, workDir)
		})
	}
}

// TestFetchLocalInvalidReference は、FetchLocal が解析できない参照を、docker CLI を起動する前に Fetch と同じエラーにすることを確かめる。
// docker がない環境でも docker が見つからないエラーにならないことで、docker CLI を起動していないことを確かめる。
// PATH を書き換えるので、並列には実行しない。
func TestFetchLocalInvalidReference(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	f := &Fetcher{Platform: linuxAmd64, WorkDir: t.TempDir(), BaseDir: t.TempDir()}
	// サービス名は大文字を含められるが、イメージの参照には使えないので、補った名前が解析できない参照になりうる。
	const ref = "myproj-Web"
	_, err := f.FetchLocal(context.Background(), ref)
	if err == nil {
		t.Fatalf("参照 %q がエラーにならなかった", ref)
	}
	if !strings.Contains(err.Error(), "parse reference") || !strings.Contains(err.Error(), ref) {
		t.Errorf("エラーメッセージに parse reference と参照が含まれない: %v", err)
	}
	if errors.Is(err, exec.ErrNotFound) {
		t.Errorf("docker CLI を起動しようとした: %v", err)
	}
}
