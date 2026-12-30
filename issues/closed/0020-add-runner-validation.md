# runner イメージの要件をビルド時に検査する

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-12-30
- Model: Opus 5.5
- Branch: feature/add-runner-validation
- Polished: 2026-12-28
- Refreshed: 2026-12-30

## 前提となる issue

- `0004`（完了 2026-11-18）: runner イメージの取得とアーキテクチャの検査（`Fetcher.checkPlatform`）、平坦化の whiteout の処理（`readLayerInfo`、`finalEntries`）を使うため。
- `0005`（完了 2026-11-18）: build に検査を加えるため。
- `0006`（完了 2026-11-20）: runner イメージのレイヤーから読んだ `/etc/passwd` と `/etc/group` でユーザーを解決するため。0006 は、この issue のために `ParseUser` を `LookupUser` と分けて公開した。
- `0011`（完了 2026-11-22）: 警告の書式（`build: warning: <警告>`）と `--strict` の仕組みを使うため。0011 は、runner イメージの検査の警告を `--strict` でエラーにするかを、この issue で決めるとした。

## 関連 issue

- `0008`（完了 2026-11-20）: `run` を実装した。0008 の時点では `run` がテストコマンドのユーザーを解決していたが、0019 で init に移った。
- `0018`（完了 2026-12-29）: `--pull`。`Fetcher.Fetch` の戻り値を `*image.Fetched` に変え、接頭辞なしの参照をローカルの Docker から先に探すようにした。runner イメージも同じ規則で取得する。アーキテクチャの検査は `Fetcher.checkPlatform` のままであり、この issue でも変えない。
- `0031`（完了 2026-12-30）: API の版が 1.48 より古いデーモンでは、`docker save` に `--platform` を付けずにローカルのイメージを読む。この場合に `checkPlatform` が失敗すると、エラーに API の版の説明が加わる。検査の条件は変わらない。
- `0019`（完了 2026-12-29）: `OCICOMPOSE_USER` で起動時にテストコマンドのユーザーを上書きする。ユーザーの解決を `run` から init に移した。この issue はビルド時に決まるユーザー（`x-ocicompose.user`、なければ runner イメージの `USER`）だけを検査する。`OCICOMPOSE_USER` の値は、init が起動時に検査する。
- `0017`（完了 2026-12-29）: `--bake-binds`。シンボリックリンクの解決の規則を `rootfs.ResolveFunc` に切り出した。この issue は、runner イメージの `/etc/passwd` と `/etc/group` のパスの解決に使う。
- `0022`（open）: 利用者向けの文書。runner イメージの要件と、この issue の検査のエラーと警告を書く。
- `0029`（完了 2026-12-29）: 統合イメージに `/oc` から `/.ocicompose/ocicompose` へのシンボリックリンクを置いた。runner イメージがすでに `/oc` を持つ場合はビルド時にエラーにする（2026-12-28 のユーザーの判断）。0029 が先に完了したので、この issue が `/oc` を検査に加える（「`/svc`、`/.ocicompose`、`/oc` の検査」）。

## 目的

docs/design.md の「runner イメージ」の「要件」の表のうち、ビルド時に確かめられる条件を検査する。

## 優先度根拠

要件を満たさない runner イメージは、統合イメージの起動時か、テストコマンドの実行時に分かりにくい失敗になる。
たとえば、`/etc/passwd` にない名前を `x-ocicompose.user` に書くと、統合イメージの起動時に init が終了コード 1 で終わる。
ビルド時に止めれば原因が明確になり、サービスのイメージの取得と平坦化の時間も無駄にしない。

## 現状

### 要件の表と検査の有無

docs/design.md の「要件」の表の各行について、現行のコードの状況は次のとおりである。

| 条件 | docs/design.md の検査 | 現行のコード |
|---|---|---|
| アーキテクチャが `--platform` と一致する | する（エラー） | 実装済み（`Fetcher.checkPlatform`） |
| `/svc` と `/.ocicompose` を持たない | する（エラー） | 検査しない |
| `x-ocicompose.user` を名前で指定する場合は、`/etc/passwd` にそのユーザーがある | する（エラー） | 検査しない |
| テストコマンドに必要なコマンドとライブラリが入っている | しない | 検査しない |
| `ENTRYPOINT` と `CMD` に頼らない | しない（設定されていれば警告） | 警告しない |

起票時の「試作はアーキテクチャだけを検査している（`checkArch`）」という記述は、現行のコードと合わない。
`checkArch` というシンボルはリポジトリにない。
アーキテクチャの検査は、0004 で `internal/image` の `Fetcher.checkPlatform` として実装された。

### アーキテクチャの検査（`internal/image/fetch.go`）

