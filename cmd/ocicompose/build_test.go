package main

import (
	"archive/tar"
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"github.com/Yasushi/ocicompose/internal/embedded"
	"github.com/Yasushi/ocicompose/internal/image"
	"github.com/Yasushi/ocicompose/internal/spec"
	"github.com/Yasushi/ocicompose/internal/version"
)

// このファイルは build サブコマンドの結合テストである。
// run を呼び、-o で書き出した統合イメージの tar を tarball.ImageFromPath で読んで調べる。
// Docker とネットワークは使わない。入力のイメージは、テストの中でレイヤーを組み立てて docker save 形式の tar に書き出し、
// compose ファイルの image に docker-archive:<相対パス> で書く。
// イメージ内用バイナリは、ELF のヘッダーだけを持つファイルをテストの中で作り、OCICOMPOSE_INIT_BINARY で渡す。
//
// どのテストも TMPDIR を空のディレクトリにして実行し、終了後にそのディレクトリが空であること（作業ディレクトリが消えていること）を確かめる。
// t.Setenv を使うので、テストは並行に実行しない。

// testItem は、テストで作るレイヤーの 1 項目である。
type testItem struct {
	// hdr は項目のヘッダーである。Size は body から決めるので設定しなくてよい。
	hdr tar.Header
	// body は通常のファイルの中身である。
	body string
}

// testFile は通常のファイルの項目を返す。パーミッションは 0644 にする。
func testFile(name, body string) testItem {
	return testItem{hdr: tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644}, body: body}
}

// testEntry は、中身のない項目を返す。パーミッションは 0755 にする。
func testEntry(typeflag byte, name, linkname string) testItem {
	return testItem{hdr: tar.Header{Typeflag: typeflag, Name: name, Linkname: linkname, Mode: 0o755}}
}

// testDir はディレクトリの項目を返す。
func testDir(name string) testItem { return testEntry(tar.TypeDir, name, "") }

// testSymlink はシンボリックリンクの項目を返す。
func testSymlink(name, target string) testItem { return testEntry(tar.TypeSymlink, name, target) }

// testLayer は items を順に書いた非圧縮の tar から、メモリの上で読むレイヤーを作る。
func testLayer(t *testing.T, items ...testItem) v1.Layer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, it := range items {
		hdr := it.hdr
		if hdr.Typeflag == tar.TypeReg {
			hdr.Size = int64(len(it.body))
		}
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatalf("テスト用レイヤーの項目 %q のヘッダーを書けなかった: %v", hdr.Name, err)
		}
		if _, err := io.WriteString(tw, it.body); err != nil {
			t.Fatalf("テスト用レイヤーの項目 %q の中身を書けなかった: %v", hdr.Name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("テスト用レイヤーの tar を閉じられなかった: %v", err)
	}
	b := buf.Bytes()
	layer, err := tarball.LayerFromOpener(func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(b)), nil
	})
	if err != nil {
		t.Fatalf("テスト用レイヤーを作れなかった: %v", err)
	}
	return layer
}

// writeTestImage は、layers を土台から順に重ね、設定ファイルの os と architecture を platform に、
// 設定を cfg にしたイメージを、dir の下の file に docker save 形式で書き出す。
func writeTestImage(t *testing.T, dir, file string, platform v1.Platform, cfg v1.Config, layers ...v1.Layer) {
	t.Helper()
	img, err := mutate.AppendLayers(empty.Image, layers...)
	if err != nil {
		t.Fatalf("テスト用イメージにレイヤーを重ねられなかった: %v", err)
	}
	cf, err := img.ConfigFile()
	if err != nil {
		t.Fatalf("テスト用イメージの設定ファイルを読めなかった: %v", err)
	}
	cf = cf.DeepCopy()
	cf.OS = platform.OS
	cf.Architecture = platform.Architecture
	cf.Variant = platform.Variant
	cf.Config = cfg
	img, err = mutate.ConfigFile(img, cf)
	if err != nil {
		t.Fatalf("テスト用イメージの設定ファイルを差し替えられなかった: %v", err)
	}
	tag, err := name.NewTag("test/" + strings.TrimSuffix(file, ".tar") + ":1")
	if err != nil {
		t.Fatalf("テスト用イメージのタグを作れなかった: %v", err)
	}
	if err := tarball.WriteToFile(filepath.Join(dir, file), tag, img); err != nil {
		t.Fatalf("テスト用イメージ %s を書き出せなかった: %v", file, err)
	}
}

// writeFakeInit は、マシンの種類が machine の ELF のヘッダーだけを持つファイルを dir の下に作り、そのパスを返す。
// debug/elf で開けて、マシンの種類を読める最小のファイルである。実行はできない。
func writeFakeInit(t *testing.T, dir string, machine elf.Machine) string {
	t.Helper()
	hdr := elf.Header64{
		Type:      uint16(elf.ET_EXEC),
		Machine:   uint16(machine),
		Version:   uint32(elf.EV_CURRENT),
		Ehsize:    64,
		Phentsize: 56,
		Shentsize: 64,
	}
	copy(hdr.Ident[:], elf.ELFMAG)
	hdr.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS64)
	hdr.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
	hdr.Ident[elf.EI_VERSION] = byte(elf.EV_CURRENT)
	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.LittleEndian, &hdr); err != nil {
		t.Fatalf("偽のイメージ内用バイナリを組み立てられなかった: %v", err)
	}
	p := filepath.Join(dir, "init-"+machine.String())
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("偽のイメージ内用バイナリを書き出せなかった: %v", err)
	}
	return p
}

// writeCompose は、dir の下に compose.yml を書き、そのパスを返す。
func writeCompose(t *testing.T, dir, body string) string {
	t.Helper()
	p := filepath.Join(dir, "compose.yml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatalf("compose ファイルを書き出せなかった: %v", err)
	}
	return p
}

// writeTestFile は、dir の下の rel（/ 区切りの相対パス）に、中身が body のファイルを書く。親のディレクトリがなければ作る。
// env_file のファイルや bind のソースなど、compose ファイルから参照する入力を用意するのに使う。
func writeTestFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("%s の親のディレクトリを作れなかった: %v", rel, err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatalf("%s を書き出せなかった: %v", rel, err)
	}
}

// buildEnv は、1 回のビルドのテストに使うディレクトリである。
type buildEnv struct {
	// src は compose ファイルと入力のイメージを置くディレクトリである。
	src string
	// out は -o の書き出し先を置くディレクトリである。
	out string
	// tmp は TMPDIR に設定する空のディレクトリである。
	tmp string
}

// newBuildEnv は、テスト用のディレクトリを作り、TMPDIR を空のディレクトリにする。
// OCICOMPOSE_INIT_BINARY には、amd64 の偽のイメージ内用バイナリを設定する。
func newBuildEnv(t *testing.T) *buildEnv {
	t.Helper()
	e := &buildEnv{src: t.TempDir(), out: t.TempDir(), tmp: t.TempDir()}
	t.Setenv("TMPDIR", e.tmp)
	t.Setenv(envInitBinary, writeFakeInit(t, e.src, elf.EM_X86_64))
	return e
}

// runBuildCmd は、build サブコマンドを args で実行し、終了コードと標準出力、標準エラー出力を返す。
// 実行後に、TMPDIR のディレクトリが空であること（作業ディレクトリが消えていること）を確かめる。
func (e *buildEnv) runBuildCmd(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var so, se bytes.Buffer
	code = run(append([]string{"build"}, args...), &so, &se)
	entries, err := os.ReadDir(e.tmp)
	if err != nil {
		t.Fatalf("TMPDIR のディレクトリを読めなかった: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("ビルドの終了後に TMPDIR のディレクトリに %d 個の項目が残っている（先頭は %s）", len(entries), entries[0].Name())
	}
	return code, so.String(), se.String()
}

// mustBuild は、build サブコマンドを args で実行し、正常終了したことを確かめる。
// ビルドのログを確かめられるように、標準エラー出力を返す。
func (e *buildEnv) mustBuild(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := e.runBuildCmd(t, args...)
	if code != exitOK {
		t.Fatalf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitOK, stderr)
	}
	if stdout != "" {
		t.Errorf("標準出力が空であることを期待したが、%q が出力された", stdout)
	}
	return stderr
}

// checkOutDirEmpty は、書き出し先を置くディレクトリ（out）に項目が残っていないことを確かめる。
// 失敗したビルドが、-o の書き出し先にも、その一時ファイルにも、何も残さないことを確かめるのに使う。
func (e *buildEnv) checkOutDirEmpty(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(e.out)
	if err != nil {
		t.Fatalf("書き出し先のディレクトリを読めなかった: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("失敗したのに、書き出し先のディレクトリに %d 個の項目が残っている（先頭は %s）", len(entries), entries[0].Name())
	}
}

// layerEntry は、統合イメージのレイヤーから読んだ 1 項目である。
type layerEntry struct {
	hdr  *tar.Header
	body []byte
}

// readLayerEntries は layer の非圧縮の tar をすべて読み、項目を順に返す。
func readLayerEntries(t *testing.T, layer v1.Layer) []layerEntry {
	t.Helper()
	rc, err := layer.Uncompressed()
	if err != nil {
		t.Fatalf("レイヤーを開けなかった: %v", err)
	}
	defer func() {
		if err := rc.Close(); err != nil {
			t.Errorf("レイヤーを閉じられなかった: %v", err)
		}
	}()
	tr := tar.NewReader(rc)
	var out []layerEntry
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("レイヤーの tar を読めなかった: %v", err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("レイヤーの項目 %q の中身を読めなかった: %v", hdr.Name, err)
		}
		out = append(out, layerEntry{hdr: hdr, body: body})
	}
}

// entryNames は項目の名前を順に返す。
func entryNames(entries []layerEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.hdr.Name)
	}
	return out
}

// loadOutput は、-o で書き出した統合イメージを読み、イメージ、設定ファイル、レイヤー、services.json を返す。
// services.json は、最後のレイヤー（制御用のレイヤー）から読む。
func loadOutput(t *testing.T, path string) (v1.Image, *v1.ConfigFile, []v1.Layer, *spec.Spec) {
	t.Helper()
	img, err := tarball.ImageFromPath(path, nil)
	if err != nil {
		t.Fatalf("統合イメージ %s を読めなかった: %v", path, err)
	}
	cf, err := img.ConfigFile()
	if err != nil {
		t.Fatalf("統合イメージの設定ファイルを読めなかった: %v", err)
	}
	layers, err := img.Layers()
	if err != nil {
		t.Fatalf("統合イメージのレイヤーを読めなかった: %v", err)
	}
	if len(layers) == 0 {
		t.Fatal("統合イメージにレイヤーがない")
	}
	var specJSON []byte
	for _, e := range readLayerEntries(t, layers[len(layers)-1]) {
		if "/"+e.hdr.Name == spec.SpecPath {
			specJSON = e.body
		}
	}
	if specJSON == nil {
		t.Fatalf("制御用のレイヤーに %s がない", spec.SpecPath)
	}
	s, err := spec.Decode(bytes.NewReader(specJSON))
	if err != nil {
		t.Fatalf("services.json を読めなかった: %v", err)
	}
	return img, cf, layers, s
}

