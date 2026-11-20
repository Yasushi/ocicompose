# run と wait と exec のサブコマンドを実装する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-run-wait-exec
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-20

## 前提となる issue

- `0006`（完了 2026-11-20）: コマンドとユーザーを解決するため。

## 関連 issue

- `0007`（open）: init がテストコマンドを `run --no-wait --` 経由で実行するので、0007 はこの issue を前提とする。`wait` と `run` が待つ `/run/ocicompose/ready` は init が作るが、パスは `spec.ReadyPath` として定義済みであり、この issue の単体テストはファイルを作って確かめられる。

## 目的

イメージ内用バイナリに `run`、`wait`、`exec` を実装する。
docs/design.md の「イメージ内用バイナリ」と「テストコマンドの権限を落とす機能」が対象である。

## 優先度根拠

テストコマンドの実行に `run` が必要である。

## 現状

- `internal/runner` は存在しない。
- 試作は `poc/ocicompose-poc/run_linux.go` の `cmdRun`、`waitReady`、`lastCap` と、`poc/ocicompose-poc/initproc_linux.go` の `cmdWait`、`cmdExec` で実装している。

## 設計方針

- `run [--no-wait] [--timeout 3m] -- cmd...`：準備完了を待ち、ケーパビリティをすべて落とし、`no_new_privs` を立て、指定のユーザーに切り替えてコマンドを実行する。`x-ocicompose.privileged` が true ならケーパビリティを落とさない。
- `wait [--timeout 3m]`：準備完了まで待つ。
- `exec <service> cmd...`：サービスの rootfs に chroot し、root のままケーパビリティを保って実行する。デバッグ用である。
- 権限を落とす処理やコマンドの探索の失敗は 126、コマンドが見つからない場合は 127 にする。
- 権限を落とす処理は安全性を保証しない（docs/design.md の「権限と安全性」）。

## テスト方針

- 単体テスト：オプションの解析と、終了コードの決定。
- 権限を落とした結果（uid、CapEff、CapBnd、NoNewPrivs）は E2E テスト（0009）で確かめる。

## 完了条件

- `run`、`wait`、`exec` が docs/design.md のとおりに動く。
- 上記の単体テストがあり、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。

## 解決方法

