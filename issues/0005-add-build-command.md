# 統合イメージを組み立てる build サブコマンドを実装する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-build-command
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-17

## 前提となる issue

- `0002`（完了 2026-11-17）: `services.json` を書き出すため。
- `0003`（open）: compose ファイルを読むため。
- `0004`（open）: イメージの取得と平坦化のため。

## 目的

ホスト用 CLI に `build` サブコマンドを実装し、統合イメージを `--load` か `-o` で出力できるようにする。
docs/design.md の「ホスト用 CLI」と「統合イメージの構造」のうち、試作の範囲が対象である。

## 優先度根拠

これがないと統合イメージを作れず、init（0007）以降を実機で確かめられない。

## 現状

- `cmd/ocicompose/main.go` の `run` は `version` だけを受け付ける。
- `internal/embedded.InitBinary` は、埋め込んだイメージ内用バイナリを返す。
- 0003 で、`internal/compose.Load` が compose ファイルの値だけを表す `compose.Project` を返す予定である。イメージの設定との合成と、ヘルスチェックの既定値の適用は 0003 では行わず、この issue で行う。

## 設計方針

- オプションは `-f`、`-t`、`--load`、`-o`、`--platform` を実装する。`--pull`、`--interpolate`、`--env-file`、`--bake-binds`、`--strict` はそれぞれの issue で加える。
- CLI は標準ライブラリの `flag` で実装する。
- イメージの設定とサービスの起動設定の合成は試作と同じにする（`entrypoint` を上書きしたら `CMD` を捨てる、`environment` をイメージの `ENV` に重ねる、`HEALTHCHECK` を引き継ぐ）。
- ヘルスチェックは試作と同じく、`compose.Healthcheck` とイメージの `HEALTHCHECK` から次のとおりに決め、`spec.Health` に変換する。
  - `Test` が nil ならイメージの `HEALTHCHECK` の `Test` を使う。結果が空か先頭が `NONE` ならヘルスチェックをしない（`spec.Service.Health` を nil にする）。
  - 先頭が `CMD` なら残りの要素を、`CMD-SHELL` なら `["/bin/sh", "-c", <コマンド>]` を `spec.Health.Test` にする。
  - `interval` は compose の値、イメージの `HEALTHCHECK` の値（0 より大きい場合）、既定値 2 秒の順に決める。`timeout` は compose の値、既定値 5 秒の順に、`start_period` は compose の値、0 の順に決める。
- 最上位のレイヤーに、`internal/embedded.InitBinary` から得たイメージ内用バイナリと `services.json` を置く。環境変数 `OCICOMPOSE_INIT_BINARY` が設定されていれば、そのファイルを代わりに使う。
- 試作の `-init` オプションは実装しない。
- イメージの設定は、`ENTRYPOINT` を `["/.ocicompose/ocicompose", "init", "--"]`、`CMD` と `USER` を空にし、`ENV` と `WORKDIR` を runner イメージから引き継ぎ、`EXPOSE` を全イメージの和にする。
- ラベル `io.ocicompose.services` と `io.ocicompose.version` を付ける。
- 引数と compose ファイルの誤りは終了コード 2、それ以外の失敗は 1 にする。

## テスト方針

- 結合テスト（Docker なし）：`testdata/` の `docker save` 形式の tar を `docker-archive:` で入力し、`-o` で書き出した統合イメージについて、レイヤーの中身、設定（`ENTRYPOINT`、`USER`、`ENV`、`EXPOSE`）、ラベル、`services.json` の内容を確かめる。
- `--load` の経路は E2E テスト（0009）で確かめる。

## 完了条件

- `ocicompose build -f <file> -t <tag> -o <tar>` で統合イメージを出力できる。`--load` は実装し、実際に Docker へ読み込めることの確認は 0009 の E2E テストで行う。
- 上記の結合テストがあり、`make check` が通る。macOS と Linux のどちらか一方（作業した環境）で通ればよい。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `build` サブコマンドを記載している。

## 解決方法