// linuxAmd64 と linuxArm64 は、テストで使うプラットフォームである。
var (
	linuxAmd64 = v1.Platform{OS: "linux", Architecture: "amd64"}
	linuxArm64 = v1.Platform{OS: "linux", Architecture: "arm64"}
)

// fullCompose は、TestBuildFull で使う compose ファイルである。
//
// 4 つのサービスで、起動設定の合成の各規則を確かめる。
//   - app：entrypoint の指定でイメージの CMD を捨てる。working_dir と user を compose の値で上書きする。
//     healthcheck の disable で、イメージの HEALTHCHECK があってもヘルスチェックをしない。
//   - cache：イメージに HEALTHCHECK がなく、compose の test を文字列で書く（CMD-SHELL になる）。
//     イメージの SHELL を設定し、CMD-SHELL をそのシェルで実行することを確かめる。時間はすべて既定値になる。
//   - db：command だけを指定し、イメージの ENTRYPOINT を残す。environment で、イメージの ENV の置き換え、
//     新しい変数の追加、値なしの変数を確かめる。healthcheck は interval だけを書き、test と start_period をイメージから引き継ぐ。
//     イメージに SHELL がないので、イメージの CMD-SHELL を /bin/sh -c で実行する。
//   - web：entrypoint を空で指定して ENTRYPOINT を使わない。healthcheck を書かず、イメージの HEALTHCHECK をすべて引き継ぐ。
//
// サービスは名前の降順に書き、統合イメージの中では昇順に並ぶことを確かめる。
const fullCompose = `x-ocicompose:
  base: docker-archive:images/runner.tar
  privileged: true
services:
  web:
    image: docker-archive:images/web.tar
    entrypoint: []
    command: ["httpd", "-f"]
  db:
    image: docker-archive:images/db.tar
    command: ["mysqld", "--skip-grant-tables"]
    environment:
      - MYSQL_DATABASE=test
      - NEW_VAR=new
      - FROM_HOST
      - GOSU_VERSION
    healthcheck:
      interval: 4s
  cache:
    image: docker-archive:images/cache.tar
    healthcheck:
      test: redis-cli ping
  app:
    image: docker-archive:images/app.tar
    entrypoint: ["/bin/run"]
    working_dir: /work
    user: "1000"
    environment:
      SECRET:
    depends_on:
      db:
        condition: service_healthy
      cache:
        condition: service_started
    healthcheck:
      disable: true
`

// writeFullImages は、fullCompose が参照する入力のイメージを src/images の下に書き出す。
func writeFullImages(t *testing.T, src string) {
	t.Helper()
	dir := filepath.Join(src, "images")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatalf("入力のイメージのディレクトリを作れなかった: %v", err)
	}
	// runner イメージ。統合イメージに残す項目（Env、WorkingDir、ラベル）と、統合イメージで消す項目
	// （Entrypoint、Cmd、User、Healthcheck、StopSignal）の両方を設定する。
	// ラベル io.ocicompose.version は、統合イメージで上書きされることを確かめるために置く。
	// ラベル io.ocicompose.runtime-env.gone は、統合イメージにないサービスのラベルとして、統合イメージで消えることを確かめるために置く。
	writeTestImage(t, dir, "runner.tar", linuxAmd64, v1.Config{
		Entrypoint:   []string{"/bin/runner-entry"},
		Cmd:          []string{"runner-cmd"},
		User:         "runner",
		Env:          []string{"PATH=/usr/bin:/bin", "RUNNER=1"},
		WorkingDir:   "/runner",
		ExposedPorts: map[string]struct{}{"9000/tcp": {}},
		Healthcheck:  &v1.HealthConfig{Test: []string{"CMD", "/bin/runner-check"}},
		StopSignal:   "SIGQUIT",
		Labels: map[string]string{
			"org.example.runner":                 "yes",
			image.LabelVersion:                   "stale",
			image.LabelRuntimeEnvPrefix + "gone": "OLD",
		},
	}, testLayer(t, testFile("bin/runner-entry", "runner"),
		// USER の runner を解決できるように、/etc/passwd を置く。
		testFile("etc/passwd", "runner:x:1000:1000::/home/runner:/bin/sh\n")))

	writeTestImage(t, dir, "app.tar", linuxAmd64, v1.Config{
		Entrypoint:  []string{"/app/entry"},
		Cmd:         []string{"serve"},
		Env:         []string{"PATH=/usr/bin:/bin"},
		WorkingDir:  "/app",
		User:        "app",
		Healthcheck: &v1.HealthConfig{Test: []string{"CMD", "/app/check"}, Interval: 9 * time.Second},
	}, testLayer(t, testFile("app/entry", "app")))

	writeTestImage(t, dir, "cache.tar", linuxAmd64, v1.Config{
		Cmd:          []string{"redis-server"},
		Shell:        []string{"/bin/bash", "-o", "pipefail", "-c"},
		ExposedPorts: map[string]struct{}{"6379/tcp": {}},
	}, testLayer(t, testFile("usr/bin/redis-server", "redis")))

	writeTestImage(t, dir, "db.tar", linuxAmd64, v1.Config{
		Entrypoint:   []string{"docker-entrypoint.sh"},
		Cmd:          []string{"mysqld"},
		Env:          []string{"PATH=/usr/bin:/bin", "MYSQL_DATABASE=default", "GOSU_VERSION=1.17"},
		WorkingDir:   "/var/lib/mysql",
		User:         "mysql",
		ExposedPorts: map[string]struct{}{"3306/tcp": {}, "9000/tcp": {}},
		Healthcheck: &v1.HealthConfig{
			Test:        []string{"CMD-SHELL", "mysqladmin ping"},
			Interval:    30 * time.Second,
			StartPeriod: 7 * time.Second,
			Retries:     6,
		},
	}, testLayer(t, testFile("usr/sbin/mysqld", "mysql")))

	writeTestImage(t, dir, "web.tar", linuxAmd64, v1.Config{
		Entrypoint: []string{"/docker-entrypoint.sh"},
		Cmd:        []string{"nginx"},
		Healthcheck: &v1.HealthConfig{
			Test:        []string{"CMD", "/bin/check", "--quiet"},
			Interval:    10 * time.Second,
			Timeout:     3 * time.Second,
			StartPeriod: 1 * time.Second,
		},
	}, testLayer(t, testFile("bin/httpd", "httpd")))
}

