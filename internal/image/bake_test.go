package image

import (
	"archive/tar"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
)

// このファイルは、bind のソースの走査（ScanBindSource）と焼き込みのレイヤー（BakeLayer）のテストである。
// ホストのソースは t.TempDir() に実際のファイルを作り、平坦化したレイヤーは makeLayer と makeImage で作ったイメージを Flatten して作る。

// hostFile は、パス p に中身 body のファイルを作り、パーミッションを perm にする。途中のディレクトリも作る。
// umask の影響を受けないように、作ったあとに os.Chmod で設定する。
func hostFile(t *testing.T, p, body string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // G301: 焼き込むディレクトリのパーミッションを確かめるため。
		t.Fatalf("ディレクトリ %s を作れなかった: %v", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte(body), perm); err != nil {
		t.Fatalf("ファイル %s を作れなかった: %v", p, err)
	}
	if err := os.Chmod(p, perm); err != nil {
		t.Fatalf("ファイル %s のパーミッションを設定できなかった: %v", p, err)
	}
}

// hostDir は、パス p にディレクトリを作り、パーミッションを perm にする。
func hostDir(t *testing.T, p string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(p, perm); err != nil {
		t.Fatalf("ディレクトリ %s を作れなかった: %v", p, err)
	}
	if err := os.Chmod(p, perm); err != nil {
		t.Fatalf("ディレクトリ %s のパーミッションを設定できなかった: %v", p, err)
	}
}

// hostLink は、パス p にリンク先 target のシンボリックリンクを作る。
func hostLink(t *testing.T, target, p string) {
	t.Helper()
	if err := os.Symlink(target, p); err != nil {
		t.Fatalf("シンボリックリンク %s を作れなかった: %v", p, err)
	}
}

// realPath は、パス p のシンボリックリンクをすべて解決したパスを返す。
// ScanBindSource はディレクトリのソースを解決したパスで走査するので、BindSource.Root と、
// エラーに含まれるソースの中のファイルのパスは、解決したパスになる。
// macOS では /tmp と、t.TempDir() が使う /var が /private の下へのシンボリックリンクであり、
// 解決する前のパスと一致しないので、これらの期待値はこの関数で作る。
func realPath(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("%s のシンボリックリンクを解決できなかった: %v", p, err)
	}
	return resolved
}

// scanSource は、ScanBindSource で p を走査する。失敗すればテストを止める。
func scanSource(t *testing.T, p string) *BindSource {
	t.Helper()
	src, err := ScanBindSource(p)
	if err != nil {
		t.Fatalf("%s を走査できなかった: %v", p, err)
	}
	return src
}

// flattenedLayer は、items を 1 枚のレイヤーにしたイメージを、svc/s の下に平坦化したレイヤーを返す。
func flattenedLayer(t *testing.T, workDir string, items ...item) v1.Layer {
	t.Helper()
	layer, err := Flatten(makeImage(t, linuxAmd64, makeLayer(t, items...)), "svc/s", workDir)
	if err != nil {
		t.Fatalf("平坦化に失敗した: %v", err)
	}
	return layer
}

// bake は、flattened と binds から焼き込みのレイヤーを作り、その項目と、解決したターゲットを返す。失敗すればテストを止める。
func bake(t *testing.T, flattened v1.Layer, binds ...Bake) ([]got, []string) {
	t.Helper()
	layer, resolved, err := BakeLayer(flattened, "svc/s", binds, t.TempDir())
	if err != nil {
		t.Fatalf("焼き込みのレイヤーを作れなかった: %v", err)
	}
	return readLayer(t, layer), resolved
}

