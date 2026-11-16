# 公式の mysql と redis を使う E2E テストを手元で実行できるようにする

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/test-e2e
- Polished: {YYYY-MM-DD}

## 前提となる issue

- `0005`（open）: 統合イメージを作るため。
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

## 解決方法

