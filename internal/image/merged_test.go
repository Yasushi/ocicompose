package image

import (
	"errors"
	"io/fs"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	"github.com/Yasushi/ocicompose/internal/rootfs"
)

// このファイルは、レイヤーを重ねた結果を読む MergedFS のテストである。
// 入力のイメージは、image_test.go の補助関数でテストの中で組み立てる。

// readMerged は、layers を土台から順に重ねたイメージの MergedFS を返す。
func readMerged(t *testing.T, layers ...v1.Layer) *MergedFS {
	t.Helper()
	m, err := ReadMergedFS(makeImage(t, linuxAmd64, layers...))
	if err != nil {
		t.Fatalf("レイヤーを重ねた結果を読めなかった: %v", err)
	}
	return m
}

// TestMergedFSOccupied は、名前 svc が、空のディレクトリ以外の形で残っているかの判定を確かめる。
func TestMergedFSOccupied(t *testing.T) {
	cases := []struct {
		name string
		// layers は、土台から順に並べたレイヤーの項目である。
		layers [][]item
		want   bool
	}{
		{name: "項目がない", layers: [][]item{{file("etc/passwd", "")}}, want: false},
		{name: "レイヤーがない", layers: nil, want: false},
		{name: "通常のファイル", layers: [][]item{{file("svc", "x")}}, want: true},
		{name: "シンボリックリンク", layers: [][]item{{symlink("svc", "srv")}}, want: true},
		{name: "ハードリンク", layers: [][]item{{file("a", "x"), hardlink("svc", "a")}}, want: true},
		{name: "空のディレクトリ", layers: [][]item{{dir("svc/")}}, want: false},
		{name: "中身のあるディレクトリ", layers: [][]item{{dir("svc/"), file("svc/x", "x")}}, want: true},
		// 中身は、空のディレクトリでも数える。
		{name: "空のディレクトリを持つディレクトリ", layers: [][]item{{dir("svc/"), dir("svc/db/")}}, want: true},
		// svc の項目がなくても、tar の展開で svc が暗黙に作られる。
		{name: "親のディレクトリの項目がない", layers: [][]item{{file("svc/a/b", "x")}}, want: true},
		{name: "名前が前方一致するだけ", layers: [][]item{{file("svcx", "x"), file("svc.d/x", "x")}}, want: false},
		{name: "最上位ではない同じ名前", layers: [][]item{{file("opt/svc", "x")}}, want: false},
		// 下のレイヤーの項目は、上のレイヤーの whiteout で消える。
		{name: "whiteout で消したファイル", layers: [][]item{{file("svc", "x")}, {file(".wh.svc", "")}}, want: false},
		{name: "whiteout で消したディレクトリ", layers: [][]item{{dir("svc/"), file("svc/x", "x")}, {file(".wh.svc", "")}}, want: false},
		{name: "最上位の opaque whiteout で消したディレクトリ", layers: [][]item{{dir("svc/"), file("svc/x", "x")}, {file(".wh..wh..opq", "")}}, want: false},
		// 中身だけを消すと、空のディレクトリが残る。
		{name: "whiteout で中身だけを消したディレクトリ", layers: [][]item{{dir("svc/"), file("svc/x", "x")}, {file("svc/.wh.x", "")}}, want: false},
		// whiteout は、それを含むレイヤーの項目を消さない。
		{name: "whiteout のあとに置き直したファイル", layers: [][]item{{file("svc", "x")}, {file(".wh.svc", ""), file("svc/y", "y")}}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layers := make([]v1.Layer, 0, len(tc.layers))
			for _, items := range tc.layers {
				layers = append(layers, makeLayer(t, items...))
			}
			if got := readMerged(t, layers...).Occupied("svc"); got != tc.want {
				t.Errorf("Occupied(\"svc\") が %v、期待値は %v", got, tc.want)
			}
		})
	}
}

