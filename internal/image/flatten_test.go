package image

import (
	"archive/tar"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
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
			name: "上のレイヤーの whiteout で消えたファイルを指すハードリンク",
			layers: [][]item{
				{file("a", "a")},
				{file(".wh.a", ""), hardlink("b", "a")},
			},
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
			name: "祖先がディレクトリではない項目",
			layers: [][]item{
				{file("p", "file")},
				{file("p/q", "q")},
			},
			prefix: "svc/db",
			want:   "is not a directory",
		},
		{
			name:   "接頭辞が空",
			layers: [][]item{{file("a", "a")}},
			prefix: "",
			want:   "empty prefix",
		},
		{
			name:   "接頭辞が絶対パス",
			layers: [][]item{{file("a", "a")}},
			prefix: "/svc/db",
			want:   "is absolute",
		},
		{
			name:   "接頭辞が path.Clean で変わる",
			layers: [][]item{{file("a", "a")}},
			prefix: "svc//db/",
			want:   "is not clean",
		},
		{
			name:   "接頭辞が上の階層を指す",
			layers: [][]item{{file("a", "a")}},
			prefix: "../svc",
			want:   "outside the layer root",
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
