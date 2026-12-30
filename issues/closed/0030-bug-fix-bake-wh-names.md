# --bake-binds で .wh. から始まる名前の項目を警告して焼き込まないようにする

- Priority: Low
- Created: 2026-12-29
- Completed: 2026-12-30
- Model: Opus 5.6
- Branch: feature/fix-bake-wh-names
- Polished: 2026-12-30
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

2026-12-30 に、Linux x86_64、Docker Engine 29.10.2、`main` の `49bba1e` で確かめた。
イメージストアは、containerd（既定）と classic（`overlay2`）の両方を使った。
サービスのイメージは、最後の行を除いて `busybox` である。
`ocicompose build --bake-binds --load` は、どの場合も `.wh.` から始まる名前について警告を出さなかった。

| ソースとターゲット | containerd | classic |
|---|---|---|
| `foo`、`zzz`、`.wh.foo` を持つディレクトリを `/d` に焼き込む | イメージの `/d` に `foo` と `zzz` だけがある。`.wh.foo` はない。ビルドのログの項目の数（3 entries）には `.wh.foo` も数える | 同じ |
| `-a` と `.wh.-a` を持つディレクトリを `/d` に焼き込む | ビルドは終了コード 0 で終わるが、コンテナを作れない。`failed to convert whiteout file "svc/a/d/.wh.-a": file exists` | `docker load` が失敗し、ビルドは終了コード 1 で終わる。`failed to mknod('svc/a/d/-a', S_IFCHR, 0): file exists` |
| 名前が `.wh.` だけのファイルを持つディレクトリを `/d` に焼き込む | ビルドは終了コード 0 で終わるが、コンテナを作れない。`invalid whiteout name: .wh.: invalid archive` | `docker load` が失敗し、ビルドは終了コード 1 で終わる。`invalid whiteout entry "svc/a/d/.wh."` |
| ファイルを `/etc/.wh.passwd` に焼き込む | イメージにあった `/etc/passwd` が消え、`/etc/.wh.passwd` もできない | 同じ |
| ファイル `in` を持つディレクトリ `.wh.dir` と、シンボリックリンク `.wh.ln` を持つディレクトリを `/d` に焼き込む | `.wh.dir/in` は残るが、`.wh.ln` はない | 同じ |
| `/lnk` が `/.wh.hidden` を指すシンボリックリンクで、`/hidden` があるイメージの `/lnk` に、ファイルを焼き込む | `/.wh.hidden` ができず、`/hidden` が消える | 同じ |

2 行目が失敗し、1 行目が失敗しないのは、レイヤーの項目を名前のバイト列の順に書くためである。
`-` は `.` より前なので、`-a` を展開したあとに `.wh.-a` を処理する。

5 行目で `.wh.dir/in` が残るのは、展開の処理が、whiteout として読んだ `.wh.dir` を、`in` の親のディレクトリとして作り直すためと考えられる。
展開の実装は確かめていない。
OCI image-spec では表せない名前なので、この結果には頼れない。

## 現状

- `ScanBindSource`（`internal/image/bake.go`）は、項目の種類だけで焼き込むかを決め、名前を見ない。通常のファイル、ディレクトリ、シンボリックリンクは、名前によらず `BindSource.Entries` に入る。
- `(*bakeFS).write` は、焼き込む項目を `svc/<サービス名>/<解決したパス>` の名前で書く。`.wh.` から始まる名前を区別しない。ocicompose が意図して書く whiteout は、ディレクトリのソースのターゲットに置く `.wh..wh..opq`（`opaqueWhiteout`）だけである。
- `whiteoutPrefix`（`.wh.`）は `internal/image/flatten.go` にあり、イメージのレイヤーを読む側だけが使う。
- ソケットなど複製できない項目は、`Kind` が `BindSpecial` の `BindEntry` として `BindSource.Skipped` に入り、`scanBinds`（`cmd/ocicompose/build.go`）が `compose.Warning` にする。`--strict` では、イメージを取得する前に終了コード 2 で終わる。警告の文は、種類の名前（`BindEntry.Special`）と、ソケットなどを複製できないという理由（`bindSpecialHint`）から作るので、名前が原因の項目にはそのまま使えない。
- ターゲットの検査（`internal/compose/volumes.go` の `classifyVolume`）は、`.wh.` から始まる要素を区別しない。
- ターゲットを解決した結果の検査（`internal/image/bake.go` の `(*bakeFS).place`）も、`.wh.` から始まる要素を区別しない。イメージのシンボリックリンクか、先に処理した bind のシンボリックリンクが、`.wh.` から始まる名前を指していると、compose ファイルに書いたターゲットになくても現れる。
- サービス名は英数字で始まるもの（`serviceNamePattern`）に限るので、`svc/<サービス名>` が whiteout になることはない。
- `internal/compose` は `internal/image` に依存していない。
- OCI image-spec の「Whiteouts」は、`.wh.` から始まる名前が whiteout の印なので、その名前のファイルやディレクトリを持つファイルシステムは作れないとしている（https://github.com/opencontainers/image-spec/blob/main/layer.md ）。レイヤーの書き方を変えても、この名前の項目は表せない。

