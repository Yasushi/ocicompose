package main

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	"github.com/Yasushi/ocicompose/internal/image"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// このファイルは、build サブコマンドの runner イメージの検査の結合テストである。
// 入力のイメージの作り方と、run を呼んで結果を調べる方法は build_test.go と同じである。

// testRunnerRef は、テストの compose ファイルに書く runner イメージの参照である。
const testRunnerRef = "docker-archive:runner.tar"

// etcUsers と etcGroups は、テストの runner イメージに置く /etc/passwd と /etc/group の中身である。
const (
	etcUsers  = "root:x:0:0:root:/root:/bin/sh\ntester:x:1000:1000::/home/tester:/bin/sh\n"
	etcGroups = "root:x:0:\nstaff:x:50:\n"
)

// testEntry は、中身のない項目を返す。
func testEntry(typeflag byte, name, linkname string) testItem {
	return testItem{hdr: tar.Header{Typeflag: typeflag, Name: name, Linkname: linkname, Mode: 0o755}}
}

// testDir はディレクトリの項目を返す。
func testDir(name string) testItem { return testEntry(tar.TypeDir, name, "") }

// testSymlink はシンボリックリンクの項目を返す。
func testSymlink(name, target string) testItem { return testEntry(tar.TypeSymlink, name, target) }

// runnerCase は、runner イメージの検査の 1 つのケースの入力である。
type runnerCase struct {
	// noBase が true なら、x-ocicompose.base を書かず、runner イメージも作らない。
	noBase bool
	// user は x-ocicompose.user の値である。空なら書かない。
	user string
	// cfg は runner イメージの設定である。
	cfg v1.Config
	// platform は runner イメージのプラットフォームである。ゼロ値なら linux/amd64 にする。
	platform v1.Platform
	// layers は、土台から順に並べた runner イメージのレイヤーの項目である。
	layers [][]testItem
	// args は build に加える引数である。
	args []string
}

// build は、tc の runner イメージと 1 つのサービスから統合イメージを作り、終了コードと標準エラー出力と書き出し先のパスを返す。
// 失敗した場合は、書き出し先に何も残らないことも確かめる。
func (tc *runnerCase) build(t *testing.T) (code int, stderr, out string) {
	t.Helper()
	e := newBuildEnv(t)
	writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}}, testLayer(t, testFile("bin/svc", "svc")))

	var x strings.Builder
	if !tc.noBase {
		platform := tc.platform
		if platform.OS == "" {
			platform = linuxAmd64
		}
		layers := make([]v1.Layer, 0, len(tc.layers))
		for _, items := range tc.layers {
			layers = append(layers, testLayer(t, items...))
		}
		writeTestImage(t, e.src, "runner.tar", platform, tc.cfg, layers...)
		x.WriteString("  base: " + testRunnerRef + "\n")
	}
	if tc.user != "" {
		x.WriteString("  user: \"" + tc.user + "\"\n")
	}
	body := "services:\n  only:\n    image: docker-archive:svc.tar\n"
	if x.Len() > 0 {
		body = "x-ocicompose:\n" + x.String() + body
	}

	out = filepath.Join(e.out, "image.tar")
	args := append([]string{"-f", writeCompose(t, e.src, body), "-t", "example/it:1", "-o", out, "--platform", "linux/amd64"}, tc.args...)
	code, stdout, stderr := e.runBuildCmd(t, args...)
	checkOutput(t, "標準出力", stdout, "")
	if code != exitOK {
		entries, err := os.ReadDir(e.out)
		if err != nil {
			t.Fatalf("書き出し先のディレクトリを読めなかった: %v", err)
		}
		if len(entries) != 0 {
			t.Errorf("失敗したのに、書き出し先のディレクトリに %d 個の項目が残っている（先頭は %s）", len(entries), entries[0].Name())
		}
	}
	return code, stderr, out
}

