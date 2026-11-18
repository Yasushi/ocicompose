# compose の変数展開と .env に --interpolate で対応する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-interpolate
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-18

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0005`（完了 2026-11-18）: build にオプションを加えるため。
- `0012`（open）: `env_file` の中身を展開するかを確定させるため。

## 目的

docs/design.md の「変数展開」に従い、`--interpolate` を付けたときだけ compose の変数展開を行う。
`--env-file` で変数を読むファイルを指定できるようにする。

## 優先度根拠

変数を使っている compose.yml を流用するために必要である。既定では無効なので、ほかの機能の前提にはならない。

## 現状

- 試作は変数を展開しない。

## 設計方針

- 展開の処理には compose-go の `template` パッケージを使う。
- 変数の値は、シェルの環境変数、`--env-file` で指定したファイル（なければ compose ファイルと同じディレクトリの `.env`）の順で探す。`--env-file` は複数回指定でき、あとのものが優先する。
- 展開の対象は YAML のスカラーの値だけで、キーは展開しない。`x-ocicompose` の値も展開する。
- 未定義の変数は空文字列にして警告する。`${VAR:?message}` などはエラーにする。
- `--interpolate` なしで値に `$VAR` や `${...}` が含まれていれば、箇所を挙げて警告し、`--interpolate` を案内する。`--strict` ではエラーにする。
- `--interpolate` なしで `--env-file` を指定したらエラーにする。
- `--interpolate` のビルドでは、展開に使った変数の名前（値は出さない）をログに出す。

## テスト方針

- 単体テスト：docs/design.md の表の各書き方、値の探す順序、`--env-file` の優先順位、キーを展開しないこと、無効時の警告と `--strict`、`--env-file` だけを指定したときのエラー。

## 完了条件

- 上記が実装され、単体テストが通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `--interpolate` と `--env-file` を記載している。

## 解決方法