// TestBuildFull は、runner イメージと 4 つのサービスから組み立てた統合イメージの、
// レイヤー、イメージの設定、services.json を確かめる。
func TestBuildFull(t *testing.T) {
	e := newBuildEnv(t)
	writeFullImages(t, e.src)
	composePath := writeCompose(t, e.src, fullCompose)
	out := filepath.Join(e.out, "image.tar")
	log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64")

	// 値なしの変数を持つサービス（app と db）だけについて、起動時に値を取る変数の名前をビルドのログに出す。
	for _, line := range []string{
		"service app: environment variables taken from the container at startup: SECRET\n",
		"service db: environment variables taken from the container at startup: FROM_HOST, GOSU_VERSION\n",
	} {
		if !strings.Contains(log, line) {
			t.Errorf("ビルドのログに %q がない\n%s", line, log)
		}
	}
	for _, svc := range []string{"cache", "web"} {
		if strings.Contains(log, "service "+svc+": environment variables taken") {
			t.Errorf("値なしの変数を持たないサービス %s の行がビルドのログにある\n%s", svc, log)
		}
	}

	// 取得元は、runner イメージと各サービスについて、取得を始めた行とは別の行に出す。
	runnerRef := "docker-archive:images/runner.tar"
	wantFetched := []string{"fetched runner image " + runnerRef + " from a docker save archive\n"}
	for _, svc := range []string{"app", "cache", "db", "web"} {
		wantFetched = append(wantFetched, "fetched image docker-archive:images/"+svc+".tar for service "+svc+" from a docker save archive\n")
	}
	for _, line := range wantFetched {
		if !strings.Contains(log, line) {
			t.Errorf("ビルドのログに取得元の行 %q がない\n%s", line, log)
		}
	}

	// runner イメージの ENTRYPOINT は統合イメージで使われないので警告する。CMD は警告しない。
	if want := `build: warning: runner image "docker-archive:images/runner.tar" sets ENTRYPOINT ["/bin/runner-entry"], `; !strings.Contains(log, want) {
		t.Errorf("ビルドのログに %q がない\n%s", want, log)
	}

	_, cf, layers, s := loadOutput(t, out)

	// レイヤーは、runner イメージの 1 枚、サービスの 4 枚（サービス名の昇順）、制御用の 1 枚の順に重なる。
	if len(layers) != 6 {
		t.Fatalf("レイヤーの数が %d、期待値は 6", len(layers))
	}
	if got := entryNames(readLayerEntries(t, layers[0])); !slices.Equal(got, []string{"bin/runner-entry", "etc/passwd"}) {
		t.Errorf("1 枚目のレイヤーが runner イメージのレイヤーではない: %q", got)
	}
	serviceFiles := map[string]string{
		"app":   "app/entry",
		"cache": "usr/bin/redis-server",
		"db":    "usr/sbin/mysqld",
		"web":   "bin/httpd",
	}
	for i, svc := range []string{"app", "cache", "db", "web"} {
		entries := readLayerEntries(t, layers[1+i])
		prefix := "svc/" + svc + "/"
		for _, en := range entries {
			if en.hdr.Name != "svc/" && !strings.HasPrefix(en.hdr.Name, prefix) {
				t.Errorf("サービス %s のレイヤーに %s の外の項目 %q がある", svc, prefix, en.hdr.Name)
			}
		}
		if !slices.Contains(entryNames(entries), prefix+serviceFiles[svc]) {
			t.Errorf("サービス %s のレイヤーに %q がない: %q", svc, prefix+serviceFiles[svc], entryNames(entries))
		}
	}
	checkControlLayer(t, layers[5], elf.EM_X86_64)

	// イメージの設定は、runner イメージの設定を元に、init で起動する形に変える。
	c := cf.Config
	if want := []string{"/.ocicompose/ocicompose", "init", "--"}; !slices.Equal(c.Entrypoint, want) {
		t.Errorf("Entrypoint が %q、期待値は %q", c.Entrypoint, want)
	}
	if len(c.Cmd) != 0 {
		t.Errorf("Cmd が空ではない: %q", c.Cmd)
	}
	if c.User != "" {
		t.Errorf("User が空ではない: %q", c.User)
	}
	// Env と WorkingDir は runner イメージのものを残す。
	if want := []string{"PATH=/usr/bin:/bin", "RUNNER=1"}; !slices.Equal(c.Env, want) {
		t.Errorf("Env が %q、期待値は %q", c.Env, want)
	}
	if c.WorkingDir != "/runner" {
		t.Errorf("WorkingDir が %q、期待値は /runner", c.WorkingDir)
	}
	// ExposedPorts は runner イメージと全サービスのイメージの和である。9000/tcp は runner と db の両方にある。
	wantPorts := map[string]struct{}{"9000/tcp": {}, "6379/tcp": {}, "3306/tcp": {}}
	if !reflect.DeepEqual(c.ExposedPorts, wantPorts) {
		t.Errorf("ExposedPorts が %v、期待値は %v", c.ExposedPorts, wantPorts)
	}
	if c.Healthcheck != nil {
		t.Errorf("Healthcheck が空ではない: %+v", c.Healthcheck)
	}
	if c.StopSignal != "" {
		t.Errorf("StopSignal が空ではない: %q", c.StopSignal)
	}
	// runner イメージのラベルを残し、ocicompose のラベルを付ける。runner イメージの io.ocicompose.version は上書きする。
	// 起動時に値を取る変数の一覧のラベルは、値なしの変数を持つサービス（app と db）だけに付ける。
	// runner イメージの io.ocicompose.runtime-env.gone は消す。
	wantLabels := map[string]string{
		"org.example.runner":                "yes",
		image.LabelServices:                 "app,cache,db,web",
		image.LabelVersion:                  version.String(),
		image.LabelRuntimeEnvPrefix + "app": "SECRET",
		image.LabelRuntimeEnvPrefix + "db":  "FROM_HOST,GOSU_VERSION",
	}
	if !reflect.DeepEqual(c.Labels, wantLabels) {
		t.Errorf("ラベルが %v、期待値は %v", c.Labels, wantLabels)
	}
	if cf.OS != "linux" || cf.Architecture != "amd64" || cf.Variant != "" {
		t.Errorf("プラットフォームが %s/%s/%s、期待値は linux/amd64", cf.OS, cf.Architecture, cf.Variant)
	}

	want := &spec.Spec{
		SchemaVersion: spec.SchemaVersion,
		Services: []spec.Service{
			{
				// entrypoint を指定したので、イメージの CMD（serve）を捨てる。
				// healthcheck の disable で、イメージの HEALTHCHECK があってもヘルスチェックをしない。
				// マップ形式で値を null にした SECRET は、焼き込まずに起動時に値を取る変数にする。
				Name:       "app",
				Root:       "/svc/app",
				Argv:       []string{"/bin/run"},
				Env:        []string{"PATH=/usr/bin:/bin"},
				RuntimeEnv: []string{"SECRET"},
				WorkDir:    "/work",
				User:       "1000",
				DependsOn:  map[string]spec.Condition{"db": spec.ConditionHealthy, "cache": spec.ConditionStarted},
			},
			{
				// test を文字列で書いたので CMD-SHELL になり、イメージの SHELL で実行する。時間はすべて既定値である。
				Name: "cache",
				Root: "/svc/cache",
				Argv: []string{"redis-server"},
				Env:  []string{},
				Health: &spec.Health{
					Test:     []string{"/bin/bash", "-o", "pipefail", "-c", "redis-cli ping"},
					Interval: spec.Duration(2 * time.Second),
					Timeout:  spec.Duration(5 * time.Second),
				},
			},
			{
				// command だけを指定したので、イメージの ENTRYPOINT を残す。
				// MYSQL_DATABASE はイメージの ENV の位置で置き換え、NEW_VAR は末尾に加え、値なしの FROM_HOST は加えない。
				// 値なしの GOSU_VERSION は、イメージの ENV の値を残し、起動時に値を取る変数にもする。
				// interval は compose の値、test、start_period、retries はイメージの値、timeout は既定値である。
				// イメージに SHELL がないので、CMD-SHELL を /bin/sh -c で実行する。
				Name:       "db",
				Root:       "/svc/db",
				Argv:       []string{"docker-entrypoint.sh", "mysqld", "--skip-grant-tables"},
				Env:        []string{"PATH=/usr/bin:/bin", "MYSQL_DATABASE=test", "GOSU_VERSION=1.17", "NEW_VAR=new"},
				RuntimeEnv: []string{"FROM_HOST", "GOSU_VERSION"},
				WorkDir:    "/var/lib/mysql",
				User:       "mysql",
				Health: &spec.Health{
					Test:        []string{"/bin/sh", "-c", "mysqladmin ping"},
					Interval:    spec.Duration(4 * time.Second),
					Timeout:     spec.Duration(5 * time.Second),
					StartPeriod: spec.Duration(7 * time.Second),
					Retries:     6,
				},
			},
			{
				// entrypoint を空で指定したので、ENTRYPOINT を使わず command だけを実行する。
				// healthcheck を書いていないので、イメージの HEALTHCHECK をすべて引き継ぐ。
				Name: "web",
				Root: "/svc/web",
				Argv: []string{"httpd", "-f"},
				Env:  []string{},
				Health: &spec.Health{
					Test:        []string{"/bin/check", "--quiet"},
					Interval:    spec.Duration(10 * time.Second),
					Timeout:     spec.Duration(3 * time.Second),
					StartPeriod: spec.Duration(1 * time.Second),
				},
			},
		},
		// x-ocicompose.user を省略したので、runner イメージの USER を使う。
		Runner: spec.Runner{User: "runner", Privileged: true},
	}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("services.json の内容が期待値と一致しない\n got: %+v\nwant: %+v", s, want)
	}
}

// checkControlLayer は、制御用のレイヤーの項目、パーミッション、リンク先、所有者、更新時刻と、
// イメージ内用バイナリの中身のマシンの種類が machine であることを確かめる。
func checkControlLayer(t *testing.T, layer v1.Layer, machine elf.Machine) {
	t.Helper()
	entries := readLayerEntries(t, layer)
	want := []struct {
		name     string
		typeflag byte
		mode     int64
		// linkname はリンク先である。シンボリックリンク以外の項目では空にする。
		linkname string
	}{
		{name: ".ocicompose/", typeflag: tar.TypeDir, mode: 0o755},
		{name: ".ocicompose/ocicompose", typeflag: tar.TypeReg, mode: 0o755},
		{name: ".ocicompose/services.json", typeflag: tar.TypeReg, mode: 0o644},
		// docker exec で短く呼ぶためのシンボリックリンクである。リンク先は絶対パスにする。
		{name: "oc", typeflag: tar.TypeSymlink, mode: 0o777, linkname: "/.ocicompose/ocicompose"},
	}
	if len(entries) != len(want) {
		t.Fatalf("制御用のレイヤーの項目が %q、期待値は %d 項目", entryNames(entries), len(want))
	}
	for i, w := range want {
		h := entries[i].hdr
		if h.Name != w.name || h.Typeflag != w.typeflag || h.Mode != w.mode {
			t.Errorf("制御用のレイヤーの %d 番目の項目が %q（種類 %c、パーミッション %o）、期待値は %q（種類 %c、パーミッション %o）",
				i, h.Name, h.Typeflag, h.Mode, w.name, w.typeflag, w.mode)
		}
		if h.Linkname != w.linkname {
			t.Errorf("制御用のレイヤーの項目 %q のリンク先が %q、期待値は %q", h.Name, h.Linkname, w.linkname)
		}
		if h.Uid != 0 || h.Gid != 0 {
			t.Errorf("制御用のレイヤーの項目 %q の所有者が %d:%d、期待値は 0:0", h.Name, h.Uid, h.Gid)
		}
		if !h.ModTime.Equal(time.Unix(0, 0)) {
			t.Errorf("制御用のレイヤーの項目 %q の更新時刻が %v、期待値は Unix 時刻 0", h.Name, h.ModTime)
		}
	}
	f, err := elf.NewFile(bytes.NewReader(entries[1].body))
	if err != nil {
		t.Fatalf("制御用のレイヤーのイメージ内用バイナリが ELF ではない: %v", err)
	}
	if f.Machine != machine {
		t.Errorf("制御用のレイヤーのイメージ内用バイナリのマシンの種類が %s、期待値は %s", f.Machine, machine)
	}
}

// TestBuildWithoutBase は、x-ocicompose.base を省略した場合に、runner のレイヤーがなく、
// 設定ファイルのプラットフォームが --platform の値になることを確かめる。
// --platform に variant 付きの linux/arm64/v8 を指定し、variant も設定ファイルに入ることを確かめる。
func TestBuildWithoutBase(t *testing.T) {
	e := newBuildEnv(t)
	t.Setenv(envInitBinary, writeFakeInit(t, e.src, elf.EM_AARCH64))
	// 入力のイメージの variant は省略する。取得の検査は variant を比べないので、linux/arm64/v8 の対象として受け付ける。
	writeTestImage(t, e.src, "svc.tar", linuxArm64, v1.Config{Cmd: []string{"/bin/svc"}},
		testLayer(t, testFile("bin/svc", "svc")))
	composePath := writeCompose(t, e.src, `x-ocicompose:
  user: "1000"
services:
  only:
    image: docker-archive:svc.tar
`)
	out := filepath.Join(e.out, "image.tar")
	e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/arm64/v8")

	_, cf, layers, s := loadOutput(t, out)
	// runner のレイヤーがないので、サービスの 1 枚と制御用の 1 枚だけになる。
	if len(layers) != 2 {
		t.Fatalf("レイヤーの数が %d、期待値は 2", len(layers))
	}
	checkControlLayer(t, layers[1], elf.EM_AARCH64)
	if cf.OS != "linux" || cf.Architecture != "arm64" || cf.Variant != "v8" {
		t.Errorf("プラットフォームが %s/%s/%s、期待値は linux/arm64/v8", cf.OS, cf.Architecture, cf.Variant)
	}
	if cf.Config.ExposedPorts != nil {
		t.Errorf("ExposedPorts が空ではない: %v", cf.Config.ExposedPorts)
	}
	// x-ocicompose.user を指定したので、テストコマンドのユーザーはその値になる。
	// runner の rootfs は空で、名前のユーザーは解決できないので、数値で指定する。
	if want := (spec.Runner{User: "1000"}); s.Runner != want {
		t.Errorf("Runner が %+v、期待値は %+v", s.Runner, want)
	}
}

