package image

import (
	"archive/tar"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"github.com/Yasushi/ocicompose/internal/rootfs"
)

// このファイルは、bind の焼き込み（docs/design.md の「bind の焼き込み」）のうち、ホストのファイルを扱う処理である。
// ScanBindSource がソースを走査し、BakeLayer が走査の結果と平坦化したレイヤーから焼き込みのレイヤーを作る。

// BindEntryKind は、bind のソースの中の項目の種類である。
type BindEntryKind int

const (
	// BindRegular は通常のファイルである。
	BindRegular BindEntryKind = iota
	// BindDir はディレクトリである。
	BindDir
	// BindSymlink はシンボリックリンクである。
	BindSymlink
	// BindSpecial は、通常のファイル、ディレクトリ、シンボリックリンクのどれでもないもの（ソケット、名前付きパイプ、デバイス、fs.ModeIrregular）である。
	// イメージに複製できないので、焼き込まない。
	BindSpecial
	// BindWhiteout は、名前が .wh.（whiteoutPrefix）で始まる通常のファイル、ディレクトリ、シンボリックリンクである。
	// レイヤーに書くと、下のレイヤーの項目を消す whiteout として解釈されるので、焼き込まない。
	// 種類が BindSpecial に当たるものは、名前によらず BindSpecial にする。名前を変えても焼き込めないためである。
	BindWhiteout
)

// BindEntry は、ディレクトリのソースの中の 1 項目である。
type BindEntry struct {
	// Path は、ソースのディレクトリからの相対パスである。区切りは / である。
	Path string
	// Kind は項目の種類である。
	Kind BindEntryKind
	// Special は、Kind が BindSpecial のときの種類の名前（socket、named pipe、device、irregular file）である。それ以外では空である。
	Special string
}

// BindSource は、ScanBindSource が bind のソースを走査した結果である。
// 走査はファイルの中身を読まず、項目の名前と種類と、通常のファイルの大きさだけを集める。
type BindSource struct {
	// HostPath は、走査したソースのパスである（compose.Bind の HostPath）。シンボリックリンクを解決する前のパスである。
	HostPath string
	// Root は、焼き込むときに読むホストのパスである。
	// ディレクトリのソースでは、HostPath を filepath.EvalSymlinks で解決したディレクトリである。
	// ファイルのソースでは HostPath そのものであり、開くときにシンボリックリンクをたどる。
	Root string
	// Dir は、ソースがディレクトリ（シンボリックリンクならリンクの先がディレクトリ）かどうかである。
	Dir bool
	// Special は、ソースそのものが通常のファイルでもディレクトリでもない場合の種類の名前である。
	// 空でなければ、その bind は焼き込まない。Entries と Skipped は空である。
	Special string
	// Entries は、ディレクトリのソースの中で焼き込む項目（通常のファイル、ディレクトリ、シンボリックリンク）である。名前が .wh. で始まるものは含めない。
	// ソースのディレクトリそのものは含めない。filepath.WalkDir の順（名前のバイト列の順の深さ優先）に並ぶ。
	Entries []BindEntry
	// Skipped は、ディレクトリのソースの中で焼き込まない項目（BindSpecial と BindWhiteout）である。走査の順に並ぶ。
	// BindWhiteout のディレクトリの下の項目は含めない。
	Skipped []BindEntry
	// Size は、焼き込む通常のファイルの大きさの合計である。ファイルのソースでは、そのファイルの大きさである。
	Size int64
}

