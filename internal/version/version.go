// Package version は ocicompose のバージョン文字列を提供する。
//
// ホスト用 CLI とイメージ内用バイナリは同じバージョン文字列を持つ。
// 統合イメージのラベル io.ocicompose.version にも、この値を書き込む。
package version

import "runtime/debug"

// Version はリンク時に -ldflags "-X github.com/Yasushi/ocicompose/internal/version.Version=..." で埋め込むバージョン文字列である。
// 空のまま（make を経由しない go build など）の場合は、String がビルド情報から代わりの値を求める。
var Version string

// String はバージョン文字列を返す。
//
// 決定の順序は次のとおりである。
//  1. リンク時に埋め込んだ Version
//  2. ビルド情報に記録されたメインモジュールのバージョン（タグ付きのモジュールとして取得した場合など）
//  3. "dev"
func String() string {
	return resolve(Version, readMainVersion())
}

// resolve は埋め込み値とビルド情報の値から、採用するバージョン文字列を決める。
// ビルド情報の値 "(devel)" は、ローカルの作業ツリーからビルドしたことを示すだけで、版を表さないため採用しない。
func resolve(embedded, buildInfo string) string {
	if embedded != "" {
		return embedded
	}
	if buildInfo != "" && buildInfo != "(devel)" {
		return buildInfo
	}
	return "dev"
}

// readMainVersion はビルド情報からメインモジュールのバージョンを読む。
// ビルド情報を持たないバイナリでは空文字列を返す。
func readMainVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return info.Main.Version
}