// TestBuildEnvFile は、env_file のファイルから読んだ変数が、イメージの ENV と environment と合成されて services.json に入ることを確かめる。
// env_file の相対パスは、compose ファイルのあるディレクトリを起点に解決する。
func TestBuildEnvFile(t *testing.T) {
	e := newBuildEnv(t)
	writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}, Env: []string{"PATH=/usr/bin:/bin", "IMG=image"}},
		testLayer(t, testFile("bin/svc", "svc")))
	for name, body := range map[string]string{
		"env/a.env": "A=1\nDUP=one\nDUP=two\nOVR=from-env-file\nNULLOVR=from-env-file\nIMG=from-env-file\nINH\n",
		"env/b.env": "B=\"b\" # not a comment\n",
	} {
		writeTestFile(t, e.src, name, body)
	}
	composePath := writeCompose(t, e.src, `services:
  only:
    image: docker-archive:svc.tar
    env_file:
      - env/a.env
      - path: env/b.env
        format: raw
      - path: env/missing.env
        required: false
    environment:
      OVR: from-environment
      NULLOVR:
`)
	out := filepath.Join(e.out, "image.tar")
	// 作業ディレクトリを compose ファイルのあるディレクトリと別にし、相対パスが compose ファイルを起点に解決されることを確かめる。
	t.Chdir(e.out)
	e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64")

	_, _, _, s := loadOutput(t, out)
	// IMG はイメージの ENV の位置で env_file の値に置き換える。DUP はあとに読んだ値、OVR は environment の値である。
	// 値なしの environment の NULLOVR と、env_file の値なしの INH は焼き込まない。
	// raw の書式の B は、引用符と # を値の一部として残す。
	want := []string{"PATH=/usr/bin:/bin", "IMG=from-env-file", "A=1", "DUP=two", "OVR=from-environment", `B="b" # not a comment`}
	if len(s.Services) != 1 || !slices.Equal(s.Services[0].Env, want) {
		t.Fatalf("services.json の Env が期待と異なる:\n got: %+v\nwant: %q", s.Services, want)
	}
	// 焼き込まなかった NULLOVR と INH は、起動時に値を取る変数として、env_file で最初に現れた順に記録する。
	if want := []string{"NULLOVR", "INH"}; !slices.Equal(s.Services[0].RuntimeEnv, want) {
		t.Errorf("services.json の RuntimeEnv が %q、期待値は %q", s.Services[0].RuntimeEnv, want)
	}
}

// interpolateCompose は、TestBuildInterpolate の compose ファイルである。
// 変数名は、テストを実行する環境の変数と重ならないように OCICOMPOSE_TEST_ で始める。
const interpolateCompose = `services:
  only:
    image: docker-archive:${OCICOMPOSE_TEST_IMAGE:-svc.tar}
    env_file: env/a.env
    environment:
      SHELL_VALUE: ${OCICOMPOSE_TEST_SHELL}
      DOT_VALUE: ${OCICOMPOSE_TEST_DOT}
      DEFAULT_VALUE: ${OCICOMPOSE_TEST_UNSET:-dflt}
      LITERAL: $$HOME
`

// TestBuildInterpolate は、--interpolate と --env-file で展開した値が services.json に入り、
// 展開に使った変数の名前がビルドのログに出ることを確かめる。
func TestBuildInterpolate(t *testing.T) {
	// setup は、サービスのイメージ、.env、env_file のファイル、--env-file のファイルを用意し、compose ファイルのパスを返す。
	setup := func(t *testing.T, e *buildEnv) string {
		t.Helper()
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}, Env: []string{"PATH=/usr/bin:/bin"}})
		for name, body := range map[string]string{
			".env":      "OCICOMPOSE_TEST_DOT=from-dotenv\n",
			"env/a.env": "FROMFILE=${OCICOMPOSE_TEST_SHELL}-file\nSQ='${OCICOMPOSE_TEST_SHELL}'\nINH\n",
			"one.env":   "OCICOMPOSE_TEST_DOT=from-one\n",
			"two.env":   "OCICOMPOSE_TEST_DOT=from-two\n",
		} {
			writeTestFile(t, e.src, name, body)
		}
		t.Setenv("OCICOMPOSE_TEST_SHELL", "shell-secret-value")
		// 未定義の変数を確かめるので、テストを実行する環境に同じ名前の変数があっても消す。t.Setenv が終了時に元に戻す。
		for _, name := range []string{"OCICOMPOSE_TEST_UNSET", "OCICOMPOSE_TEST_IMAGE"} {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatalf("%s を消せなかった: %v", name, err)
			}
		}
		return writeCompose(t, e.src, interpolateCompose)
	}

	t.Run(".env", func(t *testing.T) {
		e := newBuildEnv(t)
		composePath := setup(t, e)
		out := filepath.Join(e.out, "image.tar")
		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--interpolate")

		_, _, _, s := loadOutput(t, out)
		// env_file の値の展開はシェルの値を使い、一重引用符の値は展開しない。$$ は $ になる。
		want := []string{
			"PATH=/usr/bin:/bin", "FROMFILE=shell-secret-value-file", "SQ=${OCICOMPOSE_TEST_SHELL}",
			"SHELL_VALUE=shell-secret-value", "DOT_VALUE=from-dotenv", "DEFAULT_VALUE=dflt", "LITERAL=$HOME",
		}
		if len(s.Services) != 1 || !slices.Equal(s.Services[0].Env, want) {
			t.Fatalf("services.json の Env が期待と異なる:\n got: %+v\nwant: %q", s.Services, want)
		}
		// env_file の値なしの変数は、--interpolate を付けても起動時に値を取る。
		if want := []string{"INH"}; !slices.Equal(s.Services[0].RuntimeEnv, want) {
			t.Errorf("services.json の RuntimeEnv が %q、期待値は %q", s.Services[0].RuntimeEnv, want)
		}
		// 展開に使い、定義されていた変数の名前を昇順に出す。既定値を使った OCICOMPOSE_TEST_UNSET と OCICOMPOSE_TEST_IMAGE は含めない。
		if want := "interpolated variables: OCICOMPOSE_TEST_DOT, OCICOMPOSE_TEST_SHELL\n"; !strings.Contains(log, want) {
			t.Errorf("ビルドのログに %q が含まれていない: %q", want, log)
		}
		// 値はログに出さない。
		if strings.Contains(log, "shell-secret-value") {
			t.Errorf("ビルドのログに変数の値が出ている: %q", log)
		}
	})

	t.Run("--env-file", func(t *testing.T) {
		e := newBuildEnv(t)
		composePath := setup(t, e)
		out := filepath.Join(e.out, "image.tar")
		// --env-file の相対パスは作業ディレクトリを起点に解決する。あとに指定したファイルが優先し、.env は読まない。
		t.Chdir(e.src)
		e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64",
			"--interpolate", "--env-file", "one.env", "--env-file", "two.env")
		_, _, _, s := loadOutput(t, out)
		if !slices.Contains(s.Services[0].Env, "DOT_VALUE=from-two") {
			t.Errorf("services.json の Env に DOT_VALUE=from-two がない: %q", s.Services[0].Env)
		}
	})

	t.Run("未定義の変数", func(t *testing.T) {
		e := newBuildEnv(t)
		setup(t, e)
		// 未定義の変数を参照する compose ファイルに書き換える。
		composePath := writeCompose(t, e.src, "services:\n  only:\n    image: docker-archive:svc.tar\n    environment:\n      V: ${OCICOMPOSE_TEST_UNSET}\n")
		out := filepath.Join(e.out, "image.tar")
		warning := composePath + `:5:10: services.only.environment.V: variable "OCICOMPOSE_TEST_UNSET" is not set; using an empty string`

		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--interpolate")
		if !strings.Contains(log, "build: warning: "+warning+"\n") {
			t.Errorf("ビルドのログに未定義の変数の警告がない: %q", log)
		}
		// 展開に使い、定義されていた変数がなければ、interpolated variables: の行を出さない。
		if strings.Contains(log, "interpolated variables:") {
			t.Errorf("展開に使った変数がないのに interpolated variables: の行がある: %q", log)
		}
		_, _, _, s := loadOutput(t, out)
		if !slices.Contains(s.Services[0].Env, "V=") {
			t.Errorf("services.json の Env に V= がない: %q", s.Services[0].Env)
		}

		// --strict では、未定義の変数の警告もエラーになる。
		code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--interpolate", "--strict")
		if code != exitUsage {
			t.Fatalf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitUsage, stderr)
		}
		if !strings.Contains(stderr, "build: "+warning+"\n") {
			t.Errorf("標準エラー出力に未定義の変数のエラーがない: %q", stderr)
		}
	})

	t.Run("--interpolate なし", func(t *testing.T) {
		e := newBuildEnv(t)
		setup(t, e)
		composePath := writeCompose(t, e.src, "services:\n  only:\n    image: docker-archive:svc.tar\n    env_file: env/a.env\n"+
			"    environment:\n      SHELL_VALUE: ${OCICOMPOSE_TEST_SHELL}\n")
		out := filepath.Join(e.out, "image.tar")
		warnings := []string{
			composePath + `:6:20: services.only.environment.SHELL_VALUE: contains variable syntax "${OCICOMPOSE_TEST_SHELL}" but --interpolate is not set; the value is used as written`,
			filepath.Join(e.src, "env", "a.env") + `:1: services.only.env_file: contains variable syntax "${OCICOMPOSE_TEST_SHELL}" but --interpolate is not set; the value is used as written`,
		}

		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64")
		for _, w := range warnings {
			if !strings.Contains(log, "build: warning: "+w+"\n") {
				t.Errorf("ビルドのログに %q がない: %q", w, log)
			}
		}
		// 値は書いたとおりに焼き込む。
		_, _, _, s := loadOutput(t, out)
		for _, kv := range []string{"SHELL_VALUE=${OCICOMPOSE_TEST_SHELL}", "FROMFILE=${OCICOMPOSE_TEST_SHELL}-file"} {
			if !slices.Contains(s.Services[0].Env, kv) {
				t.Errorf("services.json の Env に %s がない: %q", kv, s.Services[0].Env)
			}
		}

		// --strict では、変数の記法の警告もエラーになる。
		code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--strict")
		if code != exitUsage {
			t.Fatalf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitUsage, stderr)
		}
		if !strings.Contains(stderr, "the compose file has 2 warning(s), which are errors with --strict") {
			t.Errorf("標準エラー出力に --strict のエラーがない: %q", stderr)
		}
	})
}

// TestBuildReproducible は、同じ入力から 2 回ビルドした統合イメージのダイジェストが一致することを確かめる。
// 2 回目は別の書き出し先に書き、ファイル名や書き出した時刻がダイジェストに影響しないことも確かめる。
func TestBuildReproducible(t *testing.T) {
	e := newBuildEnv(t)
	writeFullImages(t, e.src)
	composePath := writeCompose(t, e.src, fullCompose)

	var digests []v1.Hash
	for _, file := range []string{"first.tar", "second.tar"} {
		out := filepath.Join(e.out, file)
		e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64")
		img, _, _, _ := loadOutput(t, out)
		d, err := img.Digest()
		if err != nil {
			t.Fatalf("%s のダイジェストを求められなかった: %v", file, err)
		}
		digests = append(digests, d)
	}
	if digests[0] != digests[1] {
		t.Errorf("同じ入力からビルドした統合イメージのダイジェストが一致しない: %s と %s", digests[0], digests[1])
	}
}

