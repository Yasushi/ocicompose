# 接頭辞なしのイメージ参照をローカルの Docker から先に探す --pull を加える

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-12-29
- Model: Opus 5.5
- Branch: feature/add-pull-policy
- Polished: 2026-12-27
- Refreshed: 2026-12-29

## 前提となる issue

- `0004`（完了 2026-11-18）: イメージの取得処理（`internal/image` の `Fetcher`）を変えるため。
- `0005`（完了 2026-11-18）: build にオプションを加えるため。
- `0009`（完了 2026-11-22）: E2E テストの仕組みと `examples/mysql-redis` に、`--pull` の確認を加えるため。0009 で、`examples/mysql-redis` を `--pull always` でもビルドすると決めた。
- `0011`（完了 2026-11-22）: 未対応のキーの警告に添える案内（`serviceHints`）に、`pull_policy` の案内を加えるため。

## 関連 issue

- `0016`（完了 2026-12-28）: 変数展開。`image` と `x-ocicompose.base` の値は `compose.Load` が展開してから build に渡すので、`--pull` は展開したあとの参照に効く。どちらを先に実装しても、互いの設計は変わらない。
- `0020`（open）: runner イメージの要件の検査。0020 は「アーキテクチャが `--platform` と一致する」を検査の対象に挙げているが、どの参照から取得したイメージも `Fetcher.checkPlatform`（0004）が `os` と `architecture` を検査済みである。この issue のプラットフォームの不一致の検査（「ローカルにあるかの判定」）も、`checkPlatform` の検査に加わる。
- `0022`（open）: 利用者向けの文書。`--pull` の値と、ローカルのイメージに対象のプラットフォームがない場合の直し方を書く。

## 目的

docs/design.md の「イメージの取得」に従い、`build` に `--pull missing|always|never` を加える。
既定の `missing` では、接頭辞なしの参照をローカルの Docker から先に探す。
ローカルでビルドしたイメージを、compose.yml を書き換えずに（`docker-daemon:` を付けずに）使えるようにする。

## 優先度根拠

docker compose と同じ解決順にするための変更である。`docker-daemon:` を明示すれば代わりになるので、ほかの機能の前提にはならない。

## 現状

イメージの取得（`internal/image/fetch.go`）：

- `Fetcher` は `Platform`（`v1.Platform`）、`WorkDir`、`BaseDir` を持つ。`Fetch(ctx, ref) (v1.Image, error)` が参照の接頭辞で経路を分ける。エラーは `fetch image "<ref>": ...` の形で返す。
  - `docker-daemon:`（`DaemonPrefix`）：`fetchDaemon` が `docker save --platform <OS>/<Architecture> -o <WorkDir の下の docker-save-*.tar> -- <ref>` を実行し、`tarball.ImageFromPath` でタグを指定せずに読む。`docker` が PATH にない場合は、`exec.ErrNotFound` を包んだ `docker command not found in PATH: ...` を返す。`docker save` の失敗は、その標準エラー出力を含む `docker save failed: ...` を返す。どちらの場合も作りかけの tar を消す。
  - `docker-archive:`（`ArchivePrefix`）：`fetchArchive` が `BaseDir` を起点にパスを解決して読む。
  - 接頭辞なし：`fetchRemote` が `name.ParseReference` で解析し、`remote.Image` に `remote.WithPlatform(f.Platform)`、`authn.DefaultKeychain`、`hubTransport`（`index.docker.io` を `registry-1.docker.io` に書き換える）を渡して取得する。プラットフォームを確かめてから、`WorkDir` の下の `registry-*.tar` に書き出して読む。ローカルの Docker は探さない。
- どの経路で取得したイメージも、`checkPlatform` が設定ファイルの `os` と `architecture` を `f.Platform` と比べる。`variant` は比べない。不一致のメッセージは ``image platform is <os>/<arch>, but the target platform is <os>/<arch>; pull the image for the target platform with `docker pull --platform <os>/<arch>` `` である。
- パッケージのコメントは、このパッケージが標準出力と標準エラー出力に書かず、失敗をすべてエラーとして返すと定めている。
- `internal/image/fetch_test.go` は、`docker-archive:` の経路、プラットフォームの検査、`PATH` を空のディレクトリにした `docker-daemon:` のエラー、解析できない参照のエラーを確かめている。レジストリと `docker save` の経路は E2E テストで確かめる（0004 の判断）。

build（`cmd/ocicompose/build.go`）：

- `parseBuildArgs` は `-f`、`-t`、`--load`、`-o`、`--platform`、`--interpolate`、`--env-file`、`--bake-binds`、`--strict` を受け付ける。`buildUsage` に `--pull` はない。
- `build` は `image.Fetcher` を作り、`x-ocicompose.base` があれば `fetching runner image <ref>` を、各サービスについて `fetching image <ref> for service <name>` をログに書いてから `Fetch` を呼ぶ。取得元はログに出さない。
- `build` は runner イメージに 1 回、サービスごとに 1 回 `Fetch` を呼び、参照ごとにまとめない。`Fetcher` も取得したイメージを保持しない。同じ参照を複数のサービスが使う場合や、runner イメージとサービスが同じ参照を使う場合は、その回数だけ取得する（接頭辞なしの参照なら、その回数だけレジストリから取得して `WorkDir` の下に書き出す）。
- CODEBASE.md の `cmd/ocicompose/` の説明は、`--pull` を未実装としている。

