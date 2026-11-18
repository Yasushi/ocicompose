# イメージを取得してサービスの rootfs のレイヤーに平坦化する

- Priority: High
- Created: 2026-11-16
- Completed: 2026-11-18
- Model: Opus 5.5
- Branch: feature/add-image-fetch
- Polished: 2026-11-17

## 目的

`image` と `x-ocicompose.base` に書いた参照からイメージを取得する処理と、サービスのイメージを `/svc/<サービス名>/` の下に移した 1 枚のレイヤーに平坦化する処理を、`internal/image` に実装する。
docs/design.md の「イメージの取得」と「統合イメージの構造」のうち、試作の挙動を引き継ぐ部分が対象である。

## 優先度根拠

build（0005）の中核の処理である。

## 現状

- `internal/image` は存在しない。
- `go.mod` に go-containerregistry への依存はない。最新版は v0.22.1 で、その `go.mod` の `go` ディレクティブは `1.25.0` である。このリポジトリの `go 1.27.0` で使える。
- `internal/embedded.SupportedArchs` は `amd64` と `arm64` である。統合イメージの対象のプラットフォームは、この 2 つのどちらかの `linux/<arch>` になる。
- go-containerregistry v0.22.1 の `mutate.Extract` には、次の 2 つの挙動がある（`pkg/v1/mutate/mutate.go` の `extract` と `extractLayer`）。
  - 上のレイヤーから順に項目を書き出す。上のレイヤーのハードリンクが下のレイヤーのファイルを指すと、リンク先より前にハードリンクの項目が出る。tar を先頭から展開すると、リンク先がまだないのでハードリンクを作れない。
  - 相対パスのシンボリックリンクとハードリンクのうち、リンクの位置から解決すると `..` で rootfs の外に出るもの（`unsafeRelativeLink`）を、エラーにせず黙って捨てる。

## 設計方針

### 依存ライブラリ

- `github.com/google/go-containerregistry` の v0.22.1 以降を加える。
- 平坦化には `mutate.Extract` を使わず、`internal/image` で実装する。「現状」に書いた 2 つの挙動のためである。
  - 1 つ目の挙動では、上のレイヤーで作ったハードリンクを含むイメージを、統合イメージで展開できなくなる。
  - 2 つ目の挙動では、サービスのイメージにあるシンボリックリンクが統合イメージから消える。サービスは自分の rootfs に chroot して動くので、rootfs の外に出る相対パスのリンクも rootfs の最上位で止まり、rootfs の中に解決される。捨てる必要はない。

### 参照の解決

`Fetch` は参照の文字列を受け取り、`v1.Image` を返す。参照の種類は試作と同じ次の 3 つとする。

| 書き方 | 取得の方法 |
|---|---|
| `docker-daemon:<ref>` | `docker save -o <作業ディレクトリの下の一時ファイル> <ref>` で書き出し、`tarball.ImageFromPath` でタグを指定せずに唯一のイメージとして読む |
| `docker-archive:<path>` | `tarball.ImageFromPath` でタグを指定せずに読む。相対パスは compose ファイルのあるディレクトリを起点に解決する |
| 接頭辞なし | `name.ParseReference` で解析し、`remote.Image` でレジストリから取得する |

- `docker-daemon:` は、`docker save` で書き出したイメージをタグを指定せずに読む。試作は `name.NewTag` でタグを作って選んでいたので、ダイジェストの参照（`mysql@sha256:...`）を受け付けなかった。
- `docker-archive:` の相対パスの起点を compose ファイルのあるディレクトリにするのは、docs/design.md の `-f` の説明（`env_file` などの相対パスは、このファイルのあるディレクトリを起点に解決する）に揃えるためである。試作はカレントディレクトリを起点にしていた。
- `docker-archive:` の tar に複数のイメージが入っている場合はエラーにする（`tarball.ImageFromPath` がタグなしで返すエラーを包む）。
- 接頭辞なしの参照をローカルの Docker から先に探す `--pull missing` は 0018 で扱う。この issue では常にレジストリから取得する。
- `docker` コマンドは `exec.CommandContext` で起動し、PATH から探す。接続先は `DOCKER_HOST` と docker context の設定に従う（docker CLI に任せる）。`docker` が見つからない場合と、`docker save` が 0 以外で終了した場合はエラーにし、`docker save` の標準エラー出力をエラーメッセージに含める。`internal/image` は自分では標準エラー出力に書かない。

