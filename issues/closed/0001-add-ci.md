# GitHub Actions で手動で開始する CI を用意する

- Priority: High
- Created: 2026-11-16
- Completed: 2026-12-31
- Model: Opus 5.5
- Branch: feature/add-ci
- Polished: 2026-12-31
- Refreshed: 2026-12-30

## 目的

`make check`、`make build`、`make e2e` を、GitHub Actions の Linux と macOS のランナーで、必要なときに手動で実行できるようにする。
push、プルリクエスト、merge では自動で動かさない。
docs/design.md の「テストと CI」は、単体テストと結合テストを macOS と Linux で、E2E テストを GitHub Actions の Ubuntu ランナー（amd64、arm64）で実行すると定めている。
同じ文書の「OSS としての付帯ファイル」は、依存ライブラリの更新を Dependabot で追うと定めている。

## 優先度根拠

- docs/design.md は、CI の Ubuntu ランナーに入っている Docker Engine の版だけを正式対応とすると定めている。CI がなければ、正式対応の版を決められない。
- `0023`（リリース）が、この issue の CI を前提にしている。

## 現状

- `.github/workflows/` と `.github/dependabot.yml` は存在しない。GitHub Actions の実行は 1 回もない。
- 検証は、手元とクラウドのコンテナの `make check`、`make build`、`make e2e` だけで行っている。
- ツールの版は `mise.toml`（`go = "1.27"`、`golangci-lint = "2.16.0"`）で固定している。ワークフローを検査するツールはない。
- `GOOS` ごとに解析されるファイルが変わるので、`make lint` は実行した OS のファイルだけを解析する。
- リポジトリは private である。`main` の ruleset は、削除と force push の禁止と、直線の履歴だけを求め、必須のステータスチェックはない。

## 設計方針

### 開始の方法

- `.github/workflows/ci.yml` を作り、`on` には `workflow_dispatch` だけを書く。`push`、`pull_request`、`schedule` は書かない。
- 入力（`inputs`）は設けない。1 回の開始で、下の表のジョブをすべて動かす。
- 開始は、GitHub の Actions の画面でブランチを選ぶか、`gh workflow run ci.yml --ref <ブランチ>` で行う。検証の対象は選んだブランチの先頭であり、`main` に merge した結果ではない。`main` が進んでいるときは、先にブランチに取り込む。
- 必須のステータスチェックにはしない。開始しない限り結果が付かず、マージできなくなるためである。

### ジョブ

| ジョブ | ランナー | 実行する内容 | `timeout-minutes` |
|---|---|---|---|
| `check` | `ubuntu-26.04` と `macos-26` の matrix | `make check`、`make build` | 15 |
| `e2e` | `ubuntu-26.04` と `ubuntu-26.04-arm` の matrix | `docker version`、`make e2e` | 40 |

- `e2e` は `needs: check` にする。lint か単体テストが失敗したときに、E2E テストの時間を消費しないためである。
- ランナーは `-latest` ではなく OS の版で指定する。arm64 の Ubuntu には `-latest` のラベルがなく、`-latest` を使うと amd64 と arm64 で OS と Docker Engine の版がずれるためである。2026-12-30 の時点で、`ubuntu-26.04` と `ubuntu-26.04-arm` の Docker Engine はどちらも 29.4.2 である。
- `docker version` の出力をログに残す。0023 で、検証した Docker Engine の版をリリースごとに記載するためである。
- `timeout-minutes` は、止まらなくなったジョブが既定の 6 時間まで利用枠を消費するのを防ぐ。`e2e` の値は、`make e2e` の `go test -timeout 30m` より長くし、Go のテストが先にタイムアウトしてどのテストで止まったかを出力できるようにする。
- macOS では E2E テストを実行しない。理由は docs/design.md の「テストと CI」のとおりである。

### ツールの導入と権限

- ツールの導入は `jdx/mise-action` で行い、`mise.toml` の版をそのまま使う。CI 専用に版を書かない。
- ワークフローと `dependabot.yml` の静的解析に arbitre を使う。ユーザーが 2026-12-31 に指定した。`mise.toml` にパッチまで版を固定して加え（`arbitre = "3.2.0"`）、`make lint` で golangci-lint のあとに実行する。`make check` が `make lint` を含むので、CI の `check` のジョブでも実行される。設定ファイルは置かず、既定のプロファイル（`default`）で検査し、`--online` は使わない。
- arbitre が `run` のステップを検査するのに使う shellcheck も、`mise.toml` に版を固定して加える（`shellcheck = "0.12.0"`）。ユーザーが 2026-12-31 に指定した。PATH に shellcheck がないと arbitre は検査を飛ばし、GitHub の Ubuntu のランナーにだけ shellcheck が入っているので、OS によって検査が変わるのを防ぐためである。
- `actions/checkout` と `jdx/mise-action` は、コミットハッシュで固定し、版をコメントで添える。タグの付け替えで中身が変わるのを防ぐためである。ハッシュとコメントは Dependabot が更新する。
- ワークフローの `permissions` は `contents: read` だけにし、`actions/checkout` には `persist-credentials: false` を指定する。

