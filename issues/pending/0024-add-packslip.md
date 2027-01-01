# packslip による署名付きの配布に対応する

- Priority: Low
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-packslip
- Polished: {YYYY-MM-DD}
- Refreshed: 2027-01-01

## 前提となる issue

- `0023`（未完了）: GitHub Releases での配布ができてから追加するため（docs/design.md の「mise でのインストール」）。

## 目的

リリースのワークフローに `jdx/packslip` の GitHub Action を加え、`packslip.sigstore.json` を公開して、`mise use packslip:Yasushi/ocicompose` でインストールできるようにする。

## 優先度根拠

docs/design.md は packslip に「可能な範囲で対応する」と定めている。GitHub Releases での配布で利用はできる。

## 現状

- リリースのワークフローは 0023 で作る予定である。0023 は、`workflow_dispatch` で手動で開始する `.github/workflows/release.yml` を作り、タグを選んで開始したときの `release` のジョブで GoReleaser を動かす方針である（0023 の「リリースのワークフロー」）。
- 0023 は immutable releases を有効にしたリポジトリでのリリースを前提にする（0023 の「immutable releases」）。公開したリリースにはアセットを足せないので、`packslip.sigstore.json` は GoReleaser が draft のリリースを公開する前に上げる必要がある。

## 設計方針

- Action に渡す入力（成果物の glob、`bin` の名前）と必要な権限（`contents: write`、`id-token: write`、`attestations: write`）は、packslip の公開手順に従う。
- 署名は、ワークフローの OIDC の身元で sigstore により行う。署名鍵は作らない。

## テスト方針

- リリースで `packslip.sigstore.json` が公開されること、`mise use packslip:Yasushi/ocicompose` で署名の検証を通ってインストールできることを手元で確かめる。

## 完了条件

- リリースに `packslip.sigstore.json` が含まれる。
- `mise use packslip:Yasushi/ocicompose` でインストールできることを確かめた結果を `## 解決方法` に書いている。
- README のインストールの節に packslip の方法を加えている。

## pending にした理由

前提の `0023`（GitHub Releases での配布）を pending にしているためである。
0023 は、リリースのワークフローが前提とする `0001`（CI）を pending にしていたので pending にした。0001 は 2026-12-31 に完了し、0023 は 2027-01-01 に reopen したが、まだ完了していない。

## Pending 解除条件

- `0023` が完了したこと。packslip の Action は、0023 で作るリリースのワークフローに加えるためである。

この条件は 2027-01-01 に「`0023` の pending が解除されたこと」から改めた。
0023 の reopen で元の条件は満たされたが、前提に要るのは 0023 の完了であるため、ユーザーが書き換えを指示した。

## 解決方法

