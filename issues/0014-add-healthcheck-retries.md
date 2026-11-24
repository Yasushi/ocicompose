# healthcheck.retries に対応する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-healthcheck-retries
- Polished: 2026-11-24
- Refreshed: 2026-11-22

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0005`（完了 2026-11-18）: `retries` を、`interval`、`timeout`、`start_period` と同じ規則でイメージの `HEALTHCHECK` と合成するため。
- `0007`（完了 2026-11-20）: init のヘルスチェックに加えるため。

## 目的

docs/design.md の「対応する項目」に従い、`healthcheck.retries` に対応する。
`start_period` を過ぎてから連続で失敗した回数が `retries` に達したサービスを unhealthy とみなし、init は準備完了を待たずに終了コード 1 で終わる。

## 優先度根拠

unhealthy なサービスを、準備完了を待つ時間（既定 180 秒）より早く検出できる。

## 現状

compose の解析：

- `internal/compose/compose.go` の `Healthcheck` は `Test`、`Interval`、`Timeout`、`StartPeriod` を持ち、`retries` の欄を持たない。
- `decoder.healthcheck` は `retries` を読まず、0011 により `default` の `unsupportedKey` が `retries` を未対応のキーとして警告する。
- `internal/compose/testdata/forms.yml` の `unknown-keys` は、`healthcheck.retries: 3` を未対応のキーの例として使う。`TestLoadForms` はその警告（`testdata/forms.yml:70:7: services.unknown-keys.healthcheck.retries: ...`）を期待し、期待値のコメントも `retries` を例に挙げる。

`services.json`：

- `internal/spec/spec.go` の `spec.Health` は `Test`、`Interval`、`Timeout`、`StartPeriod` を持ち、`retries` の欄を持たない。`StartPeriod` のコメントは「失敗を数えない起動直後の猶予」だが、0007 の init は `StartPeriod` を使わない。
- `spec.Decode` は未知のキーをエラーにする。`internal/spec/spec_test.go` の「ヘルスチェックに未知のキーがある」は、`"retries": 3` を未知のキーの例として使う。

build の合成：

- `cmd/ocicompose/service.go` の `serviceHealth` は、`Interval`、`Timeout`、`StartPeriod` を、compose の値、イメージの `HEALTHCHECK` の値、既定値の順に、0 でない最初のものに決める（`firstPositive`）。Docker Engine の合成（moby の `daemon/commit.go` の `merge`）と同じ規則である。
- イメージの `HEALTHCHECK` の `Retries` は、go-containerregistry の `v1.HealthConfig.Retries`（`int`）に入る。`serviceHealth` はこの値を読まない。

init のヘルスチェック（`internal/supervisor/supervisor_linux.go`）：

- `startService` は、サービスを起動してから `Interval` の後に 1 回目のヘルスチェックを実行する。
- `runHealth` は `healthState.attempts` を増やしてヘルスチェックを起動する。起動に失敗した場合は、`Interval` の後に次を実行する。
- `healthDone` は、`Timeout` を過ぎずに終了コード 0 で終わったら healthy とし、そのサービスのヘルスチェックをやめる。それ以外は `Interval` の後に次を実行する。失敗の回数は数えない。
- healthy になったサービスのヘルスチェックは再び実行しないので、一度成功したあとに失敗が続くことはない。
- 準備完了を待つ時間を過ぎると、healthy でないサービスを `not healthy after <時間>` とログに出し、終了コード 1 で終わる。
- これらの処理は Linux 用のファイルにあり、単体テストがない。ビルドタグのない `internal/supervisor/supervisor.go` には、`startable` などの判定の関数を置き、単体テストで確かめている。

## 設計方針

### compose の解析

- `Healthcheck` に `Retries int` を加える。0 は書かなかったことを表す。`Interval` などの時間と同じ扱いである。
- `retries` は 10 進数の 0 以上の整数として読む。null は書かなかったことを表す。負の値と、整数として解釈できない値（`3.5`、`three`、リストなど）はエラーにする。
- `retries: 0` は、書かなかったのと同じに扱う。Docker Engine も 0 を未指定として扱い、既定値かイメージの値を使う。

### `services.json`

- `spec.Health` に `Retries int` を加える（JSON のキーは `retries`、0 なら書き出さない）。0 は回数の上限がないことを表す。
- `spec.Marshal` と `spec.Decode` は、負の `retries` をエラーにする。時間が負の場合と同じ扱いである。
- `SchemaVersion` は上げない。追加する欄は省略できるので、新しい init は `retries` のない `services.json` を読める。統合イメージには、`services.json` を書いたホスト用 CLI と同じビルドのイメージ内用バイナリを入れるので、古い init が新しい `services.json` を読むことはない。

### build の合成

- `Retries` は、compose の値、イメージの `HEALTHCHECK` の `Retries`、0（上限なし）の順に、正の最初の値に決める。`Interval`、`Timeout`、`StartPeriod` と同じ規則であり、Docker Engine の `merge` もコンテナの設定の `Retries` が 0 ならイメージの値を使う。
- これにより、イメージの作者が `interval` と `start_period` と組で決めた `retries` が、そのまま組で使われる。
- compose にもイメージにも `retries` がなければ、回数の上限を設けない。Docker の既定値（3）とは異なる。docs/design.md の「対応する項目」が述べるとおり、`start_period` を書いていない既存の compose.yml で、初期化に時間のかかる DB（公式の mysql など）が準備完了の前に unhealthy と判定されるのを避けるためである。
- イメージの `Retries` が負の場合は、0 と同じく未指定として扱う。`firstPositive` がイメージの負の時間を扱うのと同じである。

### init での失敗の数え方

Docker Engine の判定（moby の `daemon/health.go` の `handleProbeResult`）に合わせ、次のように数える。

- 失敗とは、ヘルスチェックの起動の失敗、`Timeout` の超過、0 以外の終了コードのどれかである。
- ヘルスチェックを起動した時刻が、サービスを起動した時刻から `StartPeriod` を過ぎていない場合は、失敗を数えない。Docker Engine と同じく、判定には終了した時刻ではなく起動した時刻を使う。
- 数えた失敗が連続して `Retries` 回に達したら、そのサービスを unhealthy とし、`<サービス名>: unhealthy after <回数> consecutive failures` とログに出して、停止の処理に入り終了コード 1 で終わる。
- `Retries` が 0 なら、失敗を数えるだけで unhealthy にはしない。準備完了を待つ時間を過ぎた場合の扱いは現状のままである。
- 成功すれば healthy になり、そのサービスのヘルスチェックをやめる。失敗の連続は成功で途切れるが、healthy のあとにヘルスチェックを実行しないので、連続の数を 0 に戻す処理は要らない。
- `start_period` の中で成功した場合も、Docker Engine と同じく healthy にする。

失敗を数えるかどうかと、unhealthy に達したかどうかの判定は、ビルドタグのない `internal/supervisor/supervisor.go` に、時刻を引数で受け取る関数か型として置く。
Linux 用のファイルからは、サービスを起動した時刻とヘルスチェックを起動した時刻を渡して呼ぶ。
判定を macOS でも単体テストで確かめるためである（CODEBASE.md の「コードの配置」の `internal/supervisor/` の約束）。

### docs/design.md

- 「対応する項目」の `healthcheck.retries` の記述に、イメージの `HEALTHCHECK` の `Retries` を引き継ぐことを書き足す。
- 「`retries` を省略した場合の扱いは、Docker と異なる」の段落を、「compose にもイメージにも `retries` がない場合」の扱いとして書き直す。

## テスト方針

単体テストで判定と合成を、E2E テストで init が終了することを確かめる。

- compose の解析：`retries` の値（正の整数、0、null）と、誤り（負の値、`3.5`、文字列、リスト）のメッセージ。`retries` を警告しないこと。
- `services.json`：`retries` の書き出しと読み込み、0 を書き出さないこと、負の値を `Marshal` と `Decode` がエラーにすること。
- build の合成：`serviceHealth` で、compose の値、イメージの値、上限なしの順に決まること。compose の 0 とイメージの負の値を未指定として扱うこと。
- init の判定：`supervisor.go` に置いた判定について、次を確かめる。
  - `StartPeriod` の中で起動したヘルスチェックの失敗を数えないこと。境界（ちょうど `StartPeriod` を過ぎた時刻）を含む。
  - `StartPeriod` を過ぎてからの失敗が `Retries` 回に達したら unhealthy になり、`Retries - 1` 回では unhealthy にならないこと。
  - `Retries` が 0 なら、何回失敗しても unhealthy にならないこと。
- E2E テスト：必ず失敗するヘルスチェック（`test: ["CMD", "false"]`）、短い `interval`、`retries` を持つサービスの compose ファイルを `e2e/testdata/` に置く。次を確かめる。
  - コンテナが終了コード 1 で終わること。
  - init のログに `unhealthy after` が出ること。
  - 準備完了を待つ時間より早く終わること。`OCICOMPOSE_READY_TIMEOUT` を長くして、待つ時間を過ぎたことによる終了と区別する。

既存のテストは次のように替える。

- `forms.yml` の `unknown-keys` の未対応のキーの例を、`retries` から `start_interval` に替える。`TestLoadForms` の期待する警告とコメントも合わせる。
- `spec_test.go` の「ヘルスチェックに未知のキーがある」の例を、`retries` から別のキーに替える。

## 完了条件

- 上記の設計方針のとおりに実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `spec.Health.StartPeriod` のコメントが、init の実際の扱いと一致している。
- docs/design.md の「対応する項目」が、設計方針のとおりに更新されている。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `healthcheck.retries` を記載している。

## 解決方法