// mustFail は、tc のビルドが終了コード wantCode で終わり、標準エラー出力の最後の行が want と一致することを確かめる。
// サービスのイメージを取得する前に止まっていることも確かめる。
func (tc *runnerCase) mustFail(t *testing.T, wantCode int, want string) {
	t.Helper()
	code, stderr, _ := tc.build(t)
	if code != wantCode {
		t.Errorf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, wantCode, stderr)
	}
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if got := lines[len(lines)-1]; got != want {
		t.Errorf("エラーメッセージが期待値と一致しない\n got: %s\nwant: %s", got, want)
	}
	if strings.Contains(stderr, "for service") {
		t.Errorf("runner イメージの誤りで止まる前に、サービスのイメージを取得している: %q", stderr)
	}
}

// mustPass は、tc のビルドに成功することを確かめ、標準エラー出力と書き出し先のパスを返す。
func (tc *runnerCase) mustPass(t *testing.T) (stderr, out string) {
	t.Helper()
	code, stderr, out := tc.build(t)
	if code != exitOK {
		t.Fatalf("終了コードが %d、期待値は %d。標準エラー出力: %s", code, exitOK, stderr)
	}
	return stderr, out
}

// TestBuildRunnerReservedPaths は、runner イメージが /svc、/.ocicompose、/oc のどれかを、
// 空のディレクトリ以外の形で持つ場合に、終了コード 1 で終わることを確かめる。
func TestBuildRunnerReservedPaths(t *testing.T) {
	message := func(paths string) string {
		return `build: runner image "` + testRunnerRef + `" contains ` + paths +
			`, which ocicompose reserves for the service root filesystems and its own files; use a runner image without them`
	}
	const integratedHint = "; the runner image looks like an integrated image built by ocicompose, which cannot be used as a runner image"
	// integrated は、統合イメージと同じく、/svc と /.ocicompose に中身を持ち、/oc がシンボリックリンクのレイヤーである。
	integrated := [][]testItem{{
		testDir("svc/"), testDir("svc/db/"), testFile("svc/db/bin", "x"),
		testDir(".ocicompose/"), testFile(".ocicompose/services.json", "{}"),
		testSymlink("oc", "/.ocicompose/ocicompose"),
	}}

	for _, tc := range []struct {
		name string
		in   runnerCase
		want string
	}{
		{name: "/svc が通常のファイル", in: runnerCase{layers: [][]testItem{{testFile("svc", "x")}}}, want: message("/svc")},
		{name: "/svc がシンボリックリンク", in: runnerCase{layers: [][]testItem{{testSymlink("svc", "srv")}}}, want: message("/svc")},
		{name: "/svc の項目がなく中身だけがある", in: runnerCase{layers: [][]testItem{{testFile("svc/x", "x")}}}, want: message("/svc")},
		{name: "/.ocicompose が中身のあるディレクトリ",
			in:   runnerCase{layers: [][]testItem{{testDir(".ocicompose/"), testFile(".ocicompose/x", "x")}}},
			want: message("/.ocicompose")},
		{name: "/oc が通常のファイル", in: runnerCase{layers: [][]testItem{{testFile("oc", "x")}}}, want: message("/oc")},
		{name: "/oc が中身のあるディレクトリ", in: runnerCase{layers: [][]testItem{{testDir("oc/"), testFile("oc/x", "x")}}}, want: message("/oc")},
		// 見つかったパスは、1 つのエラーにまとめる。
		{name: "/svc と /.ocicompose が中身のあるディレクトリ",
			in:   runnerCase{layers: [][]testItem{{testFile("svc/x", "x"), testFile(".ocicompose/x", "x")}}},
			want: message("/svc and /.ocicompose")},
		{name: "ラベルのない統合イメージ", in: runnerCase{layers: integrated}, want: message("/svc, /.ocicompose and /oc")},
		// ocicompose のラベルがあれば、統合イメージを指定した可能性を伝える。
		{name: "統合イメージ", in: runnerCase{layers: integrated, cfg: v1.Config{Labels: map[string]string{image.LabelVersion: "v1"}}},
			want: message("/svc, /.ocicompose and /oc") + integratedHint},
		// パスの検査はユーザーの検査より先に行うので、ユーザーの誤りは報告しない。
		{name: "ユーザーも解決できない", in: runnerCase{user: "nobody", layers: [][]testItem{{testFile("svc", "x")}}}, want: message("/svc")},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.in.mustFail(t, exitFailure, tc.want) })
	}

	// 下のレイヤーの /svc を、上のレイヤーの whiteout で消していれば受け付ける。
	// ocicompose のラベルが残っていても、ラベルだけではエラーにしない。
	t.Run("whiteout で消した /svc", func(t *testing.T) {
		in := runnerCase{
			cfg:    v1.Config{Labels: map[string]string{image.LabelVersion: "v1"}},
			layers: [][]testItem{{testDir("svc/"), testFile("svc/x", "x")}, {testFile(".wh.svc", "")}},
		}
		in.mustPass(t)
	})

	// 空のディレクトリは受け付ける。
	// 上に重なるレイヤー（サービスの 1 枚と制御用の 1 枚）が、空のディレクトリがない場合と同じになることも確かめる。
	t.Run("空のディレクトリ", func(t *testing.T) {
		upper := func(in runnerCase) (entries []layerEntry) {
			_, out := in.mustPass(t)
			_, _, layers, _ := loadOutput(t, out)
			if len(layers) != 3 {
				t.Fatalf("レイヤーの数が %d、期待値は 3", len(layers))
			}
			for _, l := range layers[1:] {
				entries = append(entries, readLayerEntries(t, l)...)
			}
			return entries
		}
		withDirs := upper(runnerCase{layers: [][]testItem{{testDir("svc/"), testDir(".ocicompose/"), testDir("oc/")}}})
		without := upper(runnerCase{layers: [][]testItem{{testDir("etc/")}}})
		if got, want := entryNames(withDirs), entryNames(without); !slices.Equal(got, want) {
			t.Fatalf("空のディレクトリがある場合の項目が %q、ない場合は %q", got, want)
		}
		for i := range withDirs {
			if !bytes.Equal(withDirs[i].body, without[i].body) {
				t.Errorf("項目 %q の中身が、空のディレクトリがない場合と一致しない", withDirs[i].hdr.Name)
			}
			// /oc の空のディレクトリは、制御用のレイヤーのシンボリックリンクで置き換わる。
			if h := withDirs[i].hdr; h.Name == "oc" && (h.Typeflag != tar.TypeSymlink || h.Linkname != spec.BinPath) {
				t.Errorf("/oc が種類 %c、リンク先 %q、期待値は %s へのシンボリックリンク", h.Typeflag, h.Linkname, spec.BinPath)
			}
		}
	})
}

