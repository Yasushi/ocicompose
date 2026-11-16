# イメージを取得してサービスの rootfs のレイヤーに平坦化する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-image-fetch
- Polished: {YYYY-MM-DD}

## 目的

`image` と `x-ocicompose.base` に書いた参照からイメージを取得し、サービスのイメージを `/svc/<サービス名>/` の下に移した 1 枚のレイヤーに平坦化する処理を、`internal/image` に実装する。
docs/design.md の「イメージの取得」と「統合イメージの構造」のうち、試作の挙動を引き継ぐ部分が対象である。

## 優先度根拠

build（0005）の中核の処理である。

## 現状

- `internal/image` は存在しない。
- 試作は `poc/ocicompose-poc/build.go` の `mustImage`（`docker-daemon:`、`docker-archive:`、接頭辞なしはレジストリ）、`checkArch`、`hubTransport`、`prefixedLayer`、`withPlatform` と、`poc/ocicompose-poc/daemon.go` の `daemonImage`（`docker save` を使う）で実装している。
- 試作の `prefixedLayer` と `daemonImage` は `os.CreateTemp` で作った一時ファイルを消していない。

## 設計方針

- 依存ライブラリとして `github.com/google/go-containerregistry` を加える。
- 参照の解決は試作と同じ 3 種類にする。接頭辞なしの参照は、この issue ではレジストリから取得する。ローカルの Docker を先に探す `--pull missing` は 0018 で扱う。
- レジストリの認証は `authn.DefaultKeychain` を使い、Docker Hub の接続先を `registry-1.docker.io` に揃える `hubTransport` を残す。
- 取得したイメージのアーキテクチャが対象のプラットフォームと一致しない場合はエラーを返す。
- 平坦化は whiteout を適用し、ハードリンクのリンク先にも接頭辞を付け、シンボリックリンクはそのまま残す。同じ入力から同じレイヤーを作る。
- 一時ファイルは、ビルドの終了時にまとめて消せるように、呼び出し側が渡す作業ディレクトリの下に作る。
- `must` と `log.Fatal` を使わず、エラーを返す。

## テスト方針

- 単体テスト：whiteout（通常と opaque）の適用、ハードリンクのリンク先の書き換え、同じ入力から同じダイジェストのレイヤーができること、アーキテクチャの不一致のエラー。
- 入力のイメージは、テストの中で go-containerregistry を使って組み立てるか、`testdata/` に置いた `docker save` 形式の tar を `docker-archive:` で読む。モックは使わない。
- レジストリと Docker を使う経路は E2E テスト（0009）で確かめる。

## 完了条件

- `internal/image` が 3 種類の参照からイメージを取得し、平坦化したレイヤーを返す。
- 一時ファイルが作業ディレクトリの下に作られ、ビルドの終了時に残らない。
- 上記の単体テストがあり、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。

## 解決方法