compose の解析（`internal/compose/compose.go`）：

- `pull_policy` は未対応のキーとして警告される。`serviceHints` には `ports`、`networks`、`build` の案内があり、`pull_policy` の案内はない。

E2E テスト（`e2e/`）と例：

- すべての compose ファイル（`examples/mysql-redis/compose.yml` と `e2e/testdata/*/compose.yml`）の `x-ocicompose.base` は `docker-daemon:ocicompose-e2e/runner-debian:latest` である。サービスのイメージのうち `mysql:8.4`、`redis:7`、`busybox` は接頭辞なしであり（`bake-binds/` の `probe` だけは runner イメージを `docker-daemon:` で指す）、現状ではレジストリから取得する。
- `setup` は `docker info` を確かめ、runner イメージを `docker build` で作る。公式のイメージを `docker pull` しない。
- `buildImage` は `-f`、`-t`、`--load` だけを渡し、ビルドのログを返さない。追加のオプションを渡してビルドの結果（ログ）も受け取るには、0017 が加えた `buildImageWithLog` を使う。どちらもビルドの失敗でテストを止める。`command` は環境変数を変えて実行できない。
- `examples/mysql-redis/README.md` と `examples/runner-debian/README.md` は、手元の Docker にあるイメージを使うには `docker-daemon:` を付けると案内している。

文書：

- docs/design.md の「イメージの取得」は、`--pull` の 3 つの値の動作、`docker image inspect` で有無を調べて `docker save` で読むこと、`missing` でローカルのイメージのアーキテクチャが一致しなければレジストリに切り替えずにエラーにすることを定めている。docker CLI が見つからない場合とデーモンに接続できない場合の扱い、`--pull` が接頭辞つきの参照に効くか、ビルドのログは定めていない。
- docs/design.md の「動作環境」は、ocicompose が使う docker CLI の機能（`image inspect`、`save`、`load`）は古い版から変わっていないとしている。実際には、`docker save --platform` は API 1.48（Docker Engine 28.0）以降を、`docker image inspect --platform` は API 1.49（Docker Engine 28.1）以降を要する。docker/cli v29.10.1 の `cli/command/image/save.go` と `inspect.go` のフラグの注記で確かめた。API の版と Engine の版の対応は、github.com/docker/docker の v28.0.0 と v28.1.0 の `api/common.go` の `DefaultVersion` で確かめた。

docker CLI とデーモンの挙動（docker/cli v29.10.1、github.com/moby/moby/client v0.6.3、github.com/moby/moby/v2 v2.0.0-beta.31 のソースで確かめた）：

- `docker image inspect` は、イメージがない場合もデーモンに接続できない場合も終了コード 1 で終わる。区別は標準エラー出力でしかできない。
  - イメージがない場合：デーモンの `No such image: <参照>` に、クライアントが `Error response from daemon: ` を付ける。classic の image store（`daemon/images/image.go` の `ErrImageDoesNotExist`）と containerd image store（`daemon/containerd/image.go` の `resolveImage`）のどちらも同じ文言である。
  - デーモンに接続できない場合：`failed to connect to the docker API at ...` か `Cannot connect to the Docker daemon at ...` である。この環境（デーモンなし）で実行して確かめた。存在しない docker context では `Failed to initialize: unable to resolve docker endpoint: ...` である。
- `docker image inspect` の `--platform` を省くと、CLI は `DOCKER_DEFAULT_PLATFORM` を使わずにプラットフォームを指定しない。
  - containerd image store では、ローカルにある（設定ファイルを読める）プラットフォームのうち、ホストのプラットフォームを優先して 1 つを選んで返す（`matchAnyWithPreference`）。ホストのプラットフォームがなければ別のプラットフォームを返す。
  - classic の image store では、1 つの参照は 1 つのプラットフォームのイメージだけを指す。
- `docker image inspect --platform <p>` は、指定したプラットフォームがローカルになければエラーになる。containerd image store では `image with reference <参照> was found but does not provide the specified platform (<p>)`、classic の image store では `image with reference <参照> was found but its platform (<q>) does not match the specified platform (<p>)` である。
- 参照の正規化は、docker（`github.com/distribution/reference` v0.6.0）と go-containerregistry で同じ結果になる。`mysql:8.4`、`library/mysql:8.4`、`docker.io/library/mysql:8.4`、`index.docker.io/library/mysql:8.4` は同じイメージを指す。タグを省くと `latest` になる。
- `DOCKER_HOST` は docker context と `DOCKER_CONTEXT` より優先する（docker/cli の `resolveContextName`）。

## 設計方針

### `--pull` の値と `buildUsage`

