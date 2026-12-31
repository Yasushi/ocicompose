package image

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"github.com/Yasushi/ocicompose/internal/rootfs"
)

// whiteout に関する名前と名前の接頭辞である（OCI image-spec の「Whiteouts」）。
const (
	// whiteoutPrefix は、下のレイヤーの同名の項目を消す whiteout の接頭辞である。
	whiteoutPrefix = ".wh."
	// opaqueWhiteout は、下のレイヤーにある、同じディレクトリの下のすべての項目を消す whiteout の名前である。
	opaqueWhiteout = ".wh..wh..opq"
	// aufsMetaPrefix は、AUFS が最上位に置くメタデータ（.wh..wh.plnk など）の名前の接頭辞である。
	// docker のレイヤーの適用と同じく、最上位のこの名前の項目とその下の項目は読み飛ばす。
	aufsMetaPrefix = ".wh..wh."
)

// prefixDirMode は、接頭辞の各階層のディレクトリのパーミッションである。
const prefixDirMode = 0o755

// entry は入力のレイヤーの 1 項目である。
// whiteout、AUFS のメタデータ、PAX のグローバルヘッダー、レイヤーの最上位のディレクトリは含めない。
type entry struct {
	// layer は項目を含むレイヤーの添字である。img.Layers() の順（土台のレイヤーが 0）で数える。
	layer int
	// index はレイヤーの tar の中での項目の順番である。whiteout と PAX のグローバルヘッダーも数える。
	index int
	// name は正規化した項目の名前である。接頭辞は付けていない。
	name string
	// linkname は、ハードリンクのリンク先を正規化した名前である。ハードリンク以外では空である。
	linkname string
	// hdr は入力の tar のヘッダーである。
	hdr *tar.Header
}

// layerInfo は、1 枚のレイヤーの tar のヘッダーから読んだ項目と whiteout である。
type layerInfo struct {
	// entries は項目を tar の中の順に並べたものである。
	entries []*entry
	// byName は、名前ごとの項目を tar の中の順に並べたものである。
	byName map[string][]*entry
	// whTree は、.wh.<名前> が消す名前から、その whiteout の tar の中の順番への対応である。
	// 同じ名前を消す whiteout が複数あれば、最初の whiteout の順番を持つ。
	whTree map[string]int
	// whBelow は、.wh..wh..opq を置いたディレクトリの名前から、その whiteout の tar の中の順番への対応である。
	// 同じディレクトリの whiteout が複数あれば、最初の whiteout の順番を持つ。
	whBelow map[string]int
}

// hides は、このレイヤーが、より下のレイヤーにある名前 n の項目を隠すかを返す。
//
// before が 0 以上なら、tar の中の順番が before より前の whiteout と項目だけを見る。
// ハードリンクを作る時点で、そのハードリンクより前に適用された whiteout と項目だけを数えるためである。
// before が負なら、すべての whiteout と項目を見る。
//
// 次のいずれかに当たれば隠す。
//   - .wh.<名前> が、n か n の祖先を指す。
//   - .wh..wh..opq が、n の祖先のディレクトリにある。
//   - n の祖先と同じ名前で、ディレクトリではない項目がある。
//     tar の展開では、ディレクトリではない項目が同じ名前の既存のディレクトリを中身ごと置き換えるためである。
//     その後ろに同じ名前のディレクトリの項目があっても、置き換えで消えた下のレイヤーの項目は戻らない。
func (li *layerInfo) hides(n string, before int) bool {
	// counted は、tar の中の順番が index の whiteout か項目を before の条件で数えるかを返す。
	counted := func(index int) bool { return before < 0 || index < before }
	// applies は、m の鍵 k の whiteout があり、before の条件で数える whiteout であるかを返す。
	applies := func(m map[string]int, k string) bool {
		index, ok := m[k]
		return ok && counted(index)
	}
	// replaces は、before の条件で数える項目のうち、名前が a でディレクトリではないものがあるかを返す。
	replaces := func(a string) bool {
		return slices.ContainsFunc(li.byName[a], func(e *entry) bool {
			return counted(e.index) && e.hdr.Typeflag != tar.TypeDir
		})
	}
	if applies(li.whTree, n) {
		return true
	}
	for a := path.Dir(n); ; a = path.Dir(a) {
		if applies(li.whTree, a) || applies(li.whBelow, a) || replaces(a) {
			return true
		}
		if a == "." {
			return false
		}
	}
}

