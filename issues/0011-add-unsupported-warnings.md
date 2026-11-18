# 未対応の compose 項目を警告して --strict でエラーにする

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-unsupported-warnings
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-18

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に警告を加えるため。
- `0005`（open）: `--strict` を build に加えるため。

## 目的

docs/design.md の「対応しない項目」に従い、未対応の compose 項目を警告して無視し、`--strict` を付けたらエラーにする。
試作は未対応の項目を黙って無視していたため、利用者は設定が効いていないことに気付けなかった。

## 優先度根拠

docker compose 向けの compose.yml を流用したときに、効いていない設定に気付けるようにする。動作に必須ではない。

## 現状

- 0003 では、未対応の項目を読み飛ばす予定である。

## 設計方針

- サービスの未対応の項目（`ports`、`networks`、`build`、`restart`、`tmpfs`、`profiles` など）、bind 以外の `volumes`、`--bake-binds` なしの bind、トップレベルの `volumes`、`networks`、`configs`、`secrets`、`depends_on` の `condition: service_completed_successfully` を警告の対象にする。
- `x-ocicompose` 以外の `x-` で始まる項目は警告しない。
- 警告には項目の名前と、ocicompose で同じ目的を果たす方法があればその方法を含める（例：`ports` には `docker run -P` または `-p` を案内する）。
- 未対応の項目は、対応する項目の一覧に含まれないものとして判定する。未対応の項目の一覧を持つと、compose の仕様に項目が増えたときに黙って無視するためである。
- `--strict` を付けたら、警告をエラーにして終了コード 2 で終わる。

## テスト方針

- 単体テスト：各種の未対応の項目に対する警告の内容、`x-` の項目を警告しないこと、`--strict` でエラーになること。

## 完了条件

- 上記の警告と `--strict` が実装され、単体テストが通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `--strict` を記載している。

## 解決方法