- `Fetcher.Fetch` は、参照の種類（`docker-daemon:`、`docker-archive:`、接頭辞なし）によらず、取得したイメージを `checkPlatform` で検査する。runner イメージとサービスのイメージの両方が対象である。接頭辞なしの参照では、`fetchRemote` がレイヤーを取得する前にも `checkPlatform` を呼ぶ。
- `checkPlatform` は、設定ファイルの `os` と `architecture` が `Fetcher.Platform` と一致しなければエラーを返す。エラーは `image platform is linux/arm64, but the target platform is linux/amd64; pull the image for the target platform with` に続けて `docker pull --platform linux/amd64` を案内する。`os` か `architecture` が空でもエラーにする。`variant` は比べない。
- `Fetch` はエラーを `fetch image "<参照>": ` で包む。build はこのエラーを usageError で包まないので、終了コードは 1 である。
- `cmd/ocicompose/build_test.go` の `TestBuildErrors` の「アーキテクチャの不一致」は、サービスのイメージだけで確かめている。runner イメージのアーキテクチャの不一致を確かめるテストはない。
- `x-ocicompose.base` を省略すると、build は runner イメージに `empty.Image` を使い、`Fetch` を呼ばない。統合イメージの設定ファイルの `os`、`architecture`、`variant` は、`image.Assemble` が `--platform` の値にする。

### build の処理の順序（`cmd/ocicompose/build.go`）

`build` は次の順に処理する。

1. `compose.Load` で compose ファイルを読み、`reportWarnings` で警告を書く。`--strict` で警告があれば、終了コード 2 で終わる。
2. `loadInitBinary` でイメージ内用バイナリを読む。
3. 作業ディレクトリを作り、`x-ocicompose.base` があれば `fetching runner image <参照>` をログに書いて runner イメージを取得する。
4. サービス名の昇順に、各サービスのイメージを取得する。
5. `servicesOf` で各サービスのイメージを平坦化し、起動設定を合成する。
6. runner イメージの設定ファイルを読み、`spec.Runner.User` を `cmp.Or(project.X.User, runnerCfg.Config.User)` にする。
7. `image.Assemble` で統合イメージを組み立て、書き出す。

runner イメージのファイルシステムを読む処理はない。
runner イメージのレイヤーは、`image.Assemble` が `mutate.AppendLayers` でそのまま統合イメージの下に置く。
`image.Assemble` は、runner イメージの `Entrypoint`、`Cmd`、`User`、`Healthcheck`、`StopSignal` を黙って置き換える（`internal/image/assemble.go` の `Assemble` のコメント）。

### `x-ocicompose` の値の読み込み（`internal/compose/compose.go`）

- `XOcicompose` は `Base`、`User`、`Privileged` を持つ。`x-ocicompose.user` に空文字列を書いた場合は、書かなかった場合と同じく `User` が空になる。
- `XOcicompose` は値の位置（ファイル名と行）を持たない。build の検査のエラーに、compose ファイルの位置は付けられない。
- `x-ocicompose.user` の書式（`user` か `user:group`）は、解析では検査しない。

### ユーザーの解決（`internal/rootfs/user.go`、`internal/runner/runner_linux.go`）

- `ParseUser(spec string, passwd, group []byte) (User, error)` は、`/etc/passwd` と `/etc/group` の内容で指定を解決する。指定の形は `user` と `user:group` である。主なエラーは次のとおりである。
  - 名前の user が `/etc/passwd` にない：`user "<名前>" not found in /etc/passwd`
  - 名前の group が `/etc/group` にない：`group "<名前>" not found in /etc/group`
  - 形の誤り：`invalid user spec "<指定>": want user or user:group`
  - uint32 を超える数値と 4294967295（0019）：`invalid user spec "<指定>": id "<数値>" out of range`
  - 照合した行の uid か gid が数値でない：`/etc/passwd:<行>: invalid uid "<値>"` など
- 数値の user が `/etc/passwd` にない場合は、エラーにせず uid をその数値、gid を 0 にする。
- `LookupUser(root, spec string)` は、`readEtc` で `/etc/passwd` と `/etc/group` を読んで `ParseUser` を呼ぶ。`readEtc` は `Resolve` でシンボリックリンクを解決し、ファイルがなければ内容を空として扱う。
- `Resolve(root, p string)` は、`os.Lstat` と `os.Readlink` でホストのファイルシステムを読む。イメージのレイヤーには使えない。解決の規則は `ResolveFunc(p, lookup, allowMissing)` にあり、探索関数 `lookup` を渡せばホスト以外のファイルシステムでも解決できる（0017）。
- init は、サービスを起動する前に、コンテナの `/etc/passwd` と `/etc/group` を読んで `resolveRunnerUser`（`internal/supervisor/runner_user.go`）で指定を解決する。`resolveRunnerUser` は `rootfs.ParseUser` を呼ぶ。指定が空なら uid 0 として解決される。ファイルがなければ内容を空として扱う。ビルド時に決まった指定の解決に失敗すると、init はサービスを起動せずに終了コード 1 で終わる。`run` は、init が書いた `/run/ocicompose/runner.json` を読むだけで、解決しない（0019）。

### レイヤーを whiteout を適用して読む処理（`internal/image/flatten.go`）

whiteout を適用した最終的なファイルシステムを求める処理は、平坦化のためにすでにある。
次の関数はどれも非公開であり、`Flatten` の中でだけ使っている。