// TestMergedFSReadlink は、シンボリックリンクとそれ以外の項目の区別と、存在しないパスのエラーを確かめる。
func TestMergedFSReadlink(t *testing.T) {
	m := readMerged(t,
		makeLayer(t, symlink("etc/passwd", "old"), file("etc/gone", "x")),
		makeLayer(t, symlink("etc/passwd", "../usr/etc/passwd"), file("etc/group", "x"), dir("home/"), file("etc/.wh.gone", "")))
	cases := []struct {
		name, path, target string
		isLink             bool
	}{
		// 上のレイヤーで置き換えたリンク先を、書かれたまま返す。
		{name: "シンボリックリンク", path: "/etc/passwd", target: "../usr/etc/passwd", isLink: true},
		{name: "通常のファイル", path: "/etc/group"},
		{name: "ディレクトリ", path: "/home"},
		// etc の項目はなく、下の項目だけがある。
		{name: "暗黙のディレクトリ", path: "/etc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target, isLink, err := m.Readlink(tc.path)
			if err != nil {
				t.Fatalf("Readlink(%q) が失敗した: %v", tc.path, err)
			}
			if target != tc.target || isLink != tc.isLink {
				t.Errorf("Readlink(%q) が (%q, %v)、期待値は (%q, %v)", tc.path, target, isLink, tc.target, tc.isLink)
			}
		})
	}
	// 初めからないパスと、whiteout で消えたパスは、どちらも存在しないものとして扱う。
	for _, p := range []string{"/missing", "/etc/gone"} {
		if _, _, err := m.Readlink(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Readlink(%q) のエラーが %v、期待値は fs.ErrNotExist", p, err)
		}
	}
}

// TestMergedFSReadFile は、重ねた結果のファイルの中身と、読めない項目のエラーを確かめる。
func TestMergedFSReadFile(t *testing.T) {
	m := readMerged(t,
		makeLayer(t,
			file("etc/passwd", "lower"),
			file("shared", "shared"), hardlink("link", "shared"),
			file("removed", "kept by link"), hardlink("survivor", "removed"),
			file("gone", "x")),
		makeLayer(t,
			file("etc/passwd", "upper"),
			file(".wh.removed", ""), file(".wh.gone", ""),
			dir("home/"), symlink("sym", "shared")))

	for _, tc := range []struct{ name, path, want string }{
		{name: "上のレイヤーで置き換えたファイル", path: "/etc/passwd", want: "upper"},
		{name: "下のレイヤーだけにあるファイル", path: "/shared", want: "shared"},
		{name: "ハードリンク", path: "/link", want: "shared"},
		// 元の名前が消えても、ハードリンクが共有する中身は残る。
		{name: "元の名前が消えたハードリンク", path: "/survivor", want: "kept by link"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := m.ReadFile(tc.path)
			if err != nil {
				t.Fatalf("ReadFile(%q) が失敗した: %v", tc.path, err)
			}
			if string(b) != tc.want {
				t.Errorf("ReadFile(%q) が %q、期待値は %q", tc.path, b, tc.want)
			}
		})
	}
	for _, p := range []string{"/missing", "/gone", "/removed"} {
		if _, err := m.ReadFile(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ReadFile(%q) のエラーが %v、期待値は fs.ErrNotExist", p, err)
		}
	}
	// ディレクトリ、暗黙のディレクトリ、シンボリックリンクは読まない。シンボリックリンクをたどるのは呼び出し側である。
	for _, p := range []string{"/home", "/etc", "/sym"} {
		_, err := m.ReadFile(p)
		if want := "read " + p + ": not a regular file"; err == nil || err.Error() != want {
			t.Errorf("ReadFile(%q) のエラーが %v、期待値は %q", p, err, want)
		}
	}
}

