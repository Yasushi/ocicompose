# テストコマンドのユーザーを OCICOMPOSE_USER で上書きできるようにする

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-runner-user-override
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-20

## 前提となる issue

- `0007`（完了 2026-11-20）: init がユーザーを決めるため。
- `0008`（完了 2026-11-20）: run がユーザーを読むため。

## 目的

docs/design.md の「実行時にユーザーを変える」に従い、`docker run` 時の `OCICOMPOSE_USER` でテストコマンドのユーザーを上書きできるようにする。
Linux のホストで作業ディレクトリを bind mount したときに、生成物の所有者をホストのユーザーに揃えるためである。

## 優先度根拠

Linux のホストでの利用に必要だが、uid を揃える runner イメージを用意すれば回避できる。

## 現状

- build は、`services.json` の `runner.user` を `x-ocicompose.user` から、なければ runner イメージの `USER` から決める（`cmd/ocicompose/build.go`）。`run`（0008）は `runner.user` のユーザーでテストコマンドを実行する。
- 0007 の init は、テストコマンドを `run --no-wait` 経由で起動する。ユーザーの決定と `/run/ocicompose/runner.json` の書き出しはしない。

## 設計方針

- ユーザーは `OCICOMPOSE_USER`、`x-ocicompose.user`、runner イメージの `USER`、root（ケーパビリティなし）の順で決める。空文字列は指定なしとして扱う。
- `OCICOMPOSE_USER` を読むのは init だけにし、決まったユーザーを `/run/ocicompose/runner.json`（root 所有、0644）に書く。run は環境変数を読まず、このファイルを読む。
- 指定した uid が `/etc/passwd` になければ、`ocicompose` という名前のエントリーを追加し、そのユーザーが所有する `/run/ocicompose/home` を作って `HOME` にする。
- `x-ocicompose.privileged` は `OCICOMPOSE_USER` で上書きできない。

## テスト方針

- 単体テスト：ユーザーの決定の順序、`/etc/passwd` に追加するエントリーの生成。
- E2E テスト：`-e OCICOMPOSE_USER="$(id -u):$(id -g)"` で、テストコマンドの uid と `HOME` が期待どおりになること。テストコマンドが `OCICOMPOSE_USER` を変えて `run` を呼び直してもユーザーが変わらないこと。

## 完了条件

- 上記が実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `OCICOMPOSE_USER` を記載している。

## 解決方法