### Dependabot

- `.github/dependabot.yml` を作り、`gomod` と `github-actions` の更新を週 1 回追う。
- どちらも `groups` で 1 つの PR にまとめる。Dependabot の PR でも CI は自動で動かず、確かめるには PR ごとに手動で開始するためである。
- どちらも `cooldown.default-days` を 7 にする。arbitre の `dependabot-cooldown` の規則が求めるためであり、公開された直後の乗っ取られた版や壊れた版を取り込まないためである。
- `mise.toml` の版は対象にしない。golangci-lint の版は、CODEBASE.md の「開発ツールの導入」の手順で上げる。

### 利用枠の見積もり

private リポジトリでは、標準のランナーの利用がアカウントの利用枠（GitHub Free は月 12 ドル分、Pro は月 18 ドル分）から引かれる。
支払い方法を登録していなければ、枠を使い切った時点で実行が止まり、請求は発生しない。
時間は、ジョブごとに分単位で切り上げられる。
public リポジトリでは、標準のランナーは無料である。

| ジョブ | 1 分の単価 | 見込みの時間 | 見込みの額 |
|---|---|---|---|
| `check`（`ubuntu-26.04`） | 0.006 ドル | 3 分 | 0.018 ドル |
| `check`（`macos-26`） | 0.062 ドル | 3 分 | 0.186 ドル |
| `e2e`（`ubuntu-26.04`） | 0.006 ドル | 7 分 | 0.042 ドル |
| `e2e`（`ubuntu-26.04-arm`） | 0.005 ドル | 7 分 | 0.035 ドル |

1 回の開始で約 0.28 ドルになり、GitHub Free の枠では月に 40 回ほど開始できる。
見込みの時間は、クラウドのコンテナでの実測からの推定である。
CPU を 2 つに制限し、キャッシュがない状態で、`make check` と `make build` は合わせて 100 秒だった。
`make e2e` は、CPU を制限せずに 195 秒から 230 秒だった。
GitHub のランナーでの時間は測っていないので、実装のときに実測して CODEBASE.md に書く。

### 実装の進め方

`workflow_dispatch` は、ワークフローのファイルが既定のブランチ（`main`）にないと開始できない。
そのため、実装 PR をマージするまで CI を動かして確かめられない。
検証のために `pull_request` を一時的に加えることはせず、1 issue 1 PR の例外として、次の 2 つの PR に分ける。

1. ワークフロー、Dependabot の設定、arbitre の導入、文書を加える PR。手元で arbitre を実行して、ワークフローと `dependabot.yml` に指摘がないことを確かめる。issue は close しない。
2. マージ後に `main` で CI を開始し、結果を確かめて close する PR。失敗したら、この PR のブランチで直し、`--ref` でそのブランチを指定して再び開始する。CODEBASE.md の所要時間の記載と、`## 解決方法` の記入もこの PR で行う。

## 変更対象

- `.github/workflows/ci.yml`（新規）
- `.github/dependabot.yml`（新規）
- `mise.toml`：arbitre と shellcheck を加える。
- `Makefile`：`lint` で arbitre を実行する。
- docs/design.md の「テストと CI」：CI を手動で開始することと、arbitre でワークフローを検査することを加える。
- CODEBASE.md：CI の節を加える。開始の方法、ジョブの構成、所要時間と利用枠の消費、ランナーの版を上げるときに `ci.yml` を変えることを書く。「開発ツールの導入」の表、`make lint` の説明、「静的解析と整形」に arbitre を加える。
- CHANGELOG.md

## テスト方針

テストコードは加えない。次の 2 点を GitHub Actions の上で確かめる。

- 1 つ目の PR をマージしたあと、`main` を指定して CI を開始し、すべてのジョブが成功すること。GitHub のランナーで E2E テストを動かすのはこれが初めてなので、AppArmor が有効な Ubuntu と arm64 での動作も、ここで確かめる。
- わざと lint の違反を入れたコミットを一時的なブランチに push し、それを指定して CI を開始すると、`check` が失敗し、`e2e` が実行されないこと。確かめたら、ブランチを消す。

## 完了条件

- `.github/workflows/ci.yml` があり、`on` が `workflow_dispatch` だけである。
- 手動で開始した CI で、`make check` と `make build` が `ubuntu-26.04` と `macos-26` の両方で成功する。
- 同じ CI で、`make e2e` が `ubuntu-26.04` と `ubuntu-26.04-arm` の両方で成功する。
- lint の違反で `check` が失敗し、`e2e` が実行されないことを確かめている。
- push、PR の作成、マージで CI が開始されないことを、Actions の実行の一覧で確かめている。
- `.github/dependabot.yml` があり、`gomod` と `github-actions` を週 1 回、それぞれ 1 つの PR にまとめ、7 日の cooldown を置いて更新する。
- `mise.toml` に arbitre と shellcheck がパッチまで固定してあり、`make lint` が arbitre を実行する。`arbitre` の既定のプロファイルで、shellcheck による `run` のステップの検査を含めて、ワークフローと `dependabot.yml` に指摘がない。
- docs/design.md と CODEBASE.md に、変更対象に書いた内容を加えている。CODEBASE.md の所要時間は実測した値である。
- CHANGELOG.md の `## develop` に、`ADD` として手動で開始する CI の追加を記載している。

