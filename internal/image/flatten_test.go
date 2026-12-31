package image

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/layout"
)

// flatten は img を接頭辞 svc/db で平坦化し、出力のレイヤーの項目を返す。失敗すればテストを止める。
func flatten(t *testing.T, img v1.Image) []got {
	t.Helper()
	layer, err := Flatten(img, "svc/db", t.TempDir())
	if err != nil {
		t.Fatalf("平坦化に失敗した: %v", err)
	}
	return readLayer(t, layer)
}

// assertNames は、出力の項目の名前の並びが want と一致することを確かめる。
func assertNames(t *testing.T, items []got, want []string) {
	t.Helper()
	if g := names(items); !reflect.DeepEqual(g, want) {
		t.Errorf("出力の項目の並びが期待と異なる:\n got: %q\nwant: %q", g, want)
	}
}

// TestFlattenWhiteoutRemovesFileAndDirectory は、.wh.<名前> が下のレイヤーのファイルと、
// ディレクトリとその下のすべての項目を消すことを確かめる。
func TestFlattenWhiteoutRemovesFileAndDirectory(t *testing.T) {
	lower := makeLayer(t,
		file("f", "lower"),
		dir("d/"),
		file("d/x", "x"),
		dir("d/sub/"),
		file("d/sub/y", "y"),
		file("other", "other"),
	)
	upper := makeLayer(t,
		file(".wh.f", ""),
		file(".wh.d", ""),
	)
	items := flatten(t, makeImage(t, linuxAmd64, lower, upper))

	// f、d、d の下の項目は消え、whiteout の項目そのものも出力に現れない。
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/other"})
}

// TestFlattenOpaqueWhiteout は、.wh..wh..opq が下のレイヤーにある同じディレクトリの下の項目だけを消し、
// 同じレイヤーの項目とディレクトリそのものを残すことを確かめる。
func TestFlattenOpaqueWhiteout(t *testing.T) {
	lowerDir := dir("d/")
	lowerDir.hdr.Mode = 0o700
	lower := makeLayer(t,
		lowerDir,
		file("d/a", "a"),
		dir("d/sub/"),
		file("d/sub/b", "b"),
		file("keep", "keep"),
	)
	upper := makeLayer(t,
		file("d/.wh..wh..opq", ""),
		file("d/c", "c"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, lower, upper))

	// 下のレイヤーの d/a、d/sub/、d/sub/b は消える。
	// d/ そのものは opaque whiteout の対象ではないので、下のレイヤーの属性（0700）のまま残る。
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/d/", "svc/db/keep", "svc/db/d/c"})
	if m := byName(items)["svc/db/d/"].hdr.Mode; m != 0o700 {
		t.Errorf("d/ のパーミッションが下のレイヤーのものと異なる: got %o, want 700", m)
	}
}

// TestFlattenWhiteoutEntriesAreNotOutput は、whiteout の項目が、消す対象の有無にかかわらず出力に現れないことを確かめる。
func TestFlattenWhiteoutEntriesAreNotOutput(t *testing.T) {
	// 土台のレイヤーの whiteout には、適用する下のレイヤーがない。
	base := makeLayer(t,
		file(".wh.nothing", ""),
		file(".wh..wh..opq", ""),
		file("a", "a"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, base))
	for _, n := range names(items) {
		if strings.Contains(n, ".wh.") {
			t.Errorf("whiteout の項目 %q が出力に含まれている", n)
		}
	}
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/a"})
}

// TestFlattenUpperLayerWins は、同じ名前の項目が複数のレイヤーにある場合に上のレイヤーの項目が残ること、
// 上のレイヤーのディレクトリではない項目が、下のレイヤーの同じ名前のディレクトリとその下の項目を隠すことを確かめる。
func TestFlattenUpperLayerWins(t *testing.T) {
	lower := makeLayer(t,
		file("conf", "lower"),
		dir("p/"),
		file("p/q", "q"),
	)
	upper := makeLayer(t,
		file("conf", "upper"),
		file("p", "now a file"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, lower, upper))

	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/conf", "svc/db/p"})
	m := byName(items)
	if b := m["svc/db/conf"].body; b != "upper" {
		t.Errorf("conf の中身が上のレイヤーのものではない: got %q", b)
	}
	if b := m["svc/db/p"].body; b != "now a file" {
		t.Errorf("p の中身が上のレイヤーのものではない: got %q", b)
	}
}

