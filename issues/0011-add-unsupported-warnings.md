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
- `0005`（完了 2026-11-18）: `--strict` を build に加えるため。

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

## 判断待ち

- Q1: `depends_on` に `required: false` と書いた依存で、依存先のサービスがファイルにない場合を、警告の対象にするか。`--strict` を付けたときの扱いも決める。
  - 経緯: 0003 では、`required: false` の依存先がないときに、エラーにせず依存から外すことにした。compose の仕様が、この場合を警告にとどめているためである。警告は 0011 で加えるとしたが、現在の設計方針の警告の対象には入っていない。
  - 選択肢:
    - A: 警告の対象に加える。`--strict` では、ほかの警告と同じくエラーにする。
    - B: 警告の対象に加えるが、`--strict` でもエラーにしない。compose の仕様として正しい書き方なので、未対応の項目とは分けて扱う。この場合、`--strict` の「警告をエラーにする」という規則に例外ができる。
    - C: 警告しない。依存先がないことに気付けなくなるので、推奨しない。
  - 推奨: A。`--strict` を「警告が 1 つでもあれば止める」という単純な規則に保てる。依存先がないことを許したい利用者は、`--strict` を付けなければよい。
  - 影響: 設計方針（警告の対象、`--strict` の扱い）、テスト方針、完了条件
  - 回答:

## 解決方法

