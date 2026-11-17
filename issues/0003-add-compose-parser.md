# compose ファイルを試作の範囲で解析する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-compose-parser
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-17

## 前提となる issue

- `0002`（完了 2026-11-17）: 解析結果を `services.json` の型に変換するため。

## 目的

compose ファイルを読み、試作が対応していた項目を `internal/compose` で解析する。
docs/design.md の「対応する項目」の前半（試作で対応していた項目）が対象である。

## 優先度根拠

build（0005）の入力になる。以降の compose の拡張（0011、0013、0014、0015、0016、0017）もこのパッケージに積む。

## 現状

- `internal/compose` は存在しない。
- 試作は `poc/ocicompose-poc/build.go` の `composeFile`、`composeService` と、`strOrList`、`envNode`、`dependsNode`、`health`、`dur`、`mergeEnv`、`shellSplit` で解析している。エラーは `must` と `log.Fatal` で即座に終了する。

## 設計方針

- 対象の項目は、`image`、`entrypoint`、`command`、`environment`、`user`、`working_dir`、`depends_on`（リスト形式と、`condition` が `service_started` か `service_healthy` のマップ形式）、`healthcheck`（`test`、`interval`、`timeout`、`start_period`、`disable`）、トップレベルの `x-ocicompose`（`base`、`user`、`privileged`）である。
- YAML の解析には試作と同じく `gopkg.in/yaml.v3` を使う。
- エラーは呼び出し元に返し、ファイル名とサービス名を含める。終了コードは呼び出し側が 2 にする（docs/design.md の「終了コード」）。
- `depends_on` に存在しないサービスを書いた場合と、依存が循環している場合はエラーにする。
- イメージの設定（`ENTRYPOINT`、`CMD`、`ENV`、`HEALTHCHECK` など）との合成は、イメージを取得したあとでしかできないので、このパッケージでは compose ファイルの値だけを表す型を返す。合成は 0005 で行う。
- 未対応の項目の警告は 0011 で扱う。この issue では未対応の項目を読み飛ばす。

## テスト方針

- 単体テスト：各項目の両方の書式（文字列とリスト、リストとマップ）、`shellSplit` の引用符とバックスラッシュ、`depends_on` の未知のサービスと循環のエラー、`healthcheck.disable`。
- テストの入力は `testdata/` に compose ファイルとして置く。

## 完了条件

- `internal/compose` が上記の項目を解析し、誤りをエラーとして返す。
- 上記の単体テストがあり、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。

## 解決方法

