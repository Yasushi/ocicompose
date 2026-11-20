# init でサービスを起動してヘルスチェックで準備完了を判定する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-init-supervisor
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-20

## 前提となる issue

- `0002`（完了 2026-11-17）: `services.json` を読むため。
- `0006`（完了 2026-11-20）: chroot 先のコマンドとユーザーを解決するため。

## 目的

イメージ内用バイナリに `init` サブコマンドを実装し、統合イメージの PID 1 としてサービスを起動し、準備完了を判定し、テストコマンドを実行する。
docs/design.md の「サービスの起動」が対象である。停止処理の変更は 0010 で扱う。

## 優先度根拠

統合イメージを動かすための中核である。

## 現状

- `cmd/ocicompose-init/main.go` の `run` は `version` だけを受け付ける。
- `internal/supervisor` は存在しない。
- 試作は `poc/ocicompose-poc/initproc_linux.go` の `reaper`、`spawn`、`prepareRoot`、`appendHosts`、`cmdInit`、`healthLoop`、`shutdown`、`statusCode`、`prefixPipe` で実装している。

## 設計方針

- 試作の手順（`services.json` の読み込み、`/etc/hosts` と `/etc/resolv.conf` の用意、`/proc`、`/dev`、`/sys` の用意と `CAP_SYS_ADMIN` がない場合の mknod による代替、`depends_on` の順での起動、ヘルスチェック、`/run/ocicompose/ready` の作成、テストコマンドの実行）を `internal/supervisor` に移す。
- 準備完了を待つ時間は `OCICOMPOSE_READY_TIMEOUT`（既定 180 秒）で変えられるようにする。
- ゾンビプロセスの回収を PID 1 の責務として行う。
- 終了コードは docs/design.md の表に従う（テストコマンドの終了コード、シグナルなら 128 + 番号、起動の失敗は 1）。
- Linux 固有の処理はビルドタグで分け、macOS では `init` がエラーを返すようにする。
- 停止処理は、この issue では試作と同じ挙動で移す。0010 で変更する。

## テスト方針

- 単体テスト：`depends_on` からの起動順の決定、終了ステータスから終了コードへの変換、`/etc/hosts` に追記する内容の生成。
- 実際の起動は E2E テスト（0009）で確かめる。

## 完了条件

- 統合イメージを `docker run` すると、サービスが起動し、準備完了後にテストコマンドが実行され、その終了コードでコンテナが終わる。
- 上記の単体テストがあり、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。

## 解決方法