- `build` に `--pull <policy>` を加える。値は `missing`（既定）、`always`、`never` である。大文字と小文字を区別する。
- それ以外の値は引数の誤りとして終了コード 2 で終わる。メッセージは `invalid --pull value "<値>": must be one of missing, always, never` とする。
- `buildUsage` を次のとおりにする。docs/design.md の「ホスト用 CLI」の書式の順にそろえる。
  - 書式の行：`ocicompose build [-f compose.yml] -t <tag> (--load | -o <file.tar>) [--platform linux/<arch>] [--pull missing|always|never] [--interpolate] [--env-file <path>]... [--bake-binds] [--strict]`
  - オプションの説明：`--pull <policy>       where to get images without a prefix: missing (the local Docker, then the registry), always (the registry), never (the local Docker only) (default "missing")`

### `--pull` が効く参照

- `--pull` は、`image` と `x-ocicompose.base` の接頭辞なしの参照だけに効く。runner イメージも、サービスのイメージと同じ規則で探す。docs/design.md の「イメージの取得」の表が、両者に同じ 3 種類の参照を書けると定めているためである。
- `docker-daemon:` と `docker-archive:` の参照には、`--pull` のどの値も効かない。`--pull always` でも `docker-daemon:` はローカルの Docker から読む。参照ごとに接頭辞で明示した取得元のほうが、ビルド全体に効くオプションより具体的な指定だからである。この組み合わせを警告しない。
- `--pull always` では、接頭辞なしの参照のために docker CLI を起動しない。`-o` だけを使い、`docker-daemon:` を書かなければ、これまでどおり Docker なしでビルドできる。

### `internal/image` の API

型名と関数名は実装時に変えてよいが、渡す情報は次のとおりにする。

```go
// PullPolicy は接頭辞なしの参照の取得元の決め方である。ゼロ値は既定の PullMissing である。
type PullPolicy int

const (
	PullMissing PullPolicy = iota // ローカルの Docker にあればそれを、なければレジストリから取得する
	PullAlways                    // 常にレジストリから取得する
	PullNever                     // ローカルの Docker だけから取得する
)

// ParsePullPolicy は --pull の値を解析する。String はその逆である。
func ParsePullPolicy(s string) (PullPolicy, error)
func (p PullPolicy) String() string

// Source は Fetch がイメージを読んだ取得元である。String はログに使う句を返す。
type Source int

const (
	SourceRegistry Source = iota // "the registry"
	SourceDocker                 // "the local Docker"
	SourceArchive                // "a docker save archive"
)

type Fetcher struct {
	Platform v1.Platform
	WorkDir  string
	BaseDir  string
	Pull     PullPolicy // 接頭辞なしの参照の取得元の決め方
}

// Fetched は Fetch の結果である。
type Fetched struct {
	Image  v1.Image
	Source Source
	// DockerNotFound は、PullMissing の接頭辞なしの参照で docker CLI が見つからず、
	// ローカルの Docker を探さずにレジストリから取得したときに true になる。
	DockerNotFound bool
}

func (f *Fetcher) Fetch(ctx context.Context, ref string) (*Fetched, error)
```

- `PullMissing` をゼロ値にするのは、`Fetcher` のゼロ値の動作を docs/design.md の既定に合わせるためである。
- `internal/image` は引き続き標準出力と標準エラー出力に書かない。取得元と docker CLI がなかったことは戻り値で返し、ログは build が書く。

### 接頭辞なしの参照の解決手順

`Fetch` は、接頭辞なしの参照を次の順で解決する。

1. `name.ParseReference` で解析する。解析できなければ、`--pull` の値によらず `parse reference: ...` のエラーにする。docker CLI を起動する前に、すべての値で同じエラーにするためである。
2. `PullAlways` なら、`fetchRemote` でレジストリから取得する（現状と同じ）。
3. `PullMissing` と `PullNever` では、ローカルの Docker を探す（次節）。
   - ローカルにあり、対象のプラットフォームのイメージもあれば、`fetchDaemon` と同じ手順（`docker save --platform` で `WorkDir` の下の `docker-save-*.tar` に書き出して読む）で読む。`Source` は `SourceDocker` である。
   - ローカルにないとき、`PullMissing` なら `fetchRemote` で取得する。`Source` は `SourceRegistry` である。`PullNever` ならエラーにする。
   - ローカルにあるが対象のプラットフォームのイメージがないときは、どちらの値でもエラーにする。
4. 読んだイメージは、これまでどおり `checkPlatform` で確かめる。

- docker CLI には、参照を書いたとおりの文字列で渡す。正規化した `index.docker.io/library/...` の形にしない。docker と go-containerregistry の正規化は同じ結果になるので（「現状」）、書いたとおりに渡せば、レジストリから取得する場合と同じイメージを指す。ログとエラーメッセージに出す参照も、書いたとおりの文字列である。
- ダイジェストの参照（`mysql@sha256:...`）も同じ手順で探す。ローカルの Docker にそのダイジェストのイメージがなければ、レジストリから取得する。
- `docker save` が失敗した場合は、レジストリに切り替えずにエラーにする（`fetchDaemon` と同じ `docker save failed: ...`）。`docker save` が失敗するのは、調べたあとにイメージが消された場合や、containerd image store で中身の一部が欠けている場合である。
- 同じ参照を複数のサービスや runner イメージが使う場合も、`Fetch` を呼ぶたびに調べて読む（「スコープ外」）。

