# GitHub Actions で lint とテストとビルドを CI にする

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-ci
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-12-30

## 目的

`make check` と `make build` を、プルリクエストと push のたびに GitHub Actions で実行する。
以降の issue はすべてこの CI の上で検証するので、最初に用意する。
docs/design.md の「テストと CI」は、単体テストと結合テストを macOS と Linux で実行すると定めている。
同じ節の「OSS としての付帯ファイル」の直後で、依存ライブラリの更新を Dependabot で追うと定めている。

## 優先度根拠

ほかのすべての issue の検証の土台になる。
CI がないと、macOS でしか確かめていない変更が Linux で壊れていても気付けない。

## 現状

- `.github/` ディレクトリは存在しない。
- 検証は手元の `make check`（`go vet`、`golangci-lint run`、`go test -race ./...`）だけで行っている。
- ツールの版は `mise.toml`（`go = "1.27"`、`golangci-lint = "2.16.0"`）で固定している。

## 設計方針

- `.github/workflows/ci.yml` を作り、`pull_request` と `main` への `push` で動かす。
- ジョブは `ubuntu-latest` と `macos-latest` の matrix にし、どちらでも `make check` と `make build` を実行する。
- ツールの導入は `jdx/mise-action` で行い、`mise.toml` の版をそのまま使う。CI 専用に版を書かない。
- 0009 で手元向けに用意した `make e2e` を、Ubuntu ランナーの amd64 と arm64 で実行するジョブを加える。docs/design.md の「テストと CI」の E2E テストの行に合わせるためである。
- `.github/dependabot.yml` を作り、`gomod` と `github-actions` の更新を週 1 回追う。

## テスト方針

- CI の上で `make check` と `make build` が通ることを、このプルリクエスト自体の CI の結果で確かめる。
- わざと lint の違反を入れたコミットで CI が失敗することを、一度だけ手元のブランチで確かめる（マージはしない）。

## 完了条件

- `.github/workflows/ci.yml` があり、Ubuntu と macOS の両方で `make check` と `make build` が成功する。
- `make e2e` が Ubuntu ランナーの amd64 と arm64 の両方で成功する。
- `.github/dependabot.yml` があり、`gomod` と `github-actions` を対象にしている。
- CODEBASE.md に CI の構成を追記している。
- CHANGELOG.md の `## develop` に `ADD` として CI の追加を記載している。

## pending にした理由

ある程度形になるまでは private リポジトリで開発する。
private リポジトリでは GitHub Actions の実行時間が利用枠を消費するので、その消費を抑えるために、形になるまでは CI を使わない。
それまでの検証は手元の `make check` と `make build` で行う。

## Pending 解除条件

- ある程度形になり、ユーザーが CI を使うと判断したこと。

## reopened にした理由

ユーザーが 2026-12-30 に再開を指示した。
pending にした理由は、private リポジトリでの GitHub Actions の利用枠の消費を抑えることだった。
Pending 解除条件（ある程度形になり、ユーザーが CI を使うと判断したこと）は、次の 2 点で満たされた。

- 形になったこと：compose の解析、`build`、`init`、`run`、`info` と、それらの E2E テスト（0002 から 0020、0025、0027 から 0033）が完了している。
- ユーザーが CI を使うと判断したこと：再開の指示に加えて、push や merge で自動で動かさず、手動で開始することを指定した。手動で開始するときだけ利用枠を消費するので、消費を抑えるという保留の理由とも両立する。

## 解決方法

