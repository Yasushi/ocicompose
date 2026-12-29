# ホストを bind する volumes を --bake-binds でサービスの rootfs に焼き込む

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-12-29
- Model: Opus 5.5
- Branch: feature/add-bake-binds
- Polished: 2026-12-27
- Refreshed: 2026-12-28

## 前提となる issue

- `0004`（完了 2026-11-18）: 焼き込みのレイヤーを、平坦化したサービスのレイヤーの上に置くため。平坦化したレイヤーの項目は、ターゲットの解決にも使う。
- `0005`（完了 2026-11-18）: build にオプションを加えるため。
- `0006`（完了 2026-11-20）: `rootfs.Resolve` のシンボリックリンクの解決の規則を、イメージの中でターゲットを解決するのに使うため。
- `0009`（完了 2026-11-22）: 焼き込んだ初期化スクリプトの実行を E2E テストで確かめるため。
- `0011`（完了 2026-11-22）: 0011 が加えた警告の仕組みを使うため。要素ごとの警告は `decoder.warnf` で作り、長い書式の未知のキーは `unsupportedKey` で警告する。警告の位置は `compose.Warning` の `File`、`Line`、`Column`、`Path` で表す。ソースの走査の警告も `compose.Warning` として `reportWarnings` に渡すので、`--strict` では、0011 が定めたとおりイメージを取得する前に終了コード 2 で終わる。0011 は `volumes` をほかの未対応のキーと同じく 1 つの警告にしており、それを要素ごとの警告に分けるのはこの issue である。

## 関連 issue

- `0007`（完了 2026-11-20）: init は、サービスの rootfs の `/etc/hosts` と `/etc/resolv.conf` を起動時に作り直し、`/proc`、`/dev`、`/sys` に mount する。これらに焼き込んだものは見えないので、警告して無視する。
- `0016`（完了 2026-12-28）: `--interpolate`。`volumes` の値も展開の対象になる。`Parse` と `Load` の引数の形が、この issue と重なる（「`--interpolate` との関係」）。0016 が先に完了したので、「`--interpolate` との関係」の「0016 が先に実装された場合」に当たる。
- `0022`（open）: 利用者向けの文書。焼き込んだファイルがイメージに残ること、ホストの認証情報も焼き込まれうることを書く。
- `0026`（open）: compose ファイルの流用方法の検討。`--bake-binds` をコマンドラインのオプションにした理由を前提にしている。

## 目的

docs/design.md の「bind の焼き込み」に従い、`--bake-binds` を付けたときに、ホストのファイルやディレクトリを bind する `volumes` を、ビルド時にサービスの rootfs へ複製する。
この issue では、docs/design.md にならい、この処理を「焼き込み」と呼ぶ。
公式の mysql の `/docker-entrypoint-initdb.d` のような bind を、compose.yml を書き換えずに使えるようにする。
あわせて、0011 が `volumes` を 1 つの未対応のキーとして警告している箇所を、要素ごとの警告に分ける。

## 優先度根拠

公式イメージの典型的な使い方に必要である。オプションなので、ほかの機能の前提にはならない。

## 現状

compose の解析（`internal/compose/`）：

- `decoder.service`（`compose.go`）の `switch` に `volumes` の `case` はない。`default` の `unsupportedKey` が、書き方によらず `"volumes" is not supported by ocicompose and is ignored` を 1 つ警告する。値の中身は確かめない。トップレベルの `volumes` も、`decoder.project` の `unsupportedKey` が警告する。
- `internal/compose/compose_test.go` の `TestParseWarnings` の「サービスの未対応のキー」は、`volumes: [./d:/d]` を未対応のキーの例として使い、`c.yml:8:5: services.a.volumes: "volumes" is not supported by ocicompose and is ignored` を期待している。「トップレベルの未対応のキー」は、トップレベルの `volumes` の警告を期待している。`testdata/` の compose ファイルに `volumes` はない。
- `Parse(data []byte, filename string)` は compose ファイルの中身だけを扱い、ほかのファイルを読まない。`Load(path string)` は、`Parse` のあとに `loadEnvFiles` で `env_file` のファイルを読む。`Load` が返すエラーはすべて `*Error` である。build は `Load` のエラーを `usageError` で包み、終了コード 2 で終える。
- `env_file` の相対パスは、`readEnvFile` が `filepath.Join(filepath.Dir(composePath), ...)` で解決する。絶対パスにはしない。`~` は展開しない。
- 真偽値は `optionalBool` が `!!bool` だけを受け付ける。未対応のキーの警告は `unsupportedKey`、エラーは `decoder.errorf`、警告は `decoder.warnf` で作る。

build（`cmd/ocicompose/build.go`）：

- `parseBuildArgs` は `-f`、`-t`、`--load`、`-o`、`--platform`、`--strict` だけを受け付ける。`buildUsage` に `--bake-binds` はない。
- `build` は、`compose.Load` → `reportWarnings`（`--strict` で警告があれば `usageError`）→ `loadInitBinary` → イメージの取得 → `servicesOf` → `reportRuntimeEnv` → `image.Assemble` の順に進む。
- `servicesOf` は、サービスごとに `image.Flatten(images[i], strings.TrimPrefix(ss.Root, "/"), workDir)` で平坦化し、`image.AssembledService{Name, Image, Layer, RuntimeEnv}` を作る。中断は、サービスの切れ目で `ctx.Err()` を見て確かめる。
- ビルドのログには、`reportRuntimeEnv` が `service db: environment variables taken from the container at startup: ...` の形の行を出す。

イメージ（`internal/image/`）：

- `Flatten` は、出力の先頭に接頭辞の各階層のディレクトリ（`svc/`、`svc/<サービス名>/`）を、パーミッション 0755、所有者 0:0、更新時刻 Unix 時刻 0、PAX 形式で置く。そのほかの項目は入力の属性のまま残す。tar は作業ディレクトリの下のファイルに書き、`tarball.LayerFromFile` で開く。
- `Flatten` は、祖先にシンボリックリンクがある項目をエラーにする（`Flatten` のコメント。判定は `validateAncestors` が、祖先がディレクトリでないことで行う）。docker のレイヤーの適用がシンボリックリンクをたどって書き込み、絶対パスのリンクが接頭辞の外を指しうるためである。
- `walkLayer` は、レイヤーの非圧縮の tar を先頭から読み、各項目について関数を呼ぶ。
- `Assemble` は、runner イメージのレイヤー、`Assembly.Services` の順のサービスのレイヤー、制御用のレイヤーを重ねる。`AssembledService` に焼き込みのレイヤーを渡す欄はない。制御用のレイヤーの項目は、所有者 0:0、更新時刻 Unix 時刻 0 である。

init（`internal/rootfs/`、`internal/supervisor/`）：

