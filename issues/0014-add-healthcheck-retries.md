# healthcheck.retries に対応する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-healthcheck-retries
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-22

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0007`（完了 2026-11-20）: init のヘルスチェックに加えるため。

## 目的

docs/design.md の「対応する項目」に従い、`healthcheck.retries` に対応する。

## 優先度根拠

unhealthy なサービスを準備完了の待ち時間（既定 180 秒）より早く検出できる。

## 現状

- `spec.Health` は `Test`、`Interval`、`Timeout`、`StartPeriod` を持ち、`retries` を持たない。
- `internal/compose/compose.go` の `decoder.healthcheck` は `retries` を読まず、0011 により `default` の `unsupportedKey` が `retries` を未対応のキーとして警告する。
- `internal/compose/testdata/forms.yml` の `unknown-keys` は `healthcheck.retries` を未対応のキーの例として使い、`TestLoadForms` がその警告を期待している。`retries` に対応したら、この例と期待する警告を替える。
- 0007 の init（`internal/supervisor/supervisor_linux.go`）は、ヘルスチェックの失敗を数えず、healthy になるまで `Interval` ごとに試し続ける。`StartPeriod` は実行の時刻に影響しない。

## 設計方針

- `start_period` を過ぎてから連続で失敗した回数が `retries` に達したら、そのサービスを unhealthy とみなし、init は準備完了を待たずに終了コード 1 で終わる。
- 省略した場合は回数の上限を設けない。Docker の既定値（3）とは異なる。初期化に時間のかかる DB が、`start_period` を書いていない compose.yml で unhealthy と判定されるのを避けるためである。
- `services.json` の `Health` に `Retries` を加える。

## テスト方針

- 単体テスト：連続失敗の数え方（成功で 0 に戻る、`start_period` 中は数えない）、省略時に上限がないこと。
- E2E テスト：必ず失敗するヘルスチェックと `retries` を持つサービスで、コンテナが終了コード 1 で終わること。

## 完了条件

- 上記が実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `healthcheck.retries` を記載している。

## 判断待ち

- Q1: compose で `retries` を省略し、イメージの `HEALTHCHECK` に `retries` がある場合に、イメージの値を使うか。
  - A（推奨）：compose の値、イメージの値、上限なしの順に決める。Docker Engine は、コンテナの設定の `Retries` が 0 ならイメージの値を使う（moby の `daemon/commit.go` の `merge`）。0005 は `Interval`、`Timeout`、`StartPeriod` をこの規則でイメージから引き継ぐと決めており、`retries` も同じ規則にすれば、イメージの作者が `interval` と `start_period` に合わせて決めた `retries` がそのまま組で使われる。
  - B：イメージの値は使わず、compose で書いた場合だけ上限を設ける（現在の設計方針）。イメージの `retries` が小さいと、初期化に時間のかかる DB が準備完了の前に unhealthy と判定されうるが、B ならその判定は compose に書いた場合だけに限られる。
  - 影響: 設計方針（省略時の扱いと、合成を 0005 の build で行うこと）、テスト方針（イメージの `retries` を引き継ぐ場合と引き継がない場合の確認）。
  - 回答:

## 解決方法