// TestBuildOutputPermission は、-o で書き出したファイルのパーミッションが umask に従うことを確かめる。
// 一時ファイルを rename して書き出すので、一時ファイルの作り方によっては 0600 になりうるためである。
func TestBuildOutputPermission(t *testing.T) {
	e := newBuildEnv(t)
	writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
	composePath := writeCompose(t, e.src, "services:\n  only:\n    image: docker-archive:svc.tar\n")
	out := filepath.Join(e.out, "image.tar")
	e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64")

	// umask を知るため、同じディレクトリに 0666 を指定してファイルを作り、そのパーミッションと比べる。
	ref := filepath.Join(e.out, "ref")
	if err := os.WriteFile(ref, nil, 0o666); err != nil { //nolint:gosec // G306: umask を適用した結果のパーミッションを知るため。
		t.Fatalf("比較用のファイルを作れなかった: %v", err)
	}
	want, err := os.Stat(ref)
	if err != nil {
		t.Fatalf("比較用のファイルの情報を読めなかった: %v", err)
	}
	got, err := os.Stat(out)
	if err != nil {
		t.Fatalf("書き出した統合イメージの情報を読めなかった: %v", err)
	}
	if got.Mode().Perm() != want.Mode().Perm() {
		t.Errorf("書き出した統合イメージのパーミッションが %o、期待値は %o", got.Mode().Perm(), want.Mode().Perm())
	}
}

// TestBuildHelp は、-h と --help で使い方を標準出力に書いて正常終了することを確かめる。
func TestBuildHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		t.Run(arg, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run([]string{"build", arg}, &stdout, &stderr); code != exitOK {
				t.Errorf("終了コードが %d、期待値は %d", code, exitOK)
			}
			checkOutput(t, "標準出力", stdout.String(), "ocicompose build")
			checkOutput(t, "標準出力", stdout.String(), "--bake-binds")
			checkOutput(t, "標準出力", stdout.String(), "--pull missing|always|never")
			checkOutput(t, "標準エラー出力", stderr.String(), "")
		})
	}
}

// TestParseBuildArgsPull は、--pull の既定値と、値の 2 通りの書き方の解析を確かめる。
// 未知の値のエラーと終了コードは TestBuildErrors で確かめる。
func TestParseBuildArgsPull(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want image.PullPolicy
	}{
		{name: "既定", want: image.PullMissing},
		{name: "空白で区切った値", args: []string{"--pull", "always"}, want: image.PullAlways},
		{name: "= でつないだ値", args: []string{"--pull=never"}, want: image.PullNever},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := parseBuildArgs(append([]string{"-t", "example/it:1", "--load"}, tc.args...))
			if err != nil {
				t.Fatalf("引数の解析に失敗した: %v", err)
			}
			if opts.pull != tc.want {
				t.Errorf("--pull の値が %v、期待値は %v", opts.pull, tc.want)
			}
		})
	}
}

// TestBuildPullNeverArchive は、docker CLI がない環境でも、docker-archive: だけのビルドが --pull never で成功することを確かめる。
// --pull は接頭辞なしの参照だけに効き、docker-archive: では docker CLI を探さないためである。
func TestBuildPullNeverArchive(t *testing.T) {
	e := newBuildEnv(t)
	t.Setenv("PATH", t.TempDir())
	writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}},
		testLayer(t, testFile("bin/svc", "svc")))
	composePath := writeCompose(t, e.src, "services:\n  only:\n    image: docker-archive:svc.tar\n")
	log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", filepath.Join(e.out, "image.tar"),
		"--platform", "linux/amd64", "--pull", "never")
	if strings.Contains(log, "docker command not found") {
		t.Errorf("docker CLI を使わないビルドのログに、docker CLI が見つからないことが出ている\n%s", log)
	}
}

// TestParseBuildArgsProjectName は、-p と --project-name の 2 通りの書き方と、既定値を確かめる。
// 正規化されていない値の誤りと終了コードは TestBuildErrors で確かめる。
func TestParseBuildArgsProjectName(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		// 既定では明示しないので空であり、プロジェクト名は compose.Load が COMPOSE_PROJECT_NAME、name、ディレクトリ名から決める。
		{name: "既定", want: ""},
		{name: "-p", args: []string{"-p", "proj"}, want: "proj"},
		{name: "--project-name", args: []string{"--project-name=proj_2"}, want: "proj_2"},
		// 2 つは同じ値を指すので、あとに指定したほうが使われる。
		{name: "両方を指定", args: []string{"-p", "first", "--project-name", "second"}, want: "second"},
		// 空の値は、compose-go と同じく指定しなかったものとして扱う。
		{name: "空の値", args: []string{"-p", ""}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts, err := parseBuildArgs(append([]string{"-t", "example/it:1", "--load"}, tc.args...))
			if err != nil {
				t.Fatalf("引数の解析に失敗した: %v", err)
			}
			if opts.projectName != tc.want {
				t.Errorf("-p の値が %q、期待値は %q", opts.projectName, tc.want)
			}
		})
	}
}

// TestBuildComposeBuiltImage は、build だけを書いたサービスのイメージ名を補ったビルドを、docker CLI を使わずに確かめられる範囲で確かめる。
// docker compose がビルドしたイメージをローカルの Docker から読む動作は、E2E テストの TestComposeBuild で確かめる。
//
// シェルの COMPOSE_PROJECT_NAME の影響を受けないように、空にして実行する（空の値は指定しなかったものとして扱う）。
func TestBuildComposeBuiltImage(t *testing.T) {
	t.Setenv("COMPOSE_PROJECT_NAME", "")
	const builtCompose = "services:\n  web:\n    build: .\n"

	t.Run("docker CLI がない", func(t *testing.T) {
		// 補った名前のイメージは --pull によらずローカルの Docker だけから読むので、docker CLI がなければレジストリに切り替えずに失敗する。
		// 既定の --pull missing でも --pull never でも同じである。
		for _, pull := range []string{"missing", "never"} {
			t.Run(pull, func(t *testing.T) {
				e := newBuildEnv(t)
				t.Setenv("PATH", t.TempDir())
				composePath := writeCompose(t, e.src, builtCompose)
				code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-p", "proj", "-t", "example/it:1",
					"-o", filepath.Join(e.out, "image.tar"), "--platform", "linux/amd64", "--pull", pull)
				if code != exitFailure {
					t.Errorf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitFailure, stderr)
				}
				// 取得のログは、補った名前であることと、プロジェクト名が分かる形にする。
				checkOutput(t, "標準エラー出力", stderr,
					"fetching image proj-web for service web (built by docker compose for project proj)\n")
				checkOutput(t, "標準エラー出力", stderr,
					`build: service web: fetch image "proj-web": docker command not found in PATH`)
				checkOutput(t, "標準エラー出力", stderr, "reading an image built by docker compose needs the docker CLI")
				for _, s := range []string{"registry", "--pull"} {
					if strings.Contains(stderr, s) {
						t.Errorf("標準エラー出力に %q が含まれる: %s", s, stderr)
					}
				}
				e.checkOutDirEmpty(t)
			})
		}
	})

	t.Run("COMPOSE_PROJECT_NAME", func(t *testing.T) {
		// -p がなければ、シェルの COMPOSE_PROJECT_NAME を --interpolate なしでも使う。
		e := newBuildEnv(t)
		t.Setenv("PATH", t.TempDir())
		t.Setenv("COMPOSE_PROJECT_NAME", "fromenv")
		composePath := writeCompose(t, e.src, builtCompose)
		_, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1",
			"-o", filepath.Join(e.out, "image.tar"), "--platform", "linux/amd64")
		checkOutput(t, "標準エラー出力", stderr, "fetching image fromenv-web for service web (built by docker compose for project fromenv)\n")
	})

	t.Run("image と build の両方を書いたサービスは --strict でも警告しない", func(t *testing.T) {
		// image と build の両方を書いたサービスは、docker compose がビルドしたイメージを image の名前でそのまま使うので、無視する設定がない。
		// そのため --strict でもビルドでき、イメージは image のとおりに取得する（ここでは docker-archive:）。
		e := newBuildEnv(t)
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}},
			testLayer(t, testFile("bin/svc", "svc")))
		composePath := writeCompose(t, e.src, "services:\n  both:\n    build:\n      context: .\n    image: docker-archive:svc.tar\n")
		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", filepath.Join(e.out, "image.tar"),
			"--platform", "linux/amd64", "--strict")
		if strings.Contains(log, "warning") || strings.Contains(log, "built by docker compose") {
			t.Errorf("image を書いたサービスのビルドのログに、警告か補った名前の取得が出ている\n%s", log)
		}
		checkOutput(t, "標準エラー出力", log, "fetched image docker-archive:svc.tar for service both from a docker save archive\n")
	})
}