- `rootfs.Resolve(root, p)` は、ホストのファイルシステムを `os.Lstat` で調べながら、`root` を `/` とみなしてシンボリックリンクを解決する。絶対パスのリンク先は `root` の `/` から、相対パスのリンク先はリンクのあるディレクトリからたどり直し、`..` は `/` より上へ出ない。たどるリンクは 40 個まで（`maxSymlinks`）である。途中または最後の要素が存在しなければエラーを返す。
- `prepareRootfs`（`supervisor_linux.go`）は、サービスの rootfs に `/proc`、`/dev`、`/sys`、`/tmp`、`/etc`、`/run` を用意する。`/tmp` は 1777 にし、`/etc/hosts` と `/etc/resolv.conf` は `replaceFile` で作り直す。`/proc`、`/dev`、`/sys` には mount し、代替モードでは `/dev` にデバイスを作る。

E2E とサンプル：

- `examples/mysql-redis/compose.yml` に `volumes` はない。
- `e2e/testdata/` には `check.sh` と、`fallback/`、`stop/`、`stop-kill/`、`unhealthy/`、`runtime-env/` の compose ファイルがある。`e2e/runtime_env_test.go` は、`buildImage` と `startReady` で統合イメージを作って起動し、`docker exec <コンテナ> /.ocicompose/ocicompose exec <サービス> ...` でサービスの rootfs の中を確かめる。

文書：

- docs/design.md の「ホスト用 CLI」の書式と説明、「対応する項目」「対応しない項目」「統合イメージの構造」は、`--bake-binds` をすでに書いている。
- docs/design.md の「bind の焼き込み」は、対象の判定、パスの解決、存在しないソースのエラー、レイヤーの置き方、opaque whiteout、所有者と更新時刻、シンボリックリンク、特殊なファイル、`:ro` と `read_only`、ビルドのログに組を出すことを定めている。ターゲットの祖先や本体がイメージの中でシンボリックリンクである場合、同じサービスでターゲットが重なる場合、ソースとターゲットの種類が食い違う場合、親ディレクトリの扱い、ログの形式は定めていない。
- CODEBASE.md の `cmd/ocicompose/` の説明は、`--bake-binds` を未実装としている。

docker compose v5.8.1 の挙動（`docker compose config` で確かめた）：

- 短い書式は、ソースが `.`、`/`、`~` で始まれば `type: bind` になり、それ以外のソースは名前付きボリューム、ソースのないもの（`/anon`）は匿名ボリュームになる。`~/foo` はホームディレクトリの `foo`、`../up` は compose ファイルのディレクトリの親の `up` の絶対パスになる。
- 長い書式の `type: bind` は、`./` で始まらない相対パス（`source: rel2`）も compose ファイルのディレクトリを起点に解決する。`source` がなければ `field Source must not be empty`、`target` がなければ `is missing a mount target`、`type` のないマップや未知のキーはスキーマのエラーになる。`read_only: "true"` のような文字列も受け付ける。
- `:ro` は `read_only: true` に、`:z` は `bind.selinux: z` になる。`:cached` は黙って捨てる。
- 同じサービスで同じターゲットを 2 回書くと、あとの要素だけが残る（`/data` と `/data/` も同じターゲットとして扱う）。警告は出ない。
- ターゲットに `/` や相対パスを書いても、`docker compose config` はエラーにしない（Docker Engine が起動時にエラーにするかは確かめていない）。

compose-go v2.16.2 の実装（ソースで確かめた）：

- 短い書式は `format.ParseVolume` が分ける。長さ 1 か 2 の値は匿名ボリュームのターゲットにする。`:` で区切るが、`${...}` の中の `:` と、1 文字の英字だけの区間に続く `:`（Windows のドライブ文字）では区切らない。空の区間は `empty section between colons`、ターゲットのあとの 2 つ目の区間は `too many colons` のエラーになる。3 つ目の区間はカンマで分け、`ro`、`rw`、`nocopy`、伝播（`rprivate` など）、SELinux（`z`、`Z`）を読み、それ以外は黙って捨てる。
- bind の判定（`isFilePath`）は、先頭が `.`、`/`、`~` のもの、`\\` で始まるもの、Windows のドライブ文字で始まるものを bind とする。
- ソースの解決は `paths` パッケージの `absVolumeMount` が行う。`paths.ExpandUser` は、先頭の `~` を `os.UserHomeDir()` に置き換えて残りをつなぐ（`~foo/x` は `<ホーム>/foo/x` になる）。ホームディレクトリが分からなければ logrus で警告して `~` のまま残す。そのあと、絶対パスでなければ compose ファイルのディレクトリとつなぐ。
- 同じターゲットの要素は、`override.EnforceUnicity` がターゲットを鍵にしてまとめる。
- `format` パッケージは `types` パッケージを読み込み、`types` は `github.com/distribution/reference`、`github.com/docker/go-units`、`github.com/go-viper/mapstructure/v2` などに依存する。0016 が使う `template` パッケージは、これらに依存しない。

## 設計方針

### build の `--bake-binds` オプション

- `build` に `--bake-binds`（真偽値）を加える。既定では付けない。`buildUsage` に `--bake-binds  copy the host files and directories of bind mounts into the image` を加える。docs/design.md の「ホスト用 CLI」の書式はすでに含んでいるので変えない。
- `--bake-binds` を付けても焼き込む bind が 1 つもなければ、何もしない。焼き込む bind がないことは警告しない。

### volumes の読み方（internal/compose）

`decoder.service` に `volumes` の `case` を加え、次のとおりに読む。
`--bake-binds` の有無で、解析の結果（`Service.Binds`）と警告が変わる。

書き方：

- `volumes` は null かリストである。リスト以外は `must be a sequence` のエラーにする。
- 要素は文字列（短い書式）かマップ（長い書式）である。それ以外は `must be a string or a mapping` のエラーにする。
- 短い書式は、compose-go v2.16.2 の `format.ParseVolume` と同じ規則（「現状」の記述）で、ソース、ターゲット、指定に分ける。分けた結果の種類も同じ規則で決める。空文字列は `volume must not be empty`、空の区間は `invalid volume %q: empty section between colons`、余分な区間は `invalid volume %q: too many colons` のエラーにする。
  - `format.ParseVolume` は使わず、同じ規則を `internal/compose` に実装する。`format` パッケージは `types` パッケージを通じて多くのモジュールに依存し、`format.ParseVolume` のためだけにそれらのモジュールを加えるのは見合わないためである。実装には、compose-go のどの関数に合わせたかをコメントで書く。
- 長い書式は、`type`、`source`、`target`、`read_only`、`consistency`、`bind`、`volume`、`tmpfs`、`image` を読む。
  - `type` は必須の文字列である。なければ `type is required` のエラーにする。
  - `target` は必須の空でない文字列である。なければ `target is required` のエラーにする。
  - `type: bind` で `source` がないか空文字列なら、`source is required for a bind mount` のエラーにする。docker compose もエラーにするためである。
  - `read_only` は `optionalBool` で読む。`"true"` のような文字列は、`healthcheck.disable` などと同じくエラーにする。
  - `type: bind` の `bind` のマップは、`propagation`、`create_host_path`、`selinux`、`recursive` を読んで捨てる。いずれも mount のふるまいの指定で、焼き込みには意味を持たないためである。`create_host_path` が true でも、ソースがなければエラーにする（docs/design.md のとおり）。`consistency` も同じ理由で読んで捨てる。
  - `type: bind` の `volume`、`tmpfs`、`image` のマップは、bind では意味がないので `unsupportedKey` で警告する。
  - そのほかのキーは `unsupportedKey` で警告する。`x-` で始まるキーは警告しない。