## 設計方針

`.wh.` から始まる名前は、イメージのレイヤーで表せない。
そこで、ディレクトリのソースの中にあれば警告して焼き込まず、ターゲットにあればエラーにする。

### ディレクトリのソースの中の項目

- `ScanBindSource` は、通常のファイル、ディレクトリ、シンボリックリンクのうち、名前が `whiteoutPrefix` で始まるものを `Entries` に入れず、`Skipped` に入れる。ソケットなどと同じ扱いにするのは、イメージのレイヤーで表せない点が同じであるためである。
- `BindEntryKind` に、名前が原因で焼き込まない項目を表す `BindWhiteout` を加える。`BindEntry.Special` は空にする。
- 種類の判定を先に行う。`.wh.` から始まる名前のソケットなどは、これまでどおり `BindSpecial` にする。名前を変えても焼き込めないので、名前を変えるよう案内しないためである。
- 項目がディレクトリなら `fs.SkipDir` を返し、その下をたどらない。警告はそのディレクトリについて 1 つだけ出す。
- 焼き込まない項目は `Entries` と `Size` に入らないので、ビルドのログの項目の数と大きさの合計にも入らない。
- ソースのパスそのもの（`./.wh.foo:/foo`）は判定しない。ターゲットの名前で書くので、これまでどおり焼き込む。
- `scanBinds` は、`Kind` で警告の文を分ける。文は次のとおりとし、ディレクトリかどうかで分けない。`--strict` では、ソケットなどの警告と同じく、イメージを取得する前に終了コード 2 になる。

  ```text
  <項目> in bind source <ソース> is not baked; names starting with ".wh." are reserved for whiteouts in image layers, so rename it to bake it
  ```

### compose ファイルに書いたターゲット

- `classifyVolume` は、`path.Clean` したターゲットの要素に `.wh.` から始まるものがあれば、`--bake-binds` ではエラー（終了コード 2）にする。利用者が compose ファイルに書いた値であり、ほかの焼き込めないターゲット（`/` と相対パス）と同じ扱いにするためである。エラーの位置も、これらと同じにする。

  ```text
  bind target must not contain a name starting with ".wh.", which is reserved for whiteouts in image layers: "/etc/.wh.passwd"
  ```

- この検査は、`/proc` の下など、警告して無視するターゲットの判定のあとに行う。焼き込まない bind を、焼き込めないという理由でエラーにしないためである。
- 接頭辞は `internal/compose` に定数として置き、`internal/image` の `whiteoutPrefix` と同じ値であることをコメントに書く。OCI image-spec が決めた値で変わらないので、共有のパッケージは作らない。

### 解決したターゲット

- `(*bakeFS).place` は、解決したターゲットの要素に `.wh.` から始まるものがあればエラー（終了コード 1）にする。検査しなければ、「再現手順」の最後の行のように、無関係のファイルが警告なしに消えるためである。
- 終了コードを 1 にするのは、イメージを平坦化したあとに分かる、ほかの衝突（ターゲットが `/` に解決される場合など）に合わせるためである。
- 検査は、祖先のディレクトリを調べる前に行う。

  ```text
  cannot bake <ソース> into /lnk (resolved to /.wh.hidden): ".wh.hidden" is reserved for whiteouts in image layers
  ```

### 採らない案

- ディレクトリのソースの中の項目もエラーにする。ソースにはコンテナのレイヤーの残骸のような、利用者が意図しない項目が混ざりうる。止めたい場合は `--strict` を使える。
- 「再現手順」の 5 行目のように、中身のあるディレクトリだけを焼き込む。OCI image-spec にない動作に頼ることになる。

## テスト方針

- 単体テスト（`internal/image/bake_test.go` の `TestScanBindSource`）：`.wh.` から始まる名前のファイル、中身のあるディレクトリ、シンボリックリンクと、名前が `.wh.` だけのファイルについて、次のことを確かめる。
  - `Entries` に入らず、`BindWhiteout` として `Skipped` に入り、大きさに含まれない。
  - ディレクトリの下の項目は、`Entries` にも `Skipped` にも入らない。
  - `.wh.` から始まる名前の名前付きパイプは `BindSpecial` になる。
  - 名前の途中に `.wh.` を含むもの（`a.wh.b`）と、ソースのパスそのものが `.wh.` から始まるものは焼き込む。