## スコープ外

- 自動での開始（`push`、`pull_request`、`schedule`）。ユーザーの指定により加えない。
- リリースのワークフロー。0023 で扱う。
- Go のビルドキャッシュとモジュールのキャッシュ。所要時間を実測する前には加えない。
- podman と、Windows のランナーでの検証。

## 参考

- 利用枠と単価：https://docs.github.com/en/billing/concepts/product-billing/github-actions と https://docs.github.com/en/billing/reference/actions-runner-pricing
- ランナーの一覧：https://docs.github.com/en/actions/reference/runners/github-hosted-runners

## reopened にした理由

ユーザーが 2026-12-30 に再開を指示した。
pending にした理由は、private リポジトリでの GitHub Actions の利用枠の消費を抑えることだった。
Pending 解除条件（ある程度形になり、ユーザーが CI を使うと判断したこと）は、次の 2 点で満たされた。

- 形になったこと：compose の解析、`build`、`init`、`run`、`info` と、それらの E2E テスト（0002 から 0020、0025、0027 から 0033）が完了している。
- ユーザーが CI を使うと判断したこと：再開の指示に加えて、push や merge で自動で動かさず、手動で開始することを指定した。手動で開始するときだけ利用枠を消費するので、消費を抑えるという保留の理由とも両立する。

## 解決方法

2 つの PR で実装した。

1 つ目の PR で、手動で開始する CI と Dependabot の設定を加えた。

- `.github/workflows/ci.yml`：`on` は `workflow_dispatch` だけである。`check` のジョブ（`ubuntu-26.04` と `macos-26`）で `make check` と `make build` を、`needs: check` の `e2e` のジョブ（`ubuntu-26.04` と `ubuntu-26.04-arm`）で `docker version` と `make e2e` を実行する。`timeout-minutes` は 15 と 40 である。`actions/checkout`（v7.0.1）と `jdx/mise-action`（v5.8.0）はコミットハッシュで固定し、`permissions` は `contents: read`、`persist-credentials: false` にした。
- `.github/dependabot.yml`：`gomod` と `github-actions` を週 1 回、`groups` でそれぞれ 1 つの PR にまとめ、`cooldown.default-days` を 7 にした。
- ユーザーの指定で、ワークフローと `dependabot.yml` の静的解析に arbitre（3.2.0）を、arbitre が `run` のステップを検査するのに使う shellcheck（0.12.0）を、`mise.toml` に固定して加えた。`make lint` が golangci-lint のあとに arbitre を実行する。cooldown は arbitre の `dependabot-cooldown` の指摘に合わせて加えた。
- docs/design.md の「テストと CI」と「OSS としての付帯ファイル」、CODEBASE.md の「開発ツールの導入」「ビルドとテストのタスク」「CI」「Dependabot」「静的解析と整形」「コードの配置」、CHANGELOG.md の `## develop` の ADD を更新した。

2 つ目の PR で、CI の結果を確かめ、CODEBASE.md の「所要時間と利用枠の消費」を実測の値にした。

### 検証結果

- `main` の 1 つ目の PR のマージコミット（`98310d2`）を指定して開始した CI で、`check`（`ubuntu-26.04` 2 分 51 秒、`macos-26` 1 分 0 秒）と `e2e`（`ubuntu-26.04` 6 分 29 秒、`ubuntu-26.04-arm` 6 分 39 秒）がすべて成功した。GitHub の Ubuntu のランナーで E2E テストを動かしたのはこれが初めてで、amd64 と arm64 の両方で通った。ランナーで AppArmor が有効かどうかは確かめていない。
- 両方の Ubuntu のランナーの Docker Engine は 29.4.2、containerd は v2.4.3 だった。
- mise が arbitre と shellcheck を導入し、`make lint` の arbitre に指摘はなかった。
- lint の違反（`gosec` と `unused`）を入れた一時的なブランチを指定して開始した CI で、両方の `check` が `make lint` で失敗し、`e2e` は skipped になった。
- Actions の実行の一覧で、CI の実行は `workflow_dispatch` の 2 回だけだった。1 つ目の PR の作成、そのブランチへの push、merge と、一時的なブランチの push では CI が動いていない（event が `push` と `pull_request` の実行は 0 件）。
- Dependabot が `gomod` の 3 件の更新を 1 つの PR にまとめて作った。
- CI の開始は、このセッションからはできないので、ユーザーが行った。結果は GitHub の API でジョブの時間とログを読んで確かめた。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/55
- マージコミット: `98310d2` (`0001 GitHub Actions で手動で開始する CI を用意する (#55)`)
- PR: https://github.com/Yasushi/ocicompose/pull/60
- マージコミット: `9e2dc0e` (`0001 GitHub Actions で手動で開始する CI を用意する (#60)`)
