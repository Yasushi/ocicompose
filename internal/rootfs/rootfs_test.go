package rootfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// writeFile は、root の中のパス rel に、内容 content とパーミッション perm のファイルを作る。
// 途中のディレクトリも作る。失敗すればテストを止める。
func writeFile(t *testing.T, root, rel, content string, perm fs.FileMode) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("ディレクトリの作成に失敗した: %v", err)
	}
	if err := os.WriteFile(p, []byte(content), perm); err != nil {
		t.Fatalf("ファイル %s の作成に失敗した: %v", rel, err)
	}
	// umask の影響を受けないように、パーミッションを明示的に設定する。
	if err := os.Chmod(p, perm); err != nil {
		t.Fatalf("ファイル %s のパーミッションの設定に失敗した: %v", rel, err)
	}
}

// mkdir は、root の中のパス rel にディレクトリを作る。失敗すればテストを止める。
func mkdir(t *testing.T, root, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(rel)), 0o750); err != nil {
		t.Fatalf("ディレクトリ %s の作成に失敗した: %v", rel, err)
	}
}

// symlink は、root の中のパス rel に、リンク先 target のシンボリックリンクを作る。
// target は rootfs の中での値であり、そのままリンクに書き込む。途中のディレクトリも作る。
func symlink(t *testing.T, root, rel, target string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("ディレクトリの作成に失敗した: %v", err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatalf("シンボリックリンク %s の作成に失敗した: %v", rel, err)
	}
}

