package image

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
)

// whiteout の名前の接頭辞である（OCI image-spec の「Whiteouts」）。
const (
	// whiteoutPrefix は、下のレイヤーの同名の項目を消す whiteout の接頭辞である。
	whiteoutPrefix = ".wh."
	// opaqueWhiteout は、下のレイヤーにある、同じディレクトリの下のすべての項目を消す whiteout の名前である。
	opaqueWhiteout = ".wh..wh..opq"
)

// prefixDirMode は、接頭辞の各階層のディレクトリのパーミッションである。
const prefixDirMode = 0o755

// entry は、平坦化した結果に残る 1 つの項目である。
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
	// dropped は、同じレイヤーのあとの項目が同じ名前で現れ、この項目が上書きされたことを示す。
	dropped bool
}

// Flatten は img の全レイヤーを重ねた最終的なファイルシステムを求め、各項目を prefix の下に移した 1 枚のレイヤーを返す。
//
// whiteout（.wh.<名前> と .wh..wh..opq）は、それを含むレイヤーより下のレイヤーの項目に適用し、出力には含めない。
// 出力の先頭には prefix の各階層のディレクトリを置き、ハードリンクの項目はハードリンク以外のすべての項目のあとに置く。
// 項目の属性（パーミッション、所有者、更新時刻、PAX のレコード）は入力のまま残す。
// シンボリックリンクのリンク先は変えない。ハードリンクのリンク先には prefix を付ける。
// 出力する項目の順序は、入力のレイヤーの中の順序だけで決まる。
// そのため、同じ入力からは同じダイジェストのレイヤーができる。
//
// prefix は "svc/db" のような、正規化済みの相対パスでなければならない。
// 返す v1.Layer は、読み出すたびに workDir の下に作った tar ファイルを開く。
// そのため、workDir は統合イメージを書き出し終えるまで消してはならない。
// 平坦化に失敗したときは、作りかけた tar ファイルを消す。
func Flatten(img v1.Image, prefix, workDir string) (v1.Layer, error) {
	if err := validatePrefix(prefix); err != nil {
		return nil, err
	}
	layers, err := img.Layers()
	if err != nil {
		return nil, fmt.Errorf("flatten into %s: list layers: %w", prefix, err)
	}
	perLayer, err := resolve(layers)
	if err != nil {
		return nil, fmt.Errorf("flatten into %s: %w", prefix, err)
	}

	f, err := os.CreateTemp(workDir, "flatten-*.tar")
	if err != nil {
		return nil, fmt.Errorf("flatten into %s: create layer file: %w", prefix, err)
	}
	p := f.Name()
	werr := writeFlattened(f, layers, perLayer, prefix)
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
		return nil, fmt.Errorf("flatten into %s: open layer file: %w", prefix, err)
	}
	return layer, nil
}

// validatePrefix は、prefix が空でない、正規化済みの相対パスで、上の階層を指さないことを確かめる。
func validatePrefix(prefix string) error {
	switch {
	case prefix == "":
		return errors.New("flatten: empty prefix")
	case path.IsAbs(prefix):
		return fmt.Errorf("flatten: prefix %q is absolute", prefix)
	case path.Clean(prefix) != prefix:
		return fmt.Errorf("flatten: prefix %q is not clean", prefix)
	case prefix == "." || prefix == ".." || strings.HasPrefix(prefix, "../"):
		return fmt.Errorf("flatten: prefix %q points outside the layer root", prefix)
	}
	return nil
}