// TestFlattenDuplicateInSameLayer は、同じレイヤーに同じ名前の項目が複数ある場合に、
// tar の展開と同じく後の項目だけが残ることを確かめる。
func TestFlattenDuplicateInSameLayer(t *testing.T) {
	layer := makeLayer(t,
		file("a", "first"),
		file("b", "b"),
		file("a", "second"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, layer))

	// 出力の位置は、残った（後の）項目の位置になる。
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/b", "svc/db/a"})
	if b := byName(items)["svc/db/a"].body; b != "second" {
		t.Errorf("a の中身が後の項目のものではない: got %q", b)
	}
}

// TestFlattenPrefix は、接頭辞の各階層のディレクトリが先頭に決まった属性で置かれること、
// すべての項目の名前とハードリンクのリンク先に接頭辞が付くこと、
// 先頭の "/" と "./" を除いて名前を正規化することを確かめる。
func TestFlattenPrefix(t *testing.T) {
	layer := makeLayer(t,
		dir("./"),
		dir("./etc/"),
		file("/etc/abs", "abs"),
		file("./etc/dot", "dot"),
		file("etc//double/../plain", "plain"),
		hardlink("etc/link", "/etc/abs"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, layer))

	// レイヤーの最上位のディレクトリ（"./"）は出力しない。
	assertNames(t, items, []string{
		"svc/", "svc/db/",
		"svc/db/etc/", "svc/db/etc/abs", "svc/db/etc/dot", "svc/db/etc/plain",
		"svc/db/etc/link",
	})

	// 接頭辞の各階層のディレクトリは、パーミッション 0755、所有者 0:0、更新時刻 Unix 時刻 0 である。
	for _, it := range items[:2] {
		h := it.hdr
		if h.Typeflag != tar.TypeDir || h.Mode != 0o755 || h.Uid != 0 || h.Gid != 0 || !h.ModTime.Equal(time.Unix(0, 0)) {
			t.Errorf("接頭辞のディレクトリ %q の属性が期待と異なる: type=%c mode=%o uid=%d gid=%d mtime=%v",
				h.Name, h.Typeflag, h.Mode, h.Uid, h.Gid, h.ModTime)
		}
	}

	// ハードリンクのリンク先は、レイヤーの最上位からのパスなので接頭辞が付く。
	if l := byName(items)["svc/db/etc/link"].hdr.Linkname; l != "svc/db/etc/abs" {
		t.Errorf("ハードリンクのリンク先に接頭辞が付いていない: got %q", l)
	}
}

// TestFlattenSymlinkTargetUnchanged は、シンボリックリンクのリンク先が変わらないことを確かめる。
// rootfs の外に出る相対パスのリンクも、chroot したサービスの中では rootfs の中に解決されるので残る。
func TestFlattenSymlinkTargetUnchanged(t *testing.T) {
	layer := makeLayer(t,
		dir("usr/"),
		dir("usr/lib/"),
		symlink("usr/lib/abs", "/etc/passwd"),
		symlink("usr/lib/rel", "../share"),
		symlink("usr/lib/escape", "../../../../etc/hosts"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, layer))

	want := map[string]string{
		"svc/db/usr/lib/abs":    "/etc/passwd",
		"svc/db/usr/lib/rel":    "../share",
		"svc/db/usr/lib/escape": "../../../../etc/hosts",
	}
	m := byName(items)
	for n, target := range want {
		it, ok := m[n]
		if !ok {
			t.Errorf("シンボリックリンク %q が出力にない", n)
			continue
		}
		if it.hdr.Typeflag != tar.TypeSymlink || it.hdr.Linkname != target {
			t.Errorf("シンボリックリンク %q が変わった: type=%c linkname=%q, want linkname=%q", n, it.hdr.Typeflag, it.hdr.Linkname, target)
		}
	}
}