// TestBuildErrors は、ビルドに失敗する場合の終了コードと標準エラー出力のメッセージを確かめる。
// あわせて、-o の書き出し先とその一時ファイルが残らず、作業ディレクトリも残らないことを確かめる。
func TestBuildErrors(t *testing.T) {
	// 正常な compose ファイルである。引数の誤りのケースで使う。
	const okCompose = "services:\n  only:\n    image: docker-archive:svc.tar\n"
	cases := []struct {
		name string
		// compose は compose ファイルの中身である。
		compose string
		// setup は、入力のイメージや環境変数を用意する。nil なら、linux/amd64 の svc.tar だけを用意する。
		setup func(t *testing.T, e *buildEnv)
		// args は、-f のあとに続く引数である。
		// {out} は -o の書き出し先のパスに、{outdir} はそのパスを置くディレクトリ（buildEnv の out）に置き換える。
		args       []string
		wantCode   int
		wantStderr string
		// notStderr は、標準エラー出力に含まれてはならない文字列である。空なら確かめない。
		notStderr string
	}{
		// 終了コード 2：引数の誤り。
		{name: "-t がない", compose: okCompose, args: []string{"-o", "{out}"},
			wantCode: exitUsage, wantStderr: "-t is required"},
		{name: "-t が不正", compose: okCompose, args: []string{"-t", "Bad Tag", "-o", "{out}"},
			wantCode: exitUsage, wantStderr: "invalid tag"},
		{name: "-t がダイジェストの参照", compose: okCompose,
			args:     []string{"-t", "example/it@sha256:" + strings.Repeat("0", 64), "-o", "{out}"},
			wantCode: exitUsage, wantStderr: "invalid tag"},
		{name: "--load と -o のどちらもない", compose: okCompose, args: []string{"-t", "example/it:1"},
			wantCode: exitUsage, wantStderr: "either --load or -o is required"},
		{name: "--platform の OS が linux ではない", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--platform", "windows/amd64"},
			wantCode: exitUsage, wantStderr: "must be linux/<arch>"},
		{name: "--platform に arch がない", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--platform", "linux"},
			wantCode: exitUsage, wantStderr: "must be linux/<arch>"},
		{name: "--platform が未対応の arch", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--platform", "linux/riscv64"},
			wantCode: exitUsage, wantStderr: "unsupported platform"},
		{name: "--platform が arm64/v8 以外の variant", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--platform", "linux/amd64/v2"},
			wantCode: exitUsage, wantStderr: "the only variant accepted is linux/arm64/v8"},
		{name: "--pull が未知の値", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--pull", "Always"},
			wantCode: exitUsage, wantStderr: `invalid --pull value "Always": must be one of missing, always, never`, notStderr: "fetching"},
		{name: "--pull が空", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--pull="},
			wantCode: exitUsage, wantStderr: `invalid --pull value ""`, notStderr: "fetching"},
		{name: "位置引数", compose: okCompose, args: []string{"-t", "example/it:1", "-o", "{out}", "extra"},
			wantCode: exitUsage, wantStderr: "unexpected arguments"},
		{name: "未知のフラグ", compose: okCompose, args: []string{"-t", "example/it:1", "-o", "{out}", "--nope"},
			wantCode: exitUsage, wantStderr: "flag provided but not defined"},
		// -p と --project-name は、正規化した結果と一致しなければ引数の誤りである。
		// イメージ名を補うサービスがない compose ファイルでも、利用者が明示した値なので検査する。
		{name: "-p が正規化されていない", compose: okCompose, args: []string{"-p", "My.Proj", "-t", "example/it:1", "-o", "{out}"},
			wantCode: exitUsage, wantStderr: `invalid -p value: invalid project name "My.Proj"`, notStderr: "fetching"},
		{name: "--project-name が正規化されていない", compose: okCompose,
			args:     []string{"--project-name", "_proj", "-t", "example/it:1", "-o", "{out}"},
			wantCode: exitUsage, wantStderr: `invalid -p value: invalid project name "_proj"`, notStderr: "fetching"},
		// --pull always では、docker compose がビルドしたイメージを取得できないので、イメージを取得する前に止まる。
		// イメージ名を補ったすべてのサービスを挙げ、image と build の両方を書いたサービス（ここでは both）は挙げない。
		{name: "--pull always と build だけのサービス",
			compose: "services:\n  only:\n    image: docker-archive:svc.tar\n  web:\n    build: .\n  worker:\n    build: .\n" +
				"  both:\n    build: .\n    image: docker-archive:svc.tar\n",
			args:     []string{"-p", "proj", "-t", "example/it:1", "-o", "{out}", "--pull", "always"},
			wantCode: exitUsage,
			wantStderr: `build: the images of services with only "build" are built by docker compose and exist only in the local Docker, ` +
				`so --pull always cannot get them: web (proj-web), worker (proj-worker); use --pull missing or --pull never`,
			notStderr: "fetching"},
		// build も image もないサービスは、compose ファイルの誤りである。
		{name: "build も image もないサービス", compose: "services:\n  only:\n    user: x\n",
			args:     []string{"-t", "example/it:1", "-o", "{out}"},
			wantCode: exitUsage, wantStderr: "compose.yml:3:5: services.only.image: image or build is required", notStderr: "fetching"},
		// --env-file は --interpolate なしでは使う場面がないので、引数の誤りである。
		{name: "--interpolate なしの --env-file", compose: okCompose, args: []string{"-t", "example/it:1", "-o", "{out}", "--env-file", "vars.env"},
			wantCode: exitUsage, wantStderr: "--env-file requires --interpolate", notStderr: "fetching"},
		{name: "--env-file が空", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--interpolate", "--env-file", ""},
			wantCode: exitUsage, wantStderr: "path must not be empty"},
		// 指定した --env-file のファイルがない場合は、.env と違って読み飛ばさず、イメージの取得の前に止まる。
		{name: "--env-file のファイルがない", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--interpolate", "--env-file", "missing.env"},
			wantCode: exitUsage, wantStderr: "build: missing.env: cannot read env file: open: no such file or directory", notStderr: "fetching"},
		// ${VAR:?message} のエラーは compose ファイルの誤りである。イメージの取得の前に止まる。
		{name: "必須の変数がない", compose: "services:\n  only:\n    image: docker-archive:svc.tar\n    user: ${OCICOMPOSE_TEST_UNSET:?user is required}\n",
			args: []string{"-t", "example/it:1", "-o", "{out}", "--interpolate"}, wantCode: exitUsage,
			wantStderr: "compose.yml:4:11: services.only.user: required variable OCICOMPOSE_TEST_UNSET is missing a value: user is required",
			notStderr:  "fetching"},
		// 終了コード 2：compose ファイルの誤り。
		{name: "compose ファイルの誤り", compose: "services:\n  only: {}\n",
			args: []string{"-t", "example/it:1", "-o", "{out}"}, wantCode: exitUsage, wantStderr: "compose.yml"},
		{name: "env_file のファイルが存在しない", compose: "services:\n  only:\n    image: docker-archive:svc.tar\n    env_file: missing.env\n",
			args: []string{"-t", "example/it:1", "-o", "{out}"}, wantCode: exitUsage,
			wantStderr: "compose.yml:4:15: services.only.env_file: cannot read env file ",
			// env_file の誤りは、イメージを取得する前に判定する。
			notStderr: "fetching"},
		{name: "env_file のファイルの中身の誤り", compose: "services:\n  only:\n    image: docker-archive:svc.tar\n    env_file: [bad.env]\n",
			setup: func(t *testing.T, e *buildEnv) {
				writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
				if err := os.WriteFile(filepath.Join(e.src, "bad.env"), []byte("A=1\nB='open\n"), 0o600); err != nil {
					t.Fatalf("env_file のファイルを書き出せなかった: %v", err)
				}
			},
			args: []string{"-t", "example/it:1", "-o", "{out}"}, wantCode: exitUsage,
			wantStderr: "bad.env:2: services.only.env_file[0]: unterminated quoted value 'open",
			notStderr:  "fetching"},
		{name: "Argv が空になるサービス", compose: "services:\n  empty:\n    image: docker-archive:empty.tar\n",
			setup: func(t *testing.T, e *buildEnv) {
				writeTestImage(t, e.src, "empty.tar", linuxAmd64, v1.Config{})
			},
			args: []string{"-t", "example/it:1", "-o", "{out}"}, wantCode: exitUsage, wantStderr: "service empty: nothing to run"},
		// 終了コード 1：取得、イメージの誤り、イメージ内用バイナリの誤り。
		{name: "存在しない docker-archive: のファイル", compose: "services:\n  only:\n    image: docker-archive:missing.tar\n",
			args: []string{"-t", "example/it:1", "-o", "{out}"}, wantCode: exitFailure, wantStderr: "missing.tar"},
		{name: "アーキテクチャの不一致", compose: okCompose,
			setup: func(t *testing.T, e *buildEnv) {
				writeTestImage(t, e.src, "svc.tar", linuxArm64, v1.Config{Cmd: []string{"/bin/svc"}})
			},
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--platform", "linux/amd64"},
			wantCode: exitFailure, wantStderr: "image platform is linux/arm64, but the target platform is linux/amd64"},
		{name: "イメージの HEALTHCHECK が不正", compose: okCompose,
			setup: func(t *testing.T, e *buildEnv) {
				writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{
					Cmd:         []string{"/bin/svc"},
					Healthcheck: &v1.HealthConfig{Test: []string{"BOGUS", "x"}},
				})
			},
			args: []string{"-t", "example/it:1", "-o", "{out}"}, wantCode: exitFailure, wantStderr: "invalid healthcheck test"},
		{name: "OCICOMPOSE_INIT_BINARY が ELF ではない", compose: okCompose,
			setup: func(t *testing.T, e *buildEnv) {
				writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
				p := filepath.Join(e.src, "not-elf")
				if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o600); err != nil {
					t.Fatalf("ELF ではないファイルを作れなかった: %v", err)
				}
				t.Setenv(envInitBinary, p)
			},
			args: []string{"-t", "example/it:1", "-o", "{out}"}, wantCode: exitFailure, wantStderr: "is not an ELF binary",
			// イメージ内用バイナリの誤りは、イメージを取得する前に判定する。
			notStderr: "fetching"},
		{name: "OCICOMPOSE_INIT_BINARY のマシンの種類が対象の arch と一致しない", compose: okCompose,
			setup: func(t *testing.T, e *buildEnv) {
				writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
				t.Setenv(envInitBinary, writeFakeInit(t, e.src, elf.EM_AARCH64))
			},
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--platform", "linux/amd64"},
			wantCode: exitFailure, wantStderr: "is built for EM_AARCH64, but the target is linux/amd64",
			// イメージ内用バイナリの誤りは、イメージを取得する前に判定する。
			notStderr: "fetching"},
		{name: "OCICOMPOSE_INIT_BINARY が存在しない", compose: okCompose,
			setup: func(t *testing.T, e *buildEnv) {
				writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
				t.Setenv(envInitBinary, filepath.Join(e.src, "missing-init"))
			},
			args: []string{"-t", "example/it:1", "-o", "{out}"}, wantCode: exitFailure, wantStderr: "read OCICOMPOSE_INIT_BINARY",
			// イメージ内用バイナリの誤りは、イメージを取得する前に判定する。
			notStderr: "fetching"},
		{name: "OCICOMPOSE_INIT_BINARY がなく埋め込みもない", compose: okCompose,
			setup: func(t *testing.T, e *buildEnv) {
				// make build で埋め込んだ状態では、このケースは起きない。
				if _, err := embedded.InitBinary("amd64"); !errors.Is(err, embedded.ErrNotEmbedded) {
					t.Skip("イメージ内用バイナリが埋め込まれているので、埋め込みがない場合を確かめられない")
				}
				writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
				t.Setenv(envInitBinary, "")
			},
			args:     []string{"-t", "example/it:1", "-o", "{out}", "--platform", "linux/amd64"},
			wantCode: exitFailure, wantStderr: "build ocicompose with `make build`, or set OCICOMPOSE_INIT_BINARY",
			// イメージ内用バイナリの誤りは、イメージを取得する前に判定する。
			notStderr: "fetching"},
		// 終了コード 1：--load で使う docker CLI がない。PATH を空のディレクトリにして、docker CLI が見つからない状態にする。
		// docker load を起動したときと同じエラーで、イメージを取得する前に止まる。-o も指定し、何も書き出さないことを確かめる。
		{name: "--load で docker CLI がない", compose: okCompose,
			setup: func(t *testing.T, e *buildEnv) {
				writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
				t.Setenv("PATH", t.TempDir())
			},
			args:     []string{"-t", "example/it:1", "--load", "-o", "{out}"},
			wantCode: exitFailure, wantStderr: `build: docker load: exec: "docker": executable file not found in $PATH`,
			notStderr: "fetching"},
		// 終了コード 1：書き出しの失敗。書き出し先のディレクトリが存在しない。
		{name: "-o のディレクトリが存在しない", compose: okCompose,
			args:     []string{"-t", "example/it:1", "-o", filepath.Join("{outdir}", "missing", "image.tar")},
			wantCode: exitFailure, wantStderr: "write "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newBuildEnv(t)
			if tc.setup != nil {
				tc.setup(t, e)
			} else {
				writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
			}
			composePath := writeCompose(t, e.src, tc.compose)
			out := filepath.Join(e.out, "image.tar")
			// 入力のイメージは linux/amd64 なので、ホストのアーキテクチャによらず --platform linux/amd64 を先に置く。
			// flag パッケージはあとに指定した値を使うので、tc.args の --platform で上書きできる。
			args := []string{"-f", composePath, "--platform", "linux/amd64"}
			for _, a := range tc.args {
				a = strings.ReplaceAll(a, "{outdir}", e.out)
				args = append(args, strings.ReplaceAll(a, "{out}", out))
			}

			code, stdout, stderr := e.runBuildCmd(t, args...)
			if code != tc.wantCode {
				t.Errorf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, tc.wantCode, stderr)
			}
			checkOutput(t, "標準出力", stdout, "")
			if !strings.Contains(stderr, tc.wantStderr) {
				t.Errorf("標準エラー出力に %q が含まれていない: %q", tc.wantStderr, stderr)
			}
			if tc.notStderr != "" && strings.Contains(stderr, tc.notStderr) {
				t.Errorf("標準エラー出力に %q が含まれている: %q", tc.notStderr, stderr)
			}
			// 失敗したときは、-o の書き出し先にも、その一時ファイルにも、何も残さない。
			e.checkOutDirEmpty(t)
		})
	}
}

