# 接頭辞なしのイメージ参照をローカルの Docker から先に探す --pull を加える

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-pull-policy
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-18

## 前提となる issue

- `0004`（完了 2026-11-18）: イメージの取得処理を変えるため。
- `0005`（完了 2026-11-18）: build にオプションを加えるため。

## 目的

docs/design.md の「イメージの取得」に従い、`--pull missing|always|never` を加え、既定の `missing` ではローカルの Docker を先に探す。
ローカルでビルドしたイメージを、compose.yml を書き換えずに使えるようにする。

## 優先度根拠

docker compose と同じ解決順にするための変更である。`docker-daemon:` を明示すれば代わりになるので、ほかの機能の前提にはならない。

## 現状

- `internal/image` の `Fetcher.Fetch` は、接頭辞なしの参照を常にレジストリから取得し、作業ディレクトリの下の tar に書き出してから読む。ローカルの Docker は探さない。
- `docker-daemon:` の参照は、`docker save --platform <対象のプラットフォーム>` で作業ディレクトリの下の tar に書き出してから読む。

## 設計方針

- `missing`（既定）：`docker image inspect` でローカルにあればそれを `docker save` で読み、なければレジストリから取得する。
- `always`：常にレジストリから取得する。
- `never`：ローカルだけを探し、なければエラーにする。
- `missing` でローカルのイメージのアーキテクチャが一致しない場合は、レジストリに切り替えずにエラーにし、`docker pull --platform` か `--pull always` を案内する。
- docker CLI が見つからない場合の `missing` の扱いは polish で決める。

## テスト方針

- 単体テスト：`--pull` の値の解析。
- E2E テスト：ローカルにだけあるタグを `missing` で解決できること、`never` でローカルにないとエラーになること、アーキテクチャの不一致のエラー。
- E2E テスト：0009 の `examples/mysql-redis` を `--pull always` でビルドする場合を加える。既定の `missing` では、手元の Docker にイメージがあるとレジストリから取得する経路（Docker Hub の接続先を `registry-1.docker.io` に書き換える処理を含む）を通らなくなるためである。既定の `missing` のビルドもそのまま残す（0009 の polish での判断）。

## 完了条件

- 上記が実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `--pull` を記載している。

## 解決方法