// TestJoinPaths は、エラーメッセージに並べるパスのつなぎ方を確かめる。
func TestJoinPaths(t *testing.T) {
	for _, tc := range []struct {
		paths []string
		want  string
	}{
		{paths: []string{"/a"}, want: "/a"},
		{paths: []string{"/a", "/b"}, want: "/a and /b"},
		{paths: []string{"/a", "/b", "/c"}, want: "/a, /b and /c"},
	} {
		if got := joinPaths(tc.paths); got != tc.want {
			t.Errorf("joinPaths(%q) が %q、期待値は %q", tc.paths, got, tc.want)
		}
	}
}

// TestBuildRunnerUser は、テストコマンドのユーザーを runner イメージの /etc/passwd と /etc/group で解決できるかの検査を確かめる。
func TestBuildRunnerUser(t *testing.T) {
	etc := [][]testItem{{testFile("etc/passwd", etcUsers), testFile("etc/group", etcGroups)}}

	// 解決できるユーザーは、書かれた値のまま services.json の runner.user に入る。
	for _, tc := range []struct {
		name string
		in   runnerCase
		want string
	}{
		{name: "/etc/passwd にある名前", in: runnerCase{user: "tester", layers: etc}, want: "tester"},
		{name: "/etc/group にある名前の group", in: runnerCase{user: "tester:staff", layers: etc}, want: "tester:staff"},
		// 数値の uid は、/etc/passwd になくても、/etc/passwd 自体がなくても受け付ける。
		{name: "/etc/passwd にない数値", in: runnerCase{user: "4242", layers: etc}, want: "4242"},
		{name: "/etc/passwd がない場合の数値", in: runnerCase{user: "4242:4242"}, want: "4242:4242"},
		{name: "/etc/passwd がシンボリックリンク", in: runnerCase{user: "tester", layers: [][]testItem{
			{testFile("usr/etc/passwd", etcUsers), testSymlink("etc/passwd", "/usr/etc/passwd")},
		}}, want: "tester"},
		// 途中のディレクトリのシンボリックリンクと、相対パスのリンク先もたどる。
		{name: "/etc がシンボリックリンク", in: runnerCase{user: "tester", layers: [][]testItem{
			{testFile("usr/etc/passwd", etcUsers), testSymlink("etc", "usr/etc")},
		}}, want: "tester"},
		{name: "/etc/passwd がハードリンク", in: runnerCase{user: "tester", layers: [][]testItem{
			{testFile("usr/etc/passwd", etcUsers), testEntry(tar.TypeLink, "etc/passwd", "usr/etc/passwd")},
		}}, want: "tester"},
		{name: "runner イメージの USER", in: runnerCase{cfg: v1.Config{User: "tester"}, layers: etc}, want: "tester"},
		// x-ocicompose.user があれば、runner イメージの USER は使わないので検査しない。
		{name: "解決できない USER を上書きする", in: runnerCase{user: "tester", cfg: v1.Config{User: "ghost"}, layers: etc}, want: "tester"},
		{name: "base がない場合の数値", in: runnerCase{noBase: true, user: "1000"}, want: "1000"},
		// ユーザーを指定しなければ、/etc/passwd を読まない。通常のファイルではない /etc/passwd でもエラーにならない。
		{name: "ユーザーの指定がない", in: runnerCase{layers: [][]testItem{{testDir("etc/passwd/")}}}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, out := tc.in.mustPass(t)
			_, _, _, s := loadOutput(t, out)
			if want := (spec.Runner{User: tc.want}); s.Runner != want {
				t.Errorf("Runner が %+v、期待値は %+v", s.Runner, want)
			}
		})
	}

	// x-ocicompose.user で直せる誤りは終了コード 2、runner イメージのファイルを読めない場合は終了コード 1 にする。
	inImage := func(user string) string {
		return `build: x-ocicompose.user "` + user + `" cannot be resolved in runner image "` + testRunnerRef + `": `
	}
	for _, tc := range []struct {
		name string
		in   runnerCase
		code int
		want string
	}{
		{name: "/etc/passwd にない名前", in: runnerCase{user: "ghost", layers: etc}, code: exitUsage,
			want: inImage("ghost") + `user "ghost" not found in /etc/passwd`},
		{name: "/etc/passwd がない場合の名前", in: runnerCase{user: "ghost"}, code: exitUsage,
			want: inImage("ghost") + `user "ghost" not found in /etc/passwd`},
		{name: "/etc/group にない名前の group", in: runnerCase{user: "1000:ghosts", layers: etc}, code: exitUsage,
			want: inImage("1000:ghosts") + `group "ghosts" not found in /etc/group`},
		{name: "範囲を超える数値", in: runnerCase{user: "4294967296", layers: etc}, code: exitUsage,
			want: inImage("4294967296") + `invalid user spec "4294967296": id "4294967296" out of range`},
		// 4294967295 は、カーネルでは無効な id を表すので、起動時の init も拒否する。
		{name: "無効な id を表す数値", in: runnerCase{user: "4294967295", layers: etc}, code: exitUsage,
			want: inImage("4294967295") + `invalid user spec "4294967295": id "4294967295" out of range`},
		{name: "解決できない USER", in: runnerCase{cfg: v1.Config{User: "ghost"}, layers: etc}, code: exitUsage,
			want: `build: USER "ghost" of runner image "` + testRunnerRef + `" cannot be resolved: user "ghost" not found in /etc/passwd; ` +
				`set x-ocicompose.user to a user of the runner image`},
		{name: "base がない場合の名前", in: runnerCase{noBase: true, user: "tester"}, code: exitUsage,
			want: `build: x-ocicompose.user "tester" cannot be resolved because x-ocicompose.base is not set ` +
				`and the runner root filesystem is empty: user "tester" not found in /etc/passwd`},
		{name: "/etc/passwd がディレクトリ", in: runnerCase{user: "tester", layers: [][]testItem{{testDir("etc/passwd/")}}}, code: exitFailure,
			want: `build: read /etc/passwd of runner image "` + testRunnerRef + `": read /etc/passwd: not a regular file`},
		{name: "/etc/group のシンボリックリンクが循環する", in: runnerCase{user: "tester", layers: [][]testItem{
			{testFile("etc/passwd", etcUsers), testSymlink("etc/group", "group")},
		}}, code: exitFailure,
			want: `build: read /etc/group of runner image "` + testRunnerRef + `": too many levels of symbolic links`},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.in.mustFail(t, tc.code, tc.want) })
	}
}