// TestScanBindSource は、ソースの走査が、項目を名前の順の深さ優先で並べ、種類を分けることを確かめる。
// ソケットと名前付きパイプは焼き込まない項目として分ける。デバイスファイルは root でなければ作れないので確かめない。
func TestScanBindSource(t *testing.T) {
	// ソケットのパスは macOS の上限（104 バイト）を超えないように、/tmp の下の短いパスに作る。
	root, err := os.MkdirTemp("/tmp", "ocb")
	if err != nil {
		t.Fatalf("一時ディレクトリを作れなかった: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	src := filepath.Join(root, "s")
	hostFile(t, filepath.Join(src, "b.txt"), "bb", 0o644)
	hostFile(t, filepath.Join(src, "a", "x"), "xxx", 0o644)
	hostLink(t, "b.txt", filepath.Join(src, "l"))
	if err = syscall.Mkfifo(filepath.Join(src, "p"), 0o600); err != nil {
		t.Fatalf("名前付きパイプを作れなかった: %v", err)
	}
	ln, err := net.Listen("unix", filepath.Join(src, "sock"))
	if err != nil {
		t.Fatalf("ソケットを作れなかった: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	// 走査の起点は、一時ディレクトリの祖先のシンボリックリンクも解決したパスになる。
	wantRoot := realPath(t, src)

	t.Run("ディレクトリ", func(t *testing.T) {
		s := scanSource(t, src)
		if !s.Dir || s.Special != "" || s.Root != wantRoot {
			t.Errorf("ソースの判定が期待と異なる: Dir=%v Special=%q Root=%q", s.Dir, s.Special, s.Root)
		}
		wantEntries := []BindEntry{{Path: "a", Kind: BindDir}, {Path: "a/x", Kind: BindRegular}, {Path: "b.txt", Kind: BindRegular}, {Path: "l", Kind: BindSymlink}}
		if !reflect.DeepEqual(s.Entries, wantEntries) {
			t.Errorf("焼き込む項目が期待と異なる:\n got: %v\nwant: %v", s.Entries, wantEntries)
		}
		wantSkipped := []BindEntry{{Path: "p", Kind: BindSpecial, Special: "named pipe"}, {Path: "sock", Kind: BindSpecial, Special: "socket"}}
		if !reflect.DeepEqual(s.Skipped, wantSkipped) {
			t.Errorf("焼き込まない項目が期待と異なる:\n got: %v\nwant: %v", s.Skipped, wantSkipped)
		}
		// 大きさの合計は、焼き込む通常のファイル（a/x と b.txt）だけを数える。
		if s.Size != 5 {
			t.Errorf("大きさの合計が %d、期待値は 5", s.Size)
		}
	})

	// ソースそのものがソケットなら、その種類を Special に入れ、中身を走査しない。
	t.Run("ソースがソケット", func(t *testing.T) {
		s := scanSource(t, filepath.Join(src, "sock"))
		if s.Special != "socket" || s.Dir || len(s.Entries) != 0 {
			t.Errorf("ソースの判定が期待と異なる: Special=%q Dir=%v Entries=%v", s.Special, s.Dir, s.Entries)
		}
	})

	// ディレクトリへのシンボリックリンクは、リンクの先のディレクトリを走査する。
	t.Run("ディレクトリへのシンボリックリンク", func(t *testing.T) {
		link := filepath.Join(root, "link")
		hostLink(t, "s", link)
		s := scanSource(t, link)
		if !s.Dir || s.HostPath != link || s.Root != wantRoot || len(s.Entries) != 4 {
			t.Errorf("ソースの判定が期待と異なる: Dir=%v HostPath=%q Root=%q Entries=%v", s.Dir, s.HostPath, s.Root, s.Entries)
		}
	})

	t.Run("ファイル", func(t *testing.T) {
		s := scanSource(t, filepath.Join(src, "a", "x"))
		if s.Dir || s.Special != "" || s.Size != 3 || s.Entries != nil {
			t.Errorf("ソースの判定が期待と異なる: Dir=%v Special=%q Size=%d Entries=%v", s.Dir, s.Special, s.Size, s.Entries)
		}
	})
}

// TestScanBindSourceError は、走査の失敗を、失敗したパスを 1 回だけ含む *fs.PathError のまま返すことを確かめる。
// 呼び出し側の cmd/ocicompose はソースのパスを添えないので、ここでパスを添えると二重に出る。
func TestScanBindSourceError(t *testing.T) {
	t.Run("ソースがない", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "missing")
		_, err := ScanBindSource(p)
		var pe *fs.PathError
		if !errors.As(err, &pe) || pe.Path != p || !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s の *fs.PathError で、fs.ErrNotExist を包むエラーにならなかった: %v", p, err)
		}
		if n := strings.Count(err.Error(), p); n != 1 {
			t.Errorf("エラーにソースのパスが %d 回出る: %v", n, err)
		}
	})
	t.Run("中のディレクトリを読めない", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root は権限によらずディレクトリを読めるので、読み取りの権限がないディレクトリを作れない")
		}
		src := t.TempDir()
		// エラーに出るのは、シンボリックリンクを解決したパスの下の、読めなかったディレクトリのパスである。
		locked := filepath.Join(realPath(t, src), "locked")
		hostFile(t, filepath.Join(locked, "x"), "x", 0o644)
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatalf("ディレクトリの権限を変えられなかった: %v", err)
		}
		// t.TempDir の後始末で消せるように、権限を戻す。
		t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) //nolint:gosec // G302: ディレクトリの読み取りと検索の権限を戻すため。
		_, err := ScanBindSource(src)
		var pe *fs.PathError
		if !errors.As(err, &pe) || pe.Path != locked {
			t.Fatalf("%s の *fs.PathError にならなかった: %v", locked, err)
		}
	})
}

