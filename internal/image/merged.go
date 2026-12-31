package image

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	"github.com/Yasushi/ocicompose/internal/rootfs"
)

// errNotRegular は、ReadFile に渡したパスの項目が通常のファイルではないことを示す。
var errNotRegular = errors.New("not a regular file")

// MergedFS は、イメージの全レイヤーを whiteout を適用して重ねた最終的なファイルシステムである。
//
// レイヤーを展開せずに、項目の有無、シンボリックリンクのリンク先、通常のファイルの中身を読むために使う。
// whiteout の規則は Flatten と同じである。
//
// 祖先にシンボリックリンクがある項目（例：下のレイヤーの etc -> usr/etc と、上のレイヤーの etc/passwd）は、
// 祖先のシンボリックリンクを解決した名前（例：usr/etc/passwd）の項目として扱う。
// Docker がレイヤーを展開するときに、祖先のシンボリックリンクをたどってリンク先に書くのに合わせるためである。
// 解決した名前にすでに項目があれば、あとから展開する項目（上のレイヤー、同じレイヤーでは tar の中で後ろ）が残る。
// Flatten と違って、この形の項目をエラーにしない。
// runner イメージのレイヤーは平坦化せずに統合イメージに置くので、Docker が受け付けるイメージをここで拒否しないためである。
type MergedFS struct {
	// layers はイメージのレイヤーである。土台のレイヤーが先頭にある。
	layers []v1.Layer
	// infos は、layers と同じ順に並べた、各レイヤーの項目と whiteout である。
	infos []*layerInfo
	// entries は、最終的なファイルシステムに残る項目を名前から引くマップである。
	entries map[string]*entry
	// parents は、最終的なファイルシステムで、下に項目を持つ名前の集合である。
	// 自身の項目がない、tar の展開で暗黙に作られるディレクトリの名前も含む。
	parents map[string]bool
}

// ReadMergedFS は img の全レイヤーの tar のヘッダーを読み、最終的なファイルシステムの項目を求める。
func ReadMergedFS(img v1.Image) (*MergedFS, error) {
	layers, err := img.Layers()
	if err != nil {
		return nil, fmt.Errorf("list layers: %w", err)
	}
	infos, err := readLayerInfos(layers)
	if err != nil {
		return nil, err
	}
	m := &MergedFS{layers: layers, infos: infos, entries: map[string]*entry{}, parents: map[string]bool{}}
	final := finalEntries(infos)
	for _, e := range final {
		m.entries[e.name] = e
	}
	if err := m.followSymlinkAncestors(final); err != nil {
		return nil, err
	}
	for _, e := range m.entries {
		// 登録済みの祖先に達したら、それより上の祖先も登録済みなので止める。
		for a := path.Dir(e.name); a != "." && !m.parents[a]; a = path.Dir(a) {
			m.parents[a] = true
		}
	}
	return m, nil
}

// followSymlinkAncestors は、祖先にシンボリックリンクがある項目を、祖先のシンボリックリンクを解決した名前に移す。
//
// final は finalEntries の結果で、土台のレイヤーから順に、レイヤーの中では tar の中の順に並んでいる。
// この順に移すので、移した先にある項目より後に展開する項目が、移した先に残る。
// 移した項目の name は、移した先の名前に書き換える。ReadFile の読み直しは、レイヤーと順番で項目を探すので影響しない。
func (m *MergedFS) followSymlinkAncestors(final []*entry) error {
	for _, e := range final {
		dir := path.Dir(e.name)
		links := m.symlinkAncestors(dir)
		if len(links) == 0 {
			continue
		}
		if m.entries[e.name] == e {
			delete(m.entries, e.name)
		}
		// 祖先のシンボリックリンクが e より後に書かれるなら、展開ではその時点で祖先のディレクトリごと e が消える。
		if slices.ContainsFunc(links, func(l *entry) bool { return extractedAfter(l, e) }) {
			continue
		}
		// 存在しない要素は、tar の展開で暗黙に作られるディレクトリとして扱う。
		resolved, err := rootfs.ResolveFunc("/"+dir, m.Readlink, true)
		if err != nil {
			return fmt.Errorf("resolve parent of %q: %w", e.name, err)
		}
		name := strings.TrimPrefix(path.Join(resolved, path.Base(e.name)), "/")
		if prev, ok := m.entries[name]; ok && extractedAfter(prev, e) {
			continue
		}
		moved := *e
		moved.name = name
		m.entries[name] = &moved
	}
	return nil
}