// copyOp は、平坦化したレイヤーに中身ごと書く 1 項目である。
type copyOp struct {
	// src は中身と属性を読む入力の項目である。
	src *entry
	// name は出力の名前である。接頭辞は付けていない。
	// src の名前と異なるのは、src が最終的なファイルシステムに残らず、src を指すハードリンクを通常のファイルとして書く場合である。
	name string
}

// linkOp は、平坦化したレイヤーにハードリンクとして書く 1 項目である。
type linkOp struct {
	// e は入力のハードリンクの項目である。
	e *entry
	// target は出力のリンク先の名前である。接頭辞は付けていない。
	target string
}

// plan は、平坦化したレイヤーに書く内容である。
type plan struct {
	// copies は、中身ごと書く項目をレイヤーごとに、src の tar の中の順に並べたものである。
	copies [][]copyOp
	// links は、ハードリンクとして書く項目を、土台のレイヤーから順に、レイヤーの中では tar の中の順に並べたものである。
	links []linkOp
}

// Flatten は img の全レイヤーを重ねた最終的なファイルシステムを求め、各項目を prefix の下に移した 1 枚のレイヤーを返す。
//
// whiteout（.wh.<名前> と .wh..wh..opq）は、それを含むレイヤーより下のレイヤーの項目に適用し、出力には含めない。
// 出力の先頭には prefix の各階層のディレクトリを置き、ハードリンクの項目はハードリンク以外のすべての項目のあとに置く。
// 項目の属性（パーミッション、所有者、更新時刻、PAX のレコード）は入力のまま残す。
// シンボリックリンクのリンク先は変えない。ハードリンクのリンク先には prefix を付ける。
//
// ハードリンクのリンク先は、そのハードリンクを作る時点のファイルシステムで解決する。
// その時点のリンク先が、上のレイヤーで消されるか上書きされて最終的なファイルシステムに残らない場合は、
// ハードリンクを、その時点のリンク先の中身と属性を持つ通常のファイルとして書く。
// docker のレイヤーの適用では、ハードリンクはリンク先のその時点の中身を共有し、あとでリンク先の名前が消されても中身は残るためである。
// 出力する項目の順序は、入力のレイヤーの中の順序だけで決まる。
// そのため、同じ入力からは同じダイジェストのレイヤーができる。
//
// 祖先にシンボリックリンクがある項目（例：下のレイヤーの lib -> usr/lib と、上のレイヤーの lib/x.so）はエラーにする。
// docker のレイヤーの適用はシンボリックリンクをたどって書き込むが、Flatten はシンボリックリンクを解決しない。
// 名前をそのまま出力すると、統合イメージを展開するときに絶対パスのシンボリックリンクをたどり、prefix の外に書き込みうる。
//
// prefix は "svc/db" のような、正規化済みの相対パスでなければならない。
// 返す v1.Layer は、読み出すたびに workDir の下に作った tar ファイルを開く。
// そのため、workDir は統合イメージを書き出し終えるまで消してはならない。
// 平坦化に失敗したときは、作りかけた tar ファイルを消す。
func Flatten(img v1.Image, prefix, workDir string) (v1.Layer, error) {
	if err := validatePrefix(prefix); err != nil {
		return nil, fmt.Errorf("flatten: %w", err)
	}
	layers, err := img.Layers()
	if err != nil {
		return nil, fmt.Errorf("flatten into %s: list layers: %w", prefix, err)
	}
	pl, err := resolve(layers)
	if err != nil {
		return nil, fmt.Errorf("flatten into %s: %w", prefix, err)
	}

	f, err := os.CreateTemp(workDir, "flatten-*.tar")
	if err != nil {
		return nil, fmt.Errorf("flatten into %s: create layer file: %w", prefix, err)
	}
	p := f.Name()
	werr := writeFlattened(f, layers, pl, prefix)
	if cerr := f.Close(); werr == nil && cerr != nil {
		werr = fmt.Errorf("close layer file: %w", cerr)
	}
	if werr != nil {
		// 作りかけた tar ファイルを消す。
		// 削除の失敗は返さない。呼び出し側が知るべきなのは、削除の失敗より、平坦化に失敗した理由のほうだからである。
		_ = os.Remove(p)
		return nil, fmt.Errorf("flatten into %s: %w", prefix, werr)
	}

	layer, err := tarball.LayerFromFile(p)
	if err != nil {
		_ = os.Remove(p)
		return nil, fmt.Errorf("flatten into %s: open layer file: %w", prefix, err)
	}
	return layer, nil
}