// TestScanBindSourceWhiteoutNames は、名前が .wh. で始まる項目を、焼き込まない項目として分けることを確かめる。
// この名前の項目をレイヤーに書くと、下のレイヤーの項目を消す whiteout として解釈されるためである。
func TestScanBindSourceWhiteoutNames(t *testing.T) {
	// ソースのパスそのものも .wh. で始まる名前にする。レイヤーにはターゲットの名前で書くので、ソースの名前では判定しない。
	src := filepath.Join(t.TempDir(), ".wh.src")
	hostFile(t, filepath.Join(src, ".wh."), "1", 0o644)
	hostFile(t, filepath.Join(src, ".wh.dir", "in"), "22", 0o644)
	hostFile(t, filepath.Join(src, ".wh.foo"), "333", 0o644)
	hostLink(t, "foo", filepath.Join(src, ".wh.ln"))
	if err := syscall.Mkfifo(filepath.Join(src, ".wh.pipe"), 0o600); err != nil {
		t.Fatalf("名前付きパイプを作れなかった: %v", err)
	}
	// 名前の途中に .wh. を含むだけのものは、whiteout ではないので焼き込む。
	hostFile(t, filepath.Join(src, "a.wh.b"), "4444", 0o644)
	hostFile(t, filepath.Join(src, "foo"), "55555", 0o644)
	// 最上位だけでなく、下の階層にある項目も分ける。
	hostFile(t, filepath.Join(src, "sub", ".wh.x"), "666666", 0o644)

	t.Run("ディレクトリ", func(t *testing.T) {
		s := scanSource(t, src)
		wantEntries := []BindEntry{{Path: "a.wh.b", Kind: BindRegular}, {Path: "foo", Kind: BindRegular}, {Path: "sub", Kind: BindDir}}
		if !reflect.DeepEqual(s.Entries, wantEntries) {
			t.Errorf("焼き込む項目が期待と異なる:\n got: %v\nwant: %v", s.Entries, wantEntries)
		}
		// .wh.dir の下の in は、どちらにも入らない。
		// 名前付きパイプは名前を変えても焼き込めないので、名前ではなく種類を理由にする。
		wantSkipped := []BindEntry{
			{Path: ".wh.", Kind: BindWhiteout}, {Path: ".wh.dir", Kind: BindWhiteout}, {Path: ".wh.foo", Kind: BindWhiteout},
			{Path: ".wh.ln", Kind: BindWhiteout}, {Path: ".wh.pipe", Kind: BindSpecial, Special: "named pipe"},
			{Path: "sub/.wh.x", Kind: BindWhiteout},
		}
		if !reflect.DeepEqual(s.Skipped, wantSkipped) {
			t.Errorf("焼き込まない項目が期待と異なる:\n got: %v\nwant: %v", s.Skipped, wantSkipped)
		}
		// 大きさの合計は、焼き込む a.wh.b と foo だけを数える。
		if s.Size != 9 {
			t.Errorf("大きさの合計が %d、期待値は 9", s.Size)
		}
	})

	// ファイルのソースも、ソースの名前では判定しない。
	t.Run("ファイル", func(t *testing.T) {
		s := scanSource(t, filepath.Join(src, ".wh.foo"))
		if s.Dir || s.Special != "" || s.Size != 3 || s.Skipped != nil {
			t.Errorf("ソースの判定が期待と異なる: Dir=%v Special=%q Size=%d Skipped=%v", s.Dir, s.Special, s.Size, s.Skipped)
		}
	})
}

