# GoReleaser で GitHub Releases に配布する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-release
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-12-31

## 前提となる issue

- `0001`（完了 2026-12-31）: CI の構成にリリースのワークフローを加えるため。
- `0005`（完了 2026-11-18）: 配布する build サブコマンドを持たせるため。

## 目的

docs/design.md の「配布」に従い、タグの push で GitHub Releases に成果物を公開し、`mise use github:Yasushi/ocicompose` でインストールできるようにする。

## 優先度根拠

公開の前提だが、機能がそろうまでリリースはしない。

## 現状

- `.goreleaser.yaml` とリリースのワークフローは存在しない。
- CI は `.github/workflows/ci.yml` にあり、`workflow_dispatch` で手動で開始したときだけ動く。`check`（`ubuntu-26.04`、`macos-26`）と `e2e`（`ubuntu-26.04`、`ubuntu-26.04-arm`）の 2 つのジョブがあり、`e2e` のジョブは `docker version` の出力をログに残す。2026-12-31 の実行では、両方の Ubuntu の Docker Engine は 29.4.2 だった。
- Makefile の `init` と `build` が、イメージ内用バイナリを先にビルドしてからホスト用 CLI に埋め込む。

## 設計方針

- GoReleaser の `before` フックで、linux/amd64 と linux/arm64 のイメージ内用バイナリを `internal/embedded/bin/` にビルドする。
- ホスト用 CLI を darwin と linux の amd64、arm64 向けにビルドし、`ocicompose_<version>_<os>_<arch>.tar.gz` と `checksums.txt` を公開する。
- バージョン文字列は Makefile と同じ `internal/version.Version` に埋め込む。
- `go install` には対応しない。
- リリースのたびに、CI で検証した Docker Engine の版を README と CHANGELOG に記載する手順を CODEBASE.md に書く。

## テスト方針

- `goreleaser release --snapshot --clean` を CI で実行し、4 種類の成果物ができることと、各成果物の `ocicompose version` を確かめる。
- 初回のタグで、`mise use github:Yasushi/ocicompose` でインストールできることを手元で確かめる。

## 完了条件

- `.goreleaser.yaml` とリリースのワークフローがある。
- スナップショットのビルドが CI で通る。
- CODEBASE.md にリリースの手順を書いている。

## pending にした理由

リリースは GitHub Actions のワークフローで行う方針であり、前提の `0001`（CI）を pending にしていたためである。
0001 は 2026-12-30 に reopen し、2026-12-31 に完了したので、下の解除条件は満たされている。
この issue の reopen は、ユーザーの判断を待っている。

## Pending 解除条件

- `0001` の pending が解除されたこと。

## 解決方法

