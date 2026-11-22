# 停止処理をテストコマンドへの SIGTERM と依存の逆順と短い猶予に変える

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-graceful-stop
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-22

## 前提となる issue

- `0007`（完了 2026-11-20）: 停止処理を持つ init を変えるため。
- `0009`（完了 2026-11-22）: 停止処理を E2E テストで確かめるため。

## 目的

docs/design.md の「停止」に従い、init の停止処理を試作から 3 点変える。

## 優先度根拠

試作の挙動でも停止はできる。`docker stop` で SIGKILL に切り替わる前にサービスを正しく止めるための改善である。

## 現状

- 0007 で、停止処理を `internal/supervisor/supervisor_linux.go` の `shutdown` に実装した。テストコマンドにはシグナルを送らない。動いているサービスのプロセスグループに `services.json` の順に SIGTERM を送り、`stopTimeout`（20 秒）以内にすべて終わらなければ、残りに SIGKILL を送る。
- 停止したときの終了コードは `stopExitCode` が決める。テストコマンドを指定していれば 128 + シグナル番号、指定していなければ 0 である。

## 設計方針

- テストコマンドが動いていれば、サービスより先に SIGTERM を送る。
- サービスは `depends_on` の逆順に止める。
- SIGKILL に切り替えるまでの待ち時間を 8 秒にし、`OCICOMPOSE_STOP_TIMEOUT` で変えられるようにする。

## テスト方針

- 単体テスト：停止の順序の決定、`OCICOMPOSE_STOP_TIMEOUT` の解析。
- E2E テスト：`docker stop` で、テストコマンドとサービスが SIGTERM で終わり、コンテナが 10 秒以内に止まること。

## 完了条件

- 上記の 3 点が実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `OCICOMPOSE_STOP_TIMEOUT` を記載している。

## 解決方法