// TestFlattenHardlinksAfterTargets は、上のレイヤーのハードリンクが下のレイヤーのファイルを指す場合に、
// ハードリンクの項目がリンク先より後ろ（ハードリンク以外のすべての項目のあと）に出ることを確かめる。
// mutate.Extract は上のレイヤーから順に書き出すので、この場合にリンク先より前にハードリンクを出す。
func TestFlattenHardlinksAfterTargets(t *testing.T) {
	lower := makeLayer(t,
		file("bin/a", "binary"),
	)
	upper := makeLayer(t,
		hardlink("bin/b", "bin/a"),
		file("etc/x", "x"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, lower, upper))

	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/bin/a", "svc/db/etc/x", "svc/db/bin/b"})
	link := byName(items)["svc/db/bin/b"].hdr
	if link.Typeflag != tar.TypeLink || link.Linkname != "svc/db/bin/a" {
		t.Errorf("ハードリンクが期待と異なる: type=%c linkname=%q", link.Typeflag, link.Linkname)
	}
}

// TestFlattenHardlinkTargetRemovedLater は、ハードリンクのリンク先の名前が上のレイヤーの whiteout で消されても、
// ハードリンクがリンク先の中身を持つ通常のファイルとして残ることを確かめる。
// docker のレイヤーの適用では、ハードリンクはリンク先の中身を共有するので、リンク先の名前が消されても中身は残る。
func TestFlattenHardlinkTargetRemovedLater(t *testing.T) {
	lower := makeLayer(t,
		file("usr/bin/perl", "perl"),
		hardlink("usr/bin/perl5.36", "usr/bin/perl"),
	)
	upper := makeLayer(t,
		file("usr/bin/.wh.perl", ""),
	)
	items := flatten(t, makeImage(t, linuxAmd64, lower, upper))

	// perl5.36 は、リンク先だった perl の位置に、perl の中身と属性で書かれる。
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/usr/bin/perl5.36"})
	it := byName(items)["svc/db/usr/bin/perl5.36"]
	if it.hdr.Typeflag != tar.TypeReg || it.body != "perl" {
		t.Errorf("perl5.36 が perl の中身を持つ通常のファイルではない: type=%c body=%q", it.hdr.Typeflag, it.body)
	}
}

// TestFlattenHardlinkTargetReplacedLater は、ハードリンクのリンク先の名前が上のレイヤーで別の中身に上書きされても、
// ハードリンクが上書きの前の中身を持つことを確かめる。
// 同じ中身を共有するハードリンクが複数あれば、最初の 1 つだけを通常のファイルとして書き、残りはそのファイルへのハードリンクにする。
func TestFlattenHardlinkTargetReplacedLater(t *testing.T) {
	lower := makeLayer(t,
		file("a", "old"),
		hardlink("b", "a"),
		hardlink("c", "a"),
	)
	upper := makeLayer(t,
		file("a", "new"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, lower, upper))

	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/b", "svc/db/a", "svc/db/c"})
	m := byName(items)
	if it := m["svc/db/a"]; it.body != "new" {
		t.Errorf("a の中身が上のレイヤーのものではない: it %q", it.body)
	}
	if it := m["svc/db/b"]; it.hdr.Typeflag != tar.TypeReg || it.body != "old" {
		t.Errorf("b が上書きの前の中身を持つ通常のファイルではない: type=%c body=%q", it.hdr.Typeflag, it.body)
	}
	if it := m["svc/db/c"].hdr; it.Typeflag != tar.TypeLink || it.Linkname != "svc/db/b" {
		t.Errorf("c が b へのハードリンクではない: type=%c linkname=%q", it.Typeflag, it.Linkname)
	}
}

// TestFlattenHardlinkTargetReplacedInSameLayer は、同じレイヤーの中でハードリンクのあとにリンク先の名前が上書きされた場合に、
// ハードリンクが上書きの前の中身を持つことを確かめる。
func TestFlattenHardlinkTargetReplacedInSameLayer(t *testing.T) {
	layer := makeLayer(t,
		file("a", "first"),
		hardlink("b", "a"),
		file("a", "second"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, layer))

	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/b", "svc/db/a"})
	m := byName(items)
	if it := m["svc/db/a"]; it.body != "second" {
		t.Errorf("a の中身が後の項目のものではない: it %q", it.body)
	}
	if it := m["svc/db/b"]; it.hdr.Typeflag != tar.TypeReg || it.body != "first" {
		t.Errorf("b が上書きの前の中身を持つ通常のファイルではない: type=%c body=%q", it.hdr.Typeflag, it.body)
	}
}