### ローカルにあるかの判定

docker CLI を次の順で実行する。どちらも `exec.CommandContext` で起動し、参照を `--` の後に置く。`fetchDaemon` と同じく、接続先の解決は docker CLI に任せる。

1. `docker image inspect --format '{{.Os}}/{{.Architecture}}' -- <ref>`（プラットフォームを指定しない）
   - 終了コード 0：ローカルにある。標準出力の 1 行（前後の空白を除く）を、ローカルのイメージのプラットフォームとする。
   - 0 以外で、標準エラー出力が `No such image:` を含む：ローカルにない。
   - `exec.ErrNotFound`：docker CLI が見つからない（「docker CLI が見つからない場合とデーモンに接続できない場合」の節）。
   - それ以外の失敗：ローカルの Docker を調べられない（「docker CLI が見つからない場合とデーモンに接続できない場合」の節）。
2. 1 のプラットフォームの `os` と `architecture` が対象のプラットフォームと一致すれば、3 を実行せずに `docker save` に進む。`variant` は比べない（`checkPlatform` と同じ）。
3. 一致しなければ、`docker image inspect --platform <対象の OS>/<対象の Architecture> --format '{{.Os}}/{{.Architecture}}' -- <ref>` を実行する。
   - 終了コード 0：対象のプラットフォームのイメージもある。`docker save` に進む。
   - 失敗：プラットフォームの不一致としてエラーにする（次節）。失敗の理由は区別せず、標準エラー出力をメッセージに含める。

- 1 でプラットフォームを指定しないのは、イメージがない場合と、イメージはあるが対象のプラットフォームがない場合を区別するためである。`--platform` を付けると、どちらも not found の扱いになり、標準エラー出力の文言でしか区別できない。
- 2 で一致すれば 3 を省くのは、多くのビルド（ホストのプラットフォームを対象にする場合）で、API 1.49 を要する `docker image inspect --platform` を使わずに済ませるためである。
- 3 が必要なのは、containerd image store に複数のプラットフォームのイメージがあり、1 がホストのプラットフォームを返した場合である（例：amd64 のホストで `--platform linux/arm64` を指定し、ローカルに amd64 と arm64 の両方がある）。classic の image store では 1 つの参照は 1 つのプラットフォームしか指さないので、2 で一致しなければ 3 も失敗する。
- 3 の失敗の理由を区別しないのは、イメージがあることは 1 で分かっているからである。残る理由は、対象のプラットフォームがないことと、デーモンの API が 1.49 より古いことである。どちらでも、メッセージに docker の標準エラー出力を添えれば利用者が原因を読み取れる。
- `No such image:` の文言はデーモンが返すものであり、classic と containerd の両方の image store で同じである（「現状」）。この文言は定数に置き、その根拠をコメントに書く。文言が変わった場合は、E2E テストのローカルにない参照のケースが失敗する。
- 1 の標準出力の `os` か `architecture` が空の場合（containerd image store で、どのプラットフォームの設定ファイルもない場合）も、一致しないとして 3 に進む。メッセージでは、ローカルのイメージのプラットフォームを `unknown` と書く。

### ローカルの Docker にない場合と対象のプラットフォームがない場合のエラーメッセージ

いずれも `Fetch` が `fetch image "<ref>": ` を付けて返す。build は終了コード 1 で終わる。引数や compose ファイルの誤りではないためである。
この issue では、ローカルの Docker にイメージはあるが、対象のプラットフォーム（`os` と `architecture`）のイメージがないことを「プラットフォームの不一致」と呼ぶ。docs/design.md の「アーキテクチャが一致しない」にあたる。

- プラットフォームの不一致（`PullMissing`）：
  ``the local Docker has the image for <ローカルの os/arch> but not for the target platform <対象>; pull it for the target platform with `docker pull --platform <対象> <ref>`, or use --pull always to pull it from the registry (docker image inspect --platform <対象>: <標準エラー出力>)``
- プラットフォームの不一致（`PullNever`）：上から `, or use --pull always to pull it from the registry` を除いたもの。`--pull never` を指定した利用者に、レジストリからの取得を勧めないためである。
- 3 の標準エラー出力が空の場合は、末尾の括弧を付けない。
- ローカルにない（`PullNever`）：`not found in the local Docker, and --pull never does not pull from the registry; build or pull the image into the local Docker, or use --pull missing`
- ローカルになく、レジストリからの取得に失敗した（`PullMissing`）：`not found in the local Docker; pull from registry: <理由>`。ローカルのイメージを使うつもりで参照を書き損じた利用者が、ローカルを探したことを知れるようにするためである。
- docker CLI が見つからず、レジストリからの取得に失敗した（`PullMissing`、`Fetched.DockerNotFound` が true）：`docker command not found in PATH, so the local Docker was not searched; pull from registry: <理由>`。Docker は動いているが docker CLI が PATH にない環境で、ローカルにしかないイメージを指定した利用者が、ローカルを探していないことを原因として知れるようにするためである。ビルドのログの `docker command not found in PATH` の行と合わせて、エラーの文だけでも原因が分かるようにする。
- `docker pull --platform` の案内に参照を含めるのは、そのまま実行できるコマンドにするためである。classic の image store では、このコマンドでタグがほかのプラットフォームのイメージに付け替わる。タグの付け替えは利用者が選ぶ操作なので、案内はそのまま示す。