// TestBuildRunnerEntrypoint は、runner イメージの ENTRYPOINT だけを警告し、ビルドを止めないことを確かめる。
func TestBuildRunnerEntrypoint(t *testing.T) {
	const warning = `build: warning: runner image "` + testRunnerRef + `" sets ENTRYPOINT ["/entry.sh","a b"], ` +
		"which the integrated image does not run; the test command runs without it\n"
	entrypoint := v1.Config{Entrypoint: []string{"/entry.sh", "a b"}, Cmd: []string{"bash"}}
	for _, tc := range []struct {
		name string
		in   runnerCase
		want bool
	}{
		{name: "ENTRYPOINT がある", in: runnerCase{cfg: entrypoint}, want: true},
		// --strict の対象は compose ファイルの警告だけなので、警告は出すがエラーにはしない。
		{name: "--strict を付ける", in: runnerCase{cfg: entrypoint, args: []string{"--strict"}}, want: true},
		// 公式イメージの多くが既定の CMD を持つので、CMD だけでは警告しない。
		{name: "CMD だけがある", in: runnerCase{cfg: v1.Config{Cmd: []string{"bash"}}}, want: false},
		{name: "base がない", in: runnerCase{noBase: true}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stderr, _ := tc.in.mustPass(t)
			if tc.want && !strings.Contains(stderr, warning) {
				t.Errorf("標準エラー出力に %q が含まれていない: %q", warning, stderr)
			}
			if !tc.want && strings.Contains(stderr, "warning") {
				t.Errorf("警告を期待していないのに、標準エラー出力に警告がある: %q", stderr)
			}
			// 検査を始める行は、runner イメージがある場合にだけ出す。
			if got := strings.Contains(stderr, "checking runner image "+testRunnerRef+"\n"); got == tc.in.noBase {
				t.Errorf("runner イメージの検査を始める行の有無が %v、期待値は %v: %q", got, !tc.in.noBase, stderr)
			}
		})
	}
}