// TestResolve は、シンボリックリンクを含むパスを rootfs の中で解決できることを確かめる。
func TestResolve(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "usr/bin/env", "", 0o755)
	// 相対パスのリンク：/bin -> usr/bin（usrmerge の構成）。
	symlink(t, root, "bin", "usr/bin")
	// 絶対パスのリンク：/usr/bin/sh -> /usr/bin/env。
	symlink(t, root, "usr/bin/sh", "/usr/bin/env")
	// 相対パスのリンクで .. を含むもの：/usr/local/bin/env -> ../../bin/env。
	symlink(t, root, "usr/local/bin/env", "../../bin/env")
	// リンクがリンクを指すもの：/sbin -> /bin。
	symlink(t, root, "sbin", "/bin")

	tests := []struct {
		name string
		p    string
		want string
	}{
		// シンボリックリンクを含まないパスは、そのまま返る。
		{name: "通常のパス", p: "/usr/bin/env", want: "/usr/bin/env"},
		// / で始まらないパスも、rootfs の / を起点にする。
		{name: "/ で始まらないパス", p: "usr/bin/env", want: "/usr/bin/env"},
		// . と余分な / は無視する。
		{name: ". と余分な /", p: "//usr/./bin//env", want: "/usr/bin/env"},
		// rootfs の / そのもの。
		{name: "rootfs の /", p: "/", want: "/"},
		// 最後の要素が絶対パスのリンク。
		{name: "絶対パスのリンク", p: "/usr/bin/sh", want: "/usr/bin/env"},
		// 途中のディレクトリが相対パスのリンク。
		{name: "途中のディレクトリのリンク", p: "/bin/env", want: "/usr/bin/env"},
		// リンク先の .. を、リンクのあるディレクトリから解決する。
		{name: "相対パスのリンクの ..", p: "/usr/local/bin/env", want: "/usr/bin/env"},
		// /sbin が /bin を、/bin が usr/bin を指し、/usr/bin/sh も絶対パスのリンクである。
		{name: "多段のリンク", p: "/sbin/sh", want: "/usr/bin/env"},
		// パスの .. は、リンクを解決した後の実際のディレクトリの親をたどる。/bin/.. は /usr である。
		{name: "リンクの後の ..", p: "/bin/../bin/env", want: "/usr/bin/env"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(root, tt.p)
			if err != nil {
				t.Fatalf("解決に失敗した: %v", err)
			}
			if got != tt.want {
				t.Errorf("解決したパスが期待と異なる: got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestResolveAbsoluteLinkStaysInRoot は、絶対パスのリンク先をホストではなく rootfs の中で解決することを確かめる。
func TestResolveAbsoluteLinkStaysInRoot(t *testing.T) {
	root := t.TempDir()
	// /etc/passwd -> /etc/passwd.real。ホストの /etc/passwd.real は存在しないので、ホストで解決すればエラーになる。
	writeFile(t, root, "etc/passwd.real", "", 0o644)
	symlink(t, root, "etc/passwd", "/etc/passwd.real")

	got, err := Resolve(root, "/etc/passwd")
	if err != nil {
		t.Fatalf("解決に失敗した: %v", err)
	}
	if got != "/etc/passwd.real" {
		t.Errorf("解決したパスが期待と異なる: got %q, want %q", got, "/etc/passwd.real")
	}
}

// TestResolveDotDotStopsAtRoot は、.. を多く含むリンク先が rootfs の / で止まることを確かめる。
func TestResolveDotDotStopsAtRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "etc/hosts", "", 0o644)
	// /a/b/etc -> ../../../../etc。rootfs の / より上へ出なければ /etc を指す。
	symlink(t, root, "a/b/etc", "../../../../etc")

	got, err := Resolve(root, "/a/b/etc/hosts")
	if err != nil {
		t.Fatalf("解決に失敗した: %v", err)
	}
	if got != "/etc/hosts" {
		t.Errorf("解決したパスが期待と異なる: got %q, want %q", got, "/etc/hosts")
	}

	// パスそのものの .. も、rootfs の / より上へ出ない。
	got, err = Resolve(root, "/../../etc/hosts")
	if err != nil {
		t.Fatalf("解決に失敗した: %v", err)
	}
	if got != "/etc/hosts" {
		t.Errorf("解決したパスが期待と異なる: got %q, want %q", got, "/etc/hosts")
	}
}

// TestResolveLoop は、シンボリックリンクの循環でエラーになることを確かめる。
func TestResolveLoop(t *testing.T) {
	root := t.TempDir()
	symlink(t, root, "a", "b")
	symlink(t, root, "b", "/a")

	if _, err := Resolve(root, "/a"); err == nil {
		t.Fatal("循環するシンボリックリンクでエラーにならなかった")
	}
}

// TestResolveSymlinkLimit は、シンボリックリンクを 40 回までたどり、41 回目でエラーにすることを確かめる。
func TestResolveSymlinkLimit(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "target", "", 0o644)
	// l0 -> target、l1 -> l0、…、l40 -> l39 の鎖を作る。lN をたどるとリンクを N+1 回たどる。
	symlink(t, root, "l0", "target")
	for i := 1; i <= 40; i++ {
		symlink(t, root, "l"+strconv.Itoa(i), "l"+strconv.Itoa(i-1))
	}

	// l39 は 40 回たどるので、解決できる。
	got, err := Resolve(root, "/l39")
	if err != nil {
		t.Fatalf("40 回のシンボリックリンクの解決に失敗した: %v", err)
	}
	if got != "/target" {
		t.Errorf("解決したパスが期待と異なる: got %q, want %q", got, "/target")
	}
	// l40 は 41 回たどるので、エラーになる。
	if _, err := Resolve(root, "/l40"); err == nil {
		t.Error("41 回のシンボリックリンクでエラーにならなかった")
	}
}

// TestResolveNotExist は、存在しないパスでエラーになり、そのエラーが fs.ErrNotExist を満たすことを確かめる。
func TestResolveNotExist(t *testing.T) {
	root := t.TempDir()
	mkdir(t, root, "usr/bin")
	// 壊れたリンク：/usr/bin/missing -> /nowhere。
	symlink(t, root, "usr/bin/missing", "/nowhere")

	for _, p := range []string{
		// 最後の要素が存在しない。
		"/usr/bin/none",
		// 途中の要素が存在しない。
		"/opt/bin/none",
		// リンク先が存在しない。
		"/usr/bin/missing",
	} {
		_, err := Resolve(root, p)
		if err == nil {
			t.Errorf("%s: 存在しないパスでエラーにならなかった", p)
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: エラーが fs.ErrNotExist を満たさない: %v", p, err)
		}
	}
}

// mapLookup は、links と files で表したファイルシステムを引く、ResolveFunc の探索関数を返す。
// links はシンボリックリンクのパスからリンク先への対応、files はシンボリックリンクではない項目のパスの集合である。
// どちらにもないパスには、fs.ErrNotExist を包んだエラーを返す。
func mapLookup(links map[string]string, files map[string]bool) func(string) (string, bool, error) {
	return func(q string) (string, bool, error) {
		if target, ok := links[q]; ok {
			return target, true, nil
		}
		if files[q] {
			return "", false, nil
		}
		return "", false, &fs.PathError{Op: "lookup", Path: q, Err: fs.ErrNotExist}
	}
}

// TestResolveFunc は、探索関数で表したファイルシステムの中で、存在しない要素を許す場合と許さない場合の解決を確かめる。
// 存在しない要素を許す解決は、bind の焼き込みでターゲットのパスを決めるのに使う（docs/design.md の「bind の焼き込み」）。
func TestResolveFunc(t *testing.T) {
	// /var/run -> /run、/etc/alt -> ../opt/alt、/loop -> /loop の構成である。/run と /opt はディレクトリとして存在する。
	links := map[string]string{"/var/run": "/run", "/etc/alt": "../opt/alt", "/loop": "/loop"}
	files := map[string]bool{"/var": true, "/run": true, "/etc": true, "/opt": true}
	lookup := mapLookup(links, files)

	tests := []struct {
		name         string
		p            string
		allowMissing bool
		want         string
		// wantNotExist は、fs.ErrNotExist を満たすエラーを期待することを表す。
		wantNotExist bool
		// wantLoop は、ErrTooManyLinks を期待することを表す。
		wantLoop bool
	}{
		// 存在しない要素を許すと、存在しない要素をシンボリックリンクではないものとしてたどる。
		{name: "許す：リンクの先の存在しない要素", p: "/var/run/x/y", allowMissing: true, want: "/run/x/y"},
		{name: "許す：途中から存在しない", p: "/srv/data/x", allowMissing: true, want: "/srv/data/x"},
		// 存在しない先を指す相対パスのリンクも、リンク先へたどってから続ける。
		{name: "許す：存在しない先を指すリンク", p: "/etc/alt/conf", allowMissing: true, want: "/opt/alt/conf"},
		{name: "許す：..", p: "/var/run/../x", allowMissing: true, want: "/x"},
		// 存在しない要素を許さないと、lookup のエラーをそのまま返す。
		{name: "許さない：存在しない要素", p: "/var/run/x", allowMissing: false, wantNotExist: true},
		{name: "許さない：存在する要素だけ", p: "/var/run", allowMissing: false, want: "/run"},
		// リンクの循環は、存在しない要素を許すかによらずエラーになる。
		{name: "許す：循環", p: "/loop/x", allowMissing: true, wantLoop: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveFunc(tt.p, lookup, tt.allowMissing)
			switch {
			case tt.wantNotExist:
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("fs.ErrNotExist を満たすエラーを期待したが、結果は %q, %v", got, err)
				}
			case tt.wantLoop:
				if !errors.Is(err, ErrTooManyLinks) {
					t.Errorf("ErrTooManyLinks を期待したが、結果は %q, %v", got, err)
				}
			default:
				if err != nil {
					t.Fatalf("解決に失敗した: %v", err)
				}
				if got != tt.want {
					t.Errorf("解決したパスが期待と異なる: got %q, want %q", got, tt.want)
				}
			}
		})
	}
}