### docker CLI が見つからない場合とデーモンに接続できない場合

- docker CLI が見つからない（`exec.ErrNotFound`）場合：
  - `PullMissing`：ローカルの Docker を探さずにレジストリから取得する。`Fetched.DockerNotFound` を true にする。`-o` だけを使う Docker なしのビルドを、既定の `--pull` のまま続けられるようにするためである（接頭辞なしの参照をレジストリから取得するのは現状と同じである）。
    - Docker は動いているが docker CLI が PATH にない環境（CI のジョブで PATH が異なる場合など）では、この扱いでローカルとは別のイメージが混ざりうる。ocicompose はローカルの Docker を docker CLI でしか調べないので、利用者がローカルに用意したイメージがあっても使えない。ローカルにしかないタグは、レジストリからの取得に失敗してエラーで止まる。同じタグがレジストリにもあれば、ローカルのものとは別のイメージでビルドが成功する。
    - この場合に利用者が気づけるように、docker CLI が見つからなかったことと各イメージの取得元をビルドのログに書く（「ビルドのログに書く取得元」）。ローカルの Docker のイメージだけを使いたい場合は、`--pull never` か `docker-daemon:` を使えば、docker CLI が見つからないことがエラーになる。
  - `PullNever`：`docker command not found in PATH: <理由>; --pull never needs the local Docker` のエラーにする。`exec.ErrNotFound` を包む。
- docker CLI はあるが、1 がそれ以外の理由で失敗した場合（デーモンに接続できない、docker context がない、など）は、`PullMissing` でもエラーにし、レジストリに切り替えない。
  - メッセージ（`PullMissing`）：`look up the image in the local Docker: docker image inspect failed: <理由>: <標準エラー出力>; start Docker or check the docker context, or use --pull always to pull images from the registry`
  - メッセージ（`PullNever`）：上から `, or use --pull always to pull images from the registry` を除いたもの。
  - docker CLI がある環境では、利用者がローカルの Docker でイメージを用意している可能性がある。デーモンが止まっているだけでレジストリに切り替えると、docs/design.md が避けるとしている「利用者がローカルで用意したイメージとは別のイメージが混ざる」ことが起きるためである。
- Podman などの非保証のランタイムでは、ローカルにない場合の文言が `No such image:` と異なりうる。その場合は `look up the image in the local Docker` のエラーで止まり、`--pull always` か `docker-daemon:` で回避できる。

### ビルドのログに書く取得元

- `fetching runner image <ref>` と `fetching image <ref> for service <name>` の行は残す。レジストリからの取得は時間がかかるので、取得を始めたことを先に示すためである。
- 各参照の取得が終わったら、取得元を 1 行で書く。接頭辞つきの参照も含め、すべての参照で書く。
  - runner イメージ：`fetched runner image <ref> from <取得元>`
  - サービス：`fetched image <ref> for service <name> from <取得元>`
  - `<取得元>` は `Source.String()` の `the local Docker`、`the registry`、`a docker save archive` である。
  - 例：`fetched image mysql:8.4 for service db from the local Docker`
- `Fetched.DockerNotFound` が true の取得が初めてあったときに、その取得元の行の前に `docker command not found in PATH; pulling images without a prefix from the registry` を 1 回だけ書く。
- これらの行は compose ファイルの警告ではないので、`build: warning:` を付けず、`--strict` でエラーにしない。

### compose の `pull_policy`

- サービスの `pull_policy` は引き続き未対応のキーとして警告し、無視する。ocicompose の取得元の決め方はビルド全体で 1 つであり、サービスごとの指定は持たないためである。
- `serviceHints` に `pull_policy` の案内を加える。文言は `ocicompose chooses where to get images with "ocicompose build --pull missing|always|never" for all services` とする。

### 書き直すコメントと文書

- `internal/image` のパッケージのコメントと `Fetch` のコメントを、接頭辞なしの参照の解決手順に合わせて書き直す。`build` の中の取得のコメントも書き直す。
- `e2e/e2e_test.go` の `runnerImage` のコメント（compose ファイルが `docker-daemon:` でこのタグを指すとしている）を、`e2e/testdata/pull/local/compose.yml` が接頭辞なしで指すことに合わせて直す。
- docs/design.md の「イメージの取得」に次を書き足す。
  - `--pull` は接頭辞なしの参照だけに効き、`docker-daemon:` と `docker-archive:` には効かないこと。runner イメージにも効くこと。
  - ローカルにあるかの判定の手順（プラットフォームを指定しない `docker image inspect`、必要な場合だけ `--platform` を付けた `docker image inspect`）。
  - docker CLI が見つからない場合（`missing` はレジストリ、`never` はエラー）と、デーモンに接続できない場合（どちらもエラー）の扱いと、その理由。
  - ビルドのログに取得元を出すこと。
