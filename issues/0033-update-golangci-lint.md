# golangci-lint の版を固定し、2.16.0 で make lint が通るようにする

- Priority: Medium
- Created: 2026-12-30
- Completed: {YYYY-MM-DD}
- Model: Opus 5.6
- Branch: feature/update-golangci-lint
- Polished: {YYYY-MM-DD}
- Refreshed: {YYYY-MM-DD}

## 関連 issue

- `0001`（pending）: CI の課題。CI で `make lint` を実行するなら、手元と CI で同じ版を使う必要がある。
- `0028`（open、実装は https://github.com/Yasushi/ocicompose/pull/37 ）: この失敗は、PR 37 の検証で見つかった。PR 37 の変更への指摘ではない。

## 目的

どの環境で `mise install` しても、`make lint` が同じ結果になるようにする。
今は、golangci-lint の導入時期によって版が変わり、2.16.0 を導入した Linux の環境では `main` の `make lint` が失敗する。

## 優先度根拠

`make check` は `make lint` を含むので、2.16.0 を導入した Linux の環境では、変更の内容によらず `make check` が失敗する。
新しく環境を作る人とクラウドのセッションが影響を受ける。
ビルドした成果物の動作には影響しない。
そのため Medium とする。

## 再現手順

2026-12-30 に、Linux（x86_64）、Go 1.27.5 で、`main`（`f185eb5`）に対して `golangci-lint run` を実行した。
golangci-lint は、GitHub Releases の配布物を使った。

| 版 | `GOOS=linux` | `GOOS=darwin` |
|---|---|---|
| 2.14.0 | 指摘なし | 指摘なし |
| 2.15.0 | 指摘なし | 指摘なし |
| 2.16.0 | 次の 1 件で失敗 | 指摘なし |

```text
internal/supervisor/supervisor_linux.go:433:12: G302: Expect file permissions to be 0600 or less (gosec)
	if err := os.Chmod(dirs["tmp"], fs.ModeSticky|0o777); err != nil {
```

`GOOS=darwin` で失敗しないのは、`supervisor_linux.go` が解析の対象にならないためである。
macOS で `make lint` を実行しても、この指摘は出ない。

## 現状

- `mise.toml` は `golangci-lint = "2"` としており、v2 系の最新を導入する。CODEBASE.md の「開発ツールの導入」も `2`（v2 系の最新）と書いている。
- 指摘された行は、サービスの rootfs の `/tmp` を、スティッキービットを付けた 0777 にする処理である。`/tmp` はすべてのユーザーが書ける必要があるので、権限は正しい。
- golangci-lint に含まれる gosec は、2.15.0 では v2.29.0、2.16.0 では v2.30.0 である。
- 同じ G302 の指摘は、ほかの `os.Chmod` では理由を書いた `nolint` ディレクティブで抑えている。
- `.golangci.yml` は `nolintlint` を有効にしており、使われていない `nolint` ディレクティブも指摘する。433 行目に `//nolint:gosec` を加えると、2.16.0 では指摘がなくなるが、2.14.0 と 2.15.0 では `directive ... is unused for linter "gosec"` で失敗する。3 つの版で実行して確かめた。

## 設計方針

次の方針を案とする。polish で確定する。

- `mise.toml` の golangci-lint を `2.16.0` に固定する。`nolint` を加えるだけでは 2.15.0 以前で失敗し、加えなければ 2.16.0 で失敗するので、全員が同じ版を使う必要があるためである。
- 433 行目に、`/tmp` はすべてのユーザーが書ける必要があるという理由を付けて `//nolint:gosec` を加える。権限は変えない。
- golangci-lint の版は、issue で上げる。上げるときに、新しい指摘への対応を同じ変更に含める。
- `go` は `1.27` のままとし、この issue では変えない。
- 採らない案は次のとおりである。
  - `2` のままにして `nolint` だけを加える。導入済みの古い版で `make lint` が失敗し、次の版でも同じことが起こる。
  - 2.15.0 以前に固定する。コードを変えずに済むが、新しい版の検査を使えない。
  - `.golangci.yml` で G302 を無効にする。権限の誤りをほかの箇所で検出できなくなる。

## テスト方針

- `mise install` で 2.16.0 が導入されることを確かめる。
- 2.16.0 で、`GOOS=linux` と `GOOS=darwin` の `golangci-lint run` がどちらも通ることを確かめる。片方だけでは、もう片方のビルドタグのファイルを解析しないためである。
- 動作は変わらないので、テストは加えない。

## 完了条件

- `mise.toml` が golangci-lint の版をパッチまで固定している。
- 固定した版で、Linux と macOS のどちらを対象にした `golangci-lint run` も通る。
- `make check` が通る。
- CODEBASE.md の「開発ツールの導入」の表が固定した版を示し、版を上げるときの手順を書いている。
- CHANGELOG.md には書かない。利用者に影響しないためである。

## スコープ外

- `make lint` で、手元の OS と異なる `GOOS` も解析すること。macOS では `*_linux.go` への指摘に気付けないが、CI で Linux を解析すれば検出できる。扱いは `0001` で決める。

## 解決方法