// ScanBindSource は、bind のソース hostPath を走査する。
//
// ソースは os.Stat で調べ、シンボリックリンクならリンクの先を対象にする。bind mount もリンクの先を mount するためである。
// ディレクトリなら、filepath.EvalSymlinks で解決したディレクトリを filepath.WalkDir でたどる。
// WalkDir は中のシンボリックリンクをたどらず、名前のバイト列の順に並べるので、ホストによらず同じ順序になる。
// 名前が .wh. で始まるディレクトリは、焼き込まない項目として 1 つだけ記録し、その下をたどらない。
// ソースのパスそのものの名前は判定しない。レイヤーにはターゲットの名前で書くためである。
//
// os.Stat、filepath.EvalSymlinks、WalkDir がたどる途中のディレクトリの読み込みと項目の情報の取得の失敗は、そのままエラーとして返す。
// 呼び出し側は、ソースのパスを compose.Load で確かめ終えているので、これらを compose ファイルの誤りではなくホストのファイルの状態による失敗として扱う。
func ScanBindSource(hostPath string) (*BindSource, error) {
	fi, err := os.Stat(hostPath)
	if err != nil {
		return nil, err
	}
	src := &BindSource{HostPath: hostPath}
	switch {
	case fi.Mode().IsRegular():
		src.Root = hostPath
		src.Size = fi.Size()
		return src, nil
	case fi.IsDir():
	default:
		src.Special = specialKind(fi.Mode())
		return src, nil
	}

	root, err := filepath.EvalSymlinks(hostPath)
	if err != nil {
		return nil, err
	}
	src.Root, src.Dir = root, true
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		e := BindEntry{Path: filepath.ToSlash(rel)}
		t := d.Type()
		// 種類の判定を名前の判定より先に行う。ソケットなどは名前を変えても焼き込めず、名前を変えるよう案内すると誤りになるためである。
		if !t.IsRegular() && !t.IsDir() && t&fs.ModeSymlink == 0 {
			e.Kind, e.Special = BindSpecial, specialKind(t)
			src.Skipped = append(src.Skipped, e)
			return nil
		}
		if strings.HasPrefix(d.Name(), whiteoutPrefix) {
			e.Kind = BindWhiteout
			src.Skipped = append(src.Skipped, e)
			if t.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		switch {
		case t.IsDir():
			e.Kind = BindDir
		case t&fs.ModeSymlink != 0:
			e.Kind = BindSymlink
		default:
			info, err := d.Info()
			if err != nil {
				return err
			}
			e.Kind = BindRegular
			src.Size += info.Size()
		}
		src.Entries = append(src.Entries, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return src, nil
}

// specialKind は、通常のファイル、ディレクトリ、シンボリックリンクのどれでもない種類 mode の名前を返す。
func specialKind(mode fs.FileMode) string {
	switch {
	case mode&fs.ModeSocket != 0:
		return "socket"
	case mode&fs.ModeNamedPipe != 0:
		return "named pipe"
	case mode&fs.ModeDevice != 0:
		return "device"
	default:
		return "irregular file"
	}
}

// Bake は、1 つのサービスに焼き込む 1 つの bind である。
type Bake struct {
	// Target は、compose ファイルに書いたターゲットを path.Clean したものである（compose.Bind の Target）。
	Target string
	// Source は、ScanBindSource の結果である。Special が空でなければならない。
	Source *BindSource
}

// nodeKind は、焼き込むときに見るファイルシステムの項目の種類である。
type nodeKind int

const (
	nodeDir nodeKind = iota
	nodeFile
	nodeSymlink
)

// fsNode は、焼き込むときに見るファイルシステムの 1 項目である。
// 平坦化したレイヤーの項目と、先に処理した bind が置いた項目の両方を表す。
type fsNode struct {
	kind nodeKind
	// link はシンボリックリンクのリンク先である。先に処理した bind が置いたシンボリックリンクでは、place がホストから読んだ値である。
	link string
	// origin は、先に処理した bind が置いた項目なら、その bind のソースのホストのパス（BindSource.HostPath）である。
	// 平坦化したレイヤーの項目では空である。衝突のエラーに添える。
	origin string
	// host は、焼き込む項目の属性と中身を読むホストのパスである。作った祖先のディレクトリと、平坦化したレイヤーの項目では空である。
	host string
	// follow は、host をシンボリックリンクをたどって読むかどうかである。ファイルのソースそのものだけが true である。
	follow bool
	// opaque は、この項目の直後に opaque whiteout を置くかどうかである。ディレクトリのソースそのものだけが true である。
	opaque bool
}

// bakeFS は、焼き込むときに見るファイルシステムである。
// 平坦化したレイヤーの項目 image の上に、先に処理した bind が置いた項目 baked を重ねる。
type bakeFS struct {
	// image は、平坦化したレイヤーの項目を、接頭辞を除いた / で始まるパスで引くものである。
	image map[string]fsNode
	// baked は、先に処理した bind が置いた項目である。レイヤーに書くのはこれらである。
	baked map[string]*fsNode
	// opaqueDirs は、ディレクトリのソースを置いたパスである。これらの下にある image の項目は、opaque whiteout で見えなくなる。
	opaqueDirs []string
}

// node は、パス p の項目を返す。baked を image より優先し、opaqueDirs の下の image の項目は見えないものとして扱う。
func (f *bakeFS) node(p string) (fsNode, bool) {
	if n, ok := f.baked[p]; ok {
		return *n, true
	}
	for _, d := range f.opaqueDirs {
		if isUnder(p, d) {
			return fsNode{}, false
		}
	}
	n, ok := f.image[p]
	return n, ok
}

// lookup は、rootfs.ResolveFunc に渡す探索関数である。
func (f *bakeFS) lookup(p string) (string, bool, error) {
	n, ok := f.node(p)
	if !ok {
		return "", false, fs.ErrNotExist
	}
	return n.link, n.kind == nodeSymlink, nil
}

// isUnder は、p が d の真の下にあるかを返す。p と d は / で始まる正規化したパスである。
func isUnder(p, d string) bool {
	if d == "/" {
		return p != "/"
	}
	return strings.HasPrefix(p, d+"/")
}

// BakeLayer は、平坦化したサービスのレイヤー flattened と、焼き込む bind の並び binds から、焼き込みのレイヤーを作る。
// prefix は flattened を平坦化したときの接頭辞（svc/<サービス名>）である。
// 2 つ目の戻り値は、binds の順に並べた、各 bind のターゲットをシンボリックリンクを解決して決めたパスである。ビルドのログに使う。
// binds が空なら、レイヤーを作らずに nil を返す。
//
// 各 bind のターゲットは、平坦化したレイヤーの項目に先に処理した bind が置いた項目を重ねたファイルシステムの中で、
// rootfs.ResolveFunc で（存在しない要素を作るディレクトリとして扱って）シンボリックリンクを解決して決める。
// runc が mount の先を、コンテナの rootfs の中でシンボリックリンクを解決して決めるのに合わせるためである。
// bind は、ターゲットの要素の数の少ない順に、同じなら binds の順に処理する。Docker が mount をターゲットの階層の浅い順に行うのに合わせるためである。
// あとに処理した bind は、解決したターゲットとその下にある、先に処理した bind の項目を置き換える。
//
// 次の場合はエラーにする。いずれも Docker では起動時に mount が失敗する組み合わせである。
//   - ターゲットの祖先がディレクトリでない。
//   - ソースがディレクトリで、ターゲットがディレクトリでない。ソースがファイルで、ターゲットがディレクトリである。
//   - ターゲットがサービスの rootfs の / に解決される。
//   - たどるシンボリックリンクが 40 個を超えた。
//
// 解決したターゲットの要素に .wh. で始まるものがある場合も、エラーにする。
// Docker では mount できるが、レイヤーに書くと whiteout として解釈され、イメージの無関係の項目が消えるためである。
//
// レイヤーには、bind が置いた項目と、ターゲットの祖先のうちイメージにも先の bind にもないディレクトリ（0755、所有者 0:0）を書く。
// イメージにある祖先のディレクトリは書かない。書くと、イメージのディレクトリのパーミッションと所有者を変えてしまうためである。
// ディレクトリのソースのターゲットの直後には opaque whiteout を置く。ファイルのソースには置かない。
// 項目の所有者は 0:0、更新時刻は Unix 時刻 0 にし、パーミッションはホストの Perm() に setuid、setgid、sticky を加えたものにする。
// シンボリックリンクのパーミッションは 0777 にし、リンク先は os.Readlink の値のまま書く。ホストのハードリンクは独立したファイルとして書く。
// 項目は、パスの要素ごとの深さ優先で、各階層の中では名前のバイト列の順に書く。
// これにより、同じソースの中身と同じイメージからは、ホストの更新時刻、所有者、inode、ソースの場所によらず、同じダイジェストのレイヤーができる。
//
// 返す v1.Layer は、読み出すたびに workDir の下に作った tar ファイル（bake-*.tar）を開く。失敗したときは作りかけのファイルを消す。
// エラーのメッセージにはサービス名を含めないので、呼び出し側が添える。
func BakeLayer(flattened v1.Layer, prefix string, binds []Bake, workDir string) (v1.Layer, []string, error) {
	if len(binds) == 0 {
		return nil, nil, nil
	}
	if err := validatePrefix(prefix); err != nil {
		return nil, nil, fmt.Errorf("bake: %w", err)
	}
	image, err := readImageNodes(flattened, prefix)
	if err != nil {
		return nil, nil, fmt.Errorf("read flattened layer of %s: %w", prefix, err)
	}
	f := &bakeFS{image: image, baked: map[string]*fsNode{}}

	order := make([]int, len(binds))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(strings.Count(binds[a].Target, "/"), strings.Count(binds[b].Target, "/"))
	})
	resolved := make([]string, len(binds))
	for _, i := range order {
		if resolved[i], err = f.place(binds[i]); err != nil {
			return nil, nil, err
		}
	}

	out, err := os.CreateTemp(workDir, "bake-*.tar")
	if err != nil {
		return nil, nil, fmt.Errorf("create bake layer file: %w", err)
	}
	p := out.Name()
	werr := f.write(out, prefix)
	if cerr := out.Close(); werr == nil && cerr != nil {
		werr = fmt.Errorf("close bake layer file: %w", cerr)
	}
	if werr != nil {
		// 作りかけた tar ファイルを消す。削除の失敗は返さない。呼び出し側が知るべきなのは、焼き込みに失敗した理由のほうだからである。
		_ = os.Remove(p)
		return nil, nil, werr
	}
	layer, err := tarball.LayerFromFile(p)
	if err != nil {
		_ = os.Remove(p)
		return nil, nil, fmt.Errorf("open bake layer file: %w", err)
	}
	return layer, resolved, nil
}