// TestBakeLayerDirectory は、ディレクトリのソースを焼き込んだレイヤーの項目の並びと属性を確かめる。
func TestBakeLayerDirectory(t *testing.T) {
	src := t.TempDir()
	hostFile(t, filepath.Join(src, "01.sql"), "create table t (x int);", 0o644)
	hostFile(t, filepath.Join(src, "02.sh"), "#!/bin/sh\n", 0o755)
	hostFile(t, filepath.Join(src, "suid"), "s", 0o755|os.ModeSetuid)
	hostDir(t, filepath.Join(src, "sub"), 0o750)
	hostFile(t, filepath.Join(src, "sub", "x"), "x", 0o600)
	hostLink(t, "01.sql", filepath.Join(src, "link"))
	// ハードリンクは、それぞれ独立した通常のファイルとして書く。
	if err := os.Link(filepath.Join(src, "01.sql"), filepath.Join(src, "hard")); err != nil {
		t.Fatalf("ハードリンクを作れなかった: %v", err)
	}
	hostDir(t, src, 0o755)

	// イメージのターゲットのディレクトリにはもとの中身があり、opaque whiteout で隠れる。
	flattened := flattenedLayer(t, t.TempDir(), dir("docker-entrypoint-initdb.d/"), file("docker-entrypoint-initdb.d/old.sql", "old"))
	items, resolved := bake(t, flattened, Bake{Target: "/docker-entrypoint-initdb.d", Source: scanSource(t, src)})

	const d = "svc/s/docker-entrypoint-initdb.d/"
	wantNames := []string{d, d + ".wh..wh..opq", d + "01.sql", d + "02.sh", d + "hard", d + "link", d + "sub/", d + "sub/x", d + "suid"}
	if got := names(items); !reflect.DeepEqual(got, wantNames) {
		t.Errorf("項目の並びが期待と異なる:\n got: %q\nwant: %q", got, wantNames)
	}
	if want := []string{"/docker-entrypoint-initdb.d"}; !reflect.DeepEqual(resolved, want) {
		t.Errorf("解決したターゲットが %q、期待値は %q", resolved, want)
	}

	m := byName(items)
	for _, it := range items {
		h := it.hdr
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s の所有者が 0:0 ではない: %d:%d %q:%q", h.Name, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		if !h.ModTime.Equal(time.Unix(0, 0)) || !h.AccessTime.IsZero() || !h.ChangeTime.IsZero() {
			t.Errorf("%s の時刻が期待と異なる: ModTime=%v AccessTime=%v ChangeTime=%v", h.Name, h.ModTime, h.AccessTime, h.ChangeTime)
		}
	}
	for name, want := range map[string]int64{d: 0o755, d + "01.sql": 0o644, d + "02.sh": 0o755, d + "suid": 0o4755, d + "sub/": 0o750, d + "sub/x": 0o600, d + "link": 0o777} {
		if got := m[name].hdr.Mode; got != want {
			t.Errorf("%s のパーミッションが %o、期待値は %o", name, got, want)
		}
	}
	if h := m[d+"link"].hdr; h.Typeflag != tar.TypeSymlink || h.Linkname != "01.sql" {
		t.Errorf("シンボリックリンクが期待と異なる: Typeflag=%c Linkname=%q", h.Typeflag, h.Linkname)
	}
	if h := m[d+"hard"]; h.hdr.Typeflag != tar.TypeReg || h.body != "create table t (x int);" {
		t.Errorf("ハードリンクが独立した通常のファイルになっていない: Typeflag=%c body=%q", h.hdr.Typeflag, h.body)
	}
}

// TestBakeLayerFile は、ファイルのソースには whiteout を置かず、イメージにある祖先のディレクトリを書かないことを確かめる。
// イメージにない祖先のディレクトリは 0755 で作り、イメージにある 1777 の tmp は書かない（書くとパーミッションが変わる）。
func TestBakeLayerFile(t *testing.T) {
	src := filepath.Join(t.TempDir(), "my.cnf")
	hostFile(t, src, "[mysqld]\n", 0o640)
	tmp := dir("tmp/")
	tmp.hdr.Mode = 0o1777
	flattened := flattenedLayer(t, t.TempDir(), dir("etc/"), file("etc/my.cnf", "old"), tmp)

	items, _ := bake(t, flattened,
		Bake{Target: "/etc/my.cnf", Source: scanSource(t, src)},
		Bake{Target: "/tmp/a/b/my.cnf", Source: scanSource(t, src)})
	want := []string{"svc/s/etc/my.cnf", "svc/s/tmp/a/", "svc/s/tmp/a/b/", "svc/s/tmp/a/b/my.cnf"}
	if got := names(items); !reflect.DeepEqual(got, want) {
		t.Errorf("項目の並びが期待と異なる:\n got: %q\nwant: %q", got, want)
	}
	m := byName(items)
	if h := m["svc/s/etc/my.cnf"]; h.hdr.Mode != 0o640 || h.body != "[mysqld]\n" {
		t.Errorf("焼き込んだファイルが期待と異なる: Mode=%o body=%q", h.hdr.Mode, h.body)
	}
	for _, n := range []string{"svc/s/tmp/a/", "svc/s/tmp/a/b/"} {
		if h := m[n].hdr; h.Mode != 0o755 || h.Typeflag != tar.TypeDir {
			t.Errorf("作った祖先のディレクトリ %s が期待と異なる: Typeflag=%c Mode=%o", n, h.Typeflag, h.Mode)
		}
	}
}