- `readLayerInfo(layer, li)` は、1 枚のレイヤーの tar のヘッダーを読み、項目（`entry`）と whiteout（`whTree`、`whBelow`）を集める。AUFS のメタデータと PAX のグローバルヘッダーは読み飛ばす。項目の中身は読まない。
- `finalEntries(infos)` は、上のレイヤーから順に、より上のレイヤーで上書きされたか隠された項目を除き、最終的なファイルシステムに残る項目を返す。
- `validateAncestors(final)` は、最終的なファイルシステムの項目の祖先に、ディレクトリではない項目があればエラーにする。祖先にシンボリックリンクがある項目もエラーになる。
- `linkSource(infos, e)` は、ハードリンクの項目が中身を共有する通常のファイルの項目を、ハードリンクを作った時点のファイルシステムでたどって返す。
- `walkLayer(layer, fn)` は、レイヤーの非圧縮の tar を先頭から読み、各項目について中身の `io.Reader` とともに `fn` を呼ぶ。tar の終端のあとも最後まで読み、ダイジェストと gzip の CRC を確かめる。
- `resolve(layers)` は、全レイヤーに `readLayerInfo` を呼び、`finalEntries`、`validateAncestors`、`makePlan` を順に呼ぶ。

`internal/rootfs` はファイルシステム上の rootfs だけを扱い、レイヤーを読む処理はない。

### 統合イメージが使うパス（`internal/spec/spec.go`）

- `spec.SvcDir` は `/svc`、`spec.Dir` は `/.ocicompose` である。`spec.LinkPath` は `/oc` である（0029）。
- ocicompose が作った統合イメージは、中身のある `/svc` と `/.ocicompose` と、ラベル `io.ocicompose.version`（`image.LabelVersion`）を持つ。統合イメージは runner イメージには使わない（2026-12-28 のユーザーの判断。docs/design.md の「要件」の表の下）。
- `spec.RunDir`（`/run/ocicompose`）は、init が起動時に作る。init は `MkdirAll` で作り、古い `ready` を消し、`env/` を `RemoveAll` してから作り直す（`internal/supervisor/supervisor_linux.go`）。runner イメージが `/run/ocicompose` を持っていても、起動時に整えられる。

### 公式イメージの `ENTRYPOINT` と `CMD` の値

2026-12-20 に Docker Hub から linux/amd64 の設定ファイルを読んで確かめた値である。

| イメージ | `ENTRYPOINT` | `CMD` |
|---|---|---|
| `debian:13-slim` | なし | `["bash"]` |
| `python:3.13` | なし | `["python3"]` |
| `node:22` | `["docker-entrypoint.sh"]` | `["node"]` |
| `eclipse-temurin:21` | `["/__cacert_entrypoint.sh"]` | `["jshell"]` |
| `maven:3` | `["/usr/local/bin/mvn-entrypoint.sh"]` | `["mvn"]` |

`examples/runner-debian/Dockerfile` は `FROM debian:13-slim` であり、`CMD` と `ENTRYPOINT` を書いていない。
Docker の継承の規則により、このサンプルから作る runner イメージ（E2E テストの `ocicompose-e2e/runner-debian:latest`）の `CMD` は `["bash"]` になる。
docs/design.md のとおりに `CMD` も警告すると、同梱のサンプルと E2E テストのビルドで必ず警告が出る。この issue では `CMD` を警告しない（2026-12-27 のユーザーの判断）。

### 既存のテストの補助関数

- `cmd/ocicompose/build_test.go` は、`testLayer`、`testFile`、`writeTestImage` を持つ。`testLayer` は、`archive/tar` で書いた tar から `tarball.LayerFromOpener` でメモリの上のレイヤーを作る。`writeTestImage` は、`mutate.AppendLayers(empty.Image, ...)` で重ねて `tarball.WriteToFile` で docker save 形式の tar に書き出す。書き出した tar は、compose ファイルから `docker-archive:` で参照する。
- `internal/image/image_test.go` は、`file`、`dir`、`symlink`、`hardlink`、`makeLayer`、`layerFromBytes`、`makeImage` を持つ。
- `TestBuildFull` の runner イメージ（`writeFullImages`）は、`User: "runner"`、`Entrypoint`、`Cmd` を設定し、レイヤーには `bin/runner-entry` だけを置く。`/etc/passwd` を持たない。

## 設計方針

### 検査する値と検査しない値

| 条件 | 検査 | 理由 |
|---|---|---|
| アーキテクチャが `--platform` と一致する | エラー。既存の `Fetcher.checkPlatform` のまま変えない | 0004 で実装済みである。この issue では runner イメージでのテストを加える |
| `/svc`、`/.ocicompose`、`/oc`を空のディレクトリ以外の形で持たない | エラー（終了コード 1）。空のディレクトリは許す | 統合イメージがサービスの rootfs、イメージ内用バイナリ、そのシンボリックリンクを置く場所である。中身のあるディレクトリは中身が混ざり、ファイルとシンボリックリンクはサービスのレイヤーを書けないか別の場所に書く。空のディレクトリは上のレイヤーのディレクトリの項目で属性が置き換わるだけである |
| テストコマンドのユーザーを runner イメージで解決できる | エラー（終了コード 2） | init が起動時に同じ解決をして、失敗すると終了コード 1 で終わる |
| テストコマンドに必要なコマンドとライブラリが入っている | しない | テストコマンドはビルド時に分からない |
| `ENTRYPOINT` と `CMD` に頼らない | `ENTRYPOINT` が空でなければ警告する。`CMD` は警告しない | 統合イメージでは init に置き換わり、runner イメージの値は使われない |
| `/run/ocicompose` を持たない | しない | 要件の表にない。init が起動時に作り直す |