// TestMergedFSSymlinkAncestor は、祖先にシンボリックリンクがある項目を、祖先のシンボリックリンクを解決した名前の項目として扱うことを確かめる。
// Docker はレイヤーの展開で祖先のシンボリックリンクをたどり、リンク先に書く。
// 名前のまま扱うと、/etc/passwd をシンボリックリンクを解決して読んだときに、下のレイヤーの古い中身が見える。
func TestMergedFSSymlinkAncestor(t *testing.T) {
	cases := []struct {
		name string
		// layers は、土台から順に並べたレイヤーの項目である。
		layers [][]item
		// path は、シンボリックリンクを解決して読むパスである。
		path string
		// want は読める中身である。missing なら、存在しないことを期待する。
		want    string
		missing bool
	}{
		{
			// 上のレイヤーの etc/passwd は、下のレイヤーの etc -> usr/etc をたどって usr/etc/passwd を置き換える。
			name:   "下のレイヤーのシンボリックリンクをたどって置き換える",
			layers: [][]item{{symlink("etc", "usr/etc"), file("usr/etc/passwd", "old")}, {file("etc/passwd", "new")}},
			path:   "/etc/passwd",
			want:   "new",
		},
		{
			// 絶対パスのリンク先も、イメージの / を起点にたどる。
			name:   "絶対パスのリンク先",
			layers: [][]item{{symlink("etc", "/usr/etc"), file("usr/etc/passwd", "old")}, {file("etc/passwd", "new")}},
			path:   "/usr/etc/passwd",
			want:   "new",
		},
		{
			// リンク先がまだない場合も、展開と同じくリンク先に書く。
			name:   "リンク先のディレクトリがない",
			layers: [][]item{{symlink("etc", "usr/etc")}, {file("etc/passwd", "new")}},
			path:   "/usr/etc/passwd",
			want:   "new",
		},
		{
			// 同じレイヤーの中でも、シンボリックリンクのあとに書いた項目はリンク先に書く。
			// リンク先のあとに書いた項目なら、そちらが残る。
			name:   "同じレイヤーの中では後ろの項目が残る",
			layers: [][]item{{symlink("etc", "usr/etc"), file("etc/passwd", "first"), file("usr/etc/passwd", "second")}},
			path:   "/etc/passwd",
			want:   "second",
		},
		{
			// 下のレイヤーのリンク先は、上のレイヤーのシンボリックリンクの下の項目で置き換わる。
			// その後ろの上のレイヤーの項目も、さらに上のレイヤーの項目で置き換わる。
			name: "3 つのレイヤー",
			layers: [][]item{
				{symlink("etc", "usr/etc"), file("usr/etc/passwd", "1")},
				{file("etc/passwd", "2")},
				{file("usr/etc/passwd", "3")},
			},
			path: "/etc/passwd",
			want: "3",
		},
		{
			// 同じレイヤーで、ディレクトリの下の項目のあとに同じ名前のシンボリックリンクを書くと、展開でディレクトリごと項目が消える。
			name:    "あとから祖先をシンボリックリンクに置き換える",
			layers:  [][]item{{file("etc/passwd", "gone"), symlink("etc", "usr/etc")}},
			path:    "/etc/passwd",
			missing: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layers := make([]v1.Layer, 0, len(tc.layers))
			for _, items := range tc.layers {
				layers = append(layers, makeLayer(t, items...))
			}
			m := readMerged(t, layers...)
			resolved, err := rootfs.ResolveFunc(tc.path, m.Readlink, false)
			var b []byte
			if err == nil {
				b, err = m.ReadFile(resolved)
			}
			if tc.missing {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s を読んだ結果が (%q, %v)、期待値は fs.ErrNotExist", tc.path, b, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("%s を読めなかった: %v", tc.path, err)
			}
			if string(b) != tc.want {
				t.Errorf("%s の中身が %q、期待値は %q", tc.path, b, tc.want)
			}
		})
	}
}

// TestReadMergedFSBrokenLayer は、壊れたレイヤーをエラーにし、どのレイヤーかを示すことを確かめる。
func TestReadMergedFSBrokenLayer(t *testing.T) {
	img := makeImage(t, linuxAmd64, makeLayer(t, file("a", "x")), makeLayer(t, file("../outside", "x")))
	_, err := ReadMergedFS(img)
	want := `read layer 1: entry name "../outside" points outside the layer root`
	if err == nil || err.Error() != want {
		t.Errorf("エラーが %v、期待値は %q", err, want)
	}
}
