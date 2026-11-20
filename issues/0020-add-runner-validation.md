# runner イメージの要件をビルド時に検査する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-runner-validation
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-20

## 前提となる issue

- `0005`（完了 2026-11-18）: build に検査を加えるため。
- `0006`（完了 2026-11-20）: runner の rootfs でユーザーを解決するため。

## 目的

docs/design.md の「runner イメージ」の「要件」の表のうち、ビルド時に確かめられる条件を検査する。

## 優先度根拠

要件を満たさない runner イメージは実行時に分かりにくい失敗になる。ビルド時に止めれば原因が明確になる。

## 現状

- 試作はアーキテクチャだけを検査している（`checkArch`）。

## 設計方針

- エラー：アーキテクチャが `--platform` と一致しない、`/svc` か `/.ocicompose` を持つ、`x-ocicompose.user` を名前で指定したのに `/etc/passwd` にない。
- 警告：`ENTRYPOINT` か `CMD` が設定されている。
- `/svc` と `/.ocicompose` の有無と `/etc/passwd` の中身は、runner イメージのレイヤーを whiteout を適用して読んで判定する。

## テスト方針

- 単体テスト：テストの中で組み立てたイメージで、各条件のエラーと警告を確かめる。

## 完了条件

- 上記の検査が実装され、単体テストが通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として runner イメージの検査を記載している。

## 解決方法