### 検査の時点と順序

- 検査は、runner イメージを取得した直後、サービスのイメージを取得する前に行う。runner イメージが使えない場合に、サービスのイメージの取得と平坦化の時間を無駄にしないためである。
- `x-ocicompose.base` があれば、検査の前に `checking runner image <参照>` をログに書く。runner イメージのレイヤーをすべて読むので、大きなイメージでは時間がかかるためである。
- 検査は次の順に行う。エラーになった検査でビルドを終え、後の検査は行わない。1 は警告を書くだけで、ビルドを止めない。
  1. `ENTRYPOINT` の警告。設定ファイルだけで判定できる。
  2. `/svc` と `/.ocicompose` の中身。
  3. テストコマンドのユーザーの解決。
- 2 を 3 より先に行うのは、2 でエラーになる runner イメージは runner イメージとして使えず、3 の結果を出しても意味がないためである。
- 検査のあと、`ctx.Err()` を確かめる。レイヤーの読み出しは `ctx` を受け取らないので、`servicesOf` と同じく、区切りで中断を確かめる。
- 検査は `cmd/ocicompose/runner.go` の `checkRunner` に置き、`build` から呼ぶ。`spec.Runner.User` を決めるための runner イメージの設定ファイルの読み出しも `checkRunner` の前に移し、`checkRunner` と `spec.Runner.User` の決定で同じ設定ファイルの値を使う。

### レイヤーを重ねた結果の読み出し（`internal/image`）

- `internal/image` に、whiteout を適用して重ねた最終的なファイルシステムを読む型 `MergedFS` を加える。ファイルは `internal/image/merged.go` とする。

```go
// MergedFS は、イメージの全レイヤーを whiteout を適用して重ねた最終的なファイルシステムである。
type MergedFS struct{ ... }

// ReadMergedFS は img の全レイヤーの tar のヘッダーを読み、最終的なファイルシステムの項目を求める。
func ReadMergedFS(img v1.Image) (*MergedFS, error)

// Occupied は、名前 name の項目がディレクトリ以外の項目か、name の下に項目があるかを返す。
// name が空のディレクトリだけなら false を返す。
func (m *MergedFS) Occupied(name string) bool

// Readlink は、パス p の項目がシンボリックリンクなら、そのリンク先と true を返す。
func (m *MergedFS) Readlink(p string) (target string, isLink bool, err error)

// ReadFile は、パス p の通常のファイルの中身を返す。
func (m *MergedFS) ReadFile(p string) ([]byte, error)
```

- `ReadMergedFS` は、`flatten.go` の `readLayerInfo` と `finalEntries` を使う。`resolve` の中の、全レイヤーに `readLayerInfo` を呼ぶ部分を `readLayerInfos(layers)` に切り出し、`resolve` と `ReadMergedFS` で共有する。whiteout の規則を平坦化と 1 箇所にまとめるためである。
- `ReadMergedFS` は `validateAncestors` を呼ばない。runner イメージのレイヤーは平坦化せずにそのまま統合イメージに置くので、Docker が受け付けるイメージを、この検査で新たに拒否しないためである。
- 名前とパスの扱い：
  - `Occupied` の `name` は、`svc` のような正規化済みの相対パスとする。最終的なファイルシステムに、名前が `name` でディレクトリ以外の種類（通常のファイル、シンボリックリンク、ハードリンクなど）の項目があるか、`name/` で始まる項目があれば true を返す。`name/` で始まる項目は、親のディレクトリの項目がない項目（tar の展開で暗黙に作られるディレクトリ）と、空のディレクトリの項目も数える。名前が `name` のディレクトリの項目だけがある場合と、項目がない場合は false を返す。
  - `Readlink` と `ReadFile` の `p` は、`/` で始まる rootfs の中の絶対パスとする。`rootfs.ResolveFunc`（後述）の返り値をそのまま渡せるようにするためである。
  - `Readlink` は、項目がシンボリックリンクならリンク先（tar の `Linkname`）と true を、それ以外の項目か暗黙のディレクトリなら `""` と false を返す。項目も、その下の項目もなければ `fs.ErrNotExist` を包んだエラーを返す。
  - `ReadFile` は、通常のファイルなら中身を返し、ハードリンクなら `linkSource` でたどった通常のファイルの中身を返す。項目がなければ `fs.ErrNotExist` を包んだエラーを返す。ディレクトリ、シンボリックリンク、それ以外の種類の項目なら `read <p>: not a regular file` を返す。シンボリックリンクはたどらず、呼び出し側が `rootfs.ResolveFunc` で先に解決する。
  - `ReadFile` は、その項目のあるレイヤーを `walkLayer` で読み、`entry.index` の項目の中身を取り出す。`walkLayer` はレイヤーを最後まで読むので、ダイジェストも確かめる。
