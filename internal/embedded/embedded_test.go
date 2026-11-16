package embedded

import (
	"bytes"
	"errors"
	"testing"
)

// elfMagic は ELF 形式の実行ファイルの先頭 4 バイトである。
// イメージ内用バイナリは Linux 向けなので、埋め込まれていれば必ずこの値で始まる。
var elfMagic = []byte{0x7f, 'E', 'L', 'F'}

// TestInitBinaryUnsupportedArch は、対象外のアーキテクチャを指定すると ErrUnsupportedArch を返すことを確かめる。
func TestInitBinaryUnsupportedArch(t *testing.T) {
	_, err := InitBinary("riscv64")
	if !errors.Is(err, ErrUnsupportedArch) {
		t.Fatalf("ErrUnsupportedArch を期待したが、%v が返った", err)
	}
}

// TestInitBinarySupportedArchs は、対象のアーキテクチャごとに、次のどちらかが成り立つことを確かめる。
//
//   - イメージ内用バイナリを埋め込んでいない（go test を直接実行した場合）。このときは ErrNotEmbedded を返す。
//   - 埋め込んでいる（make を経由した場合）。このときは ELF 形式のバイナリを返す。
//
// どちらの状態になるかはビルドの手順で決まるので、両方を受け入れる。
func TestInitBinarySupportedArchs(t *testing.T) {
	for _, arch := range SupportedArchs {
		t.Run(arch, func(t *testing.T) {
			b, err := InitBinary(arch)
			if errors.Is(err, ErrNotEmbedded) {
				t.Logf("linux/%s のイメージ内用バイナリは埋め込まれていない", arch)
				return
			}
			if err != nil {
				t.Fatalf("想定外のエラー: %v", err)
			}
			if !bytes.HasPrefix(b, elfMagic) {
				t.Errorf("linux/%s のイメージ内用バイナリが ELF 形式で始まっていない", arch)
			}
		})
	}
}
