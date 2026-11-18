# 公式の mysql と redis を使う E2E テストを手元で実行できるようにする

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/test-e2e
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-18

## 前提となる issue

- `0005`（完了 2026-11-18）: 統合イメージを作るため。
- `0007`（open）: サービスを起動するため。
- `0008`（open）: テストコマンドを権限を落として実行するため。

## 関連 issue

- `0001`（pending）: CI を使うと判断した時点で、この E2E テストを CI に組み込む。

## 目的

公式の mysql と redis を使う統合イメージを手元の Docker で実際に起動し、試作と同じ観点で動作を確かめる。
あわせて、E2E テストと利用者向けの例を兼ねる `examples/runner-debian` と `examples/mysql-redis` を用意する。
docs/design.md の「テストと CI」は E2E テストを GitHub Actions で実行すると定めているが、CI（0001）を pending にしている間は手元で実行する。

## 優先度根拠

init と run の動作は Linux のコンテナの中でしか確かめられない。以降の機能追加（0010 以降）の回帰を検出する土台になる。

## 現状

- `examples/` と E2E テストは存在しない。
- 試作の `poc/ocicompose-poc/demo-official/` に公式イメージを使う例、`poc/ocicompose-poc/demo-runner/check.sh` に権限の確認項目（uid、CapEff、CapBnd、NoNewPrivs、mount の可否、ほかのサービスへのシグナルの可否）がある（どちらもリポジトリには含めていない）。

## 設計方針

- `examples/runner-debian/Dockerfile` を docs/design.md の「サンプル」のとおりに作る。
- Debian の `default-mysql-client`（MariaDB のクライアント）が MySQL 8.0 の `caching_sha2_password` で接続できるかを確かめる。接続できない場合は、Oracle が配布する MySQL のクライアントを入れる手順に差し替える（docs/design.md の「実装時に確かめる事項」）。
- `examples/mysql-redis/` に compose.yml と、mysql と redis に接続する結合テストのスクリプトを置く。
- E2E テストは Makefile の `e2e` ターゲットで実行する。`make build` で作ったホスト用 CLI で統合イメージを作り、`--cap-add SYS_ADMIN --security-opt apparmor=unconfined` を付けて `docker run` する。
- 手元の Docker（Docker Desktop か colima）を使う。対象のアーキテクチャは手元のホストのアーキテクチャ（`--platform` の既定値）だけにする。もう一方のアーキテクチャの確認は、0001 で CI に組み込むときに行う。
- `make check` には含めない。Docker とネットワークを必要とし、時間がかかるためである。
- 確かめる観点は、起動、テストコマンドの終了コード、権限を落とした結果（`check.sh` と同じ項目）、`/proc` を使わない小さなイメージ（busybox など）での mknod による代替モードである。
- `--bake-binds`、`docker run -e` で渡す値、停止処理の確認は、それぞれの issue（0017、0015、0010）でこの E2E テストに加える。
- `make e2e` の使い方を CODEBASE.md に書く。

## テスト方針

- この issue 自体が E2E テストの追加である。手元で `make e2e` を実行して確かめる。

## 完了条件

- `examples/runner-debian` と `examples/mysql-redis` がある。
- MariaDB のクライアントで接続できるかの確認結果を、`## 解決方法` と `examples/runner-debian` の README に書いている。
- `make e2e` が手元の Docker で通り、実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CODEBASE.md に `make e2e` の使い方を書いている。
- CHANGELOG.md の `## develop` に `ADD` として例と E2E テストを記載している。

## 判断待ち

- Q1: 0018 で `--pull missing` が既定になったあとも、レジストリから取得する経路（Docker Hub の接続先を `registry-1.docker.io` に書き換える処理を含む）を E2E テストで通すために、`--pull always` でビルドする場合を加えるか。
  - 前提: 0018 の前は、接頭辞なしの参照（`mysql:8.0` など）は常にレジストリから取得するので、この E2E テストはレジストリの経路を通る。0018 のあとは、手元の Docker に同じイメージがあればそれを使うので、レジストリの経路を通るかどうかが手元の状態で変わる。
  - A（推奨）：0018 で、`--pull always` でビルドする場合を E2E テストに加える。既定の `missing` のビルドはそのまま残す。
  - B：加えない。レジストリの経路は、手元の Docker にイメージがない場合だけ通る。
  - 影響: 0018 のテスト方針と、この issue の設計方針（0018 で加える観点の一覧）。
  - 回答:
- Q2: 0004 と 0005 が E2E テストで確かめるとした `docker-daemon:` での取得と `--load` を、この issue の観点に含めるか。
  - 前提: 現在の設計方針の「確かめる観点」には、この 2 つがない。0018 の前は、接頭辞なしの参照をレジストリから取得するので、手元で `docker build` した `examples/runner-debian` のイメージを `x-ocicompose.base` に書くには `docker-daemon:` を使う必要がある。統合イメージを `docker run` するには、`--load` か `-o` と `docker load` が必要である。
  - A（推奨）：含める。`examples/mysql-redis/compose.yml` の `x-ocicompose.base` に `docker-daemon:<runner-debian のタグ>` を書き、`make e2e` は `--load` でビルドする。0018 で接頭辞なしの参照がローカルの Docker を探すようになったあとも、`docker-daemon:` の経路を確かめるために、この書き方を残す。
  - B：含めない。`docker-daemon:` と `--load` を確かめる issue を別に起票する。
  - 影響: 設計方針（確かめる観点、`examples/mysql-redis/compose.yml` の書き方、`make e2e` のビルドのオプション）、完了条件。
  - 回答:

## 解決方法