// TestFlattenHardlinkChain は、ハードリンクを指すハードリンクを、通常のファイルまでたどって解決することを確かめる。
func TestFlattenHardlinkChain(t *testing.T) {
	lower := makeLayer(t,
		file("a", "a"),
		hardlink("b", "a"),
	)
	upper := makeLayer(t,
		hardlink("c", "b"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, lower, upper))

	// b も c も、中身を共有する通常のファイル a へのハードリンクになる。
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/a", "svc/db/b", "svc/db/c"})
	m := byName(items)
	for _, n := range []string{"svc/db/b", "svc/db/c"} {
		if it := m[n].hdr; it.Typeflag != tar.TypeLink || it.Linkname != "svc/db/a" {
			t.Errorf("%s が a へのハードリンクではない: type=%c linkname=%q", n, it.Typeflag, it.Linkname)
		}
	}
}

// TestFlattenReplacedDirectoryHidesLowerEntries は、ディレクトリをファイルで置き換え、さらに上のレイヤーで
// ディレクトリに戻した場合に、最初のディレクトリの下の項目が残らないことを確かめる。
// 途中のレイヤーのファイルは最終的なファイルシステムに残らないが、tar の展開ではそのファイルが下のディレクトリを消している。
func TestFlattenReplacedDirectoryHidesLowerEntries(t *testing.T) {
	items := flatten(t, makeImage(t, linuxAmd64,
		makeLayer(t, dir("d/"), file("d/x", "x")),
		makeLayer(t, file("d", "file")),
		makeLayer(t, dir("d/")),
	))
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/d/"})
}

// TestFlattenReplacedDirectoryInSameLayer は、1 つのレイヤーの中でディレクトリをファイルで置き換え、
// 同じレイヤーの後ろで同じ名前のディレクトリに戻した場合に、下のレイヤーのディレクトリの下の項目が残らないことを確かめる。
// tar の展開では、ファイルの項目が下のレイヤーのディレクトリを中身ごと消し、そのあとのディレクトリの項目は空のディレクトリを作る。
func TestFlattenReplacedDirectoryInSameLayer(t *testing.T) {
	items := flatten(t, makeImage(t, linuxAmd64,
		makeLayer(t, dir("d/"), file("d/x", "x")),
		makeLayer(t, file("d", "file"), dir("d/")),
	))
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/d/"})
}

// TestFlattenHardlinkThroughSymlinkAncestor は、ハードリンクのリンク先の祖先にシンボリックリンクがある場合に、
// ハードリンクを作る時点のファイルシステムでそのシンボリックリンクを解決してリンク先を決めることを確かめる。
// docker のレイヤーの適用はリンク先のパスで link(2) を呼ぶので、カーネルが祖先のシンボリックリンクをたどる。
func TestFlattenHardlinkThroughSymlinkAncestor(t *testing.T) {
	cases := []struct {
		name string
		// layers は土台から順に重ねるレイヤーの項目である。
		layers [][]item
		// wantTarget は、x が指すべきハードリンクのリンク先（接頭辞を含む）である。
		wantTarget string
	}{
		{
			// 同じレイヤーでハードリンクより前にあるシンボリックリンクが、下のレイヤーのディレクトリ lib を置き換える。
			// lib/foo の古い中身ではなく、シンボリックリンクの先の other/foo を指す。
			name: "同じレイヤーの前にあるシンボリックリンク",
			layers: [][]item{
				{file("lib/foo", "old"), file("other/foo", "new")},
				{symlink("lib", "other"), hardlink("x", "lib/foo")},
			},
			wantTarget: "svc/db/other/foo",
		},
		{
			// 下のレイヤーのシンボリックリンクも、同じようにたどる。
			name: "下のレイヤーのシンボリックリンク",
			layers: [][]item{
				{symlink("lib", "other"), file("other/foo", "new")},
				{hardlink("x", "lib/foo")},
			},
			wantTarget: "svc/db/other/foo",
		},
		{
			// 絶対パスのリンク先は、イメージの / を起点にたどる。
			name: "絶対パスのリンク先",
			layers: [][]item{
				{dir("usr/"), dir("usr/lib/"), file("usr/lib/foo", "new"), symlink("lib", "/usr/lib")},
				{hardlink("x", "lib/foo")},
			},
			wantTarget: "svc/db/usr/lib/foo",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layers := make([]v1.Layer, 0, len(tc.layers))
			for _, items := range tc.layers {
				layers = append(layers, makeLayer(t, items...))
			}
			m := byName(flatten(t, makeImage(t, linuxAmd64, layers...)))
			if it := m["svc/db/x"].hdr; it == nil || it.Typeflag != tar.TypeLink || it.Linkname != tc.wantTarget {
				t.Fatalf("x が %s へのハードリンクではない: %+v", tc.wantTarget, it)
			}
			if body := m[tc.wantTarget].body; body != "new" {
				t.Errorf("リンク先 %s の中身が %q、期待値は %q", tc.wantTarget, body, "new")
			}
		})
	}
}

