# 統合イメージに /oc から /.ocicompose/ocicompose へのシンボリックリンクを置く

- Priority: Medium
- Created: 2026-12-27
- Completed: {YYYY-MM-DD}
- Model: Claude
- Branch: feature/add-oc-symlink
- Polished: {YYYY-MM-DD}

## 関連 issue

- `0020`（open）: runner イメージの要件の検査。`/svc` と `/.ocicompose` を ocicompose が予約するパスとして検査する。`/oc` を同じく予約するパスにして検査するかが関わる。
- `0019`（open）: `OCICOMPOSE_USER`。`docker exec` で `run` を呼ぶ場合の扱いを定めている。この issue で短くするのは、その `docker exec` のコマンドである。
- `0022`（open）: 利用者向けの文書。docs/run.md に `docker exec` で `run`、`wait`、`exec` を呼ぶ手順を書く。この issue が先に完了すれば、文書は `/oc` を使って書く。
- `0021`（open）: OSS の付帯ファイル。SECURITY.md が `/.ocicompose/ocicompose exec` に触れる。

## 目的

統合イメージの中のイメージ内用バイナリを、短いパスで呼べるようにする。
`docker exec <コンテナ> /.ocicompose/ocicompose run -- <cmd>` は長いので、`/oc` から `/.ocicompose/ocicompose` へのシンボリックリンクを統合イメージに置き、`docker exec <コンテナ> /oc run -- <cmd>` と書けるようにする（2026-12-27 のユーザーの依頼）。

## 優先度根拠

`docker exec` でテストコマンドを実行するたびに、利用者が長いパスを書いている。
変更は統合イメージの制御用のレイヤーに項目を 1 つ足すだけで小さく、利用者向けの文書（0022）より先に入れれば文書のコマンドを短く書けるので、Medium とする。

## 現状

- イメージ内用バイナリは、統合イメージに `/.ocicompose/ocicompose`（`internal/spec/spec.go` の `spec.BinPath`）として置かれる。
- 制御用のレイヤーは `internal/image/assemble.go` の `controlLayer` が作る。中身は `.ocicompose/` のディレクトリ（0755）、`spec.BinPath`（0755）、`spec.SpecPath`（0644）の 3 項目で、更新時刻は Unix 時刻 0 である。シンボリックリンクはない。
- 統合イメージの `ENTRYPOINT` は `["/.ocicompose/ocicompose", "init", "--"]` である（docs/design.md の「統合イメージの構造」）。
- イメージ内用バイナリはサブコマンドを第 1 引数で振り分ける（`cmd/ocicompose-init/main.go` の `run`）。プログラム名（`argv[0]`）は見ないので、シンボリックリンクから呼んでも同じように動く見込みである（未確認）。
- E2E テストは、`docker exec <コンテナ> /.ocicompose/ocicompose wait`、`exec` などを呼んでいる（`e2e/e2e_test.go`、`e2e/stop_test.go`、`e2e/runtime_env_test.go`）。

## 設計方針

詳細は polish で決める。起票の時点で決めていることは次のとおりである。

- 制御用のレイヤーに、`/oc` から `/.ocicompose/ocicompose` へのシンボリックリンクを加える。統合イメージの `ENTRYPOINT` は変えない。
- `/.ocicompose/ocicompose` のパスは変えない。既存の統合イメージ、文書、E2E テストのコマンドが、そのまま使えるようにするためである。

polish で決めること：

- リンク先を絶対パス（`/.ocicompose/ocicompose`）にするか相対パス（`.ocicompose/ocicompose`）にするか。
- runner イメージがすでに `/oc` を持つ場合の扱い（上書きする、エラーにする、警告する）。0020 の予約するパスの検査に `/oc` を加えるか。
- docs/design.md の「統合イメージの構造」と「イメージ内用バイナリ」、CODEBASE.md、利用者向けの文書の例を、`/oc` で書き直す範囲。
- E2E テストのコマンドを `/oc` に変えるか、`/.ocicompose/ocicompose` のまま残して `/oc` の確認を別に加えるか。

## テスト方針

polish で決める。
制御用のレイヤーの単体テストで、シンボリックリンクの項目（名前、リンク先、所有者、更新時刻）を確かめる。E2E テストで、`docker exec <コンテナ> /oc wait` などが `/.ocicompose/ocicompose` と同じように動くことを確かめる。

## 完了条件

- 設計方針（polish で詰めたもの）のとおりに実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `/oc` のシンボリックリンクを記載している。

## 解決方法