// TestBuildOutputRenameFailure は、統合イメージを一時ファイルに書き終えたあとの rename に失敗した場合に、
// 終了コード 1 で終わり、一時ファイルを消すことを確かめる。
// 書き出し先に空でないディレクトリを指定すると、ファイルをディレクトリの名前へ rename できないので、書き出しの最後の段階で失敗する。
func TestBuildOutputRenameFailure(t *testing.T) {
	e := newBuildEnv(t)
	writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
	composePath := writeCompose(t, e.src, "services:\n  only:\n    image: docker-archive:svc.tar\n")
	out := filepath.Join(e.out, "image.tar")
	if err := os.MkdirAll(filepath.Join(out, "keep"), 0o750); err != nil {
		t.Fatalf("書き出し先のディレクトリを作れなかった: %v", err)
	}

	code, stdout, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64")
	if code != exitFailure {
		t.Errorf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitFailure, stderr)
	}
	checkOutput(t, "標準出力", stdout, "")
	checkOutput(t, "標準エラー出力", stderr, "write "+out)
	// 書き出し先のディレクトリの隣に一時ファイルが残らず、書き出し先のディレクトリの中身も変わらない。
	entries, err := os.ReadDir(e.out)
	if err != nil {
		t.Fatalf("書き出し先の親ディレクトリを読めなかった: %v", err)
	}
	if got := len(entries); got != 1 || entries[0].Name() != "image.tar" {
		names := make([]string, 0, got)
		for _, en := range entries {
			names = append(names, en.Name())
		}
		t.Errorf("書き出し先の親ディレクトリの項目が %q、期待値は image.tar だけ", names)
	}
	if _, err := os.Stat(filepath.Join(out, "keep")); err != nil {
		t.Errorf("書き出し先のディレクトリの中身が失われた: %v", err)
	}
}

// warningCompose は、未対応のキーを 2 つ書いた compose ファイルである。TestBuildWarnings で使う。
const warningCompose = "services:\n  only:\n    image: docker-archive:svc.tar\n    ports: [\"80:80\"]\n    restart: always\n"

// TestBuildWarnings は、compose ファイルの警告の出力と、--strict の終了コードを確かめる。
func TestBuildWarnings(t *testing.T) {
	// --strict なしでは、警告を build: warning: の形で標準エラー出力に書き、ビルドを続ける。
	t.Run("--strict なし", func(t *testing.T) {
		e := newBuildEnv(t)
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
		composePath := writeCompose(t, e.src, warningCompose)
		out := filepath.Join(e.out, "image.tar")
		code, stdout, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64")
		if code != exitOK {
			t.Fatalf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitOK, stderr)
		}
		checkOutput(t, "標準出力", stdout, "")
		for _, want := range []string{
			"build: warning: " + composePath + `:4:5: services.only.ports: "ports" is not supported by ocicompose and is ignored`,
			"build: warning: " + composePath + `:5:5: services.only.restart: "restart" is not supported by ocicompose and is ignored`,
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("標準エラー出力に %q が含まれていない: %q", want, stderr)
			}
		}
		if _, err := os.Stat(out); err != nil {
			t.Errorf("統合イメージが書き出されていない: %v", err)
		}
	})

	// --strict ありでは、すべての警告を書いて終了コード 2 で終わる。イメージの取得の前に止まり、何も書き出さない。
	t.Run("--strict あり", func(t *testing.T) {
		e := newBuildEnv(t)
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
		composePath := writeCompose(t, e.src, warningCompose)
		out := filepath.Join(e.out, "image.tar")
		code, stdout, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--strict")
		if code != exitUsage {
			t.Fatalf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitUsage, stderr)
		}
		checkOutput(t, "標準出力", stdout, "")
		for _, want := range []string{
			"build: " + composePath + `:4:5: services.only.ports: "ports" is not supported by ocicompose and is ignored`,
			"build: " + composePath + `:5:5: services.only.restart: "restart" is not supported by ocicompose and is ignored`,
			"build: the compose file has 2 warning(s), which are errors with --strict",
		} {
			if !strings.Contains(stderr, want) {
				t.Errorf("標準エラー出力に %q が含まれていない: %q", want, stderr)
			}
		}
		// --strict では、警告をエラーとして書くので、warning: の接頭辞を付けない。
		for _, notWant := range []string{"build: warning:", "fetching"} {
			if strings.Contains(stderr, notWant) {
				t.Errorf("標準エラー出力に %q が含まれている: %q", notWant, stderr)
			}
		}
		e.checkOutDirEmpty(t)
	})

	// --strict ありでも、警告がなければビルドに成功する。
	t.Run("--strict ありで警告なし", func(t *testing.T) {
		e := newBuildEnv(t)
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
		composePath := writeCompose(t, e.src, "services:\n  only:\n    image: docker-archive:svc.tar\n")
		out := filepath.Join(e.out, "image.tar")
		code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--strict")
		if code != exitOK {
			t.Fatalf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitOK, stderr)
		}
		if strings.Contains(stderr, "warning") {
			t.Errorf("警告のないファイルなのに、標準エラー出力に警告が含まれている: %q", stderr)
		}
	})
}

// bakeCompose は、TestBuildBakeBinds で使う compose ファイルである。
// db は、ディレクトリ（:ro 付き）とファイルの bind と、名前付きボリュームを持つ。plain は volumes を持たない。
const bakeCompose = `services:
  db:
    image: docker-archive:svc.tar
    volumes:
      - ./initdb:/docker-entrypoint-initdb.d:ro
      - ./my.cnf:/etc/my.cnf
      - data:/var/lib/mysql
  plain:
    image: docker-archive:svc.tar
`

// writeBakeInputs は、bakeCompose が参照する入力のイメージと bind のソースを dir の下に書き出す。
// イメージには、焼き込みで隠れる /docker-entrypoint-initdb.d/old.sql と、ファイルを焼き込む先の親の /etc を置く。
func writeBakeInputs(t *testing.T, dir string) {
	t.Helper()
	writeTestImage(t, dir, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}},
		testLayer(t, testDir("etc/"),
			testFile("docker-entrypoint-initdb.d/old.sql", "old")))
	writeTestFile(t, dir, "initdb/01.sql", "create table t (x int);")
	writeTestFile(t, dir, "initdb/02.sql", "insert into t values (1);")
	writeTestFile(t, dir, "my.cnf", "[mysqld]\n")
}

// whiteoutNameWarning は、.wh. で始まる名前の項目を焼き込まない警告の、ソースのパスよりあとの部分である。
const whiteoutNameWarning = ` is not baked; names starting with ".wh." are reserved for whiteouts in image layers, so rename it to bake it`

// layerDigests は、レイヤーのダイジェストを順に返す。
func layerDigests(t *testing.T, layers []v1.Layer) []v1.Hash {
	t.Helper()
	out := make([]v1.Hash, 0, len(layers))
	for _, l := range layers {
		d, err := l.Digest()
		if err != nil {
			t.Fatalf("レイヤーのダイジェストを求められなかった: %v", err)
		}
		out = append(out, d)
	}
	return out
}

