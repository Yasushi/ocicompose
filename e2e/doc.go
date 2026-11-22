// Package e2e は、手元の Docker で統合イメージを起動して init と run の動作を確かめる E2E テストを置く。
//
// テストはビルドタグ e2e を付けたファイルにだけ置く。
// Docker とネットワークを必要とし、時間がかかるので、make check の go test ./... には含めない。
// 実行は make e2e で行う。make e2e は bin/ocicompose をビルドし、そのパスを環境変数 OCICOMPOSE_BIN で渡す。
package e2e