### レジストリ

- 認証には `authn.DefaultKeychain` を使う（`~/.docker/config.json` と credential helper）。
- Docker Hub への接続先を `index.docker.io` から `registry-1.docker.io` に書き換える `http.RoundTripper` を、`remote.DefaultTransport` に重ねて使う。docker CLI と同じ接続先を使えば、docker 向けに書いた送信先の許可リストがそのまま通るからである（docs/design.md の「イメージの取得」）。
- `remote.WithPlatform` に対象のプラットフォームを渡し、マルチプラットフォームのイメージから該当するものを選ばせる。
- `remote.WithContext` に呼び出し側の `context.Context` を渡す。

### プラットフォームの確認

- 3 種類のどの参照で取得したイメージも、設定ファイルの `os` と `architecture` を対象のプラットフォームと比べ、一致しなければエラーにする。試作は `docker-archive:` のイメージを確かめていなかった。
- `architecture` が空のイメージもエラーにする。OCI の image-spec は `architecture` と `os` を必須にしており、試作のように空を一致とみなすと、別のアーキテクチャのイメージを通しうるためである。
- `variant` は比べない。対象は `linux/amd64` と `linux/arm64` だけであり、arm64 の `variant`（`v8`）は省略されることが多いためである。
- エラーメッセージには、参照、イメージのプラットフォーム、対象のプラットフォームを含め、`docker pull --platform` で取り直すよう案内する。

### 平坦化

`Flatten` は `v1.Image` と接頭辞（例：`svc/db`）を受け取り、平坦化したレイヤー（`v1.Layer`）を返す。

- この節の「上のレイヤー」は新しいレイヤー、「下のレイヤー」は古いレイヤーを指す。manifest の `layers` は土台のレイヤーから順に並び、後ろの要素ほど上に重なる（`img.Layers()` もこの順で返す）。
- 全レイヤーを重ねた最終的なファイルシステムを、上のレイヤーの項目を優先して求める。whiteout は次のとおりに適用する。
  - `.wh.<名前>` は、それより下のレイヤーの `<名前>` とその下のすべての項目を消す。
  - `.wh..wh..opq` は、それより下のレイヤーにある、そのディレクトリの下のすべての項目を消す。同じレイヤーの項目は消さない。
  - whiteout の項目そのものは出力に含めない。
- 項目の名前は、先頭の `/` と `./` を除いて `path.Clean` で正規化する。正規化した結果が `..` で始まる項目はエラーにする（壊れたレイヤーであり、試作のように黙って rootfs の中に収めると、別のファイルを上書きしうるため）。イメージの最上位のディレクトリそのもの（`.`）は出力しない。
- 出力の各項目の名前に接頭辞を付ける。ハードリンクのリンク先にも接頭辞を付ける。ハードリンクのリンク先はレイヤーの最上位からのパスだからである。シンボリックリンクのリンク先は変えない。chroot したサービスの中で解決されるからである。
- 出力の先頭に、接頭辞の各階層のディレクトリ（`svc/`、`svc/db/`）を、パーミッション 0755、所有者 0:0、更新時刻 Unix 時刻 0 で置く。
- ハードリンクの項目は、ハードリンク以外のすべての項目のあとに出す。リンク先が最終的なファイルシステムにないか、通常のファイルでないハードリンクはエラーにする。
- 項目の属性（パーミッション、所有者、更新時刻、PAX のレコード）は入力のまま残す。PAX のレコードには、ファイルケーパビリティ（`SCHILY.xattr.security.capability`）などの拡張属性が入るためである。出力の tar は PAX 形式で書く。
- 出力する項目の順序は、入力のレイヤーの中の順序だけで決まるようにする。マップの走査順に依存させない。同じ ocicompose のバイナリと同じ入力のイメージから、同じダイジェストのレイヤーを作るためである（Docker のレイヤーキャッシュが効く）。

