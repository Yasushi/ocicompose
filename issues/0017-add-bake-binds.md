# ホストを bind する volumes を --bake-binds でサービスの rootfs に焼き込む

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-bake-binds
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-22

## 前提となる issue

- `0004`（完了 2026-11-18）: 焼き込みのレイヤーを平坦化したレイヤーの上に置くため。
- `0005`（完了 2026-11-18）: build にオプションを加えるため。
- `0009`（完了 2026-11-22）: 焼き込んだ初期化スクリプトの実行を E2E テストで確かめるため。
- `0011`（完了 2026-11-22）: `--bake-binds` なしの bind を警告するため。

## 目的

docs/design.md の「bind の焼き込み」に従い、`--bake-binds` を付けたときに、ホストのファイルやディレクトリを bind する `volumes` をサービスの rootfs に複製する。
公式の mysql の `/docker-entrypoint-initdb.d` のような bind を、compose.yml を書き換えずに使えるようにする。

## 優先度根拠

公式イメージの典型的な使い方に必要である。オプションなので、ほかの機能の前提にはならない。

## 現状

- 試作は `volumes` を扱わない。
- `internal/compose/compose.go` の `decoder.service` は `volumes` を読まず、0011 により `default` の `unsupportedKey` が、書き方によらず `volumes` を 1 つの未対応のキーとして警告する。警告は `Project.Warnings` に入り、`build` が表示する。`--strict` では終了コード 2 で終わる。
- `internal/compose/compose_test.go` の `TestParseWarnings` の「サービスの未対応のキー」は、サービスの `volumes` を未対応のキーの例として使っている。bind 以外の `volumes` と `--bake-binds` なしの bind を区別して警告するときに、この例と期待する警告を替える。トップレベルの `volumes` は引き続き未対応のキーである。

## 設計方針

- 対象は、短い書式でソースが `.`、`/`、`~` で始まるものと、長い書式で `type: bind` のものである。
- 相対パスは compose ファイルのあるディレクトリを起点に、`~` はビルドを実行したユーザーのホームディレクトリとして解決する。ソースが存在しなければエラーにする。
- 焼き込んだ内容はサービスごとに 1 枚のレイヤーにまとめ、平坦化したレイヤーの上に置く。
- ディレクトリにはターゲットに opaque whiteout を置く。
- 所有者は uid 0、gid 0、パーミッションはホストのもの、更新時刻は固定値にする。
- シンボリックリンクはリンクのまま複製し、通常のファイル、ディレクトリ、シンボリックリンク以外は警告して複製しない。
- `:ro` と `read_only: true` は警告して無視する。
- 焼き込んだソースとターゲットの組をすべてビルドのログに出す。

## テスト方針

- 単体テスト：短い書式と長い書式の判定、パスの解決、存在しないソースのエラー。
- 結合テスト（Docker なし）：焼き込みのレイヤーの opaque whiteout、所有者、パーミッション、更新時刻、同じソースから同じダイジェストになること、ソケットを警告して複製しないこと。
- E2E テスト：`/docker-entrypoint-initdb.d` に焼き込んだ初期化スクリプトを mysql が実行すること。

## 完了条件

- 上記が実装され、単体テストと結合テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `--bake-binds` を記載している。

## 解決方法