- docs/design.md の「動作環境」の docker CLI の機能の段落を、`docker save --platform` に Docker Engine 28.0（API 1.48）以降が、`docker image inspect --platform` に 28.1（API 1.49）以降が要ることに直す。`docker image inspect --platform` は、ローカルのイメージの既定のプラットフォームが対象と異なる場合にだけ使うことも書く。
- docs/design.md の「テストと CI」の E2E テストの行に、`--pull` の確認を加える。
- CODEBASE.md の `cmd/ocicompose/` の説明で、`--pull` を未実装の一覧から除く。`e2e/` の説明に `e2e/testdata/pull/` を加える。「E2E テストの実行」には、setup が公式のイメージを `docker pull` して残すこと、ほかのアーキテクチャのイメージを `docker build --platform` で作ること、containerd image store でだけ実行するサブテストがあることを書く。同じ節の前提の「対象のアーキテクチャは、ホストのアーキテクチャだけである。」は、プラットフォームの不一致のサブテストがほかのアーキテクチャのイメージを作って `--platform` で対象にすることと合わないので、「統合イメージを起動して確かめるのはホストのアーキテクチャだけである。ほかのアーキテクチャのイメージは、`--pull` のプラットフォームの不一致の確認のために作るだけで、起動しない」の趣旨に改める。同じ節の前提の Docker Hub の項にある「イメージを取得済みの 2 回目以降の所要時間は、Apple Silicon の macOS と Docker Desktop で 110 秒ほどである」も、測り直して改める。`--pull always` のビルドと `e2e/testdata/pull/registry` のビルドは 2 回目以降もレジストリから取得するので、「イメージを取得済みの 2 回目以降」という条件の書き方もそれに合わせる。
- `examples/mysql-redis/README.md` の「自分の runner イメージへの差し替え」と `examples/runner-debian/README.md` を、手元の Docker にあるイメージは接頭辞なしでも既定の `--pull missing` で使えることに直す。`docker-daemon:` は、レジストリを探さずにローカルの Docker だけから読ませたい場合の書き方として残す。`examples/mysql-redis/compose.yml` の `docker-daemon:` は、0009 の判断どおり変えない。

## スコープ外

- サービスごとの `pull_policy`。「compose の `pull_policy`」のとおり、警告して無視し、`--pull` を案内する。
- `build`、`daily`、`every_<期間>` などの docker compose の `pull_policy` の値と、取得したイメージをローカルの Docker に保存する動作。ocicompose はレジストリから取得したイメージをローカルの Docker に入れない。
- 同じ参照のイメージを 1 回だけ取得するまとめ処理。現状の build も、同じ参照を `Fetch` を呼んだ回数だけ取得している（「現状」）。まとめるかどうかは取得元の決め方と独立しており、`--pull` の値によらず同じ問題である。
- ローカルのイメージの ID の前方一致（`image: 1a2b3c` のような参照）の扱い。docker CLI に参照をそのまま渡すので、デーモンの解決に従う。

## テスト方針

単体テストと結合テストは `make check` で、E2E テストは `make e2e` で確かめる。
モックやスタブは使わない。
docker CLI とデーモンを使う経路は、単体テストでは `PATH` を空のディレクトリにした場合だけを確かめ、残りは E2E テストで確かめる。
レジストリから取得する経路は、0004 と同じく単体テストでは成功させない。

単体テスト（`internal/image`）：

- `ParsePullPolicy`：3 つの値の解析と `String` との往復、空文字列と `Always` のような未知の値のエラー。
- `PATH` を空のディレクトリにした `Fetch`（並列に実行しない）：
  - `PullMissing` の接頭辞なしの参照（接続先が閉じたポートの `127.0.0.1:1/ocicompose/test:latest`）が、docker が見つからないエラーではなく `pull from registry` のエラーになること。このホストのループバックのポート 1 への接続を試み、待ち受けるプロセスがなければ接続を拒否されてすぐに失敗する。外部のレジストリに接続せずに、レジストリに切り替えたことを確かめるためである（Go の HTTP クライアントはループバックのアドレスにプロキシを使わない）。メッセージが `docker command not found in PATH, so the local Docker was not searched; pull from registry` を含み、`not found in the local Docker` を含まないこと（ローカルを探していないため）。
  - `PullNever` の接頭辞なしの参照が、`exec.ErrNotFound` を包んだ `--pull never needs the local Docker` のエラーになること。
  - `PullAlways` の接頭辞なしの参照が、`pull from registry` のエラーになること。
  - `PullAlways` の `docker-daemon:` の参照が、docker が見つからないエラーになること（`--pull` が `docker-daemon:` に効かないこと）。
  - 3 つの値で、`docker-archive:` の参照を読めて、`Source` が `SourceArchive` であること。
  - 3 つの値で、解析できない参照が `parse reference` のエラーになること。
  - どのエラーでも、`WorkDir` に一時ファイルが残っていないこと。

単体テスト（`internal/compose`）：

- `pull_policy` の警告に、`--pull` の案内が添えられること。`TestParseWarnings` の期待する警告を加える。

結合テスト（`cmd/ocicompose`）：