// TestBuildRunnerPlatform は、runner イメージのアーキテクチャの不一致を、サービスのイメージを取得する前にエラーにすることを確かめる。
func TestBuildRunnerPlatform(t *testing.T) {
	in := runnerCase{platform: linuxArm64}
	in.mustFail(t, exitFailure, `build: fetch image "`+testRunnerRef+`": image platform is linux/arm64, but the target platform is linux/amd64; `+
		"pull the image for the target platform with `docker pull --platform linux/amd64`")
}

// TestWarnEntrypointInvalidUTF8 は、UTF-8 として不正なバイト列を含む ENTRYPOINT も、U+FFFD に置き換えて警告に書くことを確かめる。
// warnEntrypoint は JSON への書き出しのエラーを捨てるので、書き出しが失敗しうる唯一の入力でも、警告が欠けないことを確かめておく。
func TestWarnEntrypointInvalidUTF8(t *testing.T) {
	var log strings.Builder
	warnEntrypoint("example/runner", []string{"/entry\xff.sh"}, &log)
	want := `build: warning: runner image "example/runner" sets ENTRYPOINT ["/entry` + "\uFFFD" + `.sh"], ` +
		"which the integrated image does not run; the test command runs without it\n"
	checkOutput(t, "警告", log.String(), want)
}