- 祖先にシンボリックリンクがある項目（例：下のレイヤーの `etc -> usr/etc` と、上のレイヤーの `etc/passwd`）は、名前のまま扱う。Docker は書き込み時にシンボリックリンクをたどるが、`MergedFS` はたどらない。Docker が作るレイヤーにはこの形の項目が現れないので、対応しない。
- `ReadMergedFS` は、runner イメージのレイヤーをすべて 1 回伸張して読む。ユーザーを解決する場合は、`/etc/passwd` と `/etc/group` のあるレイヤーをもう 1 回ずつ読む。ビルドの時間は、この読み出しの分だけ増える。`/svc` と `/.ocicompose` とその下の項目は、どのレイヤーでも置かれるか whiteout で消されうる。そのため、whiteout を適用したあとにこれらがないか空のディレクトリだけであること（通常の runner イメージではどちらもない）を確かめるには、全レイヤーのヘッダーを読むほかない。

### シンボリックリンクの解決（`internal/rootfs`）

- `/etc/passwd` と `/etc/group` のシンボリックリンクは、コンテナの `/` を起点にした場合と同じ規則で解決する。規則が食い違うと、ビルド時と起動時で別のファイルを読むためである。
- 解決には `rootfs.ResolveFunc` を使い、`allowMissing` は false にする。規則を 1 箇所にまとめるためである。`internal/rootfs` は変えない。
- `MergedFS.Readlink` は `ResolveFunc` の探索関数と同じ形のメソッドとし、`cmd/ocicompose` が両者をつなぐ。

### `/svc`、`/.ocicompose`、`/oc` の検査

- `MergedFS.Occupied` で、`spec.SvcDir` と `spec.Dir` から先頭の `/` を除いた名前（`svc` と `.ocicompose`）を調べ、true ならエラーにする。`spec.LinkPath` の `oc` も同じく調べる。
  - `/oc` は、制御用のレイヤーのシンボリックリンクが runner イメージの `/oc` を置き換え、runner イメージの `/oc` が黙って使えなくなるので、エラーにする（2026-12-28 のユーザーの判断）。空のディレクトリの `/oc` は、置き換わっても失うものがないので、`/svc` と `/.ocicompose` と同じく許す。
  - ファイルとシンボリックリンクはエラーにする。統合イメージを展開するときに、サービスのレイヤーを書けないか、別の場所に書くためである。
  - 中身のあるディレクトリはエラーにする。runner イメージの中身と、サービスの rootfs やイメージ内用バイナリが混ざるためである。
  - 空のディレクトリは許す。サービスのレイヤーは `writeFlattened`（`internal/image/flatten.go`）が先頭に `svc/` と `svc/<サービス名>/` のディレクトリの項目を置き、制御用のレイヤーは `controlLayer`（`internal/image/assemble.go`）が `.ocicompose/` のディレクトリの項目を置く。`Assemble` はこれらを runner イメージのレイヤーの上に `mutate.AppendLayers` で重ねるので、空のディレクトリは上のレイヤーのディレクトリの項目で属性が置き換わるだけで、中身は混ざらない。Docker が受け付ける runner イメージを、この検査で新たに拒否しないためでもある（`ReadMergedFS` が `validateAncestors` を呼ばないのと同じ方針）。サービスが 0 個のときは空の `/svc` が残るが、init は `services.json` を読むので動作に影響しない。
- 下のレイヤーにあっても、上のレイヤーの whiteout（`.wh.svc` や最上位の `.wh..wh..opq`）で消えていればエラーにしない。
- 見つかったパスをすべて 1 つのエラーにまとめる。メッセージは次のとおりとする。`<paths>` は、見つかったパスを `/svc`、`/.ocicompose`、`/oc` の順に並べ、2 つなら ` and ` で、3 つなら `/svc, /.ocicompose and /oc` のようにつないだものである。

```
runner image "<参照>" contains <paths>, which ocicompose reserves for the service root filesystems and its own files; use a runner image without them
```

- runner イメージの設定ファイルにラベル `io.ocicompose.version` があれば、上のメッセージに続けて `; the runner image looks like an integrated image built by ocicompose, which cannot be used as a runner image` を加える。統合イメージを runner イメージに書いた利用者に、パスの名前より直接の原因を知らせるためである。ラベルだけで検査はしない。ラベルは `FROM` で継承されるので、統合イメージを元に `/svc` と `/.ocicompose` を消して作ったイメージにも残るためである。

- 終了コードは 1 とする。アーキテクチャの不一致と同じく入力のイメージの誤りであり、compose ファイルの記述では直せないためである。
- `x-ocicompose.base` を省略した場合は検査しない（空の rootfs である）。

### テストコマンドのユーザーの検査

