# env_file に対応する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-env-file
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-18

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0012`（open）: ファイルの中身の変数展開と、`=` を含まない行の扱いを確定させるため。

## 目的

docs/design.md の「対応する項目」に従い、サービスの `env_file` に対応する。

## 優先度根拠

docker compose 向けの compose.yml でよく使われる項目である。

## 現状

- 0003 では `env_file` を解析しない予定である。

## 設計方針

- 文字列とリストの両方の形式を受け付ける。
- ファイルは `KEY=VALUE` の行の並びとして読み、`#` で始まる行と空行は無視する。
- 相対パスは compose ファイルのあるディレクトリを起点に解決する。
- 値は `environment` で上書きできる。
- ファイルの中身の変数展開と、`=` を含まない行の扱いは、0012 の結果に従う。

## テスト方針

- 単体テスト：両方の形式、コメント行と空行、`environment` による上書き、相対パスの解決、存在しないファイルのエラー。

## 完了条件

- `env_file` が上記のとおりに解析され、単体テストが通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `env_file` を記載している。

## 解決方法