// TestResolveLoopMessage は、Resolve のリンクの循環のエラーが、ResolveFunc に切り出す前と同じ文言であることを確かめる。
func TestResolveLoopMessage(t *testing.T) {
	root := t.TempDir()
	symlink(t, root, "a", "/a")
	_, err := Resolve(root, "/a")
	if want := `resolve "/a" in ` + root + ": too many levels of symbolic links"; err == nil || err.Error() != want {
		t.Errorf("エラーが期待と異なる: got %v, want %s", err, want)
	}
	if !errors.Is(err, ErrTooManyLinks) {
		t.Errorf("エラーが ErrTooManyLinks を満たさない: %v", err)
	}
}

// TestLookPath は、PATH に従ってコマンドを探す規則を確かめる。
func TestLookPath(t *testing.T) {
	root := t.TempDir()
	// 両方のディレクトリにある tool は、PATH の先頭の /first のものを返す。
	writeFile(t, root, "first/tool", "", 0o755)
	writeFile(t, root, "second/tool", "", 0o755)
	// noexec（実行ビットなし）、isdir（ディレクトリ）、broken（壊れたリンク）は、/first の候補を飛ばして /second のものを返す。
	writeFile(t, root, "first/noexec", "", 0o644)
	writeFile(t, root, "second/noexec", "", 0o755)
	mkdir(t, root, "first/isdir")
	writeFile(t, root, "second/isdir", "", 0o755)
	symlink(t, root, "first/broken", "/nowhere")
	writeFile(t, root, "second/broken", "", 0o755)
	// その他の実行ビットだけが立ったファイルも、実行できるものとして扱う。
	writeFile(t, root, "first/otheronly", "", 0o601)
	// シンボリックリンクのコマンド：/first/link -> /real/target。解決する前のパスを返す。
	writeFile(t, root, "real/target", "", 0o755)
	symlink(t, root, "first/link", "/real/target")
	// 相対パスの要素 rel は飛ばす。rootfs の中に rel/tool があっても、/second/tool を返す。
	writeFile(t, root, "rel/tool", "", 0o755)

	pathEnv := "/first:/second"
	tests := []struct {
		name    string
		file    string
		pathEnv string
		want    string
	}{
		{name: "先頭のディレクトリを優先する", file: "tool", pathEnv: pathEnv, want: "/first/tool"},
		{name: "実行ビットのないファイルを飛ばす", file: "noexec", pathEnv: pathEnv, want: "/second/noexec"},
		{name: "ディレクトリを飛ばす", file: "isdir", pathEnv: pathEnv, want: "/second/isdir"},
		{name: "壊れたリンクを飛ばす", file: "broken", pathEnv: pathEnv, want: "/second/broken"},
		{name: "その他の実行ビット", file: "otheronly", pathEnv: pathEnv, want: "/first/otheronly"},
		{name: "リンクは解決する前のパスを返す", file: "link", pathEnv: pathEnv, want: "/first/link"},
		// 空の要素と相対パスの要素を飛ばし、その後ろの絶対パスの要素で見つける。
		{name: "空の要素と相対パスの要素を飛ばす", file: "tool", pathEnv: "::rel:.:/second", want: "/second/tool"},
		// PATH の要素が / で終わっても、返すパスに / を重ねない。
		{name: "末尾の / のあるディレクトリ", file: "tool", pathEnv: "/second/", want: "/second/tool"},
		// / を含むコマンド名は、存在しなくても探索せずにそのまま返す。
		{name: "/ を含む絶対パス", file: "/no/such/cmd", pathEnv: pathEnv, want: "/no/such/cmd"},
		{name: "/ を含む相対パス", file: "./cmd", pathEnv: pathEnv, want: "./cmd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LookPath(root, tt.file, tt.pathEnv)
			if err != nil {
				t.Fatalf("探索に失敗した: %v", err)
			}
			if got != tt.want {
				t.Errorf("探索の結果が期待と異なる: got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLookPathDefault は、PATH が空のときに既定の PATH で探すことを確かめる。
func TestLookPathDefault(t *testing.T) {
	root := t.TempDir()
	// 既定の PATH では /usr/local/bin が /bin より前にある。
	writeFile(t, root, "bin/sh", "", 0o755)
	writeFile(t, root, "usr/local/bin/sh", "", 0o755)

	got, err := LookPath(root, "sh", "")
	if err != nil {
		t.Fatalf("探索に失敗した: %v", err)
	}
	if got != "/usr/local/bin/sh" {
		t.Errorf("探索の結果が期待と異なる: got %q, want %q", got, "/usr/local/bin/sh")
	}
}

// TestLookPathNotFound は、コマンドが見つからない場合のエラーが ErrNotFound を満たすことを確かめる。
func TestLookPathNotFound(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "bin/noexec", "", 0o644)
	writeFile(t, root, "rel/onlyrel", "", 0o755)

	for _, tt := range []struct {
		name    string
		file    string
		pathEnv string
	}{
		// どのディレクトリにもない。
		{name: "存在しない", file: "none", pathEnv: "/bin:/usr/bin"},
		// 実行ビットのないファイルしかない。
		{name: "実行できない", file: "noexec", pathEnv: "/bin"},
		// 相対パスの要素にしかない。
		{name: "相対パスの要素にしかない", file: "onlyrel", pathEnv: "rel"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LookPath(root, tt.file, tt.pathEnv)
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("エラーが ErrNotFound を満たさない: %v", err)
			}
		})
	}
}

// TestLookPathEmpty は、空のコマンド名でエラーになり、そのエラーが ErrNotFound ではないことを確かめる。
// internal/runner は ErrNotFound のときに終了コード 127 を選ぶので、コマンド名の誤りを ErrNotFound と区別する。
func TestLookPathEmpty(t *testing.T) {
	_, err := LookPath(t.TempDir(), "", "")
	if err == nil {
		t.Fatal("空のコマンド名でエラーにならなかった")
	}
	if errors.Is(err, ErrNotFound) {
		t.Errorf("空のコマンド名のエラーが ErrNotFound を満たす: %v", err)
	}
}
