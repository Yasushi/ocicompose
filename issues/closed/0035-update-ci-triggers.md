# CI をプルリクエストと main への push で自動で動かす

- Priority: Medium
- Created: 2027-01-01
- Completed: 2027-01-02
- Model: Claude
- Branch: feature/update-ci-triggers
- Polished: 2027-01-02
- Refreshed: {YYYY-MM-DD}

## 関連 issue

- `0001`（完了 2026-12-31）: 手動で開始する CI を作った。`on` を `workflow_dispatch` だけにしたのは、private リポジトリで利用枠の消費を抑えるためのユーザーの判断（2026-12-30）である。この issue はその判断の前提が変わったので見直す。
- `0023`（完了 2027-01-01）: リリースの手順の 2 で、リリース用のブランチの CI を手で開始する。この issue で手順が変わる。
- `0036`（open）: govulncheck を CI に加える。同じ `ci.yml` を変えるので、この issue の後に実装する。
- `0037`（open）: e2e のジョブで Docker Engine の版をジョブの summary に書く。同じ `ci.yml` を変えるので、この issue の後に実装する。

## 目的

CI をプルリクエストと `main` への push で自動で動かし、手で開始するコマンドをなくす。
2027.01.1 のリリース（2027-01-01）では、12:22 から 13:40（UTC）までに CI を手で 7 回開始した（うち 2 回は取り消し）。
リリースのブランチを rebase するたびと、リリースノートの修正の PR（#79）で lint の指摘を直したときに、開始し直す必要があった。
開始のコマンドはこのアプリのセッションからは実行できないので、毎回ユーザーがコマンドを受け取って打っていた。

