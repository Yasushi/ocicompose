# golangci-lint の版を固定し、2.16.0 で make lint が通るようにする

- Priority: Medium
- Created: 2026-12-30
- Completed: 2026-12-30
- Model: Opus 5.6
- Branch: feature/update-golangci-lint
- Polished: 2026-12-30
- Refreshed: 2026-12-30

## 関連 issue

- `0001`（pending）: CI の課題。CI で `make lint` を実行するなら、手元と CI で同じ版を使う必要がある。本文に `golangci-lint = "2"` と書いているので、この issue の PR をマージしたあとの課題 PR で直す。
- `0028`（完了 2026-12-30、実装は https://github.com/Yasushi/ocicompose/pull/37 ）: この失敗は、PR 37 の検証で見つかった。PR 37 の変更への指摘ではない。
- `0020`（完了 2026-12-30、実装は https://github.com/Yasushi/ocicompose/pull/27 ）: PR 27 のブランチと、PR 37 を取り込んだ `main`（`e3c1aff`）でも、2.16.0 の指摘は同じ 1 件だけである（2026-12-30 に `GOOS=linux` と `GOOS=darwin` で確かめた）。PR 27 は `main` にマージ済みである（`d9c7515`）。

## 目的

どの環境で `mise install` しても、`make lint` が同じ結果になるようにする。
今は、golangci-lint の導入時期によって版が変わり、2.16.0 を導入した Linux の環境では `main` の `make lint` が失敗する。

## 優先度根拠

`make check` は `make lint` を含むので、2.16.0 を導入した Linux の環境では、変更の内容によらず `make check` が失敗する。
新しく環境を作る人とクラウドのセッションが影響を受ける。
ビルドした成果物の動作には影響しない。
そのため Medium とする。

## 再現手順

2026-12-30 に、Linux（x86_64）、Go 1.27.5 で、`main`（`f185eb5`。2.16.0 は `49bba1e` でも確かめた）に対して `golangci-lint run` を実行した。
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
- mise で `golangci-lint` の版に `2.16.0` を指定すると、2.16.0 が導入される。2026-12-30 の時点で、mise が示す最新の版も 2.16.0 である。
- クラウドのセッションのコンテナには、mise とは別に golangci-lint 2.14.0 が `/usr/local/bin` に入っている。mise を通さずに `make lint` を実行すると、この版が使われる。
- 同じ G302 の指摘は、ほかの `os.Chmod` では理由を書いた `nolint` ディレクティブで抑えている。
- `.golangci.yml` は `nolintlint` を有効にしており、使われていない `nolint` ディレクティブも指摘する。433 行目に `//nolint:gosec` を加えると、2.16.0 では指摘がなくなるが、2.14.0 と 2.15.0 では `directive ... is unused for linter "gosec"` で失敗する。3 つの版で実行して確かめた。

## 設計方針

- `mise.toml` の golangci-lint を `2.16.0` に固定する。`nolint` を加えるだけでは 2.15.0 以前で失敗し、加えなければ 2.16.0 で失敗するので、全員が同じ版を使う必要があるためである。
- `prepareRootfs`（`internal/supervisor/supervisor_linux.go`）の、`/tmp` の権限を設定する `os.Chmod` に、次のディレクティブを加える。権限は変えない。

  ```go
  //nolint:gosec // G302: /tmp はすべてのユーザーが書けなければならない
  ```

- CODEBASE.md の「開発ツールの導入」を次のように変える。
  - 表の golangci-lint の版を `2.16.0` にする。
  - golangci-lint だけをパッチまで固定する理由を書く。版によって指摘が変わり、`nolintlint` が使われていないディレクティブも指摘するので、版が違うと同じコードで結果が変わるためである。
  - 版を上げる手順を書く。`mise.toml` と CODEBASE.md の表を変え、`mise install` のあと `GOOS=linux` と `GOOS=darwin` の両方で `golangci-lint run` を実行し、新しい指摘への対応を同じ変更に含める。
  - mise を通さずに `make lint` を実行すると、PATH にある別の版が使われて失敗することがあるので、`mise exec -- make check` のように実行することを書く。クラウドのセッションがこれに当たる。
- `go` は `1.27` のままとし、この issue では変えない。
- 採らない案は次のとおりである。
  - `2` のままにして `nolint` だけを加える。導入済みの古い版で `make lint` が失敗し、次の版でも同じことが起こる。
  - 2.15.0 以前に固定する。コードを変えずに済むが、新しい版の検査を使えない。
  - `.golangci.yml` で G302 を無効にする。権限の誤りをほかの箇所で検出できなくなる。
  - `.golangci.yml` で `nolintlint` の `allow-unused` を有効にする。複数の版で通るが、不要になったディレクティブを検出できなくなる。
  - `make lint` で golangci-lint の版を検査する。版を書く場所が増える。mise を通して実行すれば版は揃う。

## テスト方針

- `mise install` のあと、`mise exec -- golangci-lint version` が 2.16.0 を示すことを確かめる。
- `mise exec` を通した 2.16.0 で、`GOOS=linux` と `GOOS=darwin` の `golangci-lint run` がどちらも通ることを確かめる。片方だけでは、もう片方のビルドタグのファイルを解析しないためである。polish の時点で、上のディレクティブを加えた `main`（`49bba1e`）がどちらでも通ることを確かめた。
- 動作は変わらないので、テストは加えない。

## 完了条件

- `mise.toml` が golangci-lint の版をパッチまで固定している。
- 固定した版で、Linux と macOS のどちらを対象にした `golangci-lint run` も通る。
- `mise exec -- make check` が通る。
- CODEBASE.md の「開発ツールの導入」が、固定した版、固定する理由、版を上げる手順、mise を通して実行することを書いている。
- CHANGELOG.md には書かない。利用者に影響しないためである。

## スコープ外

- `make lint` で、手元の OS と異なる `GOOS` も解析すること。macOS では `*_linux.go` への指摘に気付けないが、CI で Linux を解析すれば検出できる。扱いは `0001` で決める。

## 解決方法

- `mise.toml` の golangci-lint を `2` から `2.16.0` に変えた。
- `prepareRootfs`（`internal/supervisor/supervisor_linux.go`）の、`/tmp` の権限を設定する `os.Chmod` に、G302 を抑える `nolint` ディレクティブを理由とともに加えた。権限は変えていない。
- CODEBASE.md の「開発ツールの導入」で、表の版を `2.16.0` に変え、パッチまで固定する理由、版を上げる手順、mise を通して実行することを書いた。
- CHANGELOG.md には書いていない。利用者に影響しないためである。

### 検証結果

2026-12-30 に、Linux（x86_64）、Go 1.27.5 で確かめた。

- `mise install` のあと、`mise exec -- golangci-lint version` は 2.16.0 を示した。
- `mise exec` を通した `golangci-lint run` は、`GOOS=linux` と `GOOS=darwin` のどちらでも指摘なしで通った。
- `mise exec -- make check` が通った。
- macOS の実機では実行していない。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/45
- マージコミット: `3997f7a` (`0033 golangci-lint の版を固定し、2.16.0 で make lint が通るようにする (#45)`)