// TestBakeLayerResolveTarget は、ターゲットをイメージの中でシンボリックリンクを解決して決めることを確かめる。
// 途中の要素がリンクの場合と、最後の要素がリンクの場合の両方を確かめる。
func TestBakeLayerResolveTarget(t *testing.T) {
	srcDir := t.TempDir()
	hostFile(t, filepath.Join(srcDir, "x"), "x", 0o644)
	srcFile := filepath.Join(t.TempDir(), "my.cnf")
	hostFile(t, srcFile, "cnf", 0o644)
	flattened := flattenedLayer(t, t.TempDir(),
		dir("var/"), symlink("var/run", "/run"), dir("run/"),
		dir("etc/"), dir("etc/mysql/"), symlink("etc/mysql/my.cnf", "my.cnf.fallback"), file("etc/mysql/my.cnf.fallback", "old"))

	items, resolved := bake(t, flattened,
		Bake{Target: "/var/run/probe", Source: scanSource(t, srcDir)},
		Bake{Target: "/etc/mysql/my.cnf", Source: scanSource(t, srcFile)})
	want := []string{"svc/s/etc/mysql/my.cnf.fallback", "svc/s/run/probe/", "svc/s/run/probe/.wh..wh..opq", "svc/s/run/probe/x"}
	if got := names(items); !reflect.DeepEqual(got, want) {
		t.Errorf("項目の並びが期待と異なる:\n got: %q\nwant: %q", got, want)
	}
	if want := []string{"/run/probe", "/etc/mysql/my.cnf.fallback"}; !reflect.DeepEqual(resolved, want) {
		t.Errorf("解決したターゲットが %q、期待値は %q", resolved, want)
	}
}