手動で開始するだけにしたのは、private リポジトリではランナーの利用がアカウントの利用枠から引かれるからだった（0001）。
リポジトリは 2027-01-01 に public にした。
GitHub の文書は、public リポジトリでは標準の GitHub-hosted runners を無料で使えるとしている（[How use of GitHub Actions is measured](https://docs.github.com/en/billing/concepts/product-billing/github-actions)、2027-01-01 に確認）。
`ci.yml` のランナー（`ubuntu-26.04`、`ubuntu-26.04-arm`、`macos-26`）はどれも larger runners ではない。
手動にした理由はなくなった。

## 優先度根拠

PR のたびに手で開始する手間は、リリースに限らずすべての PR にかかる。
Dependabot の PR も手で開始しないと確かめられない。
ただし、開始すれば今でも確かめられるので、急ぎではない。

## 現状

- `.github/workflows/ci.yml` の `on` は `workflow_dispatch` だけである。冒頭のコメントは「利用枠を消費するのは、手動で開始したときだけにするためである」と書く。
- `ci.yml` の `permissions` は `contents: read` だけで、`actions/checkout` は `persist-credentials: false` である。
- `check` と `e2e` の `timeout-minutes` のコメントは、止まったジョブが利用枠を消費するのを防ぐためと書く。
- `main` の ruleset（id 27429431）は、削除の禁止、force push の禁止、直線の履歴の 3 つの規則だけを持つ。必須のステータスチェックはない（2027-01-01 に `gh api repos/Yasushi/ocicompose/rulesets/27429431` で確かめた）。
- CODEBASE.md の「CI」は、手動で開始する理由、開始の方法、検証の対象がブランチの先頭で `main` に merge した結果ではないこと、必須のステータスチェックにしない理由（開始しない限り結果が付かずマージできなくなる）を書く。
- CODEBASE.md の「Dependabot」と `.github/dependabot.yml` のコメントは、Dependabot の PR でも CI は自動で動かないので、開始の回数を抑えるために更新を `groups` で 1 つの PR にまとめると書く。
- docs/design.md の「テストと CI」は、CI を手動で開始したときだけ動かし、必須のステータスチェックにしないと書く。「OSS としての付帯ファイル」の表は `ci.yml` を「手動で開始する CI」と書き、その下の段落は Dependabot の PR ごとに手動で開始すると書く。
- ユーザーは 2027-01-01 に、Actions の設定の「Approval for running fork pull request workflows from contributors」を「Require approval for all external contributors」にした。CONTRIBUTING.md は外部からのプルリクエストを受け付けない。

## 設計方針

### 開始の契機

`ci.yml` の `on` を次の 3 つにする。

- `pull_request`（`branches: [main]`）：`main` に向けた PR の作成と push で動く。検証の対象は、GitHub が作る PR のブランチと `main` を merge したコミットになる。
- `push`（`branches: [main]`）：`main` に入ったコミットを確かめる。
- `workflow_dispatch`：PR のないブランチを確かめたいときのために残す。

`pull_request_target` は使わない。
fork からの PR に書き込みの権限を渡さないためである。
`pull_request` では fork からの PR のトークンは読み取りだけになり、secrets も渡らない。
外部の contributor の PR はユーザーの設定で承認するまで動かない。

### 同じ PR の古い実行の取り消し

同じ PR に続けて push したときは前の実行を取り消す。
rebase して force push するたびに、古いコミットの実行がランナーを使い続けないようにするためである。

```yaml
concurrency:
  group: ${{ github.event_name == 'pull_request' && format('ci-pr-{0}', github.event.pull_request.number) || format('ci-run-{0}', github.run_id) }}
  cancel-in-progress: true
```

`main` への push と手動の開始の実行は取り消さない。
続けてマージしたときもそれぞれのコミットの結果を残すためである。
そのために、PR 以外の実行は `github.run_id` で実行ごとに別の group にする。
`main` への push を `github.ref` の同じ group にすると、`cancel-in-progress` が false でも、待っている実行は後から来た実行に置き換えられて取り消される（GitHub の `concurrency` の仕様）。
1 つ目の実行が終わる前に 2 つ目と 3 つ目をマージすると、待っていた 2 つ目の実行が取り消される。

### 必須のステータスチェック

`main` の ruleset に、次の 4 つを必須のステータスチェックとして加える。

- `check (ubuntu-26.04)`
- `check (macos-26)`
- `e2e (ubuntu-26.04)`
- `e2e (ubuntu-26.04-arm)`

必須にしなかった理由（開始しない限り結果が付かずマージできなくなる）は、自動で動くのでなくなる。
文書だけの PR も 10 分ほど待つことになるが、`paths` で CI を飛ばすと必須のチェックが付かずにマージできなくなるので、`paths` では絞らない。
ruleset の変更はユーザーが行う。
この issue の PR をマージして、PR で 4 つのチェックが付くことを確かめてから変える。

### 利用枠についての記述

ワークフローと文書から、利用枠の消費を理由にした記述を消す。

- `ci.yml` の冒頭のコメントを、開始の契機の説明に書き換える。ジョブの名前か matrix の OS を変えるときは ruleset も変えることを書き添える。
- `timeout-minutes` は残し、コメントを「止まったジョブがランナーを既定の 6 時間使い続けないようにする」に改める。`release.yml` の同じコメントも改める。
- `dependabot.yml` の `groups` は残す。理由のコメントを、PR の数を抑えて CI の実行とレビューを 1 回にまとめるためと改める。

## 変更対象

- `.github/workflows/ci.yml`
- `.github/workflows/release.yml`（`timeout-minutes` のコメントだけ）
- `.github/dependabot.yml`（コメントだけ）
- CODEBASE.md：「CI」（開始の契機、検証の対象、必須のステータスチェック、所要時間の節の開始から終了までの説明、ランナーの版を上げるときに ruleset も変えること）、「Dependabot」、「リリース」の「release.yml」のスナップショットを `ci.yml` のジョブにしなかった理由と、手順の 2 と 4、「コードの配置」の `.github/workflows/` の説明
- docs/design.md：「テストと CI」、「OSS としての付帯ファイル」の表の `ci.yml` の行とその下の段落、「リポジトリの構成」の `ci.yml` の説明
- CHANGELOG.md の `## develop`

## テスト方針

- `make lint` で arbitre の検査を通す。
- この issue の PR 自体で、`pull_request` の実行が 4 つのジョブで動くことを確かめる。`pull_request` は PR のブランチの `ci.yml` で動くので、マージの前に確かめられる。
- 同じ PR に 2 回続けて push し、1 回目の実行が取り消されることを確かめる。
- マージのあと、`main` への push で実行が動くことを確かめる。結果は `## 解決方法` に書く。

## スコープ外

- `make snapshot` を `ci.yml` のジョブにすること。`snapshot` は GoReleaser の changelog の処理を飛ばすので、2027.01.1 で本文が空になった誤りは検出できなかった。`release.yml` をブランチで開始する今の方法を残す。
- macOS のホストでの E2E テスト。GitHub Actions の macOS ランナーでは Docker を動かせない（docs/design.md の「テストと CI」）ので、リリースの前に手で確かめることは変えない。

## 完了条件

- `ci.yml` の `on` が `pull_request`（`main`）、`push`（`main`）、`workflow_dispatch` であり、`concurrency` で同じ PR の古い実行を取り消す。
- この issue の PR で、`pull_request` の実行が 4 つのジョブとも成功している。
- `main` への push で CI が動き、成功している。
- ワークフロー、`dependabot.yml`、CODEBASE.md、docs/design.md に、利用枠の消費を理由にした記述と、CI を手動で開始したときだけ動かすという記述が残っていない。
- `main` の ruleset に 4 つの必須のステータスチェックを加えたことを、ユーザーの操作として `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に、`UPDATE` として CI をプルリクエストと `main` への push で自動で動かすようにしたことを記載している。

## 解決方法

`.github/workflows/ci.yml` の `on` を `pull_request`（`main`）、`push`（`main`）、`workflow_dispatch` にした。
`pull_request_target` は使わない。
`concurrency` は、PR の実行を PR の番号で同じ group にして前の実行を取り消し、PR 以外の実行は `github.run_id` で実行ごとに別の group にした。
設計方針の例からこの形に変えた理由は「同じ PR の古い実行の取り消し」に書いた（実装 PR の polished のコミット）。

ワークフローと文書から、利用枠の消費を理由にした記述と、CI を手動で開始したときだけ動かすという記述を消した。

- `ci.yml` の冒頭のコメントを開始の契機の説明にし、ジョブの名前か matrix の OS を変えるときは ruleset も変えることを書いた。`ci.yml` と `release.yml` の `timeout-minutes` のコメントを、ランナーを既定の 6 時間使い続けないようにすると改めた。
- `dependabot.yml` の `groups` の理由を、PR の数を抑えて CI の実行とレビューを 1 回で済ませるためと改めた。
- CODEBASE.md の「CI」に、開始の契機と検証の対象の表、`concurrency` の説明、「必須のステータスチェック」の節を書いた。ランナーの版を上げる手順に ruleset の更新を加えた。「release.yml」のスナップショットを `ci.yml` のジョブにしない理由を、スコープ外に書いた理由に改めた。リリースの手順の 2 と 4 を、リリース用の PR で CI が自動で動く形にした。「Dependabot」と「コードの配置」の記述も改めた。
- docs/design.md の「テストと CI」、「OSS としての付帯ファイル」の表とその下の段落、「リポジトリの構成」の `ci.yml` の説明を改めた。
- CHANGELOG.md の `## develop` の `UPDATE` に記載した。

### 検証結果

- 実装 PR の最初の push（2027-01-02）で、`pull_request` の実行（run 53300994507）が手で開始せずに動き、4 つのジョブがすべて成功した。`check` の `make lint` で、arbitre がワークフローと `dependabot.yml` を検査して指摘がなかった。コミットに付いたチェックの名前は `check (ubuntu-26.04)`、`check (macos-26)`、`e2e (ubuntu-26.04)`、`e2e (ubuntu-26.04-arm)` だった。
- 実行の開始から全ジョブの終了までは 8 分 24 秒だった。
- 同じ PR に続けて 2 回 push した（解決方法の追記と close のコミット）。1 回目の push の実行（run 53302278698）は、2 回目の push の実行（run 53302318132）が始まったところで `cancelled` になり、3 つのジョブがすべて取り消された。
- マージした `c60bc97` の `main` への push で、`push` の実行（run 53304117637）が動き、4 つのジョブがすべて成功した（2027-01-02、開始から終了まで 8 分 25 秒）。

### ユーザーの操作

`main` の ruleset（id 27429431）に 4 つの必須のステータスチェックを加えるのは、ユーザーが行う。
このアプリのセッションからは ruleset を変えられない。
ユーザーは実装 PR のマージの後（2027-01-02）に、ruleset に「Require status checks to pass」の規則を加えた。
`gh api repos/Yasushi/ocicompose/rulesets/27429431` で、`required_status_checks` に `check (macos-26)`、`check (ubuntu-26.04)`、`e2e (ubuntu-26.04)`、`e2e (ubuntu-26.04-arm)` の 4 つがあり、どれも GitHub Actions（`integration_id` 15368）のチェックであることを確かめた。
`strict_required_status_checks_policy` は false で、マージの前に PR のブランチを `main` に追いつかせることは求めない。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/81
- マージコミット: `c60bc97` (`0035 CI をプルリクエストと main への push で自動で動かす (#81)`)