// TestBuildBakeBinds は、--bake-binds で焼き込みのレイヤーを作ることと、ビルドのログと、--bake-binds なしの警告を確かめる。
func TestBuildBakeBinds(t *testing.T) {
	t.Run("--bake-binds", func(t *testing.T) {
		e := newBuildEnv(t)
		writeBakeInputs(t, e.src)
		composePath := writeCompose(t, e.src, bakeCompose)
		out := filepath.Join(e.out, "image.tar")
		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--bake-binds")

		for _, want := range []string{
			"build: warning: " + composePath + `:5:9: services.db.volumes[0]: ":ro" is ignored when baking; ` +
				"the baked files are writable in the container and changes are not written back to the host\n",
			"build: warning: " + composePath + `:7:9: services.db.volumes[2]: named volume "data" at "/var/lib/mysql" is not supported by ocicompose and is ignored` + "\n",
			// 項目の数はソースのディレクトリそのものを除いて数え、大きさは通常のファイルの合計である。
			"service db: baked directory " + filepath.Join(e.src, "initdb") + " into /docker-entrypoint-initdb.d (2 entries, 48 bytes)\n",
			"service db: baked file " + filepath.Join(e.src, "my.cnf") + " into /etc/my.cnf (9 bytes)\n",
		} {
			if !strings.Contains(log, want) {
				t.Errorf("ビルドのログに %q がない\n%s", want, log)
			}
		}

		// レイヤーは、db の平坦化したレイヤー、db の焼き込みのレイヤー、plain の平坦化したレイヤー、制御用のレイヤーの順に並ぶ。
		// 焼き込む bind のない plain には、焼き込みのレイヤーがない。
		_, _, layers, _ := loadOutput(t, out)
		if len(layers) != 4 {
			t.Fatalf("レイヤーの数が %d、期待値は 4", len(layers))
		}
		want := []string{
			"svc/db/docker-entrypoint-initdb.d/", "svc/db/docker-entrypoint-initdb.d/.wh..wh..opq",
			"svc/db/docker-entrypoint-initdb.d/01.sql", "svc/db/docker-entrypoint-initdb.d/02.sql", "svc/db/etc/my.cnf",
		}
		if got := entryNames(readLayerEntries(t, layers[1])); !reflect.DeepEqual(got, want) {
			t.Errorf("焼き込みのレイヤーの項目が期待と異なる:\n got: %q\nwant: %q", got, want)
		}
		if got := entryNames(readLayerEntries(t, layers[2])); !slices.Contains(got, "svc/plain/") {
			t.Errorf("3 枚目のレイヤーが plain の平坦化したレイヤーではない: %q", got)
		}
	})

	t.Run("--bake-binds なし", func(t *testing.T) {
		e := newBuildEnv(t)
		writeBakeInputs(t, e.src)
		composePath := writeCompose(t, e.src, bakeCompose)
		out := filepath.Join(e.out, "image.tar")
		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64")
		for _, want := range []string{
			"build: warning: " + composePath + `:5:9: services.db.volumes[0]: bind mount of "./initdb" at "/docker-entrypoint-initdb.d" is ignored; ` +
				"use --bake-binds to copy it into the image at build time\n",
			"build: warning: " + composePath + `:6:9: services.db.volumes[1]: bind mount of "./my.cnf" at "/etc/my.cnf" is ignored; ` +
				"use --bake-binds to copy it into the image at build time\n",
		} {
			if !strings.Contains(log, want) {
				t.Errorf("ビルドのログに %q がない\n%s", want, log)
			}
		}
		if strings.Contains(log, "baked") {
			t.Errorf("--bake-binds なしで焼き込んだ行がある\n%s", log)
		}
		if _, _, layers, _ := loadOutput(t, out); len(layers) != 3 {
			t.Errorf("レイヤーの数が %d、期待値は 3（焼き込みのレイヤーがない）", len(layers))
		}
	})

	// .wh. で始まる名前の項目は、警告して焼き込まない。レイヤーに書くと、下のレイヤーの項目を消す whiteout として解釈されるためである。
	t.Run(".wh. で始まる名前の項目", func(t *testing.T) {
		e := newBuildEnv(t)
		writeBakeInputs(t, e.src)
		writeTestFile(t, e.src, "initdb/.wh.01.sql", "x")
		writeTestFile(t, e.src, "initdb/.wh.dir/in", "x")
		composePath := writeCompose(t, e.src, bakeCompose)
		out := filepath.Join(e.out, "image.tar")
		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--bake-binds")
		src := filepath.Join(e.src, "initdb")
		for _, want := range []string{
			"build: warning: " + composePath + ":5:9: services.db.volumes[0]: .wh.01.sql in bind source " + src + whiteoutNameWarning + "\n",
			"build: warning: " + composePath + ":5:9: services.db.volumes[0]: .wh.dir in bind source " + src + whiteoutNameWarning + "\n",
			// 項目の数と大きさには、焼き込まない項目を数えない。
			"service db: baked directory " + src + " into /docker-entrypoint-initdb.d (2 entries, 48 bytes)\n",
		} {
			if !strings.Contains(log, want) {
				t.Errorf("ビルドのログに %q がない\n%s", want, log)
			}
		}
		// ディレクトリの下の項目については、重ねて警告しない。
		if strings.Contains(log, ".wh.dir/in") {
			t.Errorf(".wh.dir の下の項目についての行がある\n%s", log)
		}
		// 焼き込みのレイヤーにある .wh. で始まる名前は、ターゲットの opaque whiteout だけである。
		_, _, layers, _ := loadOutput(t, out)
		if len(layers) != 4 {
			t.Fatalf("レイヤーの数が %d、期待値は 4", len(layers))
		}
		want := []string{
			"svc/db/docker-entrypoint-initdb.d/", "svc/db/docker-entrypoint-initdb.d/.wh..wh..opq",
			"svc/db/docker-entrypoint-initdb.d/01.sql", "svc/db/docker-entrypoint-initdb.d/02.sql", "svc/db/etc/my.cnf",
		}
		if got := entryNames(readLayerEntries(t, layers[1])); !reflect.DeepEqual(got, want) {
			t.Errorf("焼き込みのレイヤーの項目が期待と異なる:\n got: %q\nwant: %q", got, want)
		}
	})

	// 同じ入力からは同じダイジェストの統合イメージができる。
	// ソースの中身を変えると、焼き込みのレイヤーのダイジェストだけが変わり、平坦化したレイヤーのダイジェストは変わらない。
	t.Run("再現性", func(t *testing.T) {
		e := newBuildEnv(t)
		writeBakeInputs(t, e.src)
		composePath := writeCompose(t, e.src, bakeCompose)
		buildDigests := func(file string) (v1.Hash, []v1.Hash) {
			t.Helper()
			out := filepath.Join(e.out, file)
			e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--bake-binds")
			img, _, layers, _ := loadOutput(t, out)
			d, err := img.Digest()
			if err != nil {
				t.Fatalf("%s のダイジェストを求められなかった: %v", file, err)
			}
			return d, layerDigests(t, layers)
		}
		first, firstLayers := buildDigests("first.tar")
		second, _ := buildDigests("second.tar")
		if first != second {
			t.Errorf("同じ入力からビルドした統合イメージのダイジェストが一致しない: %s と %s", first, second)
		}

		writeTestFile(t, e.src, "initdb/02.sql", "insert into t values (2);")
		_, changedLayers := buildDigests("changed.tar")
		if firstLayers[0] != changedLayers[0] {
			t.Errorf("ソースを変えたら db の平坦化したレイヤーのダイジェストが変わった: %s と %s", firstLayers[0], changedLayers[0])
		}
		if firstLayers[1] == changedLayers[1] {
			t.Errorf("ソースを変えても焼き込みのレイヤーのダイジェストが変わらない: %s", firstLayers[1])
		}
	})
}

// TestBuildBakeBindsErrors は、--bake-binds の失敗の終了コードとメッセージを確かめる。
// 存在しないソースと --strict での警告は compose ファイルの誤りとして終了コード 2 で、イメージを取得する前に止まる。
// イメージとの衝突は、イメージを平坦化したあとに分かるので終了コード 1 である。
func TestBuildBakeBindsErrors(t *testing.T) {
	t.Run("存在しないソース", func(t *testing.T) {
		e := newBuildEnv(t)
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
		composePath := writeCompose(t, e.src, "services:\n  db:\n    image: docker-archive:svc.tar\n    volumes: [./missing:/d]\n")
		code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", filepath.Join(e.out, "image.tar"),
			"--platform", "linux/amd64", "--bake-binds")
		if code != exitUsage {
			t.Errorf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitUsage, stderr)
		}
		checkOutput(t, "標準エラー出力", stderr, composePath+":4:15: services.db.volumes[0]: bind source "+filepath.Join(e.src, "missing")+" does not exist")
		if strings.Contains(stderr, "fetching") {
			t.Errorf("イメージを取得する前に止まっていない: %q", stderr)
		}
	})

	// ソケットを含むソースの警告は、--strict ではエラーになり、イメージを取得する前に止まる。
	t.Run("--strict でソケットを含むソース", func(t *testing.T) {
		e := newBuildEnv(t)
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
		// ソケットのパスは macOS の上限（104 バイト）を超えないように、/tmp の下の短いパスに作る。
		src, err := os.MkdirTemp("/tmp", "ocb")
		if err != nil {
			t.Fatalf("一時ディレクトリを作れなかった: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(src) })
		ln, err := net.Listen("unix", filepath.Join(src, "s.sock"))
		if err != nil {
			t.Fatalf("ソケットを作れなかった: %v", err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		composePath := writeCompose(t, e.src, "services:\n  db:\n    image: docker-archive:svc.tar\n    volumes: ['"+src+":/d']\n")
		code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", filepath.Join(e.out, "image.tar"),
			"--platform", "linux/amd64", "--bake-binds", "--strict")
		if code != exitUsage {
			t.Errorf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitUsage, stderr)
		}
		checkOutput(t, "標準エラー出力", stderr, "build: "+composePath+":4:15: services.db.volumes[0]: s.sock in bind source "+src+
			" is a socket and is not baked; sockets, named pipes and devices cannot be copied into an image")
		checkOutput(t, "標準エラー出力", stderr, "build: the compose file has 1 warning(s), which are errors with --strict")
		if strings.Contains(stderr, "fetching") {
			t.Errorf("イメージを取得する前に止まっていない: %q", stderr)
		}
	})

	// .wh. で始まる名前の項目の警告も、--strict ではエラーになり、イメージを取得する前に止まる。
	t.Run("--strict で .wh. で始まる名前の項目を含むソース", func(t *testing.T) {
		e := newBuildEnv(t)
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}})
		writeTestFile(t, e.src, "d/.wh.foo", "x")
		composePath := writeCompose(t, e.src, "services:\n  db:\n    image: docker-archive:svc.tar\n    volumes: [./d:/d]\n")
		code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", filepath.Join(e.out, "image.tar"),
			"--platform", "linux/amd64", "--bake-binds", "--strict")
		if code != exitUsage {
			t.Errorf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitUsage, stderr)
		}
		checkOutput(t, "標準エラー出力", stderr, "build: "+composePath+":4:15: services.db.volumes[0]: .wh.foo in bind source "+
			filepath.Join(e.src, "d")+whiteoutNameWarning)
		checkOutput(t, "標準エラー出力", stderr, "build: the compose file has 1 warning(s), which are errors with --strict")
		if strings.Contains(stderr, "fetching") {
			t.Errorf("イメージを取得する前に止まっていない: %q", stderr)
		}
	})

	t.Run("イメージとの衝突", func(t *testing.T) {
		e := newBuildEnv(t)
		writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}},
			testLayer(t, testDir("etc/")))
		writeTestFile(t, e.src, "my.cnf", "x")
		composePath := writeCompose(t, e.src, "services:\n  db:\n    image: docker-archive:svc.tar\n    volumes: [./my.cnf:/etc]\n")
		code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", filepath.Join(e.out, "image.tar"),
			"--platform", "linux/amd64", "--bake-binds")
		if code != exitFailure {
			t.Errorf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitFailure, stderr)
		}
		checkOutput(t, "標準エラー出力", stderr, "build: service db: cannot bake file "+filepath.Join(e.src, "my.cnf")+" into /etc: the target is a directory")
		e.checkOutDirEmpty(t)
	})
}