- 検査する値は、`services.json` の `runner.user` に書く値、つまり `x-ocicompose.user`、空なら runner イメージの `USER` である。`OCICOMPOSE_USER` を指定しない起動で init が解決するのはこの値だからである。docs/design.md の「要件」の表は `x-ocicompose.user` だけを挙げているが、runner イメージの `USER` が解決できない場合も起動時に同じく失敗するので、両方を検査する。
- 値が空なら検査しない。init は空を uid 0 として解決し、root の行が壊れていない限り失敗しないためである。また、ユーザーを指定しないビルドで、`/etc/passwd` と `/etc/group` を読む時間をかけないためである。
- 値が空でなければ、名前か数値かによらず検査する。数値の uid でも、名前の group（`1000:staff`）、範囲を超える数値、照合した行の壊れた uid か gid で、実行時に失敗するためである。数値の uid が `/etc/passwd` にないことはエラーにしない（`ParseUser` の規則のまま）。
- 手順：
  1. `rootfs.ResolveFunc("/etc/passwd", m.Readlink, false)` で解決し、`m.ReadFile` で読む。どちらかが `fs.ErrNotExist` を返したら、内容を空とする。init と同じ扱いである。`/etc/group` も同じ手順で読む。
  2. `rootfs.ParseUser(値, passwd, group)` を呼ぶ。
- `/etc/passwd` と `/etc/group` の読み出しの、`fs.ErrNotExist` 以外の失敗（シンボリックリンクの循環、通常のファイルではない、レイヤーの破損）は、`read /etc/passwd of runner image "<参照>": <理由>` として返し、終了コードは 1 とする。
- `ParseUser` のエラーは、値の出所ごとに次のメッセージで包む。終了コードは 2 とする。`Argv` が空になるサービスと同じく、compose ファイルの記述（`x-ocicompose.user`）で直せる誤りだからである。
  - `x-ocicompose.user` の値：`x-ocicompose.user "<値>" cannot be resolved in runner image "<参照>": <ParseUser のエラー>`
  - runner イメージの `USER`：`USER "<値>" of runner image "<参照>" cannot be resolved: <ParseUser のエラー>; set x-ocicompose.user to a user of the runner image`
- `x-ocicompose.base` を省略した場合は、空の rootfs（`/etc/passwd` も `/etc/group` もない）で同じ検査をする。名前のユーザーはエラーになり、数値のユーザーは通る。メッセージは `x-ocicompose.user "<値>" cannot be resolved because x-ocicompose.base is not set and the runner root filesystem is empty: <ParseUser のエラー>` とする。テストコマンドを実行できない構成で名前を書くのは誤りとみなす。
- 0019 との関係：
  - ビルド時の検査は、`OCICOMPOSE_USER` を実行時に指定する予定があっても行う。`OCICOMPOSE_USER` は省略でき、省略したときはビルド時の値を使うためである。
  - `OCICOMPOSE_USER` の値はビルド時に分からないので、この issue では検査しない。init が起動時に検査し、解決できなければ終了コード 2 で終わる（0019）。
  - 0019 の init は、`/etc/passwd` にない uid に `ocicompose` のエントリーを追加する。この issue は、数値の uid が `/etc/passwd` にないことをエラーにしないので、0019 の動作と矛盾しない。

### `ENTRYPOINT` と `CMD` の警告

`ENTRYPOINT` だけを警告し、`CMD` は警告しない（2026-12-27 のユーザーの判断）。

- runner イメージの設定ファイルの `Entrypoint` の長さが 0 でなければ、警告する。`nil` と空の配列は、どちらも設定されていないものとして扱う。
- 警告は `build: warning: ` に続けて次の 1 行を書く。`<値>` は `encoding/json/v2` の `json.Marshal` で書いた JSON の配列（Dockerfile の exec 形式と同じ形）である。

```
runner image "<参照>" sets ENTRYPOINT <値>, which the integrated image does not run; the test command runs without it
```

- `CMD` は警告しない。テストコマンドは `docker run` の引数で渡すものであり、公式イメージの多くが既定のコマンドとして `CMD` にシェルや REPL を設定しているためである（「現状」の表）。
- `--strict` でもエラーにしない。理由は次のとおりである。
  - docs/design.md と `buildUsage` は、`--strict` を compose ファイルの警告をエラーにするオプションと定めている。0011 も `--strict` の対象を compose ファイルの警告とした。
  - 警告の原因は runner イメージの中身であり、compose ファイルでは消せない。
  - `--strict` は、イメージを取得する前に止まることで時間を無駄にしない。runner イメージの警告は取得したあとでしか分からないので、この性質を保てない。
- `x-ocicompose.base` を省略した場合は警告しない（`empty.Image` の設定は空である）。

### docs/design.md と CODEBASE.md の更新

