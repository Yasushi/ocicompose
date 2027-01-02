# govulncheck で依存の脆弱性を CI とリリースの前に検査する

- Priority: Medium
- Created: 2027-01-01
- Completed: {YYYY-MM-DD}
- Model: Claude
- Branch: feature/add-govulncheck
- Polished: 2027-01-02
- Refreshed: 2027-01-02

## 関連 issue

- `0035`（完了 2027-01-02）: CI をプルリクエストと `main` への push で自動で動かすようにした。この検査も PR ごとに自動で動く。
- `0037`（open）: 公開後の確認を `release.yml` で行う。同じ `release.yml` の `release` のジョブを変えるので、どちらか先にマージしたほうにもう片方を合わせる。

## 目的

依存ライブラリの既知の脆弱性を、CI とリリースの前に govulncheck で自動で検査する。
2027.01.1 のリリース（2027-01-01）では、公開の直前にユーザーが手で govulncheck を実行し、GO-2026-6865（`github.com/klauspost/compress` v1.19.2）を見つけた。
修正の PR（#78）を作ってマージし、リリースのブランチを rebase して CI と Mac の E2E テストをやり直すことになった。
手で実行しなければ、脆弱性のある版のまま公開していた。

## 優先度根拠

公開したリリースは immutable なので、脆弱性のある版を公開すると直せず、次の `patch` の番号でリリースし直すことになる（CODEBASE.md の「リリース」）。
Dependabot alerts は有効だが、脆弱なコードに到達するかは判定しない。security updates は無効である。

## 現状

- リポジトリのどこにも govulncheck の記述も実行もない（2027-01-01 に `grep -rn govulncheck` で、issues/ 以外に見つからないことを確かめた）。
- `Makefile` の `check` は `vet`、`lint`、`test` を順に実行する。
- `ci.yml` の `check` のジョブ（`ubuntu-26.04`、`macos-26`）は `make check` と `make build` を実行する。
- `release.yml` の `release` のジョブは、タグの形式、`origin/main` からの到達、CHANGELOG.md の節を検査してから GoReleaser で公開する。依存の検査はしない。
- GO-2026-6865 は、`github.com/google/go-containerregistry` v0.22.1 の間接の依存の `github.com/klauspost/compress` から来ていた。#78 で v1.20.5 に上げ、今の `go.mod` は `github.com/klauspost/compress v1.20.5 // indirect` である。
  - govulncheck が示したトレースは `internal/supervisor/supervisor.go:82` の `logger.Printf` を経由していたが、これは通らない。`internal/supervisor` はイメージ内用バイナリだけに入っていて、そのバイナリは compress を含まない（`govulncheck ./cmd/ocicompose-init` は何も報告しなかった）。
  - ホスト用 CLI では、`internal/image/flatten.go` の `walkLayer` が `layer.Uncompressed()` で zstd のレイヤーを展開するので、コードを読んだ限りでは展開の側に到達する。再現はしていない。
- ユーザーは 2027-01-01 に Dependabot alerts を有効にした。Dependabot security updates は無効のままである。
- golang.org/x/vuln の最新の版は v1.11.0 である（2027-01-01 に `https://proxy.golang.org/golang.org/x/vuln/@latest` で確かめた）。

## 設計方針

### 導入

govulncheck の版はほかのツールと同じく `mise.toml` で固定する。
版によって報告の形式や解析が変わりうるためである。

- mise の go バックエンド（`"go:golang.org/x/vuln/cmd/govulncheck" = "1.11.0"`）を第一の候補にする。`mise install` と `jdx/mise-action` で導入できることを実装で確かめる。go バックエンドは `go install` を使うので、`mise.toml` の go で導入されることも確かめる。
- 導入できなければ別のバックエンドを選び、理由を `mise.toml` のコメントと CODEBASE.md に書く。
- CODEBASE.md の「開発ツールの導入」の表に加える。版を上げる手順は golangci-lint と同じく、`mise.toml` と表を変えて `make vuln` を実行することにする。

### 実行するところ

- `Makefile` に `vuln` を加え、`GOOS=linux` と `GOOS=darwin` で `govulncheck ./...` を実行する。OS ごとにビルドするファイルが違い（例：`cmd/ocicompose/info_darwin.go`）、解析の対象が変わるので、リリースの成果物の OS（`.goreleaser.yaml` の `goos`）ごとに解析する。
- `make check` には含めない。govulncheck は脆弱性のデータベース（vuln.go.dev）に接続するので、ネットワークのない環境で `make check` が失敗するのを避けるためである。
- `ci.yml` の `check` のジョブ（`ubuntu-26.04`、`macos-26`）で、`make build` の後に `make vuln` を実行する。データベースに後から加わった報告でも失敗するので、ビルドの結果を先に残すためである。
- `release.yml` の `release` のジョブで、GoReleaser を動かす前に `make vuln` を実行し、報告があれば公開しない。`release` のジョブは Linux のランナーだけで動くが、`make vuln` が `GOOS=darwin` でも解析するので、macOS の成果物の分も検査できる。

govulncheck は脆弱なシンボルに到達する呼び出しがあると 0 以外で終わる。
GO-2026-6865 のように、示したトレースが実際には通らなくても同じ脆弱性に別の経路で到達することがあるので、報告を除外する仕組みは作らない。
修正版がない脆弱性で止まった場合は、その時点でユーザーが判断する。

## 変更対象

- `mise.toml`
- `Makefile`
- `.github/workflows/ci.yml`
- `.github/workflows/release.yml`
- CODEBASE.md：「開発ツールの導入」の表、「ビルドとテストのタスク」の表、「CI」のジョブの構成、「リリース」の `release` のジョブの検査
- docs/design.md：「テストと CI」の静的解析の段落
- CHANGELOG.md の `## develop`

## テスト方針

- 手元で `make vuln` を実行し、今の `main` で両方の `GOOS` とも報告がないことを確かめる。
- `github.com/klauspost/compress` を v1.19.2 に戻した一時的な変更で `make vuln` が失敗し、GO-2026-6865 を報告することを確かめる。`GOOS=darwin` の解析でも同じく報告することを確かめる。一時的な変更はコミットしない。
- CI の `check` のジョブで `make vuln` が両方の OS で動くことを確かめる。
- `release.yml` の変更はブランチで開始した `snapshot` のジョブでは確かめられない。`release` のジョブの `make vuln` は、`ci.yml` の `check` のジョブと同じコマンドであることで確かめたとし、次のリリースで動いたことを確かめる。

## スコープ外

- 定期的な実行（`schedule`）。公開した版の依存に後から見つかった脆弱性は、Dependabot alerts が知らせる。
- Dependabot security updates の有効化。リポジトリの設定であり、ユーザーが判断する。

## 完了条件

- `mise.toml` で govulncheck の版を固定し、`make vuln` で `GOOS=linux` と `GOOS=darwin` の `govulncheck ./...` を実行できる。
- `ci.yml` の `check` のジョブが両方の OS で `make vuln` を実行し、成功している。
- `release.yml` の `release` のジョブが、GoReleaser の前に `make vuln` を実行する。
- 脆弱な版に戻した一時的な変更で `make vuln` が失敗することを確かめ、結果を `## 解決方法` に書いている。
- CODEBASE.md と docs/design.md に govulncheck の導入と実行するところを書いている。
- CHANGELOG.md の `## develop` に、`ADD` として CI とリリースの前の govulncheck の検査を加えたことを記載している。

## 解決方法