// symlinkAncestors は、dir と dir の祖先のうち、シンボリックリンクの項目を返す。
func (m *MergedFS) symlinkAncestors(dir string) []*entry {
	var links []*entry
	for a := dir; a != "."; a = path.Dir(a) {
		if e, ok := m.entries[a]; ok && e.hdr.Typeflag == tar.TypeSymlink {
			links = append(links, e)
		}
	}
	return links
}

// extractedAfter は、レイヤーの展開で a が b より後に書かれるかを返す。
// 上のレイヤーの項目が後であり、同じレイヤーでは tar の中で後ろの項目が後である。
func extractedAfter(a, b *entry) bool {
	if a.layer != b.layer {
		return a.layer > b.layer
	}
	return a.index > b.index
}

// Occupied は、名前 name の項目がディレクトリ以外の項目か、name の下に項目があるかを返す。
// name が空のディレクトリだけの場合と、name の項目がない場合は false を返す。
//
// name は "svc" のような、正規化済みの相対パスである。
func (m *MergedFS) Occupied(name string) bool {
	if m.parents[name] {
		return true
	}
	e, ok := m.entries[name]
	return ok && e.hdr.Typeflag != tar.TypeDir
}

// Readlink は、パス p の項目がシンボリックリンクなら、そのリンク先と true を返す。
// シンボリックリンク以外の項目と、暗黙のディレクトリでは "" と false を返す。
// 項目も、その下の項目もなければ、fs.ErrNotExist を包んだエラーを返す。
//
// p は / で始まる、正規化済みの絶対パスである。
func (m *MergedFS) Readlink(p string) (target string, isLink bool, err error) {
	name := strings.TrimPrefix(p, "/")
	e, ok := m.entries[name]
	switch {
	case ok && e.hdr.Typeflag == tar.TypeSymlink:
		return e.hdr.Linkname, true, nil
	case ok || m.parents[name]:
		return "", false, nil
	}
	return "", false, &fs.PathError{Op: "readlink", Path: p, Err: fs.ErrNotExist}
}

// ReadFile は、パス p の通常のファイルの中身を返す。
// ハードリンクなら、リンクを作った時点のリンク先の中身を返す。
// 項目がなければ、fs.ErrNotExist を包んだエラーを返す。
//
// シンボリックリンクはたどらずにエラーにする。呼び出し側が、Readlink で先に解決する。
// p は / で始まる、正規化済みの絶対パスである。
func (m *MergedFS) ReadFile(p string) ([]byte, error) {
	name := strings.TrimPrefix(p, "/")
	e, ok := m.entries[name]
	if !ok {
		if m.parents[name] {
			// 暗黙のディレクトリである。
			return nil, &fs.PathError{Op: "read", Path: p, Err: errNotRegular}
		}
		return nil, &fs.PathError{Op: "read", Path: p, Err: fs.ErrNotExist}
	}
	if e.hdr.Typeflag == tar.TypeLink {
		src, err := linkSource(m.infos, e)
		if err != nil {
			return nil, &fs.PathError{Op: "read", Path: p, Err: err}
		}
		e = src
	}
	if e.hdr.Typeflag != tar.TypeReg {
		return nil, &fs.PathError{Op: "read", Path: p, Err: errNotRegular}
	}
	data, err := readEntry(m.layers[e.layer], e)
	if err != nil {
		return nil, &fs.PathError{Op: "read", Path: p, Err: err}
	}
	return data, nil
}

// readEntry は、layer を読み直して項目 e の中身を返す。
// 中身を読んだあともレイヤーを最後まで読むので、レイヤーのダイジェストも確かめられる（walkLayer を参照）。
func readEntry(layer v1.Layer, e *entry) ([]byte, error) {
	var data []byte
	found := false
	err := walkLayer(layer, func(index int, hdr *tar.Header, r io.Reader) error {
		if index != e.index {
			return nil
		}
		if hdr.Name != e.hdr.Name {
			return fmt.Errorf("entry %d changed between reads: %q != %q", index, hdr.Name, e.hdr.Name)
		}
		found = true
		var err error
		data, err = io.ReadAll(r)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("layer %d: %w", e.layer, err)
	}
	if !found {
		return nil, fmt.Errorf("layer %d: entry %d disappeared between reads", e.layer, e.index)
	}
	return data, nil
}