- 同じターゲットの要素が複数あれば、docker compose と同じく最後の要素だけを残し、前の要素を捨てる。ターゲットは `/` で始まる場合だけ `path.Clean` してから比べる。
  - 捨てた要素も、書き方の誤りはエラーにする（要素を読む時点で返す）。
  - 捨てた要素については、未対応のキーの警告を含めて警告を出さない。docker compose は警告せずに捨てるので、捨てた要素の書き方を利用者に直させる理由がないためである。捨てた要素の警告を出さないために、警告を要素ごとに集め、要素を捨てるかが決まってから `Project.Warnings` に加える。

分類：

- 短い書式でソースが `.`、`/`、`~`、`\\`、Windows のドライブ文字で始まるものと、長い書式の `type: bind` を bind とする。それ以外は bind ではない。
- `--bake-binds` を付けた場合だけ、bind について次を確かめてエラーにする。付けない場合は確かめない。docker compose が受け付ける compose ファイルを、焼き込まないのにエラーにしないためである。
  - ターゲットが `/` で始まらなければ `bind target must be an absolute path: %q`、`path.Clean` した結果が `/` なら `bind target must not be "/"` のエラーにする。
  - ソースが `\\` か Windows のドライブ文字で始まれば、`Windows paths are not supported as a bind source: %q` のエラーにする。ocicompose のホストは macOS と Linux だけである。

警告（`decoder.warnf`）：

| 対象 | 理由の文 |
|---|---|
| 名前付きボリューム | `named volume %q at %q is not supported by ocicompose and is ignored`（名前、ターゲット） |
| 匿名ボリューム | `anonymous volume at %q is not supported by ocicompose and is ignored` |
| 長い書式の bind 以外 | `volume of type %q at %q is not supported by ocicompose and is ignored` |
| `--bake-binds` なしの bind | `bind mount of %q at %q is ignored; use --bake-binds to copy it into the image at build time`（書いたソース、ターゲット） |
| `--bake-binds` での `:ro` | `":ro" is ignored when baking; the baked files are writable in the container and changes are not written back to the host` |
| `--bake-binds` での `read_only: true` | `"read_only" is ignored when baking; the baked files are writable in the container and changes are not written back to the host` |
| `--bake-binds` での短い書式の未知の指定 | `unknown volume option %q is ignored` |
| `--bake-binds` でターゲットが `/proc`、`/dev`、`/sys` かその下 | `bind target %q is under %q, which ocicompose mounts at startup, so the bind is ignored` |
| `--bake-binds` でターゲットが `/etc/hosts` か `/etc/resolv.conf` | `bind target %q is rewritten by ocicompose at startup, so the bind is ignored` |

- 警告の位置は、短い書式では要素の値、長い書式では要素のマップ、`read_only` の警告では `read_only` のキーである。キーの位置は `services.<名前>.volumes[<添字>]` か、その下のキーである。
- 短い書式の指定のうち、`rw`、`nocopy`、伝播（`shared`、`rshared`、`slave`、`rslave`、`private`、`rprivate`）、SELinux（`z`、`Z`）、整合性（`cached`、`delegated`、`consistent`）は警告しない。焼き込みには意味を持たず、効かないことを知らせる必要がないためである。docker compose が黙って捨てるそれ以外の指定は、書き損じとみなして警告する。
- `/proc` などと `/etc/hosts` などの判定は、compose ファイルに書いたターゲットを `path.Clean` したもので行う。イメージの中でシンボリックリンクを解決した結果では判定しない。
- 警告した bind は `Service.Binds` に入れない。
- トップレベルの `volumes` は、これまでどおり未対応のキーとして警告する。

compose パッケージの API：

- `Parse` に `opts ParseOptions` を加え、`ParseOptions` に `BakeBinds bool` を置く。`Load` に `opts LoadOptions` を加え、`LoadOptions` に `BakeBinds bool` を置く。`Load` はこの値を `Parse` に渡す。0016 との調整は「`--interpolate` との関係」に書く。
- `Service` に `Binds []Bind` を加える。焼き込む bind を、同じターゲットの要素を捨てたあと、compose ファイルに書いた順に並べる。`--bake-binds` なしでは nil である。
- `Bind` は次のフィールドを持つ。
  - `Source`：compose ファイルに書いたソース（`--interpolate` では展開したあとの値）。
  - `HostPath`：`Load` が解決したホストの絶対パス。`Parse` の結果では空である。
  - `Target`：`path.Clean` したターゲット。
  - `Line`、`Column`、`KeyPath`：要素の位置とキーの位置。`Load` のエラーと、build が作る警告に使う。

### ソースのパスの解決（Load）

- `Load` は、`Parse` と `loadEnvFiles` のあとに、各サービスの `Binds` の `HostPath` を決める。順序は、サービス名の昇順、各サービスの中では `Binds` の順である。
- `~` は、compose-go の `paths.ExpandUser` と同じく、ソースが `~` で始まれば `os.UserHomeDir()` に残りをつなぐ。`~foo/x` は `<ホーム>/foo/x` になる。docker compose と同じ結果にするためである。
  - `os.UserHomeDir()` がエラーなら、`cannot expand "~" in bind source %q: %v` のエラーにする。compose-go は警告して `~` のまま残すが、そのまま進めると compose ファイルのディレクトリの下の `~` というディレクトリを探すことになり、利用者の意図と異なるためである。
- 絶対パスでなければ `filepath.Dir(path)` とつなぎ、`filepath.Abs` で絶対パスにする。`env_file` と異なり絶対パスにするのは、ビルドのログに、焼き込んだソースを作業ディレクトリによらずに特定できる形で出すためである。
- 解決したパスを `os.Stat`（シンボリックリンクをたどる）で調べる。
  - 存在しなければ、`bind source %s does not exist` のエラーにする。ソースが、存在しない先を指すシンボリックリンクの場合も同じである。
  - それ以外の理由で調べられなければ、`cannot access bind source %s: <操作>: <原因>` のエラーにする。形は `readEnvFile` の読めない場合のエラーにそろえる。
  - どちらも、`File` を compose ファイルのパス、`Line` と `Column` を要素の位置、`Path` を `KeyPath` とする `*Error` である。
- ソースがシンボリックリンクなら、リンクの先を焼き込む。bind mount もリンクの先を mount するためである。`HostPath` はリンクを解決する前のパスのままにする。
- ソースの種類（ファイル、ディレクトリ、それ以外）は、ここでは判定しない。次の「ソースの走査」で判定する。

### ソースの走査（イメージの取得の前）

