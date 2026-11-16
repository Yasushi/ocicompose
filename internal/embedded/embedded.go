// Package embedded は、ホスト用 CLI に埋め込んだイメージ内用バイナリを提供する。
//
// イメージ内用バイナリ（cmd/ocicompose-init）は、ホスト用 CLI のビルドより前に
// linux/amd64 と linux/arm64 向けにビルドし、bin/ の下に次の名前で置く。
//
//	bin/ocicompose-init-linux-amd64
//	bin/ocicompose-init-linux-arm64
//
// この配置は Makefile の init ターゲットが行う。
// bin/ には .gitkeep だけをコミットしておき、イメージ内用バイナリをビルドしていない状態でも
// go build、go test、go vet が通るようにする。
// その状態でビルドしたホスト用 CLI では、InitBinary が ErrNotEmbedded を返す。
package embedded

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
)

// files は bin/ の内容である。
// "all:" を付けて .gitkeep も含めることで、イメージ内用バイナリがない状態でも埋め込みのパターンが空にならないようにする。
//
//go:embed all:bin
var files embed.FS

// SupportedArchs は、イメージ内用バイナリを埋め込む対象のアーキテクチャ（GOARCH の値）である。
var SupportedArchs = []string{"amd64", "arm64"}

// ErrUnsupportedArch は、対象外のアーキテクチャを指定したことを示す。
var ErrUnsupportedArch = errors.New("unsupported architecture")

// ErrNotEmbedded は、対象のアーキテクチャのイメージ内用バイナリが埋め込まれていないことを示す。
// make を経由せずにホスト用 CLI をビルドした場合に起きる。
var ErrNotEmbedded = errors.New("init binary is not embedded")

// FileName は、指定したアーキテクチャのイメージ内用バイナリの bin/ の下でのファイル名を返す。
func FileName(arch string) string {
	return "ocicompose-init-linux-" + arch
}

// InitBinary は、指定したアーキテクチャ（GOARCH の値）向けのイメージ内用バイナリの中身を返す。
func InitBinary(arch string) ([]byte, error) {
	if !slices.Contains(SupportedArchs, arch) {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedArch, arch)
	}
	b, err := files.ReadFile("bin/" + FileName(arch))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: linux/%s", ErrNotEmbedded, arch)
	}
	if err != nil {
		return nil, fmt.Errorf("read embedded init binary for linux/%s: %w", arch, err)
	}
	return b, nil
}