// validatePrefix は、prefix が空でない、正規化済みの相対パスで、上の階層を指さないことを確かめる。
// Flatten と BakeLayer の両方から呼ぶので、エラーのメッセージには処理の名前を含めない。呼び出し側が添える。
func validatePrefix(prefix string) error {
	switch {
	case prefix == "":
		return errors.New("empty prefix")
	case path.IsAbs(prefix):
		return fmt.Errorf("prefix %q is absolute", prefix)
	case path.Clean(prefix) != prefix:
		return fmt.Errorf("prefix %q is not clean", prefix)
	case prefix == "." || prefix == ".." || strings.HasPrefix(prefix, "../"):
		return fmt.Errorf("prefix %q points outside the layer root", prefix)
	}
	return nil
}

// resolve は全レイヤーのヘッダーを読み、平坦化したレイヤーに書く内容を求める。
func resolve(layers []v1.Layer) (*plan, error) {
	infos, err := readLayerInfos(layers)
	if err != nil {
		return nil, err
	}
	final := finalEntries(infos)
	if err := validateAncestors(final); err != nil {
		return nil, err
	}
	return makePlan(infos, final)
}

// readLayerInfos は、layers の全レイヤーのヘッダーを読み、項目と whiteout を layers と同じ順に返す。
func readLayerInfos(layers []v1.Layer) ([]*layerInfo, error) {
	infos := make([]*layerInfo, len(layers))
	for i, l := range layers {
		info, err := readLayerInfo(l, i)
		if err != nil {
			return nil, fmt.Errorf("read layer %d: %w", i, err)
		}
		infos[i] = info
	}
	return infos, nil
}