- build は、`compose.Load` のあと、`reportWarnings` の前に、`Binds` のソースを走査する。走査は `internal/image` に置く関数（例：`image.ScanBindSource(hostPath string) (*image.BindSource, error)`）が行う。
- 走査はファイルの中身を読まず、項目の名前と種類だけを集める。
  - ソースは `os.Stat` で調べ、シンボリックリンクならリンクの先を対象にする。ディレクトリなら、`filepath.EvalSymlinks` で解決したディレクトリを `filepath.WalkDir` でたどる。`WalkDir` は中のシンボリックリンクをたどらず、名前のバイト列の順に並べるので、ホストによらず同じ順序になる。
  - 項目の種類は、通常のファイル、ディレクトリ、シンボリックリンク、それ以外（ソケット、名前付きパイプ、デバイス、`fs.ModeIrregular`）に分ける。
  - 結果は、ソースがディレクトリかどうか、項目の相対パスと種類の並び、焼き込まない項目の並び、項目の数、通常のファイルの大きさの合計を持つ。
- ソースそのものが通常のファイルでもディレクトリでもなければ、その bind を焼き込まずに警告する。理由は `bind source %s is a %s and the bind is ignored; sockets, named pipes and devices cannot be copied into an image` とする。`/var/run/docker.sock` の bind がこれに当たる。
- ディレクトリの中の、通常のファイル、ディレクトリ、シンボリックリンクのどれでもない項目は、焼き込まずに警告する。理由は `%s in bind source %s is a %s and is not baked; sockets, named pipes and devices cannot be copied into an image` とする。
- 種類の名前は `socket`、`named pipe`、`device`、`irregular file` とする。
- これらの警告は、build が `compose.Warning`（`File` は compose ファイルのパス、位置は要素の位置、`Path` は `KeyPath`）として作る。`Project.Warnings` のあとに、サービス名の昇順、`Binds` の順、走査の順に並べて `reportWarnings` に渡す。
  - `--strict` ではエラーになり、イメージを取得する前に終了コード 2 で終わる。走査をイメージの取得の前に行うのは、`--strict` の判定をイメージの取得の前に行うという docs/design.md の規則を、これらの警告にも当てはめるためである。
- 走査が失敗した場合は、`service %s: read bind source %s: %v` のエラーにして終了コード 1 で終える。走査の `os.Stat` と `filepath.EvalSymlinks` の失敗、`WalkDir` がたどる途中のディレクトリの読み込みと項目の情報の取得の失敗がこれに当たる。
  - 「ソースのパスの解決」の `os.Stat` の失敗（存在しない、調べられない）との境界は、失敗した処理で決まる。`Load` の `os.Stat` はソースのパスそのもの（シンボリックリンクならリンクの先）を調べるだけで、その失敗は `Load` の `*Error` として終了コード 2 になる。`env_file` を読めない場合と同じである。走査は `Load` の `os.Stat` が成功したあとに行うので、走査の失敗は、ソースのパスではなくディレクトリの中身を読めないことによる。たとえば、読み取りの権限のないディレクトリは、`Load` の `os.Stat` は通り、走査で終了コード 1 になる。
  - 走査の失敗を終了コード 1 にするのは、compose ファイルに書いたソースのパスは `Load` で確かめ終えており、失敗の原因が compose ファイルの誤りではなく、ホストのファイルの状態にあるためである。

### 焼き込みのレイヤー（internal/image）

サービスごとに、平坦化したレイヤーと走査の結果から 1 枚のレイヤーを作る関数（例：`image.BakeLayer(flattened v1.Layer, prefix string, binds []image.Bake, workDir string)`）を加える。
build の `servicesOf` は、`Flatten` のあとに、焼き込む bind があるサービスだけ焼き込みのレイヤーを作る関数を呼ぶ。

ターゲットの解決：

- `walkLayer` で平坦化したレイヤーのヘッダーを読み、接頭辞を除いた名前から、種類とシンボリックリンクのリンク先への対応を作る。これに、先に処理した bind が置いた項目を重ねたものを、ファイルシステムとみなす。先に処理した bind のディレクトリの下にあったイメージの項目は、見えないものとして扱う。
- bind は、ターゲットの要素の数の少ない順に、同じなら `Binds` の順に処理する。Docker が mount をターゲットの階層の浅い順に行うのに合わせるためである。
- 各 bind のターゲットは、上のファイルシステムの中で、`rootfs.Resolve` と同じ規則でシンボリックリンクを解決する。最後の要素も解決する。runc が mount の先を、コンテナの rootfs の中でシンボリックリンクを解決して決めるのに合わせるためである。たとえば、イメージの `/var/run` が `/run` へのリンクなら、`/var/run/x` へのターゲットは `/run/x` に焼き込む。
  - `rootfs.Resolve` と違い、存在しない要素はエラーにせず、シンボリックリンクではないものとして続ける。存在しない要素は、作るディレクトリとして扱う。
  - そのために、`internal/rootfs` の解決の処理を、要素の種類とリンク先を返す関数を受け取る形に切り出す（例：`rootfs.ResolveFunc(p string, lookup func(p string) (link string, isLink bool, err error), allowMissing bool) (string, error)`）。`rootfs.Resolve` はこれを使うように書き換え、動作を変えない。同じ規則を 2 か所に書かないためである。
- `Flatten` は祖先のシンボリックリンクをエラーにするが、焼き込みではエラーにせずに解決する。焼き込みは、リンクを含む名前を tar に書かず、解決した名前だけを書くので、接頭辞の外に書き込むことがないためである。

衝突：

次の表の状況は、どれも Docker では起動時に mount が失敗する組み合わせなので、焼き込みでも先に進めない。終了コードは 1 である。

| 状況 | メッセージ |
|---|---|
| ターゲットの祖先がディレクトリでない（シンボリックリンクは解決した先で判定する） | `service %s: cannot bake %s into %s: %s is not a directory` |
| ソースがディレクトリで、ターゲットがディレクトリでない | `service %s: cannot bake directory %s into %s: the target is not a directory` |
| ソースがファイルで、ターゲットがディレクトリ | `service %s: cannot bake file %s into %s: the target is a directory` |
| ターゲットがサービスの rootfs の `/` に解決される | `service %s: cannot bake %s into %s: the target resolves to "/"` |
| たどるリンクが 40 個を超えた | `service %s: cannot bake %s into %s: too many levels of symbolic links` |

