package image

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
)

// このファイルには、平坦化と取得のテストが共有する補助関数を置く。
// 補助関数は、入力のイメージを組み立てる関数と、出力のレイヤーを読み出す関数である。
// 入力のイメージはバイナリの tar を testdata/ に置かず、テストの中で archive/tar を使って組み立てる。

// item はテストで作るレイヤーの 1 項目である。
type item struct {
	// hdr は項目のヘッダーである。Size は body から決めるので設定しなくてよい。
	hdr tar.Header
	// body は通常のファイルの中身である。
	body string
}

// file は通常のファイルの項目を返す。パーミッションは 0644 にする。
func file(name, body string) item {
	return item{hdr: tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644}, body: body}
}

// dir はディレクトリの項目を返す。パーミッションは 0755 にする。
func dir(name string) item {
	return item{hdr: tar.Header{Typeflag: tar.TypeDir, Name: name, Mode: 0o755}}
}

// symlink はシンボリックリンクの項目を返す。
func symlink(name, target string) item {
	return item{hdr: tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: target, Mode: 0o777}}
}

// hardlink はハードリンクの項目を返す。
func hardlink(name, target string) item {
	return item{hdr: tar.Header{Typeflag: tar.TypeLink, Name: name, Linkname: target, Mode: 0o644}}
}

// makeLayer は items を順に書いた非圧縮の tar から、メモリの上で読むレイヤーを作る。
// 一時ファイルを作らないので、平坦化が作る一時ファイルの置き場所のテストに影響しない。
func makeLayer(t *testing.T, items ...item) v1.Layer {
	t.Helper()
	return layerFromBytes(t, tarBytes(t, items...))
}

// layerFromBytes は、b を中身とするレイヤーをメモリの上に作る。
// b は非圧縮の tar でも、gzip で圧縮した tar でもよい。
func layerFromBytes(t *testing.T, b []byte) v1.Layer {
	t.Helper()
	layer, err := tarball.LayerFromOpener(func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(b)), nil
	})
	if err != nil {
		t.Fatalf("テスト用レイヤーを作れなかった: %v", err)
	}
	return layer
}

// tarBytes は items を順に書いた非圧縮の tar を返す。
func tarBytes(t *testing.T, items ...item) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, it := range items {
		hdr := it.hdr
		if hdr.Typeflag == tar.TypeReg {
			hdr.Size = int64(len(it.body))
		}
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatalf("テスト用レイヤーの項目 %q のヘッダーを書けなかった: %v", hdr.Name, err)
		}
		if _, err := io.WriteString(tw, it.body); err != nil {
			t.Fatalf("テスト用レイヤーの項目 %q の中身を書けなかった: %v", hdr.Name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("テスト用レイヤーの tar を閉じられなかった: %v", err)
	}
	return buf.Bytes()
}

// makeImage は layers を土台から順に重ね、設定ファイルの os、architecture、variant を指定したイメージを作る。
func makeImage(t *testing.T, platform v1.Platform, layers ...v1.Layer) v1.Image {
	t.Helper()
	img, err := mutate.AppendLayers(empty.Image, layers...)
	if err != nil {
		t.Fatalf("テスト用イメージにレイヤーを重ねられなかった: %v", err)
	}
	cfg, err := img.ConfigFile()
	if err != nil {
		t.Fatalf("テスト用イメージの設定ファイルを読めなかった: %v", err)
	}
	cfg = cfg.DeepCopy()
	cfg.OS = platform.OS
	cfg.Architecture = platform.Architecture
	cfg.Variant = platform.Variant
	img, err = mutate.ConfigFile(img, cfg)
	if err != nil {
		t.Fatalf("テスト用イメージの設定ファイルを差し替えられなかった: %v", err)
	}
	return img
}

// linuxAmd64 は、テストで使う既定のプラットフォームである。
var linuxAmd64 = v1.Platform{OS: "linux", Architecture: "amd64"}

// got は、出力のレイヤーから読んだ 1 項目である。
type got struct {
	hdr  *tar.Header
	body string
}

// readLayer は layer の非圧縮の tar をすべて読み、項目を順に返す。
func readLayer(t *testing.T, layer v1.Layer) []got {
	t.Helper()
	rc, err := layer.Uncompressed()
	if err != nil {
		t.Fatalf("出力のレイヤーを開けなかった: %v", err)
	}
	defer func() {
		if err := rc.Close(); err != nil {
			t.Errorf("出力のレイヤーを閉じられなかった: %v", err)
		}
	}()
	tr := tar.NewReader(rc)
	var out []got
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("出力のレイヤーの tar を読めなかった: %v", err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("出力のレイヤーの項目 %q の中身を読めなかった: %v", hdr.Name, err)
		}
		out = append(out, got{hdr: hdr, body: string(body)})
	}
}

// names は項目の名前を順に返す。
func names(items []got) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.hdr.Name)
	}
	return out
}

// byName は名前から項目を引くマップを返す。
func byName(items []got) map[string]got {
	out := make(map[string]got, len(items))
	for _, it := range items {
		out[it.hdr.Name] = it
	}
	return out
}
