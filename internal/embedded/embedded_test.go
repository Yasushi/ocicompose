package embedded

import (
	"bytes"
	"debug/elf"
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

// TestELFMachine は、SupportedArchs の各アーキテクチャに ELF のマシンの種類が対応し、
// SupportedArchs にないアーキテクチャには対応しないことを確かめる。
// SupportedArchs に要素を加えて elfMachines を直し忘れると、そのアーキテクチャの OCICOMPOSE_INIT_BINARY をすべて拒否するためである。
func TestELFMachine(t *testing.T) {
	want := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}
	for _, arch := range SupportedArchs {
		m, err := ELFMachine(arch)
		if err != nil {
			t.Errorf("linux/%s の ELF のマシンの種類を得られなかった: %v", arch, err)
			continue
		}
		if w, ok := want[arch]; ok && m != w {
			t.Errorf("linux/%s の ELF のマシンの種類が %s、期待値は %s", arch, m, w)
		}
	}
	if len(elfMachines) != len(SupportedArchs) {
		t.Errorf("elfMachines の要素数 %d が SupportedArchs の要素数 %d と一致しない", len(elfMachines), len(SupportedArchs))
	}
	if _, err := ELFMachine("riscv64"); !errors.Is(err, ErrUnsupportedArch) {
		t.Errorf("対象外のアーキテクチャで ErrUnsupportedArch を期待したが、%v が返った", err)
	}
}