- 1 つ目の `%s` はサービス名、2 つ目はホストのパス、3 つ目は compose ファイルに書いたターゲットである。解決したターゲットが書いたものと異なれば、3 つ目の `%s` の直後（`: ` の前）に ` (resolved to %s)` を加える。ただし、表の 4 行目と 5 行目には加えない。4 行目は解決した先が常に `/` であり、理由の文（`the target resolves to "/"`）と重なるためである。5 行目は解決が終わらず、解決した先がないためである。衝突の相手が先に処理した bind の項目なら、メッセージの末尾に `; it comes from bind source %s` を加える。
- 1 行目の 4 つ目の `%s` は、ディレクトリでない祖先の、サービスの rootfs の中のパスである。「ターゲットの解決」は、要素ごとにシンボリックリンクかどうかだけを見て、ファイルの下の要素は存在しない要素として続けるので、祖先がディレクトリでなくてもターゲットは最後まで解決される。判定は解決したターゲットの祖先について行うので、4 つ目の `%s` は解決したターゲットの途中までと一致する。` (resolved to %s)` を加えない場合は、書いたターゲットの途中までと一致する。たとえば、イメージの `/var/run` が `/run` へのリンクで `/run/x` がファイルなら、ターゲット `/var/run/x/y` のエラーは `service probe: cannot bake /home/u/app/y into /var/run/x/y (resolved to /run/x/y): /run/x is not a directory` になる。

重なるターゲット：

- あとに処理した bind は、解決したターゲットとその下を置き換える。先に処理した bind が置いた項目のうち、そのターゲットとその下にあるものは書かない。Docker でも、あとの mount が先の mount の一部を隠すためである。
- 同じパスに解決される bind が複数あれば、あとに処理したものだけが残る。

レイヤーの中身：

- ターゲットの祖先のうち、イメージにも先の bind にもないディレクトリは、パーミッション 0755、所有者 0:0 で作る。runc が mount の先のディレクトリを 0755 で作るのに合わせる。
- イメージにある祖先のディレクトリは、レイヤーに書かない。書くと、イメージのディレクトリのパーミッションと所有者（`/tmp` の 1777 など）を変えてしまうためである。下のレイヤーにそのディレクトリがあるので、祖先の項目を書かなくても展開できる。
- ソースがディレクトリなら、ターゲットのディレクトリの項目の直後に `.wh..wh..opq` を置く。ターゲットがイメージにない場合も置く。何も隠さない opaque whiteout は害がなく、ターゲットに何があったかでレイヤーの形を変えないためである。同じレイヤーの項目は opaque whiteout の影響を受けない。
- ソースがファイルなら、whiteout は置かない。通常のファイルの項目が、下のレイヤーの同じ名前の項目を置き換えるためである。
- 項目の属性は次のとおりにする。
  - 所有者は uid 0、gid 0 にし、`Uname` と `Gname` は空にする。
  - ファイルとディレクトリのパーミッションは、ホストの `Mode().Perm()` に setuid、setgid、sticky のビットを加えたものにする。シンボリックリンクは 0777 にする。シンボリックリンクのパーミッションは macOS と Linux で異なり、意味も持たないので、ホストによらず同じ値にする。
  - 更新時刻は Unix 時刻 0 にし、アクセス時刻と変更時刻は書かない。拡張属性、ACL、macOS のファイルフラグは書かない。
  - シンボリックリンクのリンク先は `os.Readlink` の値のまま書く。リンク先はサービスの rootfs の中で解決される（docs/design.md のとおり）。
  - ホストでハードリンクになっているファイルは、それぞれ独立した通常のファイルとして書く。ホストの inode の共有はコンテナの中で意味を持たず、出力をハードリンクの検出に依存させないためである。
- tar は PAX 形式で書く。項目の名前は `svc/<サービス名>/<解決したパス>`（ディレクトリは末尾に `/`）である。順序は、パスの要素ごとの深さ優先で、ディレクトリの項目、その opaque whiteout、子の項目（名前のバイト列の順）とする。作った祖先のディレクトリも、この順序に含まれる。
- ファイルの中身は、開いたファイルを `Stat` して通常のファイルであることを確かめ、その大きさで書く。走査のあとに種類が変わった、消えた、読んだ大きさが足りない場合は、`service %s: bind source %s changed during the build: %s` のエラーにして終了コード 1 で終える。
- ファイルを開けない場合と、中身の読み込みが失敗した場合（読み取りの権限がないファイルなど）は、`service %s: read bind source file %s: %v` のエラーにして終了コード 1 で終える。2 つ目の `%s` はホストのファイルのパスである。走査はファイルの中身を読まないので、この失敗は焼き込みで初めて分かる。終了コードを 1 にするのは、ソースの走査の失敗と同じく、原因が compose ファイルの誤りではなくホストのファイルの状態にあるためである。
- tar は作業ディレクトリの下のファイル（`bake-*.tar`）に書き、`tarball.LayerFromFile` で開く。失敗したら作りかけのファイルを消す。`Flatten` と同じである。
- 焼き込む項目が残らなければ（すべての bind が警告で除かれた場合）、レイヤーを作らない。

再現性：

- 同じソースの中身（名前、種類、パーミッション、中身、リンク先）と同じサービスのイメージからは、ホストの更新時刻、所有者、inode、ソースのディレクトリの場所によらず、同じダイジェストのレイヤーができる。
- 焼き込みのレイヤーを平坦化したレイヤーと分けるので、ホストのファイルを変えても、平坦化したレイヤーのダイジェストは変わらない（docs/design.md のとおり）。

### 統合イメージへの焼き込みのレイヤーの追加

- `image.AssembledService` に `Bake v1.Layer` を加える。nil なら焼き込みのレイヤーはない。
- `Assemble` は、各サービスのレイヤーの直後に、そのサービスの `Bake` を重ねる。`Assemble` のコメントのレイヤーの順序を書き直す。
- `services.json` とラベルは変えない。

### 焼き込んだ bind のビルドのログ

- 焼き込みのレイヤーを作ったあと、焼き込んだ bind ごとに `Binds` の順に 1 行を出す。
  - ディレクトリ：`service db: baked directory /home/u/app/initdb into /docker-entrypoint-initdb.d (3 entries, 1530 bytes)`
  - ファイル：`service db: baked file /home/u/app/my.cnf into /etc/mysql/my.cnf -> /etc/mysql/my.cnf.fallback (120 bytes)`
- パスは `HostPath`、`into` のあとは compose ファイルに書いたターゲット（`path.Clean` したもの）である。解決したターゲットが異なる場合だけ、` -> <解決したパス>` を加える。
- 項目の数（ソースのディレクトリそのものを除く）と大きさの合計は、走査した結果から、焼き込まない項目を除いて数える。あとの bind に一部を置き換えられた場合も、ソースの値のまま出す。
- 警告で除いた bind は、この行を出さない。
- `servicesOf` がサービスごとに出すので、行はサービス名の昇順に並び、`reportRuntimeEnv` の行より前に出る。

### エラーごとの終了コード

- 2：`Parse` のエラー（書き方の誤り、`--bake-binds` でのターゲットと Windows のパスのエラー）、`Load` のソースのエラー（存在しない、調べられない、`~` を展開できない）、`--strict` で警告がある場合。いずれもイメージを取得する前に起きる。
- 1：ソースの走査の失敗（ソースのパスを `Load` で確かめたあとの、ディレクトリの中身の読み込みの失敗）、イメージや先の bind との衝突、焼き込みの途中でソースが変わった場合、焼き込むファイルを開けないか読めない場合、レイヤーを書けない場合。

### `--interpolate` との関係