- docs/design.md の「要件」の表を、設計方針の「検査する値と検査しない値」と「`/svc`、`/.ocicompose`、`/oc` の検査」に合わせる。`/svc` と `/.ocicompose` の行は、`/oc` を加え、空のディレクトリは許すと書き、理由を「中身が混ざる」から、ファイルとシンボリックリンクと中身のあるディレクトリに分けて書き直す。ユーザーの行は「テストコマンドのユーザー（`x-ocicompose.user`、なければ runner イメージの `USER`）を、runner イメージの `/etc/passwd` と `/etc/group` で解決できる」とし、数値の uid が `/etc/passwd` にないことは許すと書く。`ENTRYPOINT` と `CMD` の行は、`ENTRYPOINT` が空でなければ警告し、`CMD` は警告しないことと、その理由に改める。表の下に、検査は whiteout を適用したあとのファイルシステムで行うこと、警告は `--strict` の対象にしないことを書く。
- docs/design.md の「テストと CI」の単体テストの対象に、runner イメージの検査を加える。
- CODEBASE.md の「コードの配置」の `internal/image/` の説明に、レイヤーを重ねた結果の読み出し（`MergedFS`）を加える。`internal/rootfs/` の `ResolveFunc` の説明に、runner イメージの検査でも使うことを加える。

## 変更対象

- `internal/image/merged.go`（新規）、`internal/image/flatten.go`（`readLayerInfos` の切り出し）
- `cmd/ocicompose/runner.go`（新規。`checkRunner`）、`cmd/ocicompose/build.go`
- 各パッケージのテスト
- docs/design.md、CODEBASE.md、CHANGELOG.md

## スコープ外

- サービスの `user` を、サービスの rootfs の `/etc/passwd` で検査すること。要件の表は runner イメージの条件であり、サービスの `user` は init が起動時に `rootfs.LookupUser` で解決する。必要なら別の issue で扱う。
- `OCICOMPOSE_USER` の値の検査。値はビルド時に分からない。init が起動時に検査する（0019）。
- ローカルの Docker のイメージのプラットフォームが合わない場合のメッセージに `--pull always` の案内を入れること。0018 で実装した。`Fetcher.checkPlatform` のメッセージは変えない。
- `x-ocicompose.user` の書式を、compose ファイルの解析で位置つきのエラーにすること。書式の誤りはこの issue の検査で `invalid user spec` として分かる。位置を付けるには `XOcicompose` に位置を持たせる必要があり、この issue の目的から外れる。

## テスト方針

モックとスタブは使わない。
入力のイメージは、既存の補助関数と同じく、テストの中で `archive/tar` でレイヤーの tar を書き、`tarball.LayerFromOpener` と `mutate.AppendLayers(empty.Image, ...)` で組み立てる。
`cmd/ocicompose` のテストは、そのイメージを `writeTestImage` で docker save 形式の tar に書き出し、compose ファイルから `docker-archive:` で参照する。
`rootfs.ResolveFunc` に渡す探索関数は、本番と同じ `MergedFS.Readlink` を使い、テスト用の関数を作らない。

- 単体テスト（`internal/image`、`MergedFS`）：
  - `Occupied`：名前の通常のファイルとシンボリックリンクで true になること、名前の空のディレクトリの項目だけで false になること、名前のディレクトリの下に項目（空のディレクトリを含む）があれば true になること、下のレイヤーの項目が上のレイヤーの `.wh.<名前>` と最上位の `.wh..wh..opq` で消えること、下のレイヤーの `svc/x` が上のレイヤーの `svc/.wh.x` で消えて空のディレクトリだけが残れば false になること、親のディレクトリの項目がない項目（`svc/x` だけ）で親の名前が true になること、名前が前方一致するだけの項目（`svcx`）で false になること、項目がなければ false になること。
  - `Readlink`：シンボリックリンク、通常のファイル、暗黙のディレクトリ、存在しないパス（`fs.ErrNotExist`）。
  - `ReadFile`：上のレイヤーで置き換えたファイルの中身が上のものになること、ハードリンクの中身、ハードリンクの元の名前が上のレイヤーで消された場合の中身、存在しないパス（`fs.ErrNotExist`）、ディレクトリとシンボリックリンクのエラー。
  - 平坦化の既存のテストがそのまま通ること（`readLayerInfos` の切り出しで挙動が変わらないこと）。