// resolve は全レイヤーを重ねた最終的なファイルシステムに残る項目を求め、レイヤーごとに tar の中の順で返す。
//
// 戻り値の添字はレイヤーの添字（土台のレイヤーが 0）である。
// 上のレイヤー（添字の大きいレイヤー）から順に読む。
// 下のレイヤーの項目は、上のレイヤーに同じ名前の項目があるか、上のレイヤーによって隠されていれば捨てる。
// 下のレイヤーの項目は、次のいずれかに当たると隠される。
//   - 上のレイヤーの .wh.<名前> が、その項目かその祖先を指す。
//   - 上のレイヤーの .wh..wh..opq が、その項目の祖先のディレクトリにある。
//   - 上のレイヤーに、その項目の祖先と同じ名前の、ディレクトリではない項目がある。
//     tar の展開では、ディレクトリではない項目が、同じ名前の既存のディレクトリを置き換えるためである。
func resolve(layers []v1.Layer) ([][]*entry, error) {
	// decided は、上のレイヤーで最終的な項目が決まった名前である。
	decided := map[string]bool{}
	// hideTree は、その名前とその下のすべての項目を下のレイヤーで隠す名前である。
	hideTree := map[string]bool{}
	// hideBelow は、その下のすべての項目を下のレイヤーで隠すディレクトリの名前である。名前そのものは隠さない。
	hideBelow := map[string]bool{}

	perLayer := make([][]*entry, len(layers))
	for li := len(layers) - 1; li >= 0; li-- {
		var (
			entries []*entry
			// byName は、このレイヤーの中で名前ごとに最後に現れた項目である。
			byName = map[string]*entry{}
			// このレイヤーの whiteout は、このレイヤーを読み終えてから下のレイヤーに適用する。
			layerHideTree  []string
			layerHideBelow []string
		)
		err := walkLayer(layers[li], func(index int, hdr *tar.Header, _ io.Reader) error {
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
				layerHideBelow = append(layerHideBelow, dir)
				return nil
			case strings.HasPrefix(base, whiteoutPrefix):
				target := strings.TrimPrefix(base, whiteoutPrefix)
				if target == "" {
					return fmt.Errorf("invalid whiteout %q", hdr.Name)
				}
				layerHideTree = append(layerHideTree, path.Join(dir, target))
				return nil
			}
			if n == "." {
				// レイヤーの最上位のディレクトリそのものは出力しない。
				return nil
			}
			if decided[n] || isHidden(n, hideTree, hideBelow) {
				return nil
			}
			e := &entry{layer: li, index: index, name: n, hdr: hdr}
			if hdr.Typeflag == tar.TypeLink {
				if e.linkname, err = cleanName(hdr.Linkname); err != nil {
					return fmt.Errorf("hard link %q: %w", hdr.Name, err)
				}
			}
			if prev, ok := byName[n]; ok {
				// 同じレイヤーに同じ名前の項目が複数あれば、tar の展開と同じく後の項目を残す。
				prev.dropped = true
			}
			byName[n] = e
			entries = append(entries, e)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("read layer %d: %w", li, err)
		}

		kept := entries[:0]
		for _, e := range entries {
			if e.dropped {
				continue
			}
			kept = append(kept, e)
			decided[e.name] = true
			if e.hdr.Typeflag != tar.TypeDir {
				hideTree[e.name] = true
			}
		}
		perLayer[li] = kept
		for _, n := range layerHideTree {
			hideTree[n] = true
		}
		for _, n := range layerHideBelow {
			hideBelow[n] = true
		}
	}

	if err := validate(perLayer); err != nil {
		return nil, err
	}
	return perLayer, nil
}

// validate は、最終的なファイルシステムが tar として展開できることを確かめる。
//
//   - ハードリンクのリンク先が最終的なファイルシステムにあり、通常のファイルであること。
//   - 項目の祖先に、ディレクトリではない項目がないこと。
//
// 祖先のディレクトリの項目がない項目は許す。
// tar の展開では、ない祖先のディレクトリは暗黙に作られるためである。
func validate(perLayer [][]*entry) error {
	final := map[string]*entry{}
	for _, entries := range perLayer {
		for _, e := range entries {
			final[e.name] = e
		}
	}
	for _, entries := range perLayer {
		for _, e := range entries {
			for a := path.Dir(e.name); a != "."; a = path.Dir(a) {
				if p, ok := final[a]; ok && p.hdr.Typeflag != tar.TypeDir {
					return fmt.Errorf("parent %q of %q is not a directory", a, e.name)
				}
			}
			if e.hdr.Typeflag != tar.TypeLink {
				continue
			}
			t, ok := final[e.linkname]
			if !ok {
				return fmt.Errorf("hard link %q points to %q, which does not exist in the flattened filesystem", e.name, e.linkname)
			}
			if t.hdr.Typeflag != tar.TypeReg {
				return fmt.Errorf("hard link %q points to %q, which is not a regular file", e.name, e.linkname)
			}
		}
	}
	return nil
}