- 0016 の展開は、`decoder` が値を読む前にノードの木で行うので、`volumes` の文字列と長い書式の値も展開してから分類する。docker compose と同じ順序である。`${PWD}/initdb:/docker-entrypoint-initdb.d` は、`--interpolate` を付ければ bind として焼き込む。
- `~` は変数ではないので、`--interpolate` の有無によらず展開する。
- `--interpolate` なしでは、値を書いたとおりに分類する。
  - `${PWD}/initdb:/x` は、ソースが `.`、`/`、`~` で始まらないので、名前付きボリュームとして警告する。0016 の「変数の記法を含む」警告も同じ値に出る。
  - 長い書式の bind の `source: ${PWD}/initdb` は、相対パスとして解決して、存在しないソースのエラーになる。このとき、書いたソースが `$` を含めば、メッセージの末尾に `; the source contains "$" but --interpolate is not set` を加える。0017 が先に実装された場合、この案内は 0016 が加える。
- 0016 の「`--interpolate` なしの警告」は、`decoder` が読む値を対象にする。この issue で `volumes` を読むようになるので、`volumes` の値も対象に含める。0016 と 0017 のうち後に実装するほうが、`volumes` の値と「`--interpolate` なしの警告」の組み合わせを確かめる。
- `Parse` と `Load` の引数：
  - 0016 が先に実装された場合、0016 が `Load(path string, opts LoadOptions)` と `Parse(data []byte, filename string, opts ParseOptions)`（`ParseOptions.Vars`）を導入している（0016 の「compose パッケージの API」）。0017 は `LoadOptions` と `ParseOptions` に `BakeBinds` を加える。
  - 0017 が先に実装された場合、0017 は `Load(path string, opts LoadOptions)` と `Parse(data []byte, filename string, opts ParseOptions)` を導入し、0016 はそれぞれにフィールドを加える。
  - どちらでも、オプションを構造体で渡し、位置引数を増やさない。

### 更新するコメントと文書

- docs/design.md の「bind の焼き込み」に、次を書き足す。
  - 長い書式の `./` で始まらない相対パスも bind であること。Windows のパスはエラーにすること。
  - 同じターゲットの要素は最後のものだけを残すこと。
  - `~` の展開の規則（`~foo` を含む）と、ソースがシンボリックリンクならリンクの先を焼き込むこと。
  - ターゲットをイメージの中でシンボリックリンクを解決して決めること、重なるターゲットの扱い、種類の食い違いをエラーにすること。
  - 作る祖先のディレクトリと、イメージにある祖先のディレクトリを書かないこと。シンボリックリンクのパーミッションを 0777 にすること、ハードリンクを独立したファイルにすること。
  - `/proc`、`/dev`、`/sys` の下と、`/etc/hosts`、`/etc/resolv.conf` へのターゲットを警告して無視すること。
  - 特殊なファイルの警告が `--strict` でエラーになること。
  - ビルドのログの形式。
- docs/design.md の「対応しない項目」に、短い書式の指定のうち焼き込みに意味を持たないもの（`rw`、伝播、SELinux、整合性、`nocopy`）は警告しないことを書く。
- CODEBASE.md の `cmd/ocicompose/` の説明で、`--bake-binds` を未実装の一覧から除く。`internal/compose/` の説明に bind のソースのパスの解決を、`internal/image/` の説明に bind のソースの走査と焼き込みのレイヤーを、`e2e/` の説明に `bake-binds/` を加える。
- `internal/compose` のパッケージのコメントに、`Load` が bind のソースのパスを解決することを書き足す。

## スコープ外

- 焼き込んだ bind の一覧のラベル。ホストのパス（ユーザー名を含みうる）がイメージの設定に残るためである。焼き込んだものは、ビルドのログで確かめる。
- ソースの一部を除く指定（`.dockerignore` のようなもの）。bind mount にもない機能である。
- 焼き込んだファイルの所有者をホストのものにする指定。ホストの uid はコンテナの中で意味を持たない（docs/design.md のとおり）。
- `volumes_from` と、サービスの `tmpfs`。これまでどおり未対応のキーとして警告する。
- Windows のホスト。

## テスト方針

単体テスト（`make check`）：

- `internal/compose` の `Parse`：
  - 短い書式の分け方と分類。`./d:/d`、`/abs:/a:ro,z`、`~/x:/x`、`../up:/up`、`name:/v`、`/anon`、2 文字の値、`${A:-/x}:/y`（`${...}` の中の `:`）、`a:/b`（Windows のドライブ文字の規則で匿名ボリュームになる）、空文字列、`./x::/y`、`./x:/y:ro:z`。
  - 長い書式の `type: bind`、`type: volume`、`type: tmpfs`、`type` なし、`target` なし、`source` なし、`read_only` の文字列、未知のキー、`bind` のキー、`volume` のマップ。
  - 同じターゲット（`/data` と `/data/`）で最後の要素だけが残り、前の要素の警告が出ないこと。
  - `--bake-binds` での相対パスのターゲット、`/` のターゲット、Windows のパスのエラー。`--bake-binds` なしではこれらをエラーにしないこと。
  - `Service.Binds` の中身と、`--bake-binds` なしで nil であること。
- `TestParseWarnings`：
  - 「サービスの未対応のキー」から `volumes` を除き、コメントの「volumes には添えない」を消す。期待する警告から `services.a.volumes` の行を除く。
  - 「volumes の警告」のケースを加え、名前付きボリューム、匿名ボリューム、`type: tmpfs`、`--bake-binds` なしの bind の警告と、その位置を確かめる。
  - 「volumes の警告（--bake-binds）」のケースを加え、`:ro`、`read_only: true`、未知の指定、警告しない指定（`rw`、`z`、`cached`）、`/proc/x`、`/etc/hosts` の警告を確かめる。
  - 「トップレベルの未対応のキー」は、トップレベルの `volumes` の警告のまま変えない。
- `internal/compose` の `Load`（`t.TempDir()` に実際のファイルを作る）：相対パス、`./` で始まらない長い書式の相対パス、`../`、絶対パス、`~` と `~foo`（`t.Setenv("HOME", ...)`）、`HOME` が空の場合のエラー、存在しないソースのエラーとその位置、存在しない先を指すシンボリックリンクのエラー、シンボリックリンクのソースの `HostPath`、`$` を含むソースのエラーの案内（0016 の実装後）。
- `internal/image` の走査：通常のファイル、ディレクトリ、シンボリックリンク、ソケット（`net.Listen("unix", ...)`）、名前付きパイプ（`syscall.Mkfifo`）の分類と順序、ソースそのものがソケットの場合、ソースがディレクトリへのシンボリックリンクの場合。ソケットのパスは macOS の上限（104 バイト）を超えないように、`os.MkdirTemp("/tmp", ...)` の下に作り、`t.Cleanup` で消す。デバイスファイルは root でなければ作れないので、テストしない。
- `internal/rootfs`：切り出した解決の関数で、存在しない要素を許す場合と許さない場合。既存の `rootfs.Resolve` のテストが変わらずに通ること。