- 単体テスト（`internal/rootfs`）：既存の `Resolve` のテストがそのまま通ること。
- 結合テスト（`cmd/ocicompose`、`run` を呼ぶ）：
  - `/svc` が通常のファイルである、`/svc` がシンボリックリンクである、`/.ocicompose` が中身のあるディレクトリである、両方が中身のあるディレクトリである、`svc/x` だけを持つ runner イメージで、終了コード 1 とメッセージ。サービスのイメージを取得していないこと（標準エラー出力に `for service` を含む `fetching image` の行がないこと）と、書き出し先に何も残らないこと。
  - 下のレイヤーの `/svc` を上のレイヤーの whiteout で消した runner イメージで、ビルドに成功すること。
  - `/oc` が通常のファイルである runner イメージと、`/oc` が中身のあるディレクトリである runner イメージで、終了コード 1 とメッセージ。空のディレクトリの `/oc` を持つ runner イメージで、ビルドに成功し、統合イメージの `/oc` が `/.ocicompose/ocicompose` へのシンボリックリンクであること。
  - 中身のある `/svc` と `/.ocicompose` とラベル `io.ocicompose.version` を持つ runner イメージ（統合イメージと同じ形）で、終了コード 1 と、統合イメージは runner イメージに使えないという追加の文言。同じ中身でラベルのない runner イメージでは、追加の文言がないこと。
  - 空のディレクトリの `/svc` と `/.ocicompose` を持つ runner イメージで、ビルドに成功し、統合イメージの `/svc/<サービス名>/` と `/.ocicompose/` の中身が、空のディレクトリを持たない runner イメージの場合と同じであること。
  - `x-ocicompose.user` の名前が `/etc/passwd` にある場合に成功し、`services.json` の `runner.user` がその値であること。名前がない場合、名前の group が `/etc/group` にない場合、範囲を超える数値の場合に、終了コード 2 とメッセージ。数値の uid が `/etc/passwd` にない場合に成功すること。
  - `/etc/passwd` が別のパスへのシンボリックリンクである場合と、ハードリンクである場合に、リンク先の中身で解決すること。
  - runner イメージの `USER` が `/etc/passwd` にない名前で、`x-ocicompose.user` がない場合に、終了コード 2 と `USER` のメッセージ。`x-ocicompose.user` があれば `USER` を検査しないこと。
  - `x-ocicompose.base` を省略し、`x-ocicompose.user` に名前を書いた場合に終了コード 2、数値を書いた場合に成功すること。
  - runner イメージの `ENTRYPOINT` で警告を書き、ビルドに成功すること。`--strict` でも終了コード 0 であること。`CMD` だけの runner イメージで警告しないこと。
  - runner イメージのアーキテクチャが `--platform` と一致しない場合に、終了コード 1 と既存のメッセージで終わり、サービスのイメージを取得していないこと。
  - `TestBuildFull` の runner イメージに、`runner` のエントリーを持つ `etc/passwd` を加える。`ENTRYPOINT` の警告が出ることも確かめる。
- E2E テストは加えない。検査はビルド時に終わり、統合イメージの起動時の動作を変えないためである。既存の `make e2e` が通ることで、実際の Debian の runner イメージ（`examples/runner-debian`）で誤検出しないことを確かめる。

## 完了条件

- 上記の設計方針のとおりに実装され、`make check` と `make e2e` が通る。
- docs/design.md の「要件」と「テストと CI」、CODEBASE.md の「コードの配置」が、設計方針のとおりに更新されている。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に、次の内容を `ADD` として記載している。
  - `build` が、サービスのイメージを取得する前に runner イメージを検査するようにした。whiteout を適用したあとのファイルシステムに `/svc`、`/.ocicompose`、`/oc` のどれかが空のディレクトリ以外の形であれば、エラーにする（終了コード 1）。統合イメージは runner イメージに使えない。テストコマンドのユーザー（`x-ocicompose.user`、なければ runner イメージの `USER`）を runner イメージの `/etc/passwd` と `/etc/group` で解決できなければエラーにする（終了コード 2）。runner イメージに `ENTRYPOINT` があれば、統合イメージでは使われないことを警告する。この警告は `--strict` でもエラーにしない。

## 解決方法

設計方針のとおりに実装した。

- `internal/image/merged.go`：`MergedFS` と `ReadMergedFS` を加えた。全レイヤーのヘッダーを読む処理を `flatten.go` の `readLayerInfos` に切り出し、平坦化と共有した。
- `cmd/ocicompose/runner.go`：`checkRunner` を加えた。`build` は、runner イメージを取得した直後に呼ぶ。検査するパスの一覧（`/svc`、`/.ocicompose`、`/oc`）は `reservedPaths` に置いた。
- docs/design.md、CODEBASE.md、CHANGELOG.md を、設計方針のとおりに更新した。

`rootfs.ParseUser` は、0019 で 4294967295 を解決できない値として扱うようになった。
この値を `x-ocicompose.user` に書いた場合も、起動時を待たずにビルド時にエラーになる。

### テスト

- `internal/image/merged_test.go` と `cmd/ocicompose/runner_test.go` を加え、テスト方針のケースを確かめた。
- `TestBuildFull` の runner イメージに `etc/passwd` を加え、`ENTRYPOINT` の警告を確かめるようにした。
- `TestBuildWithoutBase` は、`x-ocicompose.user` を `tester` から `"1000"` に変えた。`x-ocicompose.base` を省略したときの名前のユーザーが、この issue の検査でエラーになるためである。

### 検証

実行環境は、Ubuntu 24.04.5（linux/amd64）と Docker Engine 29.10.2 である。

- 0027、0028、0031 までを含む main（`e3c1aff`）に rebase したあとで、`make check` の内容（`go vet ./...`、`golangci-lint run`、`go test -race ./...`）を並列に実行し、すべて通った。
- `make e2e`：同じ main に rebase したコミットで成功した。リポジトリを変更せず、`examples/runner-debian` の runner イメージで実行した。所要時間は 380 秒である。runner イメージの検査による誤検出はなかった。
- macOS：ユーザーが E2E テストを実行済みである（PR 27 のコメントでの報告による）。報告された環境は、macOS 27.3.1（arm64）、docker は `29.10.2 / linux/arm64/fedora-45 6.2.1 linux/arm64` である。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/27
- マージコミット: `d9c7515` (`0020 runner イメージの要件をビルド時に検査する (#27)`)
