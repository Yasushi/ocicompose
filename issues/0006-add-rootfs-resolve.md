# chroot 先での PATH とユーザーの解決を internal/rootfs に実装する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-rootfs-resolve
- Polished: {YYYY-MM-DD}

## 目的

サービスの rootfs や runner の rootfs を起点に、コマンドの PATH 探索とユーザー（名前、uid、`uid:gid`）の解決を行う処理を `internal/rootfs` に実装する。
init（0007）と run（0008）が共通して使う。

## 優先度根拠

init と run の前提になる。

## 現状

- `internal/rootfs` は存在しない。
- 試作は `poc/ocicompose-poc/initproc_linux.go` の `lookPath`、`resolveIn`、`resolveUser`、`readColon`、`atou` で実装している。`atou` は変換の失敗を 0（root）として扱う。

## 設計方針

- rootfs のパスを引数に取り、その中の `/etc/passwd` と `/etc/group` を読み、シンボリックリンクを rootfs の外へ出さずに解決する。
- 数値の uid と gid は `/etc/passwd` になくても受け付ける。名前で指定してエントリーがなければエラーにする。
- 変換に失敗した値を 0 として扱わず、エラーにする。
- Linux 固有の型（`syscall.Credential`）に依存しない形にして、macOS でも単体テストを実行できるようにする。

## テスト方針

- 単体テスト：`testdata/` に置いた rootfs の断片で、PATH の探索、rootfs の外を指すシンボリックリンク、名前と uid と `uid:gid` の解決、存在しない名前と不正な数値のエラーを確かめる。

## 完了条件

- `internal/rootfs` に PATH とユーザーを解決する関数がある。
- 上記の単体テストがあり、`make check` が通る。macOS と Linux のどちらか一方（作業した環境）で通ればよい。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。

## 解決方法