結合テスト（Docker なし、`make check`）：

- `internal/image` の焼き込みのレイヤー（平坦化したレイヤーは、`makeLayer` と `makeImage` で作ったイメージを `Flatten` して作る）：
  - ディレクトリのソースで、ターゲットの項目の直後に opaque whiteout があり、子の項目が名前の順に並ぶこと。ファイルのソースで whiteout がないこと。
  - 所有者が 0:0 で `Uname` と `Gname` が空、パーミッションがホストのもの（setuid を含む）、シンボリックリンクが 0777 でリンク先がそのまま、更新時刻が Unix 時刻 0 であること。ハードリンクが独立したファイルになること。
  - イメージにない祖先のディレクトリを 0755 で作り、イメージにある祖先（1777 の `tmp` など）を書かないこと。
  - イメージの `var/run -> /run` を通るターゲットと、最後の要素がシンボリックリンクのターゲットを、解決したパスに書くこと。
  - 衝突のエラー（ファイルとディレクトリの食い違い、祖先がファイル、`/` に解決される、リンクの循環）とメッセージ。`/` に解決される場合とリンクの循環で、` (resolved to %s)` が付かないこと。
  - 読み取りの権限がないファイル（`os.Chmod(path, 0)`）を含むソースで、`read bind source file` のエラーになること。root では権限によらず読めるので、`os.Geteuid() == 0` のときはこのケースを飛ばし、飛ばしたことをログに書く。
  - 重なるターゲット（外側と内側、同じパスに解決される 2 つ、先の bind が置いたシンボリックリンクを通るターゲット）。
  - 同じ中身のソースを別のディレクトリに置き、`os.Chtimes` で更新時刻を変えても、レイヤーのダイジェストが一致すること。
  - 失敗したときに作業ディレクトリに tar を残さないこと。
- `cmd/ocicompose` の build（`docker-archive:` の入力と `OCICOMPOSE_INIT_BINARY` の偽のバイナリ）：
  - `--bake-binds` でビルドした統合イメージで、サービスのレイヤーの直後に焼き込みのレイヤーがあり、焼き込むもののないサービスにはないこと。
  - ビルドのログの `baked` の行と、警告の行。
  - ソースの中身を変えたビルドで、平坦化したレイヤーのダイジェストが変わらず、焼き込みのレイヤーのダイジェストだけが変わること。`TestBuildReproducible` に `--bake-binds` のケースを加える。
  - `--strict` で、ソケットを含むソースの警告が終了コード 2 になり、イメージを取得しないこと。
  - 存在しないソースが終了コード 2、イメージとの衝突が終了コード 1 になること。
  - `--bake-binds` なしでは、bind の警告が出て、焼き込みのレイヤーがないこと。
  - `TestBuildHelp` の使い方に `--bake-binds` があること。

E2E テスト（`make e2e`）：

- compose ファイルと入力を `e2e/testdata/bake-binds/` に置き、テストを `e2e/bake_binds_test.go` に置く。`examples/mysql-redis` には加えない。サンプルを、`--bake-binds` なしで動く最小の例に保つためである。
- `e2e/testdata/bake-binds/` の中身：
  - `compose.yml`：`x-ocicompose.base` は `docker-daemon:ocicompose-e2e/runner-debian:latest` である。サービス `db`（`mysql:8.4`、`examples/mysql-redis` と同じ環境変数とヘルスチェック、`./initdb:/docker-entrypoint-initdb.d:ro`）と、サービス `probe`（`docker-daemon:ocicompose-e2e/runner-debian:latest`、`command: ["sleep", "infinity"]`、`./apt:/etc/apt` と `./files/marker.txt:/opt/ocicompose/marker.txt`）を持つ。新しいイメージを取得しないように、すでに E2E で使うイメージだけを使う。
  - `initdb/01-schema.sql`：表を作り、1 行を入れる。`initdb/02-insert.sh`：`mysql` で 2 行目を入れる。
  - `apt/baked.txt`、`files/marker.txt`。
- テストは、`e2e/testdata/bake-binds/` を `t.TempDir()` に複製し、ディレクトリを 0755、ファイルを 0644（`02-insert.sh` は 0755）に設定してからビルドする。リポジトリを取得したときの umask によって、mysql のユーザーが初期化スクリプトを読めなくなるのを避けるためである。`apt/link -> baked.txt` のシンボリックリンクも、複製のあとにテストが作る。
- 確かめること：
  - `--bake-binds` でビルドが成功し、ログに `baked directory` と `baked file` の行と、`:ro` の警告が出ること。
  - テストコマンドで、runner の mysql クライアントから、初期化スクリプトが入れた 2 行を読めること。
  - `ocicompose exec probe ls -A /etc/apt` の出力が `baked.txt` と `link` だけであること。runner-debian のもとの `/etc/apt` の中身が、opaque whiteout で隠れることの確認である。
  - `ocicompose exec probe stat -c '%a %u %g' /opt/ocicompose /opt/ocicompose/marker.txt` が `755 0 0` と `644 0 0` であること。
  - `ocicompose exec probe readlink /etc/apt/link` が `baked.txt` であること。

## 完了条件

- 上記の設計方針のとおりに実装され、単体テストと結合テストが `make check` で、E2E テストが `make e2e` で通る。
- `TestParseWarnings` の例が、テスト方針のとおりに差し替えられている。
- docs/design.md の「bind の焼き込み」と「対応しない項目」、CODEBASE.md、`internal/compose` のパッケージのコメント、`image.Assemble` のコメントが、設計方針のとおりに更新されている。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に次を記載している。
  - `ADD`：`build` に `--bake-binds` を加えた。ホストのファイルやディレクトリを bind する `volumes`（短い書式でソースが `.`、`/`、`~` で始まるものと、長い書式の `type: bind`）を、サービスごとに 1 枚のレイヤーにしてサービスの rootfs に焼き込む。ターゲットはイメージの中でシンボリックリンクを解決して決め、ディレクトリには opaque whiteout を置く。所有者は root、更新時刻は固定値にする。存在しないソースはエラーにし、ソケットなどは警告して焼き込まない。焼き込んだソースとターゲットをビルドのログに出す。
  - `UPDATE`：サービスの `volumes` の警告を、名前付きボリュームなどの bind 以外のもの、`--bake-binds` なしの bind、焼き込みで無視する `:ro` と `read_only` に分けた。

## 解決方法

設計方針のとおりに実装した（`c1fe568`、`fde16ae`）。
そのあと、macOS で失敗した `internal/image` のテストの期待値（`f59da95`）と、レビューで見つけた閉じていない `${` の扱い（`f9c7f59`）を直した。
これらは PR のブランチのコミットであり、squash merge したので `main` の履歴にはない。
変更は次のとおりである。

