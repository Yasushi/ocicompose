package image

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	v1 "github.com/google/go-containerregistry/pkg/v1"
)

// errNotRegular は、ReadFile に渡したパスの項目が通常のファイルではないことを示す。
var errNotRegular = errors.New("not a regular file")

// MergedFS は、イメージの全レイヤーを whiteout を適用して重ねた最終的なファイルシステムである。
//
// レイヤーを展開せずに、項目の有無、シンボリックリンクのリンク先、通常のファイルの中身を読むために使う。
// whiteout の規則は Flatten と同じである。
//
// 祖先にシンボリックリンクがある項目（例：下のレイヤーの etc -> usr/etc と、上のレイヤーの etc/passwd）は、名前のまま扱う。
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
	for _, e := range finalEntries(infos) {
		m.entries[e.name] = e
		// 登録済みの祖先に達したら、それより上の祖先も登録済みなので止める。
		for a := path.Dir(e.name); a != "." && !m.parents[a]; a = path.Dir(a) {
			m.parents[a] = true
		}
	}
	return m, nil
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