// TestFlattenErrors は、展開できないレイヤーと不正な接頭辞をエラーにすることを確かめる。
func TestFlattenErrors(t *testing.T) {
	cases := []struct {
		// name はテストケースの説明である。
		name string
		// layers は土台から順に重ねるレイヤーの項目である。
		layers [][]item
		// prefix は Flatten に渡す接頭辞である。
		prefix string
		// want はエラーメッセージに含まれるべき文字列である。
		want string
	}{
		{
			name:   "リンク先がないハードリンク",
			layers: [][]item{{hardlink("b", "missing")}},
			prefix: "svc/db",
			want:   "does not exist",
		},
		{
			// docker のレイヤーの適用は、同じレイヤーの前にある whiteout を先に適用するので、ハードリンクを作れない。
			name: "同じレイヤーの前にある whiteout で消えたファイルを指すハードリンク",
			layers: [][]item{
				{file("a", "a")},
				{file(".wh.a", ""), hardlink("b", "a")},
			},
			prefix: "svc/db",
			want:   "does not exist",
		},
		{
			// 祖先がディレクトリではなく通常のファイルなら、link(2) は失敗する。
			name:   "祖先が通常のファイルのリンク先を指すハードリンク",
			layers: [][]item{{file("f", "f"), hardlink("b", "f/foo")}},
			prefix: "svc/db",
			want:   "does not exist",
		},
		{
			name:   "ディレクトリを指すハードリンク",
			layers: [][]item{{dir("d/"), hardlink("b", "d")}},
			prefix: "svc/db",
			want:   "not a regular file",
		},
		{
			name:   "シンボリックリンクを指すハードリンク",
			layers: [][]item{{symlink("s", "/x"), hardlink("b", "s")}},
			prefix: "svc/db",
			want:   "not a regular file",
		},
		{
			name:   ".. で始まる名前の項目",
			layers: [][]item{{file("../evil", "x")}},
			prefix: "svc/db",
			want:   "outside the layer root",
		},
		{
			name:   "正規化すると .. で始まる名前の項目",
			layers: [][]item{{file("a/../../evil", "x")}},
			prefix: "svc/db",
			want:   "outside the layer root",
		},
		{
			name:   ".. で始まるリンク先のハードリンク",
			layers: [][]item{{hardlink("b", "../evil")}},
			prefix: "svc/db",
			want:   "outside the layer root",
		},
		{
			name: "対象が . の whiteout",
			layers: [][]item{
				{file("a/x", "x")},
				{file("a/.wh..", "")},
			},
			prefix: "svc/db",
			want:   "invalid whiteout",
		},
		{
			name: "対象が .. の whiteout",
			layers: [][]item{
				{file("a/x", "x"), file("b", "b")},
				{file("a/.wh...", "")},
			},
			prefix: "svc/db",
			want:   "invalid whiteout",
		},
		{
			// docker のレイヤーの適用はシンボリックリンクをたどって lib/x.so を usr/lib/x.so に書くが、
			// Flatten はシンボリックリンクを解決しないので、この入力をエラーにする。
			name: "祖先がシンボリックリンクの項目",
			layers: [][]item{
				{dir("usr/"), dir("usr/lib/"), symlink("lib", "usr/lib")},
				{file("lib/x.so", "so")},
			},
			prefix: "svc/db",
			want:   "is not a directory",
		},
		{
			name: "祖先がディレクトリではない項目",
			layers: [][]item{
				{file("p", "file")},
				{file("p/q", "q")},
			},
			prefix: "svc/db",
			want:   "is not a directory",
		},
		// 接頭辞の検査は BakeLayer と共有しているので、メッセージの先頭の flatten: は Flatten が添える。
		{
			name:   "接頭辞が空",
			layers: [][]item{{file("a", "a")}},
			prefix: "",
			want:   "flatten: empty prefix",
		},
		{
			name:   "接頭辞が絶対パス",
			layers: [][]item{{file("a", "a")}},
			prefix: "/svc/db",
			want:   `flatten: prefix "/svc/db" is absolute`,
		},
		{
			name:   "接頭辞が path.Clean で変わる",
			layers: [][]item{{file("a", "a")}},
			prefix: "svc//db/",
			want:   `flatten: prefix "svc//db/" is not clean`,
		},
		{
			name:   "接頭辞が上の階層を指す",
			layers: [][]item{{file("a", "a")}},
			prefix: "../svc",
			want:   `flatten: prefix "../svc" points outside the layer root`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			layers := make([]v1.Layer, 0, len(tc.layers))
			for _, items := range tc.layers {
				layers = append(layers, makeLayer(t, items...))
			}
			workDir := t.TempDir()
			_, err := Flatten(makeImage(t, linuxAmd64, layers...), tc.prefix, workDir)
			if err == nil {
				t.Fatalf("エラーにならなかった。%q を含むエラーを期待した", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("エラーメッセージに %q が含まれない: %v", tc.want, err)
			}
			// 失敗したときは、作りかけた tar ファイルを作業ディレクトリに残さない。
			if ents, err := os.ReadDir(workDir); err != nil {
				t.Fatalf("作業ディレクトリを読めなかった: %v", err)
			} else if len(ents) != 0 {
				t.Errorf("失敗した平坦化のファイルが作業ディレクトリに残っている: %v", ents)
			}
		})
	}
}