- `parseBuildArgs`：`--pull` の既定が `missing` であること、`--pull always` と `--pull=never` の解析、未知の値のエラーと終了コード 2。
- `TestBuildFull` などの `docker-archive:` のビルドで、ログに `fetched runner image docker-archive:... from a docker save archive` と `fetched image docker-archive:... for service ... from a docker save archive` が出ること。
- `PATH` を空のディレクトリにし、`--pull never` で `docker-archive:` だけのビルドが成功すること。

E2E テスト：

- `setup` で、`mysql:8.4`、`redis:7`、`busybox` を `docker pull` する。既定の `missing` でのビルドが、ホストの環境によらずローカルの Docker から読む経路を通るようにするためである。runner イメージと同じく、次の実行で再利用するために、テストの終了時に消さない。
- 追加の引数を渡してビルドのログを確かめるケースでは、`buildImageWithLog`（0017）を使う。環境変数を加えて実行できる `command` の変種を加える。
- `TestMySQLRedis`（0009）：
  - 既定のビルドのログに、`fetched image mysql:8.4 for service db from the local Docker` と、`redis:7` の同じ形の行があること。
  - `--pull always` でもビルドし、ログに `fetched image mysql:8.4 for service db from the registry`、`redis:7` の同じ形の行、`fetched runner image docker-daemon:ocicompose-e2e/runner-debian:latest from the local Docker` があること。`--pull always` でも `docker-daemon:` がローカルから読まれることを確かめるためである。その統合イメージで `it.sh` が `IT OK` を出して終了コード 0 で終わること。Docker Hub の接続先を書き換える処理（`hubTransport`）を通る経路の確認である。
- `TestPull`（新しいファイル `e2e/pull_test.go`）：
  - `e2e/testdata/pull/local/compose.yml`：`x-ocicompose.base` とサービス `app` の `image` の両方に、接頭辞なしの `ocicompose-e2e/runner-debian:latest`（ローカルの Docker にだけあるタグ）を書く。`app` の `command` は `["sleep", "3600"]` である。
    - `--pull missing` で `--load` でき、ログに runner とサービスの `from the local Docker` の行があり、`true` をテストコマンドにした起動が終了コード 0 で終わること。
    - `--pull never` で `-o` に書き出せること。
    - 環境変数 `DOCKER_HOST=unix:///nonexistent/docker.sock` を加えて `--pull missing` でビルドすると、終了コード 1 で、`look up the image in the local Docker` と `--pull always` を含むエラーになること。`--pull never` では `--pull always` を含まないこと。
  - `e2e/testdata/pull/registry/compose.yml`：`x-ocicompose` を書かず、サービス `box`（`busybox`、`command: ["sleep", "3600"]`）だけを書く。
    - `DOCKER_HOST=unix:///nonexistent/docker.sock` を加えて `--pull always` で `-o` に書き出せること。`always` が docker CLI を起動しないことの確認である。
    - 環境変数 `PATH` を空のディレクトリにして（ホスト用 CLI は絶対パスで起動する）`--pull missing` で `-o` に書き出せること。ログに `docker command not found in PATH; pulling images without a prefix from the registry` が 1 回だけあり、`fetched image busybox for service box from the registry` があること。
  - ローカルにない参照：テストの中で、サービスの `image` を `ocicompose-e2e/absent:<nameSuffix>` にした compose ファイルを `t.TempDir()` に書く。
    - `--pull never` で、終了コード 1 で `not found in the local Docker, and --pull never` を含むエラーになること。`No such image:` の判定の確認である。
    - `--pull missing` で、終了コード 1 で `not found in the local Docker; pull from registry` を含むエラーになること。Docker Hub にこのリポジトリがないので、レジストリからの取得も失敗する。
  - プラットフォームの不一致：`e2e/testdata/pull/arch/Dockerfile`（`FROM scratch`、`COPY Dockerfile /Dockerfile`、`CMD ["/Dockerfile"]`）を `docker build --platform linux/<ホストでないほうの arch> -t ocicompose-e2e/pull-arch:<nameSuffix>` で作り、テストの終了時に消す。`RUN` を持たないので、エミュレーションなしで作れる。そのタグをサービスの `image` に書いた compose ファイル（`x-ocicompose` なし）を `t.TempDir()` に書く。
    - 既定の `--platform` と `--pull missing` で、終了コード 1 で、`not for the target platform linux/<ホストの arch>`、`docker pull --platform linux/<ホストの arch> ocicompose-e2e/pull-arch:<nameSuffix>`、`--pull always` を含むエラーになること。
    - `--pull never` で、`--pull always` を含まないこと。
    - `--platform linux/<ホストでないほうの arch>` で `-o` に書き出せて、ログに `from the local Docker` の行があること。ホストと異なるプラットフォームを、「ローカルにあるかの判定」の 1 の inspect だけで解決する経路の確認である。
  - 複数のプラットフォーム：`docker info --format '{{json .DriverStatus}}'` が `io.containerd.snapshotter` を含む場合（containerd image store）だけ実行し、それ以外では理由を書いて `t.Skip` する。classic の image store は複数のプラットフォームのイメージを 1 つの参照に持てず、この経路が存在しないためである。
    - `e2e/testdata/pull/arch` を `docker build --platform linux/amd64,linux/arm64 -t ocicompose-e2e/pull-multi:<nameSuffix>` で作り、テストの終了時に消す。
    - そのタグをサービスの `image` に書いた compose ファイルを、`--platform linux/<ホストでないほうの arch>` で `-o` に書き出せて、ログに `from the local Docker` の行があること。「ローカルにあるかの判定」の 1 の inspect がホストのプラットフォームを返し、3 の inspect で対象のプラットフォームを確かめる経路の確認である。