### 一時ファイルと作業ディレクトリ

- `docker save` の書き出し先と平坦化したレイヤーの tar は、呼び出し側が渡す作業ディレクトリの下に作る。`os.TempDir` には作らない。
- 平坦化したレイヤーは、作業ディレクトリの下の tar を `tarball.LayerFromFile` で開いて返す。`docker-daemon:` のイメージも、作業ディレクトリの下の tar から読む。どちらも読み出すたびにファイルを開くので、作業ディレクトリは統合イメージを書き出し終えるまで消してはならない。この制約を `internal/image` の公開 API の doc コメントに書く。
- 作業ディレクトリを作って、ビルドの終了時に消すのは呼び出し側（0005）である。

### API

型名と関数名は実装時に変えてよいが、渡す情報は次のとおりにする。

```go
// Fetcher はイメージの参照を解決して取得する。
type Fetcher struct {
	Platform v1.Platform // 対象のプラットフォーム。OS は linux
	WorkDir  string      // 一時ファイルを置く作業ディレクトリ
	BaseDir  string      // docker-archive: の相対パスの起点（compose ファイルのあるディレクトリ）
}

func (f *Fetcher) Fetch(ctx context.Context, ref string) (v1.Image, error)

// Flatten は img を平坦化し、各項目を prefix の下に移した 1 枚のレイヤーを返す。
func Flatten(img v1.Image, prefix, workDir string) (v1.Layer, error)
```

- `Flatten` は、`prefix` が空、絶対パス、または `path.Clean` で変わる値ならエラーにする。サービス名の検査は 0003 で行う。
- エラーは呼び出し元に返す。`must` と `log.Fatal` は使わない。エラーメッセージは英語で、参照の文字列を含める。

## テスト方針

- 単体テストで確かめる。モックやスタブは使わない。
- 入力のイメージは、テストの中で `archive/tar` で作ったレイヤーを go-containerregistry の `empty.Image` と `mutate.AppendLayers` で重ねて組み立てる。`docker-archive:` の経路は、組み立てたイメージを `tarball.WriteToFile` で `t.TempDir()` の下に書き出して読む。バイナリの tar を `testdata/` に置かない。
- 平坦化で確かめること:
  - `.wh.<名前>` がファイルとディレクトリ（その下の項目を含む）を消すこと。
  - `.wh..wh..opq` が下のレイヤーの項目だけを消し、同じレイヤーの項目を残すこと。
  - whiteout の項目が出力にないこと。
  - 接頭辞の各階層のディレクトリが先頭にあり、すべての項目の名前とハードリンクのリンク先に接頭辞が付くこと。
  - シンボリックリンクのリンク先が変わらないこと。rootfs の外に出る相対パスのリンクも残ること。
  - 上のレイヤーのハードリンクが下のレイヤーのファイルを指す場合に、ハードリンクの項目がリンク先より後ろに出ること。
  - リンク先がないハードリンクと、`..` で始まる名前の項目がエラーになること。
  - PAX のレコード（拡張属性）、パーミッション、所有者、更新時刻が入力のまま残ること。
  - 同じ入力から 2 回平坦化して、レイヤーのダイジェストと DiffID が一致すること。
- 取得で確かめること:
  - `docker-archive:` の絶対パスと、`BaseDir` を起点にした相対パスで読めること。
  - `docker-archive:` の tar に複数のイメージがある場合のエラー。
  - `os` の不一致、`architecture` の不一致、`architecture` が空のイメージのエラー。`variant` だけが違うイメージを受け付けること。
  - `PATH` を空のディレクトリにして `docker-daemon:` を取得したときに、`docker` が見つからないことを示すエラーになること。
  - 解析できない参照のエラー。
- 一時ファイルの置き場所：`TMPDIR` を空のディレクトリにして平坦化し、そのディレクトリが空のままで、一時ファイルが作業ディレクトリの下にだけできていること。
- `docker save` で実際に読む経路と、レジストリから取得する経路（Docker Hub の接続先の書き換えを含む）は、E2E テスト（0009）で確かめる。

## 完了条件