- 単体テスト（`internal/image/bake_test.go` の `TestBakeLayerConflicts`）：イメージのシンボリックリンクと、先の bind が置いたシンボリックリンクのそれぞれで、`.wh.` から始まる要素に解決されるターゲットがエラーになることを確かめる。
- 単体テスト（`internal/compose/volumes_test.go`）：`.wh.` から始まる要素を最後と途中に持つターゲットが、短い書式と長い書式でエラーになること、`/proc/.wh.x` は警告して無視すること、`--bake-binds` なしではエラーにならないことを確かめる。
- 結合テスト（`cmd/ocicompose/build_test.go`）：ビルドのログに警告が出て、項目の数に含まれないこと、焼き込みのレイヤーに `.wh..wh..opq` 以外の `.wh.` から始まる名前がないこと、`--strict` ではイメージを取得する前に終了コード 2 になることを確かめる。
- E2E テストには加えない。レイヤーに whiteout として読まれる名前がないことを結合テストで確かめられるためである。Docker での起動は、「再現手順」を手動で実行して確かめる。

## 完了条件

- 「再現手順」の表の 1、2、3、5 行目は、警告して `.wh.` から始まる名前の項目を焼き込まない。できた統合イメージを Docker の containerd と classic のイメージストアで起動でき、ほかの項目が残っている。
- 4 行目は終了コード 2、6 行目は終了コード 1 のエラーになる。
- `--strict` では、1、2、3、5 行目が、イメージを取得する前に終了コード 2 になる。
- 上記のテストが `make check` で通り、`make e2e` も通る。
- docs/design.md の「bind の焼き込み」に、ソースの中の項目、書いたターゲット、解決したターゲットのそれぞれについて、`.wh.` から始まる名前の扱いと理由を書いている。
- CHANGELOG.md の `## develop` の `FIX` に、次の趣旨のエントリがある：`build` が、`--bake-binds` で `.wh.` から始まる名前の項目を焼き込み、ファイルが欠けるか起動できない統合イメージを作らないようにした。ソースの中の項目は警告して焼き込まず、ターゲットに含まれる場合はエラーにする。

## 解決方法

`.wh.` で始まる名前の項目を、焼き込みのレイヤーに書かないようにした。
設計方針から変えた点はない。

- ソースの中の項目：`internal/image/bake.go` の `BindEntryKind` に `BindWhiteout` を加え、`ScanBindSource` が、名前が `.wh.` で始まる通常のファイル、ディレクトリ、シンボリックリンクを `Skipped` に入れるようにした。ディレクトリはその下をたどらない。ソケットなどの種類の判定を、名前の判定より先に行う。
- 警告：`cmd/ocicompose/build.go` の `scanBinds` が、`BindWhiteout` の項目に、名前を変えるよう案内する警告を出す。
- 書いたターゲット：`internal/compose/volumes.go` の `classifyVolume` が、警告して無視するターゲットの判定のあとで、`.wh.` で始まる要素をエラーにする。
- 解決したターゲット：`internal/image/bake.go` の `(*bakeFS).place` が、祖先のディレクトリを調べる前に、`.wh.` で始まる要素をエラーにする。
- テスト：`TestScanBindSourceWhiteoutNames` を加え、`TestBakeLayerConflicts`、`TestParseVolumeErrors`、`TestParseVolumesWithoutBake`、`TestParseBinds`、`TestBuildBakeBinds`、`TestBuildBakeBindsErrors` に、テスト方針の場合を加えた。
- docs/design.md の「bind の焼き込み」と CHANGELOG.md に書いた。

### 検証結果

2026-12-30 に、Ubuntu 24.04（x86_64）、Docker Engine 29.10.2 で確かめた。

- 「再現手順」の 6 つの場合を、containerd と classic（`overlay2`）のイメージストアで実行し、結果はどちらも同じだった。
  - 1、2、3、5 行目は、警告して `.wh.` で始まる名前の項目を焼き込まなかった。統合イメージを起動でき、ほかの項目が残っていた。`--strict` では、イメージを取得する前に終了コード 2 になった。5 行目は、残る項目を確かめるため、ソースに通常のファイルを 1 つ加えて実行した。
  - 4 行目は終了コード 2、6 行目は終了コード 1 のエラーになった。
- 0032 と 0033 をマージした `main`（`902a909`）を取り込んだあとに、`make vet`、`make lint`（golangci-lint 2.16.0）、`make test` を実行し、すべて通った。
- 同じく取り込んだあとに、`make build` で作ったバイナリで、`make e2e` と同じ E2E テストを 4 つに分けて並行に実行し、すべて通った。「再現手順」は取り込む前に確かめた。
- macOS：ユーザーが E2E テストを実行済みである（PR 48 のコメントでの報告による）。報告された環境は、macOS 27.3.1（arm64）、docker は `29.10.2 / linux/arm64/fedora-45 6.2.1 linux/arm64` である。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/48
- マージコミット: `25f3696` (`0030 --bake-binds で .wh. から始まる名前の項目を警告して焼き込まないようにする (#48)`)