- `internal/rootfs`：シンボリックリンクの解決の規則を `ResolveFunc(p, lookup, allowMissing)` に切り出し、`Resolve` はこれを使うように書き換えた。リンクの循環は `ErrTooManyLinks` で返し、`Resolve` のエラーの文言は変えていない。
- `internal/compose`：`internal/compose/volumes.go` に `volumes` の読み方を置いた。短い書式は `splitVolume` と `isFilePath` が compose-go v2.16.2 の `format.ParseVolume` と同じ規則で分ける。`ParseOptions` と `LoadOptions` に `BakeBinds` を、`Service` に `Binds []Bind` を加えた。`Load` は `loadEnvFiles` のあとに `resolveBindSources` でソースのパスを解決する。
- `internal/image`：`internal/image/bake.go` に `ScanBindSource` と `BakeLayer` を置いた。`AssembledService` に `Bake` を加え、`Assemble` はサービスのレイヤーの直後に重ねる。
- build：`--bake-binds` を加え、`compose.Load` のあとに `scanBinds` でソースを走査し、その警告を `Project.Warnings` のあとに並べて `reportWarnings` に渡す。`servicesOf` は、`Flatten` のあとに `BakeLayer` を呼び、`reportBaked` で `baked directory` と `baked file` の行を出す。`cmd/ocicompose/main.go` の使い方の `build` の書式にも `--bake-binds` を加えた。
- E2E：`e2e/bake_binds_test.go` と `e2e/testdata/bake-binds/` を加えた。`buildImage` に、追加のオプションを渡してビルドのログを返す `buildImageWithLog` を加えた。
- 文書：docs/design.md の「bind の焼き込み」と「対応しない項目」、CODEBASE.md、CHANGELOG.md、`internal/compose` のパッケージのコメントと `Load` のコメント、`image.Assemble` のコメントを更新した。

### 設計方針で決めていなかった細部

次のとおりに決めた。

- 短い書式の閉じていない `${`（`${DATA:/x`、`./d:/x${A`）は、`invalid volume %q: unclosed "${"` のエラーにした。`--bake-binds` の有無によらない。`format.ParseVolume` は最後の区間を黙って捨てるので、同じ規則では、書いた値の一部を失い、`./d:/x${A` のソースをターゲットと取り違えるためである。最初の実装はこの場合を扱っておらず、`${DATA:/x` で panic した。PR のレビューで見つけて直した。
- `volumes` は要素を 2 回読む。1 回目で全要素の書き方を確かめ、同じターゲットの要素のうち残すものを決める。1 回目の警告と、`checkSyntax` が変数の記法を確かめたノードの記録は、読む前の状態に戻す。2 回目に残す要素だけを読み直して警告する。アンカーで共有したノードの変数の記法の警告が、捨てる要素に吸われないようにするためである（`TestParseBinds` の「捨てた要素と共有したノードの変数の記法の警告」）。
- 焼き込みに固有の検査（相対パスのターゲット、`/` のターゲット、Windows のパス）は、残す要素だけに行う。捨てる要素は焼き込まないので、`--bake-binds` なしと同じ理由でエラーにしない。
- `/proc` などと `/etc/hosts` などで無視する bind には、`:ro`、`read_only`、未知の指定の警告を重ねない。bind ごと無視することをすでに警告しているためである。
- 長い書式の `type: bind` 以外の要素では、`bind`、`volume`、`tmpfs`、`image` を読まず、警告もしない。要素ごと無視して警告するためである。それ以外の未知のキーは、`type` によらず警告する。
- 長い書式の `target` の空文字列も `target is required` にした。長い書式のターゲットと Windows のソースのエラーの位置は、`target` と `source` の値にした。
- ソースのパスを `filepath.Abs` で絶対パスにできない場合（作業ディレクトリを読めない場合）は、`cannot resolve bind source %s: %v` のエラーにした。
- ビルドのログの数は、1 のときだけ `1 entry`、`1 byte` と単数形にした。
- ディレクトリのソースの中の焼き込まない項目の警告では、最初の `%s` をソースのディレクトリからの相対パスにした（`s.sock in bind source /tmp/x is a socket and is not baked; ...`）。
- 先の bind が置いたシンボリックリンクのリンク先は、ターゲットを解決するときにホストから読み、その値をレイヤーに書く。解決に使ったリンク先と書いたリンク先が食い違わないようにするためである。
- 衝突の相手が、先の bind が作った祖先のディレクトリでも、`; it comes from bind source %s` を添える。
- 焼き込みの途中でソースが変わった場合の理由は、`<パス> no longer exists`、`<パス> is no longer a regular file`（ディレクトリとシンボリックリンクも同じ形）、`<パス> is shorter than expected (<読んだ> of <期待> bytes)` にした。ファイルは、開く前にも種類を確かめる。名前付きパイプに変わったファイルを開いて止まるのを避けるためである。
- opaque whiteout は、所有者 0:0、パーミッション 0644、更新時刻 Unix 時刻 0 の空の通常のファイルとして書く。

### 検証

- `make check`：成功した（`go vet`、golangci-lint v2.14.0 で 0 件、`go test -race ./...`）。`GOOS=darwin golangci-lint run ./...` も 0 件だった。
- 読み取りの権限がないファイルのテスト（`TestBakeLayerUnreadableFile`）は、root では飛ばす。`internal/image` のテストのバイナリを nobody で実行し、このテストを含めてすべて成功することを確かめた。デバイスファイルは、テスト方針のとおり確かめていない。
- `make e2e`：この環境では `examples/runner-debian` の `apt-get` が deb.debian.org に届かず、runner イメージを作れなかった。そこで、手元だけで `examples/runner-debian/Dockerfile` を `mariadb:11.8` を土台にしたもの（`mysql` を `mariadb` へのシンボリックリンクにし、uid 1000 の `runner` を作る）に置き換えて実行した（置き換えはコミットしていない）。`TestBakeBinds` はすべて成功した。ほかのテストは、置き換えた runner イメージに `redis-cli` がない `TestMySQLRedis` の「起動と結合テスト」を除いて成功した。この時点では、runner-debian で `make e2e` を実行した確認はできていなかった。
- `make e2e`（runner-debian）：deb.debian.org に接続できる別のクラウドのコンテナで、`f9c7f59` を新しく clone し、Dockerfile を変えずに実行した。すべて成功した（2026-12-29、221 秒）。runner イメージは、同じ Docker で直前にビルドした、同じ Dockerfile のレイヤーのキャッシュを再利用した。環境は、Ubuntu 24.04.5 LTS、x86_64、Docker Engine 29.10.2（`dockerd` を手で起動、overlayfs）である。

runner-debian での `make e2e` を除き、実行した環境は次のとおりである。

- ホスト：Linux（クラウドのコンテナ）、x86_64
- Docker：Docker Engine 29.10.2（`dockerd` を手で起動、containerd のイメージストア）
- Go：go1.27.5 linux/amd64

PR とマージコミット：

- PR：https://github.com/Yasushi/ocicompose/pull/24
- マージコミット：`fd035f7`（`0017 ホストを bind する volumes を --bake-binds でサービスの rootfs に焼き込む (#24)`）

レビューで見つけた、`.wh.` から始まる名前の項目を焼き込めない問題は、0030 で扱う。