// isHidden は、名前 n の項目が、上のレイヤーの whiteout かディレクトリではない項目によって隠されているかを返す。
func isHidden(n string, hideTree, hideBelow map[string]bool) bool {
	if hideTree[n] {
		return true
	}
	for a := path.Dir(n); ; a = path.Dir(a) {
		if hideTree[a] || hideBelow[a] {
			return true
		}
		if a == "." {
			return false
		}
	}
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

// writeFlattened は、resolve が求めた項目を prefix の下に移して w に PAX 形式の tar として書く。
//
// 書く順序は、prefix の各階層のディレクトリ、ハードリンク以外の項目、ハードリンクの項目である。
// ハードリンク以外の項目とハードリンクの項目は、それぞれ土台のレイヤーから順に書き、レイヤーの中では tar の中の順に書く。
// 下のレイヤーから書くと、親のディレクトリの項目が子の項目より先に出ることが多い。
// ただし、上のレイヤーで属性を変えたディレクトリの項目は、下のレイヤーにある子の項目より後に出る。
func writeFlattened(w io.Writer, layers []v1.Layer, perLayer [][]*entry, prefix string) error {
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

	var links []*entry
	for li, entries := range perLayer {
		if len(entries) == 0 {
			continue
		}
		next := 0
		err := walkLayer(layers[li], func(index int, hdr *tar.Header, r io.Reader) error {
			if next == len(entries) || entries[next].index != index {
				return nil
			}
			e := entries[next]
			next++
			if hdr.Name != e.hdr.Name {
				return fmt.Errorf("entry %d changed between reads: %q != %q", index, hdr.Name, e.hdr.Name)
			}
			if e.hdr.Typeflag == tar.TypeLink {
				links = append(links, e)
				return nil
			}
			if err := tw.WriteHeader(outputHeader(e, prefix)); err != nil {
				return fmt.Errorf("write header of %q: %w", e.name, err)
			}
			if _, err := io.Copy(tw, r); err != nil {
				return fmt.Errorf("write content of %q: %w", e.name, err)
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("copy layer %d: %w", li, err)
		}
		if next != len(entries) {
			return fmt.Errorf("copy layer %d: %d entries disappeared between reads", li, len(entries)-next)
		}
	}

	for _, e := range links {
		if err := tw.WriteHeader(outputHeader(e, prefix)); err != nil {
			return fmt.Errorf("write header of %q: %w", e.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("finish tar: %w", err)
	}
	return nil
}

// outputHeader は、項目 e の入力のヘッダーの名前とハードリンクのリンク先に prefix を付けたヘッダーを返す。
//
// 名前以外の属性（パーミッション、所有者、更新時刻、PAX のレコード）は入力のまま残す。
// PAX のレコードのうち path と linkpath は、tar.Writer がヘッダーの値と一致しなければ書かないので、
// 名前を変えても入力の古い名前は出力に残らない。
// シンボリックリンクのリンク先は、chroot したサービスの中で解決されるので変えない。
func outputHeader(e *entry, prefix string) *tar.Header {
	hdr := *e.hdr
	hdr.Name = path.Join(prefix, e.name)
	if hdr.Typeflag == tar.TypeDir {
		hdr.Name += "/"
	}
	if hdr.Typeflag == tar.TypeLink {
		hdr.Linkname = path.Join(prefix, e.linkname)
	}
	hdr.Format = tar.FormatPAX
	return &hdr
}

// walkLayer は layer の非圧縮の tar を先頭から読み、各項目について fn を呼ぶ。
// fn に渡す io.Reader はその項目の中身であり、fn から戻ると読めなくなる。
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