// readLayerInfo は layer の tar のヘッダーを読み、項目と whiteout を集める。li はレイヤーの添字である。
func readLayerInfo(layer v1.Layer, li int) (*layerInfo, error) {
	info := &layerInfo{
		byName:  map[string][]*entry{},
		whTree:  map[string]int{},
		whBelow: map[string]int{},
	}
	err := walkLayer(layer, func(index int, hdr *tar.Header, _ io.Reader) error {
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			// PAX のグローバルヘッダーはファイルシステムの項目ではない。
			return nil
		}
		n, err := cleanName(hdr.Name)
		if err != nil {
			return err
		}
		dir, base := path.Split(n)
		dir = path.Clean(dir)
		switch {
		case base == opaqueWhiteout:
			if _, ok := info.whBelow[dir]; !ok {
				info.whBelow[dir] = index
			}
			return nil
		case strings.HasPrefix(n, aufsMetaPrefix):
			// 最上位の AUFS のメタデータとその下の項目である。
			return nil
		case strings.HasPrefix(base, whiteoutPrefix):
			target := strings.TrimPrefix(base, whiteoutPrefix)
			// "." と ".." を対象にすると、whiteout を置いたディレクトリやその親の下の項目をすべて消すことになる。
			// tar の展開ではこの名前のファイルを作れないので、壊れたレイヤーとしてエラーにする。
			if target == "" || target == "." || target == ".." {
				return fmt.Errorf("invalid whiteout %q", hdr.Name)
			}
			t := path.Join(dir, target)
			if _, ok := info.whTree[t]; !ok {
				info.whTree[t] = index
			}
			return nil
		}
		if n == "." {
			// レイヤーの最上位のディレクトリそのものは出力しない。
			return nil
		}
		e := &entry{layer: li, index: index, name: n, hdr: hdr}
		if hdr.Typeflag == tar.TypeLink {
			if e.linkname, err = cleanName(hdr.Linkname); err != nil {
				return fmt.Errorf("hard link %q: %w", hdr.Name, err)
			}
		}
		info.entries = append(info.entries, e)
		info.byName[n] = append(info.byName[n], e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return info, nil
}

// finalEntries は、全レイヤーを重ねた最終的なファイルシステムに残る項目を、
// 土台のレイヤーから順に、レイヤーの中では tar の中の順に並べて返す。
//
// 上のレイヤー（添字の大きいレイヤー）から順に見る。
// 項目は、より上のレイヤーに同じ名前の項目があるか、より上のレイヤーに隠されていれば残らない。
// 同じレイヤーに同じ名前の項目が複数あれば、tar の展開と同じく後の項目だけが残る。
// whiteout は、それを含むレイヤーより下のレイヤーの項目にだけ適用する。
func finalEntries(infos []*layerInfo) []*entry {
	decided := map[string]bool{}
	perLayer := make([][]*entry, len(infos))
	for li := len(infos) - 1; li >= 0; li-- {
		info := infos[li]
		var kept []*entry
		for _, e := range info.entries {
			if decided[e.name] {
				continue
			}
			if same := info.byName[e.name]; same[len(same)-1] != e {
				continue
			}
			if hiddenByUpper(infos, li, e.name) {
				continue
			}
			kept = append(kept, e)
		}
		for _, e := range kept {
			decided[e.name] = true
		}
		perLayer[li] = kept
	}
	var out []*entry
	for _, kept := range perLayer {
		out = append(out, kept...)
	}
	return out
}

// hiddenByUpper は、レイヤー li の名前 n の項目が、li より上のいずれかのレイヤーに隠されるかを返す。
func hiddenByUpper(infos []*layerInfo, li int, n string) bool {
	for m := li + 1; m < len(infos); m++ {
		if infos[m].hides(n, -1) {
			return true
		}
	}
	return false
}

// validateAncestors は、最終的なファイルシステムの項目の祖先に、ディレクトリではない項目がないことを確かめる。
// そのような項目を含む tar は展開できない。
//
// 祖先のディレクトリの項目がない項目は許す。
// tar の展開では、ない祖先のディレクトリは暗黙に作られるためである。
func validateAncestors(final []*entry) error {
	byName := make(map[string]*entry, len(final))
	for _, e := range final {
		byName[e.name] = e
	}
	for _, e := range final {
		for a := path.Dir(e.name); a != "."; a = path.Dir(a) {
			if p, ok := byName[a]; ok && p.hdr.Typeflag != tar.TypeDir {
				return fmt.Errorf("parent %q of %q is not a directory", a, e.name)
			}
		}
	}
	return nil
}

// makePlan は、最終的なファイルシステムの項目 final から、平坦化したレイヤーに書く内容を求める。
//
// 同じ通常のファイル（入力の 1 項目）を中身として共有する項目の組ごとに、最初の項目だけを中身ごと書き、
// 残りの項目をその最初の項目へのハードリンクとして書く。
// 組の最初の項目は、中身の元の項目が最終的なファイルシステムに残っていればその項目であり、
// 残っていなければ、その項目を指すハードリンクのうち final の順で最初のものである。
func makePlan(infos []*layerInfo, final []*entry) (*plan, error) {
	pl := &plan{copies: make([][]copyOp, len(infos))}
	// primary は、中身の元の項目から、その中身を書く出力の名前への対応である。
	primary := map[*entry]string{}
	for _, e := range final {
		src := e
		if e.hdr.Typeflag == tar.TypeLink {
			var err error
			if src, err = linkSource(infos, e); err != nil {
				return nil, err
			}
		}
		if target, ok := primary[src]; ok {
			pl.links = append(pl.links, linkOp{e: e, target: target})
			continue
		}
		// ハードリンクの中身の元の項目は、そのハードリンクより前（下のレイヤーか、同じレイヤーの前の位置）にある。
		// そのため、中身の元の項目が final に含まれるなら、その項目は e として先に現れ、ここで primary に入る。
		primary[src] = e.name
		pl.copies[src.layer] = append(pl.copies[src.layer], copyOp{src: src, name: e.name})
	}
	for _, ops := range pl.copies {
		slices.SortFunc(ops, func(a, b copyOp) int { return a.src.index - b.src.index })
	}
	return pl, nil
}

// linkSource は、ハードリンクの項目 e が中身を共有する通常のファイルの項目を返す。
// リンク先がハードリンクなら、通常のファイルに達するまでたどる。
func linkSource(infos []*layerInfo, e *entry) (*entry, error) {
	cur := e
	for cur.hdr.Typeflag == tar.TypeLink {
		t, err := linkTarget(infos, cur)
		if err != nil {
			return nil, err
		}
		cur = t
	}
	if cur.hdr.Typeflag != tar.TypeReg {
		// シンボリックリンクやデバイスなど、通常のファイルでない項目を指すハードリンクは、
		// Linux の link(2) でも Docker のレイヤーの適用でも作れるが、ここではエラーにする。
		// このパッケージは、ハードリンクの項目を、リンク先の通常のファイルと中身を共有するものとして扱うためである。
		// 平坦化の出力では、リンク先が最終的なファイルシステムに残らないハードリンクを、リンク先の中身を持つ通常のファイルとして書く。
		// 焼き込み（readImageNodes）と MergedFS も、ハードリンクの項目をシンボリックリンクとして解決しない。
		// 受け付けるには、これらがリンク先の種類を保って扱うように、平坦化の出力の作りから変える必要がある。
		return nil, fmt.Errorf("hard link %q points to %q, which is not a regular file", e.name, cur.name)
	}
	return cur, nil
}

// linkTarget は、ハードリンクの項目 l を作る時点で、リンク先の名前にある項目を返す。
//
// リンク先の祖先にシンボリックリンクがあれば、その時点のファイルシステムで解決してから探す。
// docker のレイヤーの適用はリンク先のパスで link(2) を呼ぶので、カーネルが祖先のシンボリックリンクをたどるためである。
// リンク先そのものがシンボリックリンクの場合はたどらない。link(2) も最後の要素はたどらない。
//
// どこにもなければ、tar の展開でハードリンクを作れないのでエラーにする。
func linkTarget(infos []*layerInfo, l *entry) (*entry, error) {
	// lookup は、rootfs.ResolveFunc に渡す探索関数である。l を作る時点で見えている項目で答える。
	lookup := func(q string) (string, bool, error) {
		e := entryAt(infos, l, strings.TrimPrefix(q, "/"))
		switch {
		case e == nil:
			return "", false, fs.ErrNotExist
		case e.hdr.Typeflag == tar.TypeSymlink:
			return e.hdr.Linkname, true, nil
		}
		return "", false, nil
	}
	// 項目のない祖先は、tar の展開で暗黙に作られるディレクトリとして扱う。
	dir, err := rootfs.ResolveFunc("/"+path.Dir(l.linkname), lookup, true)
	if err != nil {
		return nil, fmt.Errorf("hard link %q points to %q: resolve parent: %w", l.name, l.linkname, err)
	}
	t := strings.TrimPrefix(path.Join(dir, path.Base(l.linkname)), "/")
	if e := entryAt(infos, l, t); e != nil {
		return e, nil
	}
	return nil, fmt.Errorf("hard link %q points to %q, which does not exist when the link is created", l.name, l.linkname)
}

// entryAt は、ハードリンクの項目 l を作る時点で、名前 n にある項目を返す。なければ nil を返す。
//
// 次の順に探す。
//  1. l と同じレイヤーで、l より前にある同じ名前の項目のうち、最後のもの。
//  2. l より下のレイヤーで、その時点で見えている項目。
//     下のレイヤーの項目を隠すのは、l と同じレイヤーで l より前にある whiteout とディレクトリではない項目と、
//     途中のレイヤーの whiteout とディレクトリではない項目である。
func entryAt(infos []*layerInfo, l *entry, n string) *entry {
	same := infos[l.layer].byName[n]
	for i := len(same) - 1; i >= 0; i-- {
		if same[i].index < l.index {
			return same[i]
		}
	}
	if infos[l.layer].hides(n, l.index) {
		return nil
	}
	for k := l.layer - 1; k >= 0; k-- {
		if es := infos[k].byName[n]; len(es) > 0 {
			return es[len(es)-1]
		}
		if infos[k].hides(n, -1) {
			return nil
		}
	}
	return nil
}

// cleanName は tar の項目の名前を正規化する。
//
// 先頭の "/" と "./" を除いて path.Clean で正規化する。
// 正規化した結果が ".." で始まる名前はエラーにする。
// そのような名前を含むレイヤーは壊れている。
// 名前を rootfs の中に収めて続けると、別のファイルを上書きしうる。
func cleanName(name string) (string, error) {
	// path.Clean は先頭の "./" を除く。空の名前とレイヤーの最上位のディレクトリは "." になる。
	n := path.Clean(strings.TrimLeft(name, "/"))
	if n == ".." || strings.HasPrefix(n, "../") {
		return "", fmt.Errorf("entry name %q points outside the layer root", name)
	}
	return n, nil
}

// writeFlattened は、pl の内容を prefix の下に移して w に PAX 形式の tar として書く。
//
// 書く順序は、prefix の各階層のディレクトリ、中身ごと書く項目、ハードリンクの項目である。
// 中身ごと書く項目とハードリンクの項目は、それぞれ土台のレイヤーから順に書き、レイヤーの中では tar の中の順に書く。
// 下のレイヤーから書くと、親のディレクトリの項目が子の項目より先に出ることが多い。
// ただし、上のレイヤーで属性を変えたディレクトリの項目は、下のレイヤーにある子の項目より後に出る。
func writeFlattened(w io.Writer, layers []v1.Layer, pl *plan, prefix string) error {
	tw := tar.NewWriter(w)

	// prefix の各階層のディレクトリを、浅い階層から順に置く。
	parts := strings.Split(prefix, "/")
	for i := range parts {
		hdr := &tar.Header{
			Typeflag: tar.TypeDir,
			Name:     strings.Join(parts[:i+1], "/") + "/",
			Mode:     prefixDirMode,
			ModTime:  time.Unix(0, 0),
			Format:   tar.FormatPAX,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return fmt.Errorf("write prefix directory %s: %w", hdr.Name, err)
		}
	}

	for li, ops := range pl.copies {
		if len(ops) == 0 {
			continue
		}
		next := 0
		err := walkLayer(layers[li], func(index int, hdr *tar.Header, r io.Reader) error {
			if next == len(ops) || ops[next].src.index != index {
				return nil
			}
			op := ops[next]
			next++
			if hdr.Name != op.src.hdr.Name {
				return fmt.Errorf("entry %d changed between reads: %q != %q", index, hdr.Name, op.src.hdr.Name)
			}
			if err := tw.WriteHeader(outputHeader(op.src.hdr, op.name, "", prefix)); err != nil {
				return fmt.Errorf("write header of %q: %w", op.name, err)
			}
			if _, err := io.Copy(tw, r); err != nil {
				return fmt.Errorf("write content of %q: %w", op.name, err)
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("copy layer %d: %w", li, err)
		}
		if next != len(ops) {
			return fmt.Errorf("copy layer %d: %d entries disappeared between reads", li, len(ops)-next)
		}
	}

	for _, op := range pl.links {
		if err := tw.WriteHeader(outputHeader(op.e.hdr, op.e.name, op.target, prefix)); err != nil {
			return fmt.Errorf("write header of %q: %w", op.e.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("finish tar: %w", err)
	}
	return nil
}

// outputHeader は、入力のヘッダー hdr の名前を prefix の下の name に変えたヘッダーを返す。
// hdr がハードリンクなら、リンク先を prefix の下の linkTarget に変える。
//
// 名前以外の属性（パーミッション、所有者、更新時刻、PAX のレコード）は入力のまま残す。
// PAX のレコードのうち、path や linkpath などのヘッダーのフィールドに対応するキーは、tar.Writer が PAXRecords から写さない。
// tar.Writer は Name や Linkname などのフィールドの値から必要なときだけ作り直すので、
// 名前を変えても入力の古い名前は出力に残らない。
// シンボリックリンクのリンク先は、chroot したサービスの中で解決されるので変えない。
func outputHeader(hdr *tar.Header, name, linkTarget, prefix string) *tar.Header {
	out := *hdr
	out.Name = path.Join(prefix, name)
	if out.Typeflag == tar.TypeDir {
		out.Name += "/"
	}
	if out.Typeflag == tar.TypeLink {
		out.Linkname = path.Join(prefix, linkTarget)
	}
	out.Format = tar.FormatPAX
	return &out
}

// walkLayer は layer の非圧縮の tar を先頭から読み、各項目について fn を呼ぶ。
// fn に渡す io.Reader はその項目の中身であり、fn から戻ると読めなくなる。
//
// tar の終端に達したあとも、レイヤーを最後まで読む。
// gzip の CRC と、go-containerregistry のレイヤーのダイジェストは、最後まで読んだときにだけ確かめられるためである。
// tar.Reader は終端のブロックを読んだ時点で io.EOF を返し、gzip のトレーラーを読まない。
func walkLayer(layer v1.Layer, fn func(index int, hdr *tar.Header, r io.Reader) error) (err error) {
	rc, err := layer.Uncompressed()
	if err != nil {
		return fmt.Errorf("open layer: %w", err)
	}
	defer func() {
		if cerr := rc.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("close layer: %w", cerr)
		}
	}()
	tr := tar.NewReader(rc)
	for index := 0; ; index++ {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if _, derr := io.Copy(io.Discard, rc); derr != nil {
				return fmt.Errorf("read layer after end of tar: %w", derr)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar entry %d: %w", index, err)
		}
		if err := fn(index, hdr, tr); err != nil {
			return err
		}
	}
}