// TestFlattenPreservesAttributes は、PAX のレコード（拡張属性）、パーミッション、所有者、更新時刻が
// 入力のまま残り、出力の tar が PAX 形式であることを確かめる。
func TestFlattenPreservesAttributes(t *testing.T) {
	// ファイルケーパビリティの拡張属性は NUL を含むバイナリの値である。
	capability := "\x01\x00\x00\x02\x00\x04\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"
	mtime := time.Unix(1700000000, 123456789)
	src := item{
		hdr: tar.Header{
			Typeflag: tar.TypeReg,
			Name:     "usr/bin/ping",
			Mode:     0o4755,
			Uid:      999,
			Gid:      998,
			Uname:    "mysql",
			Gname:    "mysqlgrp",
			ModTime:  mtime,
			PAXRecords: map[string]string{
				"SCHILY.xattr.security.capability": capability,
				"SCHILY.xattr.user.note":           "kept",
			},
			Format: tar.FormatPAX,
		},
		body: "ping",
	}
	items := flatten(t, makeImage(t, linuxAmd64, makeLayer(t, src)))

	it, ok := byName(items)["svc/db/usr/bin/ping"]
	if !ok {
		t.Fatalf("usr/bin/ping が出力にない: %q", names(items))
	}
	h := it.hdr
	if h.Mode != 0o4755 || h.Uid != 999 || h.Gid != 998 || h.Uname != "mysql" || h.Gname != "mysqlgrp" {
		t.Errorf("パーミッションまたは所有者が変わった: mode=%o uid=%d gid=%d uname=%q gname=%q", h.Mode, h.Uid, h.Gid, h.Uname, h.Gname)
	}
	// PAX 形式ではナノ秒までの更新時刻が残る。
	if !h.ModTime.Equal(mtime) {
		t.Errorf("更新時刻が変わった: got %v, want %v", h.ModTime, mtime)
	}
	for k, v := range src.hdr.PAXRecords {
		if h.PAXRecords[k] != v {
			t.Errorf("PAX のレコード %s が変わった: got %q, want %q", k, h.PAXRecords[k], v)
		}
	}
	// 入力の名前を収めた PAX の path レコードは、出力に残らない。
	if p, ok := h.PAXRecords["path"]; ok && p != h.Name {
		t.Errorf("PAX の path レコードに入力の名前が残っている: %q", p)
	}
	if h.Format != tar.FormatPAX {
		t.Errorf("出力の tar が PAX 形式ではない: %v", h.Format)
	}
	if it.body != "ping" {
		t.Errorf("中身が変わった: got %q", it.body)
	}
}