// TestBakeLayerOverlap は、ターゲットが重なる bind の扱いを確かめる。
// bind はターゲットの要素の数の少ない順に処理し、あとに処理した bind が、解決したターゲットとその下を置き換える。
func TestBakeLayerOverlap(t *testing.T) {
	outer := t.TempDir()
	hostFile(t, filepath.Join(outer, "f1"), "outer", 0o644)
	hostFile(t, filepath.Join(outer, "b", "old"), "hidden", 0o644)
	hostLink(t, "/c", filepath.Join(outer, "l"))
	inner := t.TempDir()
	hostFile(t, filepath.Join(inner, "f2"), "inner", 0o644)
	one := filepath.Join(t.TempDir(), "one")
	hostFile(t, one, "one", 0o644)
	two := filepath.Join(t.TempDir(), "two")
	hostFile(t, two, "two", 0o644)

	// 内側のターゲット /a/b を先に書いても、外側の /a を先に処理するので、/a/b は外側のソースの b を置き換える。
	t.Run("外側と内側", func(t *testing.T) {
		items, _ := bake(t, flattenedLayer(t, t.TempDir()),
			Bake{Target: "/a/b", Source: scanSource(t, inner)},
			Bake{Target: "/a", Source: scanSource(t, outer)})
		want := []string{"svc/s/a/", "svc/s/a/.wh..wh..opq", "svc/s/a/b/", "svc/s/a/b/.wh..wh..opq", "svc/s/a/b/f2", "svc/s/a/f1", "svc/s/a/l"}
		if got := names(items); !reflect.DeepEqual(got, want) {
			t.Errorf("項目の並びが期待と異なる:\n got: %q\nwant: %q", got, want)
		}
	})

	// 同じパスに解決される bind は、あとに処理したものだけが残る。
	t.Run("同じパスに解決される", func(t *testing.T) {
		items, resolved := bake(t, flattenedLayer(t, t.TempDir(), symlink("l", "/x")),
			Bake{Target: "/x", Source: scanSource(t, one)},
			Bake{Target: "/l", Source: scanSource(t, two)})
		if got := names(items); !reflect.DeepEqual(got, []string{"svc/s/x"}) || items[0].body != "two" {
			t.Errorf("あとの bind だけが残っていない: %q %q", got, items[0].body)
		}
		if want := []string{"/x", "/x"}; !reflect.DeepEqual(resolved, want) {
			t.Errorf("解決したターゲットが %q、期待値は %q", resolved, want)
		}
	})

	// 先の bind が置いたシンボリックリンク（/a/l -> /c）を通るターゲットは、リンクの先に焼き込む。
	t.Run("先の bind のシンボリックリンクを通る", func(t *testing.T) {
		items, resolved := bake(t, flattenedLayer(t, t.TempDir()),
			Bake{Target: "/a", Source: scanSource(t, outer)},
			Bake{Target: "/a/l", Source: scanSource(t, inner)})
		want := []string{"svc/s/a/", "svc/s/a/.wh..wh..opq", "svc/s/a/b/", "svc/s/a/b/old", "svc/s/a/f1", "svc/s/a/l",
			"svc/s/c/", "svc/s/c/.wh..wh..opq", "svc/s/c/f2"}
		if got := names(items); !reflect.DeepEqual(got, want) {
			t.Errorf("項目の並びが期待と異なる:\n got: %q\nwant: %q", got, want)
		}
		if want := []string{"/a", "/c"}; !reflect.DeepEqual(resolved, want) {
			t.Errorf("解決したターゲットが %q、期待値は %q", resolved, want)
		}
	})

	// 先の bind がディレクトリを置いたパスの下にあるイメージの項目は opaque whiteout で見えなくなるので、ターゲットの解決でたどらない。
	// イメージの /a/x -> /etc は、外側のソースに隠されるので、/a/x/y は /etc/y ではなく /a/x/y になる。
	t.Run("隠したイメージの項目はたどらない", func(t *testing.T) {
		items, resolved := bake(t, flattenedLayer(t, t.TempDir(), dir("a/"), symlink("a/x", "/etc"), dir("etc/")),
			Bake{Target: "/a", Source: scanSource(t, inner)},
			Bake{Target: "/a/x/y", Source: scanSource(t, one)})
		want := []string{"svc/s/a/", "svc/s/a/.wh..wh..opq", "svc/s/a/f2", "svc/s/a/x/", "svc/s/a/x/y"}
		if got := names(items); !reflect.DeepEqual(got, want) {
			t.Errorf("項目の並びが期待と異なる:\n got: %q\nwant: %q", got, want)
		}
		if want := []string{"/a", "/a/x/y"}; !reflect.DeepEqual(resolved, want) {
			t.Errorf("解決したターゲットが %q、期待値は %q", resolved, want)
		}
	})
}