// readImageNodes は、平坦化したレイヤー flattened の項目を、接頭辞 prefix を除いた / で始まるパスで引くマップにして返す。
// 接頭辞の各階層のディレクトリそのものは含めない。
// ハードリンクとシンボリックリンク以外のディレクトリでない項目は、すべて nodeFile として扱う。種類の違いが焼き込みの判定に影響しないためである。
func readImageNodes(flattened v1.Layer, prefix string) (map[string]fsNode, error) {
	nodes := map[string]fsNode{}
	err := walkLayer(flattened, func(_ int, hdr *tar.Header, _ io.Reader) error {
		n, err := cleanName(hdr.Name)
		if err != nil {
			return err
		}
		rest, ok := strings.CutPrefix(n, prefix+"/")
		if !ok {
			return nil
		}
		node := fsNode{kind: nodeFile}
		switch hdr.Typeflag {
		case tar.TypeDir:
			node.kind = nodeDir
		case tar.TypeSymlink:
			node.kind, node.link = nodeSymlink, hdr.Linkname
		}
		nodes["/"+rest] = node
		return nil
	})
	return nodes, err
}

// place は、bind b のターゲットを解決し、衝突を確かめてから、b の項目を f.baked に置く。解決したターゲットを返す。
func (f *bakeFS) place(b Bake) (string, error) {
	src := b.Source
	resolved, err := rootfs.ResolveFunc(b.Target, f.lookup, true)
	switch {
	case errors.Is(err, rootfs.ErrTooManyLinks):
		return "", fmt.Errorf("cannot bake %s into %s: too many levels of symbolic links", src.HostPath, b.Target)
	case err != nil:
		return "", fmt.Errorf("cannot bake %s into %s: %w", src.HostPath, b.Target, err)
	case resolved == "/":
		return "", fmt.Errorf(`cannot bake %s into %s: the target resolves to "/"`, src.HostPath, b.Target)
	}
	desc := b.Target
	if resolved != b.Target {
		desc += " (resolved to " + resolved + ")"
	}
	// compose ファイルに書いたターゲットは internal/compose が検査済みだが、イメージか先の bind のシンボリックリンクをたどった先に、
	// .wh. で始まる名前が現れることがある。
	for _, name := range strings.Split(resolved, "/") {
		if strings.HasPrefix(name, whiteoutPrefix) {
			return "", fmt.Errorf("cannot bake %s into %s: %q is reserved for whiteouts in image layers", src.HostPath, desc, name)
		}
	}
	// comesFrom は、衝突の相手が先に処理した bind の項目なら、その bind のソースを示す文を返す。
	comesFrom := func(n fsNode) string {
		if n.origin == "" {
			return ""
		}
		return "; it comes from bind source " + n.origin
	}

	// 祖先を浅いほうから調べる。存在しない祖先は、焼き込みのレイヤーに作る。
	// ターゲットの解決は、ファイルの下の要素を存在しない要素として続けるので、祖先がディレクトリでなくても解決は終わる。そのためここで確かめる。
	var missing []string
	for _, a := range ancestors(resolved) {
		n, ok := f.node(a)
		switch {
		case !ok:
			missing = append(missing, a)
		case n.kind != nodeDir:
			return "", fmt.Errorf("cannot bake %s into %s: %s is not a directory%s", src.HostPath, desc, a, comesFrom(n))
		}
	}
	if n, ok := f.node(resolved); ok {
		switch {
		case src.Dir && n.kind != nodeDir:
			return "", fmt.Errorf("cannot bake directory %s into %s: the target is not a directory%s", src.HostPath, desc, comesFrom(n))
		case !src.Dir && n.kind == nodeDir:
			return "", fmt.Errorf("cannot bake file %s into %s: the target is a directory%s", src.HostPath, desc, comesFrom(n))
		}
	}

	// 先に処理した bind が、解決したターゲットとその下に置いた項目を捨てる。Docker でも、あとの mount が先の mount の一部を隠すためである。
	for p := range f.baked {
		if p == resolved || isUnder(p, resolved) {
			delete(f.baked, p)
		}
	}
	f.opaqueDirs = slices.DeleteFunc(f.opaqueDirs, func(d string) bool { return d == resolved || isUnder(d, resolved) })

	for _, a := range missing {
		f.baked[a] = &fsNode{kind: nodeDir, origin: src.HostPath}
	}
	if !src.Dir {
		f.baked[resolved] = &fsNode{kind: nodeFile, origin: src.HostPath, host: src.Root, follow: true}
		return resolved, nil
	}
	f.baked[resolved] = &fsNode{kind: nodeDir, origin: src.HostPath, host: src.Root, opaque: true}
	f.opaqueDirs = append(f.opaqueDirs, resolved)
	for _, e := range src.Entries {
		n := &fsNode{origin: src.HostPath, host: filepath.Join(src.Root, filepath.FromSlash(e.Path))}
		switch e.Kind {
		case BindDir:
			n.kind = nodeDir
		case BindSymlink:
			// 先に置いたシンボリックリンクは、あとの bind のターゲットの解決でたどるので、ここでリンク先を読む。
			// レイヤーにもこの値を書き、解決に使ったリンク先と書いたリンク先が食い違わないようにする。
			link, err := os.Readlink(n.host)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return "", fmt.Errorf("bind source %s changed during the build: %s no longer exists", src.HostPath, n.host)
			case err != nil:
				return "", fmt.Errorf("read bind source %s: %w", n.host, err)
			}
			n.kind, n.link = nodeSymlink, link
		default:
			n.kind = nodeFile
		}
		f.baked[path.Join(resolved, e.Path)] = n
	}
	return resolved, nil
}

