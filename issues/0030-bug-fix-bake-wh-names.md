# --bake-binds で .wh. から始まる名前の項目を警告して焼き込まないようにする

- Priority: Low
- Created: 2026-12-29
- Completed: {YYYY-MM-DD}
- Model: Opus 5.6
- Branch: feature/fix-bake-wh-names
- Polished: {YYYY-MM-DD}
- Refreshed: {YYYY-MM-DD}

## 関連 issue

- `0017`（完了 2026-12-29）: `--bake-binds` を加えた。この不具合は、0017 の PR（https://github.com/Yasushi/ocicompose/pull/24 ）のレビューで見つけた。

## 目的

`--bake-binds` が、`.wh.` から始まる名前のファイルやディレクトリを、whiteout（下のレイヤーの項目を消す印）として解釈される形でレイヤーに書かないようにする。
今は、警告なしにファイルが欠けた統合イメージや、起動できない統合イメージができる。

## 優先度根拠

`.wh.` から始まる名前は、コンテナのレイヤーを展開した残骸などを除けば、bind のソースにほとんど現れない。
利用者は、その項目を取り除くか、名前を変えれば回避できる。
そのため Low とする。

## 再現手順

2026-12-29 に、Linux x86_64、Docker Engine 29.10.2（containerd のイメージストア）で、`f59da95` 相当の焼き込みの処理（`internal/image/bake.go` は `main` の `fd035f7` と同じ）を使って確かめた。
サービスのイメージは `busybox` である。
`ocicompose build --bake-binds` は、どの場合も警告を出さずに終了コード 0 で終わった。

| ソースとターゲット | 結果 |
|---|---|
| `foo`、`zzz`、`.wh.foo` を持つディレクトリを `/d` に焼き込む | イメージの `/d` に `foo` と `zzz` だけがある。`.wh.foo` はない。ビルドのログの項目の数（3 entries）には `.wh.foo` も数える |
| `-a` と `.wh.-a` を含むディレクトリを `/d` に焼き込む | イメージを展開できず、コンテナを作れない。`failed to convert whiteout file "svc/a/d/.wh.-a": file exists` |
| 名前が `.wh.` だけのファイルを含むディレクトリを `/d` に焼き込む | イメージを展開できず、コンテナを作れない。`invalid whiteout name: .wh.: invalid archive` |
| ファイルを `/etc/.wh.passwd` に焼き込む | イメージにあった `/etc/passwd` が消え、`/etc/.wh.passwd` もできない |

2 行目が失敗し、1 行目が失敗しないのは、レイヤーの項目を名前のバイト列の順に書くためである。
`-` は `.` より前なので、`-a` を展開したあとに `.wh.-a` を処理する。
classic の image store では確かめていない。

## 現状

- `ScanBindSource`（`internal/image/bake.go`）は、項目の種類だけで焼き込むかを決め、名前を見ない。通常のファイル、ディレクトリ、シンボリックリンクは、名前によらず `BindSource.Entries` に入る。
- `(*bakeFS).write` は、焼き込む項目を `svc/<サービス名>/<解決したパス>` の名前で書く。`.wh.` から始まる名前を区別しない。ocicompose が意図して書く whiteout は、ディレクトリのソースのターゲットに置く `.wh..wh..opq`（`opaqueWhiteout`）だけである。
- `whiteoutPrefix`（`.wh.`）は `internal/image/flatten.go` にあり、イメージのレイヤーを読む側だけが使う。
- ソケットなど複製できない項目は `BindSource.Skipped` に入り、`scanBinds`（`cmd/ocicompose/build.go`）が `compose.Warning` にする。`--strict` では、イメージを取得する前に終了コード 2 で終わる。
- ターゲットの検査（`internal/compose/volumes.go` の `classifyVolume`）は、`.wh.` から始まる要素を区別しない。
- OCI image-spec の「Whiteouts」は、`.wh.` から始まる名前が whiteout の印なので、その名前のファイルやディレクトリを持つファイルシステムは作れないとしている（https://github.com/opencontainers/image-spec/blob/main/layer.md ）。レイヤーの書き方を変えても、この名前の項目は表せない。

## 設計方針

次の方針を案とする。polish で確定する。

- ディレクトリのソースの中の `.wh.` から始まる名前の項目は、ソケットなどと同じく、警告して焼き込まない。イメージのレイヤーで表せない点が同じであるためである。
  - 項目がディレクトリなら、その下も焼き込まない。警告はそのディレクトリについて 1 つだけ出す。
  - 焼き込まない項目は、ビルドのログの項目の数と大きさの合計に含めない。
  - 警告は、`--strict` ではイメージを取得する前に終了コード 2 になる。
  - 警告の文は、原因が名前にあることと、名前を変えれば焼き込めることが分かるものにする。
- ターゲットのパスの要素に `.wh.` から始まるものがあれば、`--bake-binds` ではエラー（終了コード 2）にする。利用者が compose ファイルに書いた値であり、ほかの焼き込めないターゲット（`/` と相対パス）と同じ扱いにするためである。
- 判定に使う接頭辞は、`internal/image` の `whiteoutPrefix` と同じ値にする。
- ソースのパスそのもの（`./.wh.foo:/foo`）は、ターゲットの名前で書くので、これまでどおり焼き込む。
- イメージの中のシンボリックリンクの解決でターゲットに `.wh.` から始まる要素が現れる場合を、`BakeLayer` でもエラー（終了コード 1）にするかを、polish で決める。

## テスト方針

- 単体テスト（`internal/image/bake_test.go`）：`.wh.` から始まる名前のファイル、ディレクトリ、シンボリックリンクと、名前が `.wh.` だけのファイルを `ScanBindSource` で走査し、`Entries` に入らず `Skipped` に入ること、大きさに含めないこと、ディレクトリの下をたどらないことを確かめる。
- 単体テスト（`internal/compose/volumes_test.go`）：`.wh.` から始まる要素を持つターゲットが、短い書式と長い書式でエラーになること、`--bake-binds` なしではエラーにならないことを確かめる。
- 結合テスト（`cmd/ocicompose/build_test.go`）：ビルドのログに警告が出ること、焼き込みのレイヤーに `.wh..wh..opq` 以外の `.wh.` から始まる名前がないこと、`--strict` で終了コード 2 になることを確かめる。

## 完了条件

- 「再現手順」の 4 つの場合が、設計方針のとおりに警告かエラーになり、警告した場合の統合イメージを Docker で起動できる。
- 上記のテストが `make check` で通り、`make e2e` も通る。
- docs/design.md の「bind の焼き込み」に、`.wh.` から始まる名前の扱いを書いている。
- CHANGELOG.md の `## develop` の `FIX` に、`--bake-binds` で `.wh.` から始まる名前の項目を焼き込むと、ファイルが欠けるか起動できない統合イメージができる不具合を直したことを書いている。

## 解決方法