// TestBakeLayerConflicts は、Docker では起動時に mount が失敗する組み合わせと、レイヤーで表せない名前に解決されるターゲットを
// エラーにすることと、そのメッセージを確かめる。
// / に解決される場合とリンクの循環では、(resolved to ...) を付けない。
func TestBakeLayerConflicts(t *testing.T) {
	srcDir := t.TempDir()
	hostFile(t, filepath.Join(srcDir, "f"), "f", 0o644)
	srcFile := filepath.Join(t.TempDir(), "file")
	hostFile(t, srcFile, "file", 0o644)
	// linkDir は、.wh. で始まる名前を指すシンボリックリンクを持つソースである。リンクそのものの名前は .wh. で始まらないので焼き込める。
	linkDir := t.TempDir()
	hostLink(t, "/.wh.etc", filepath.Join(linkDir, "l"))
	image := []item{
		dir("etc/"), file("etc/passwd", "root"),
		dir("var/"), symlink("var/run", "/run"), dir("run/"), file("run/x", "x"),
		symlink("root", "/"), symlink("loop", "/loop"), symlink("l", "/a"),
		symlink("wh", "/.wh.etc"),
	}
	tests := []struct {
		name  string
		binds []Bake
		want  string
	}{
		{name: "ファイルをディレクトリに", binds: []Bake{{Target: "/etc", Source: scanSource(t, srcFile)}},
			want: "cannot bake file " + srcFile + " into /etc: the target is a directory"},
		{name: "ディレクトリをファイルに", binds: []Bake{{Target: "/etc/passwd", Source: scanSource(t, srcDir)}},
			want: "cannot bake directory " + srcDir + " into /etc/passwd: the target is not a directory"},
		{name: "祖先がファイル", binds: []Bake{{Target: "/etc/passwd/x", Source: scanSource(t, srcFile)}},
			want: "cannot bake " + srcFile + " into /etc/passwd/x: /etc/passwd is not a directory"},
		{name: "解決した祖先がファイル", binds: []Bake{{Target: "/var/run/x/y", Source: scanSource(t, srcFile)}},
			want: "cannot bake " + srcFile + " into /var/run/x/y (resolved to /run/x/y): /run/x is not a directory"},
		{name: "/ に解決される", binds: []Bake{{Target: "/root", Source: scanSource(t, srcDir)}},
			want: "cannot bake " + srcDir + ` into /root: the target resolves to "/"`},
		{name: "リンクの循環", binds: []Bake{{Target: "/loop/x", Source: scanSource(t, srcFile)}},
			want: "cannot bake " + srcFile + " into /loop/x: too many levels of symbolic links"},
		// 衝突の相手が先の bind の項目なら、その bind のソースを添える。
		{name: "先の bind のファイルが祖先", binds: []Bake{
			{Target: "/a", Source: scanSource(t, srcDir)},
			{Target: "/a/f/x", Source: scanSource(t, srcFile)},
		}, want: "cannot bake " + srcFile + " into /a/f/x: /a/f is not a directory; it comes from bind source " + srcDir},
		{name: "先の bind のディレクトリにファイル", binds: []Bake{
			{Target: "/a/b", Source: scanSource(t, srcDir)},
			{Target: "/l/b", Source: scanSource(t, srcFile)},
		}, want: "cannot bake file " + srcFile + " into /l/b (resolved to /a/b): the target is a directory; it comes from bind source " + srcDir},
		// 検査しなければ、/.wh.etc が whiteout として解釈され、イメージの /etc が消える。
		{name: "イメージのリンクが .wh. で始まる名前を指す", binds: []Bake{{Target: "/wh", Source: scanSource(t, srcFile)}},
			want: "cannot bake " + srcFile + ` into /wh (resolved to /.wh.etc): ".wh.etc" is reserved for whiteouts in image layers`},
		// 途中の要素が .wh. で始まる場合も、その祖先のディレクトリを作る前に止める。
		{name: "先の bind のリンクが .wh. で始まる名前を指す", binds: []Bake{
			{Target: "/d", Source: scanSource(t, linkDir)},
			{Target: "/d/l/x", Source: scanSource(t, srcFile)},
		}, want: "cannot bake " + srcFile + ` into /d/l/x (resolved to /.wh.etc/x): ".wh.etc" is reserved for whiteouts in image layers`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workDir := t.TempDir()
			flattened := flattenedLayer(t, t.TempDir(), image...)
			_, _, err := BakeLayer(flattened, "svc/s", tt.binds, workDir)
			if err == nil || err.Error() != tt.want {
				t.Errorf("エラーが期待と異なる:\n got: %v\nwant: %s", err, tt.want)
			}
			// 失敗したときは、作業ディレクトリに tar を残さない。
			if ents, err := os.ReadDir(workDir); err != nil || len(ents) != 0 {
				t.Errorf("作業ディレクトリに %d 個の項目が残っている（%v）", len(ents), err)
			}
		})
	}
}

// TestBakeLayerSourceChanged は、走査したあとにソースのファイルが消えた場合にエラーにし、作りかけの tar を消すことを確かめる。
func TestBakeLayerSourceChanged(t *testing.T) {
	src := t.TempDir()
	hostFile(t, filepath.Join(src, "a"), "a", 0o644)
	s := scanSource(t, src)
	// エラーには、ソースは compose ファイルから決めたパスで、消えたファイルは解決したパスで出る。
	gone := filepath.Join(realPath(t, src), "a")
	if err := os.Remove(filepath.Join(src, "a")); err != nil {
		t.Fatalf("ファイルを消せなかった: %v", err)
	}
	workDir := t.TempDir()
	_, _, err := BakeLayer(flattenedLayer(t, t.TempDir()), "svc/s", []Bake{{Target: "/d", Source: s}}, workDir)
	want := "bind source " + src + " changed during the build: " + gone + " no longer exists"
	if err == nil || err.Error() != want {
		t.Errorf("エラーが期待と異なる:\n got: %v\nwant: %s", err, want)
	}
	if ents, err := os.ReadDir(workDir); err != nil || len(ents) != 0 {
		t.Errorf("作業ディレクトリに %d 個の項目が残っている（%v）", len(ents), err)
	}
}

