# CI とリリースで使う mise とツールの版とチェックサムを固定する

- Priority: Low
- Created: 2027-01-01
- Completed: {YYYY-MM-DD}
- Model: Claude
- Branch: feature/update-pin-mise
- Polished: {YYYY-MM-DD}
- Refreshed: {YYYY-MM-DD}

## 関連 issue

- `0035`（open）、`0036`（open）、`0037`（open）、`0038`（open）: どれも `ci.yml` か `release.yml` を変える。この issue は `jdx/mise-action` のステップの入力を変えるので、先にマージしたほうにもう片方を合わせる。

## 目的

GitHub Actions のジョブで使う mise 本体の版とチェックサム、mise が導入するツールのチェックサムを固定する。
公開前のセキュリティレビュー（2027-01-01）が重要度「低」の任意の対処として挙げたものである。
`release` のジョブは `contents: write` の権限を持つので、上流が乗っ取られた場合に、改ざんされたツールがこの権限のもとで動く余地を減らす。

あわせて、ユーザーが 2027-01-01 に設定した GitHub Actions の設定を CODEBASE.md に書く。
許可するアクションを選んで限っているので、ワークフローに新しいアクションを加えるときは設定も変える必要があり、そのことを文書から辿れるようにするためである。

## 優先度根拠

書き込みの権限を持つのは Yasushi だけで、ツールはそれぞれの提供元から取得している。
レビューは任意の対処としている。

## 現状

- `ci.yml` と `release.yml` の `jdx/mise-action`（v5.8.0、コミットハッシュで固定）に `version` と `sha256` を渡していない。レビューによると、この場合は 24 時間以上たった最新の安定版の mise を取得する。
- `mise.lock` はない。レビューによると、mise-action は `mise.lock` があると `--locked` を付けて導入する。
- `release` のジョブでは、mise-action の入力 `github_token` の既定値 `github.token`（`contents: write`）が mise の導入に使われる。ピン留めした版の `action.yml` では、既定でこのトークンを後のステップに渡さない（`persist_github_token: false`）（レビューの記述）。
- mise.toml で版を固定しているツールは、go（`1.27`、系列だけの指定）、golangci-lint、arbitre、shellcheck、goreleaser である。
- ユーザーは 2027-01-01 に GitHub Actions の設定を次のようにした（ユーザーの報告）。この設定はこのアプリのセッションからは読めない（`actions/permissions` の API がプロキシで 403 になる）。
  - Actions permissions：「Allow Yasushi, and select non-Yasushi, actions and reusable workflows」で、GitHub が作ったアクションと `jdx/mise-actions@*` を許可した。報告の文面の `jdx/mise-actions` は、ワークフローが使う `jdx/mise-action` と 1 文字違う。
  - Approval for running fork pull request workflows from contributors：「Require approval for all external contributors」
  - Workflow permissions：「Read repository contents and packages permissions」
- CODEBASE.md には GitHub Actions の設定についての記述がない。

## 設計方針

### mise 本体

`ci.yml` と `release.yml` のすべての `jdx/mise-action` のステップに、`version` と `sha256` を渡す。
版は実装の時点の mise の安定版とし、`sha256` は mise の GitHub Releases が公開するチェックサムから取る。
mise の版を上げる手順（版とチェックサムの取り方、変える箇所）を CODEBASE.md の「開発ツールの導入」に書く。
Dependabot は mise-action の入力を更新しないので、手で上げる。

### ツールのチェックサム

`mise lock` で `mise.lock` を作ってコミットする。
ロックするプラットフォームは、CI のランナー（linux の x64 と arm64、macOS の arm64）と、開発に使う macOS の arm64 である。
go は mise.toml で系列だけを指定しているので、`mise.lock` には解決した版が入る。
go の版を上げるときは `mise.lock` を更新する手順を CODEBASE.md に書く。
`mise.toml` のほかのツールの版を上げる手順にも、`mise lock` の実行を加える。

実装では次を確かめる。

- mise-action が `mise.lock` を読んで `--locked` で導入し、チェックサムが一致しないと失敗すること。
- 手元の `mise install` が `mise.lock` のある状態で動くこと。
- 0036 で govulncheck を mise.toml に加えていれば、そのバックエンドが `mise.lock` に対応していること。対応していなければ、そのツールがロックの対象外であることを CODEBASE.md に書く。

### GitHub Actions の設定の記録

CODEBASE.md の「CI」に、ユーザーが設定した 3 つの項目と理由を書く。
ワークフローに新しいアクションを加えるときは、Actions permissions の許可の一覧にも加えることを書く。
許可の一覧の `jdx/mise-action` の綴りは、実装の前にユーザーが確かめる（「現状」の 1 文字の違い）。

## 変更対象

- `.github/workflows/ci.yml`
- `.github/workflows/release.yml`
- `mise.lock`（新規）
- CODEBASE.md：「開発ツールの導入」、「CI」
- CHANGELOG.md の `## develop`

## テスト方針

- `make lint` で arbitre の検査を通す。
- CI の実行で、mise-action のログに渡した版の mise が入り、`--locked` で導入したことを確かめる。
- `mise.lock` の 1 つのツールのチェックサムを書き換えた一時的なブランチで CI を開始し、導入が失敗することを確かめる。一時的なブランチはマージしない。
- `release.yml` はブランチで開始した `snapshot` のジョブで確かめる。

## スコープ外

- `actions/checkout` と `jdx/mise-action` の固定。すでにコミットハッシュで固定している。
- Actions の設定の「Require actions to be pinned to a full-length commit SHA」の有効化。リポジトリの設定であり、ユーザーが判断する。

## 完了条件

- すべての `jdx/mise-action` のステップに `version` と `sha256` を渡している。
- `mise.lock` があり、CI の mise-action が `--locked` で導入している。
- チェックサムを書き換えた一時的なブランチで導入が失敗したことを `## 解決方法` に書いている。
- CODEBASE.md に、mise の版と `mise.lock` を更新する手順と、GitHub Actions の設定を書いている。
- CHANGELOG.md の `## develop` に、`UPDATE` として mise の版とツールのチェックサムを固定したことを記載している。

## 解決方法