// TestFlattenSkipsAufsMetadata は、最上位の AUFS のメタデータ（.wh..wh. で始まる名前）とその下の項目を出力しないことを確かめる。
// docker のレイヤーの適用も、これらの項目を読み飛ばす。
func TestFlattenSkipsAufsMetadata(t *testing.T) {
	layer := makeLayer(t,
		dir(".wh..wh.plnk/"),
		file(".wh..wh.plnk/123.456", "aufs"),
		file(".wh..wh.aufs", ""),
		file("a", "a"),
	)
	items := flatten(t, makeImage(t, linuxAmd64, layer))
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/a"})
}

// TestFlattenDetectsCorruptGzip は、gzip の CRC が壊れたレイヤーを平坦化するとエラーになることを確かめる。
// gzip の CRC は、tar の終端の後ろにあるトレーラーに入っている。
// tar の終端で読むのをやめると、CRC も、go-containerregistry がレジストリのレイヤーに対して行うダイジェストの確認も行われない。
//
// 入力には OCI layout に書き出したイメージを使う。
// OCI layout のイメージは、レイヤーを読み出すまで blob を読まないので、blob を壊しても平坦化の前にはエラーにならない。
func TestFlattenDetectsCorruptGzip(t *testing.T) {
	src := makeImage(t, linuxAmd64, makeLayer(t, file("a", "a")))
	dir := t.TempDir()
	lp, err := layout.Write(dir, empty.Index)
	if err != nil {
		t.Fatalf("OCI layout を作れなかった: %v", err)
	}
	if err = lp.AppendImage(src); err != nil {
		t.Fatalf("OCI layout にイメージを書き出せなかった: %v", err)
	}
	layers, err := src.Layers()
	if err != nil {
		t.Fatalf("テスト用イメージのレイヤーを得られなかった: %v", err)
	}
	digest, err := layers[0].Digest()
	if err != nil {
		t.Fatalf("テスト用レイヤーのダイジェストを求められなかった: %v", err)
	}

	// gzip のトレーラーは、末尾の 8 バイト（CRC-32 の 4 バイトと、非圧縮の大きさの 4 バイト）である。
	// CRC-32 の先頭のバイトを反転して壊す。
	blob := filepath.Join(dir, "blobs", digest.Algorithm, digest.Hex)
	b, err := os.ReadFile(blob) //nolint:gosec // G304: blob は t.TempDir() の下に、テストが書いたレイヤーのダイジェストから組み立てたパスである。
	if err != nil {
		t.Fatalf("レイヤーの blob を読めなかった: %v", err)
	}
	b[len(b)-8] ^= 0xff
	if err = os.WriteFile(blob, b, 0o600); err != nil { //nolint:gosec // G703: blob は t.TempDir() の下に、テストが書いたレイヤーのダイジェストから組み立てたパスである。
		t.Fatalf("壊したレイヤーの blob を書けなかった: %v", err)
	}

	imgDigest, err := src.Digest()
	if err != nil {
		t.Fatalf("テスト用イメージのダイジェストを求められなかった: %v", err)
	}
	img, err := lp.Image(imgDigest)
	if err != nil {
		t.Fatalf("OCI layout からイメージを読めなかった: %v", err)
	}
	_, err = Flatten(img, "svc/db", t.TempDir())
	if !errors.Is(err, gzip.ErrChecksum) {
		t.Fatalf("gzip の CRC の不一致を示すエラーにならなかった: %v", err)
	}
}