// TestBakeLayerUnreadableFile は、読み取りの権限がないファイルを含むソースで、read bind source file のエラーになることを確かめる。
// 走査はファイルの中身を読まないので、この失敗は焼き込みで初めて分かる。
func TestBakeLayerUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root は権限によらずファイルを読めるので、読み取りの権限がないファイルを作れない")
	}
	src := t.TempDir()
	// エラーに出るのは、シンボリックリンクを解決したパスである。
	p := filepath.Join(realPath(t, src), "secret")
	hostFile(t, p, "s", 0o000)
	_, _, err := BakeLayer(flattenedLayer(t, t.TempDir()), "svc/s", []Bake{{Target: "/d", Source: scanSource(t, src)}}, t.TempDir())
	if err == nil || !strings.HasPrefix(err.Error(), "read bind source file "+p+": ") {
		t.Errorf("read bind source file のエラーにならなかった: %v", err)
	}
}

// TestBakeLayerReproducible は、同じ中身のソースを別のディレクトリに置き、更新時刻を変えても、同じダイジェストのレイヤーができることを確かめる。
func TestBakeLayerReproducible(t *testing.T) {
	var digests []v1.Hash
	for i, mtime := range []time.Time{time.Unix(1000, 0), time.Unix(2000000000, 0)} {
		src := t.TempDir()
		hostFile(t, filepath.Join(src, "x", "a"), "a", 0o644)
		hostLink(t, "x/a", filepath.Join(src, "l"))
		for _, p := range []string{filepath.Join(src, "x", "a"), filepath.Join(src, "x"), src} {
			if err := os.Chtimes(p, mtime, mtime); err != nil {
				t.Fatalf("更新時刻を変えられなかった: %v", err)
			}
		}
		layer, _, err := BakeLayer(flattenedLayer(t, t.TempDir(), dir("d/")), "svc/s", []Bake{{Target: "/d", Source: scanSource(t, src)}}, t.TempDir())
		if err != nil {
			t.Fatalf("%d 回目の焼き込みに失敗した: %v", i+1, err)
		}
		d, err := layer.Digest()
		if err != nil {
			t.Fatalf("ダイジェストを求められなかった: %v", err)
		}
		digests = append(digests, d)
	}
	if digests[0] != digests[1] {
		t.Errorf("同じ中身のソースから作ったレイヤーのダイジェストが一致しない: %s と %s", digests[0], digests[1])
	}
}

// TestBakeLayerInvalidPrefix は、不正な接頭辞のエラーが、平坦化ではなく焼き込みの失敗として出ることを確かめる。
// 接頭辞の検査は Flatten と共有しているので、メッセージの先頭は呼び出し側の BakeLayer が決める。
func TestBakeLayerInvalidPrefix(t *testing.T) {
	src := t.TempDir()
	hostFile(t, filepath.Join(src, "a"), "a", 0o644)
	workDir := t.TempDir()
	_, _, err := BakeLayer(flattenedLayer(t, t.TempDir()), "/svc/s", []Bake{{Target: "/d", Source: scanSource(t, src)}}, workDir)
	if want := `bake: prefix "/svc/s" is absolute`; err == nil || err.Error() != want {
		t.Errorf("エラーが期待と異なる:\n got: %v\nwant: %s", err, want)
	}
	// 接頭辞の検査はファイルを作る前に行うので、作業ディレクトリには何も残らない。
	if ents, err := os.ReadDir(workDir); err != nil || len(ents) != 0 {
		t.Errorf("作業ディレクトリに %d 個の項目が残っている（%v）", len(ents), err)
	}
}

// TestBakeLayerEmpty は、焼き込む bind がなければレイヤーを作らないことを確かめる。
func TestBakeLayerEmpty(t *testing.T) {
	workDir := t.TempDir()
	layer, resolved, err := BakeLayer(flattenedLayer(t, t.TempDir()), "svc/s", nil, workDir)
	if layer != nil || resolved != nil || err != nil {
		t.Errorf("焼き込む bind がないのに、結果が (%v, %v, %v)", layer, resolved, err)
	}
}