## 完了条件

- 設計方針のとおりに `--pull` が実装されている。
- 上記の単体テストと結合テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版、image store が classic か containerd か、複数のプラットフォームのサブテストを実行したか）を `## 解決方法` に書いている。
- docs/design.md の「イメージの取得」「動作環境」「テストと CI」、CODEBASE.md、`examples/mysql-redis/README.md`、`examples/runner-debian/README.md` が、設計方針のとおりに更新されている。
- 「書き直すコメントと文書」に挙げたコメントが、実装と一致している。
- CHANGELOG.md の `## develop` の `ADD` に、次の趣旨のエントリがある：`build` に `--pull missing|always|never` を加えた。既定の `missing` では、接頭辞なしの参照（`image` と `x-ocicompose.base`）をローカルの Docker から先に探し、なければレジストリから取得する。`always` は常にレジストリから、`never` はローカルの Docker だけから取得する。ローカルのイメージに対象のプラットフォームがない場合と、Docker のデーモンに接続できない場合は、レジストリに切り替えずにエラーにする。docker CLI が見つからない場合は、`missing` ではレジストリから取得し、取得に失敗したときはローカルを探していないことをエラーに含める。`docker-daemon:` と `docker-archive:` の参照には効かない。ビルドのログに各イメージの取得元を出す。サービスの `pull_policy` の警告に `--pull` の案内を添える。

## 解決方法

`build` に `--pull missing|always|never` を加え、既定の `missing` で、接頭辞なしの参照をローカルの Docker から先に探すようにした。
`make check` と `make e2e` は、どちらもクラウドのコンテナで成功した。

変更は次のとおりである。

- `internal/image/pull.go`（新規）：`PullPolicy`、`ParsePullPolicy`、`Source`、`Fetched` を定義した。`fetchUnprefixed` が接頭辞なしの参照を `Fetcher.Pull` に従って取得し、`findLocal` がローカルの Docker にあるかを調べる。
- `internal/image/fetch.go`：`Fetcher` に `Pull` を加え、`Fetch` の戻り値を `*Fetched` にした。`docker save` で読む処理を `dockerSave` に分け、`docker-daemon:` の参照と、ローカルで見つかった接頭辞なしの参照の両方で使う。
- `cmd/ocicompose/build.go`：`--pull` の解析と、取得元のログを加えた。
- `internal/compose/compose.go`：`serviceHints` に `pull_policy` の案内を加えた。
- テスト：`internal/image/pull_test.go`、`e2e/pull_test.go`（`TestPull`）、`e2e/testdata/pull/` を加えた。`TestMySQLRedis` に既定の取得元と `--pull always` の確認を加え、E2E テストの `setup` で公式のイメージを `docker pull` するようにした。
- 文書：docs/design.md の「イメージの取得」「動作環境」「テストと CI」、CODEBASE.md、`examples/mysql-redis/README.md`、`examples/runner-debian/README.md`、CHANGELOG.md の `## develop` の `ADD` を更新した。

設計方針に書いていない動作を 1 つ加えた。
シグナルによる中断で `docker image inspect` が止まった場合は、Docker の起動やプラットフォームの不一致を案内せず、中断したことだけをエラーにする。
この動作を確かめるテストはない。

### 検証

- `make check`：成功した（golangci-lint は 0 件）。
- `make e2e`：成功した（229 秒）。`TestPull` の、複数のプラットフォームを持つイメージのサブテストも実行した。
- コードレビューの指摘で、`TestPull` の「missing で docker CLI がない」を直した。このサブテストは PATH を空のディレクトリにするので、Docker Desktop のように `~/.docker/config.json` に `credsStore` がある環境では、credential helper が見つからずに失敗する。`DOCKER_CONFIG` も空のディレクトリにして、設定を読ませないようにした。`credsStore` を書いた設定ファイルを使い、修正前の条件で失敗し、修正後の条件で成功することを、クラウドのコンテナで確かめた。修正後は `make check` に当たる検査と `TestPull` を実行し、成功した。ほかの E2E テストは変更の影響を受けないので、再実行していない。
- 未確認：macOS での実行と、classic の image store での実行。
- CODEBASE.md の `make e2e` の所要時間は、macOS では測り直せないので、下の環境で測った値に書き換えた。

実行した環境は次のとおりである。

- ホスト：Ubuntu 24.04.5 LTS（クラウドのコンテナ、Linux 6.18）、x86_64
- Docker：Docker Engine 29.10.2（client と server、API 1.57、linux/amd64）、containerd image store
- Go：go1.27.5 linux/amd64

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/31
- マージコミット: `5c9732e` (`0018 接頭辞なしのイメージ参照をローカルの Docker から先に探す --pull を加える (#31)`)