// ancestors は、/ で始まる正規化したパス p の祖先を、/ と p 自身を除いて浅い順に返す（/a/b/c なら /a と /a/b）。
func ancestors(p string) []string {
	var out []string
	for a := path.Dir(p); a != "/"; a = path.Dir(a) {
		out = append(out, a)
	}
	slices.Reverse(out)
	return out
}

// comparePaths は、/ で始まるパス a と b を、パスの要素ごとに名前のバイト列で比べる。
// 祖先は子孫より前に並ぶので、この順に並べると、ディレクトリの項目のあとに、その下の項目が深さ優先で続く。
func comparePaths(a, b string) int {
	as := strings.Split(strings.TrimPrefix(a, "/"), "/")
	bs := strings.Split(strings.TrimPrefix(b, "/"), "/")
	for i := 0; i < len(as) && i < len(bs); i++ {
		if c := strings.Compare(as[i], bs[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}

// bakeEpoch は、焼き込む項目の更新時刻である。
var bakeEpoch = time.Unix(0, 0)

// write は、f.baked の項目を prefix の下に移して、w に PAX 形式の tar として書く。順序は comparePaths の順である。
func (f *bakeFS) write(w io.Writer, prefix string) error {
	paths := make([]string, 0, len(f.baked))
	for p := range f.baked {
		paths = append(paths, p)
	}
	slices.SortFunc(paths, comparePaths)

	tw := tar.NewWriter(w)
	for _, p := range paths {
		n := f.baked[p]
		name := path.Join(prefix, strings.TrimPrefix(p, "/"))
		if err := writeBakedNode(tw, name, n); err != nil {
			return err
		}
		if n.opaque {
			hdr := &tar.Header{
				Typeflag: tar.TypeReg,
				Name:     path.Join(name, opaqueWhiteout),
				Mode:     0o644,
				ModTime:  bakeEpoch,
				Format:   tar.FormatPAX,
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return fmt.Errorf("write bake layer: %w", err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("write bake layer: %w", err)
	}
	return nil
}

// writeBakedNode は、焼き込む項目 n を name の名前で tw に書く。
// 属性と中身はホストから読み直す。走査のあとに種類が変わった場合、消えた場合、ファイルが書く途中で短くなった場合は、ソースが変わったとしてエラーにする。
// 検出するのはこれらだけであり、ファイルが伸びた場合と大きさを変えずに中身が変わった場合は検出しない（writeBakedFile を参照）。
func writeBakedNode(tw *tar.Writer, name string, n *fsNode) error {
	hdr := &tar.Header{Name: name, ModTime: bakeEpoch, Format: tar.FormatPAX}
	changed := func(format string, args ...any) error {
		return fmt.Errorf("bind source %s changed during the build: %s", n.origin, fmt.Sprintf(format, args...))
	}
	if n.host == "" {
		// イメージにも先の bind にもない祖先のディレクトリである。runc が mount の先のディレクトリを 0755 で作るのに合わせる。
		hdr.Typeflag, hdr.Name, hdr.Mode = tar.TypeDir, name+"/", 0o755
		return writeHeader(tw, hdr)
	}

	if n.kind == nodeFile {
		return writeBakedFile(tw, hdr, n, changed)
	}
	fi, err := os.Lstat(n.host)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return changed("%s no longer exists", n.host)
	case err != nil:
		return fmt.Errorf("read bind source %s: %w", n.host, err)
	}
	switch n.kind {
	case nodeDir:
		if !fi.IsDir() {
			return changed("%s is no longer a directory", n.host)
		}
		hdr.Typeflag, hdr.Name, hdr.Mode = tar.TypeDir, name+"/", tarMode(fi.Mode())
	case nodeSymlink:
		if fi.Mode()&fs.ModeSymlink == 0 {
			return changed("%s is no longer a symbolic link", n.host)
		}
		// リンク先は、ターゲットの解決に使った値（place が読んだ値）を書く。
		// シンボリックリンクのパーミッションは macOS と Linux で異なり、意味も持たないので、ホストによらず同じ値にする。
		hdr.Typeflag, hdr.Linkname, hdr.Mode = tar.TypeSymlink, n.link, 0o777
	}
	return writeHeader(tw, hdr)
}

// writeBakedFile は、焼き込む通常のファイル n を、ヘッダー hdr（名前と更新時刻を設定済み）で tw に書く。changed はソースが変わったエラーを作る。
//
// ファイルを開いてから Stat して通常のファイルであることを確かめ、その大きさで書く。開く前にも種類を確かめ、名前付きパイプなどを開いて止まるのを避ける。
// ファイルを開けない場合と、中身を読めない場合は、read bind source file のエラーにする。
// Stat の大きさを読み切る前に EOF になった（書く途中で短くなった）場合は、ソースが変わったエラーにする。
// Stat のあとで伸びた場合は、ファイルの先頭から Stat の大きさだけを書き、エラーにしない。tar のヘッダーに書いた大きさと中身を一致させるためである。
func writeBakedFile(tw *tar.Writer, hdr *tar.Header, n *fsNode, changed func(string, ...any) error) error {
	stat := os.Lstat
	if n.follow {
		stat = os.Stat
	}
	fi, err := stat(n.host)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return changed("%s no longer exists", n.host)
	case err != nil:
		return fmt.Errorf("read bind source file %s: %w", n.host, err)
	case !fi.Mode().IsRegular():
		return changed("%s is no longer a regular file", n.host)
	}
	file, err := os.Open(n.host)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return changed("%s no longer exists", n.host)
	case err != nil:
		return fmt.Errorf("read bind source file %s: %w", n.host, err)
	}
	defer func() { _ = file.Close() }()
	fi, err = file.Stat()
	switch {
	case err != nil:
		return fmt.Errorf("read bind source file %s: %w", n.host, err)
	case !fi.Mode().IsRegular():
		return changed("%s is no longer a regular file", n.host)
	}
	hdr.Typeflag, hdr.Mode, hdr.Size = tar.TypeReg, tarMode(fi.Mode()), fi.Size()
	if err = writeHeader(tw, hdr); err != nil {
		return err
	}
	// 読み込みの失敗と書き込みの失敗を分けるために、読み込みのエラーを記録する。
	r := &errReader{r: file}
	written, err := io.CopyN(tw, r, fi.Size())
	switch {
	case r.err != nil && !errors.Is(r.err, io.EOF):
		return fmt.Errorf("read bind source file %s: %w", n.host, r.err)
	case errors.Is(err, io.EOF):
		return changed("%s is shorter than expected (%d of %d bytes)", n.host, written, fi.Size())
	case err != nil:
		return fmt.Errorf("write bake layer: %w", err)
	}
	return nil
}

// errReader は、r から読んだときの最後のエラーを err に記録する io.Reader である。
type errReader struct {
	r   io.Reader
	err error
}

func (e *errReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil {
		e.err = err
	}
	return n, err
}

// writeHeader は、hdr を所有者 0:0 にして tw に書く。
func writeHeader(tw *tar.Writer, hdr *tar.Header) error {
	hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("write bake layer: %w", err)
	}
	return nil
}

// tarMode は、ホストの mode を tar のヘッダーのパーミッションに変える。Perm() に setuid、setgid、sticky のビットを加える。
func tarMode(mode fs.FileMode) int64 {
	m := int64(mode.Perm())
	if mode&fs.ModeSetuid != 0 {
		m |= 0o4000
	}
	if mode&fs.ModeSetgid != 0 {
		m |= 0o2000
	}
	if mode&fs.ModeSticky != 0 {
		m |= 0o1000
	}
	return m
}