- `internal/image` が 3 種類の参照からイメージを取得し、プラットフォームを確かめ、平坦化したレイヤーを返す。
- 平坦化に `mutate.Extract` を使っていない。
- 一時ファイルを作業ディレクトリの下にだけ作る。
- `go.mod` が `github.com/google/go-containerregistry` の v0.22.1 以降に依存している。
- 上記の単体テストがあり、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- `CHANGELOG.md` の `## develop` の ADD に、イメージの取得と平坦化を `internal/image` に実装した旨のエントリがある。
- `CODEBASE.md` の「コードの配置」の表に `internal/image/` がある。

## スコープ外

- 作業ディレクトリの作成と削除、統合イメージの組み立てと書き出し、`docker load`（0005）。
- `--pull` と、ローカルの Docker を先に探す処理（0018）。
- bind の焼き込みのレイヤー（0017）。

## 解決方法

`internal/image` に、イメージの取得（`Fetcher.Fetch`）と平坦化（`Flatten`）を実装した。
API は設計方針の案のままである。
平坦化には `mutate.Extract` を使っていない。
代わりに、レイヤーの tar を 2 回読んで平坦化する。

### 変更したファイル

- `internal/image/fetch.go`：`Fetcher`、`Fetch`、3 種類の参照の取得、プラットフォームの確認、Docker Hub の接続先を書き換える `hubTransport`
- `internal/image/flatten.go`：`Flatten`
- `internal/image/image_test.go`、`internal/image/flatten_test.go`、`internal/image/fetch_test.go`：単体テスト
- `go.mod`、`go.sum`：`github.com/google/go-containerregistry` v0.22.1 を追加した
- `CHANGELOG.md`：`## develop` の ADD にエントリを追加した
- `CODEBASE.md`：「コードの配置」の表に `internal/image/` を追加した

### 平坦化の手順と、tar を 2 回読む理由

1. 上のレイヤーから順に tar のヘッダーだけを読む。最終的なファイルシステムに残る項目を、レイヤーの添字と tar の中の順番で記録する（`resolve`）。
2. 残る項目を検査する（`validate`）。
3. 土台のレイヤーから順に tar をもう一度読み、記録した項目を書き出す（`writeFlattened`）。ハードリンクの項目は、ハードリンク以外のすべての項目のあとに書く。

tar を 2 回読むのは、項目の中身をメモリに持たないためである。
出力の順序は、レイヤーの添字と tar の中の順番だけで決まる。
マップの走査順には依存しない。

### 設計方針にない扱い

設計方針に書いていない扱いを 6 つ加えた。

tar の展開（docker のレイヤーの適用）と同じ結果にするための扱い：

- 上のレイヤーのディレクトリではない項目は、下のレイヤーの同じ名前のディレクトリの下の項目を隠す。tar の展開では、ディレクトリではない項目が既存のディレクトリを置き換えるためである。
- 同じレイヤーに同じ名前の項目が複数ある場合は、後の項目を残す。
- PAX のグローバルヘッダー（`tar.TypeXGlobalHeader`）は項目として扱わず、出力しない。

展開できない入力をエラーにするための扱い：

- 最終的なファイルシステムで、項目の祖先にディレクトリではない項目がある場合はエラーにする（例：下のレイヤーのファイル `p` と上のレイヤーの `p/q`）。この tar は展開できないためである。
- 名前が `.wh.` だけの whiteout はエラーにする。

`docker save` の呼び出し：

- `docker save` には参照の前に `--` を渡す。`-` で始まる参照を、オプションとして解釈させないためである。

### 検証の結果と未確認の経路

- `make check` が通った。実行環境は macOS（Darwin arm64）、Go 1.27.4 である。
- テスト方針に挙げた項目は、単体テストで確かめた。設計方針にない扱いのうち、次の 4 つにもテストがある。ディレクトリではない項目による隠蔽、同じレイヤーの重複、祖先がディレクトリではない項目、PAX のグローバルヘッダー。
- `docker save` で実際に読む経路と、レジストリから取得する経路（Docker Hub の接続先の書き換えを含む）は未確認である。どちらも E2E テスト（0009）で確かめる。

PR とマージコミット：未作成
