# services.json の型を internal/spec に定義する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-spec
- Polished: {YYYY-MM-DD}

## 目的

ホスト用 CLI とイメージ内用バイナリが共有する起動設定（`/.ocicompose/services.json`）の型を、`internal/spec` に定義する。
docs/design.md の「統合イメージの構造」は、`services.json` に `schemaVersion` を持たせ、イメージ内用バイナリが知らない版を読んだらエラーで止まると定めている。

## 優先度根拠

build（0005）と init（0007）の両方がこの型に依存する。

## 現状

- `internal/spec` は存在しない。
- 試作では `poc/ocicompose-poc/spec.go`（リポジトリには含めていない）に `Spec`、`Runner`、`Service`、`Health` の型と、パスの定数（`Dir`、`BinPath`、`SpecPath`、`RunDir`、`Ready`）、`loadSpec` がある。`schemaVersion` はない。

## 設計方針

- 試作の型とパスの定数を `internal/spec` に移し、`SchemaVersion` フィールドと現在の版の定数を加える。
- 読み込み関数は `error` を返し、`schemaVersion` が現在の版と一致しない場合はエラーにする。
- 書き出し関数を用意し、出力を決定的にする（同じ入力から同じバイト列）。レイヤーのダイジェストを安定させるためである。
- 値なしの環境変数（0015）、`healthcheck.retries`（0014）、テストコマンドのユーザー（0019）で増えるフィールドは、それぞれの issue で加える。この issue では試作の範囲に限る。

## テスト方針

- 単体テスト：書き出しと読み込みの往復で値が一致すること、`schemaVersion` が一致しない入力をエラーにすること、同じ値から同じバイト列が出ること。

## 完了条件

- `internal/spec` に型、パスの定数、読み込みと書き出しの関数がある。
- 上記の単体テストがあり、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。

## 解決方法