// TestFlattenSkipsGlobalHeader は、PAX のグローバルヘッダーをファイルシステムの項目として扱わず、出力しないことを確かめる。
func TestFlattenSkipsGlobalHeader(t *testing.T) {
	global := item{hdr: tar.Header{
		Typeflag:   tar.TypeXGlobalHeader,
		Name:       "pax_global_header",
		PAXRecords: map[string]string{"comment": "global"},
		Format:     tar.FormatPAX,
	}}
	items := flatten(t, makeImage(t, linuxAmd64, makeLayer(t, global, file("a", "a"))))
	assertNames(t, items, []string{"svc/", "svc/db/", "svc/db/a"})
}

// TestFlattenDeterministic は、同じ入力から 2 回平坦化して、レイヤーのダイジェストと DiffID が一致することを確かめる。
// 項目の順序がマップの走査順に依存すると、この 2 つが回ごとに変わりうる。
func TestFlattenDeterministic(t *testing.T) {
	// マップの走査順の影響が現れやすいように、多数の項目と whiteout とハードリンクを含める。
	var lowerItems, upperItems []item
	for i := range 50 {
		n := string(rune('a'+i%26)) + strings.Repeat("x", i)
		lowerItems = append(lowerItems, file("lower/"+n, n))
		upperItems = append(upperItems, file("upper/"+n, n), hardlink("links/"+n, "lower/"+n))
	}
	// whiteout で消す項目は、ハードリンクのリンク先にしない。
	lowerItems = append(lowerItems, file("lower/gone", "gone"))
	upperItems = append(upperItems, file("lower/.wh.gone", ""))
	img := makeImage(t, linuxAmd64, makeLayer(t, lowerItems...), makeLayer(t, upperItems...))

	digests := func() (v1.Hash, v1.Hash) {
		layer, err := Flatten(img, "svc/db", t.TempDir())
		if err != nil {
			t.Fatalf("平坦化に失敗した: %v", err)
		}
		d, err := layer.Digest()
		if err != nil {
			t.Fatalf("ダイジェストを求められなかった: %v", err)
		}
		diffID, err := layer.DiffID()
		if err != nil {
			t.Fatalf("DiffID を求められなかった: %v", err)
		}
		return d, diffID
	}
	d1, id1 := digests()
	d2, id2 := digests()
	if d1 != d2 {
		t.Errorf("ダイジェストが一致しない: %s != %s", d1, d2)
	}
	if id1 != id2 {
		t.Errorf("DiffID が一致しない: %s != %s", id1, id2)
	}
}

// TestFlattenTempFilesOnlyInWorkDir は、平坦化が一時ファイルを作業ディレクトリの下にだけ作り、
// TMPDIR（os.TempDir）に作らないことを確かめる。
// TMPDIR を書き換えるので、並列には実行しない。
func TestFlattenTempFilesOnlyInWorkDir(t *testing.T) {
	tmp := t.TempDir()
	workDir := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	img := makeImage(t, linuxAmd64,
		makeLayer(t, file("a", strings.Repeat("a", 1<<16))),
		makeLayer(t, file("b", "b"), hardlink("c", "a")),
	)
	layer, err := Flatten(img, "svc/db", workDir)
	if err != nil {
		t.Fatalf("平坦化に失敗した: %v", err)
	}
	// 平坦化のあとにレイヤーに対して行う処理（ダイジェストの計算と非圧縮の読み出し）も実行し、
	// その処理でも TMPDIR に一時ファイルを作らないことを確かめる。
	if _, err = layer.Digest(); err != nil {
		t.Fatalf("ダイジェストを求められなかった: %v", err)
	}
	readLayer(t, layer)

	tmpEnts, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatalf("TMPDIR を読めなかった: %v", err)
	}
	if len(tmpEnts) != 0 {
		t.Errorf("TMPDIR に一時ファイルが作られた: %v", tmpEnts)
	}
	matches, err := filepath.Glob(filepath.Join(workDir, "flatten-*.tar"))
	if err != nil {
		t.Fatalf("作業ディレクトリを探せなかった: %v", err)
	}
	ents, err := os.ReadDir(workDir)
	if err != nil {
		t.Fatalf("作業ディレクトリを読めなかった: %v", err)
	}
	if len(matches) != 1 || len(ents) != 1 {
		t.Errorf("作業ディレクトリに平坦化したレイヤーの tar が 1 つだけあることを期待した: %v", ents)
	}
}
