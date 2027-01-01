# build だけを書いたサービスで docker compose がビルドしたイメージを使う

- Priority: Medium
- Created: 2027-01-01
- Completed: 2027-01-01
- Model: Claude
- Branch: feature/add-compose-built-image
- Polished: 2027-01-01
- Refreshed: {YYYY-MM-DD}

## 関連 issue

- `0011`（完了 2026-11-22）: 未対応のキーの警告。`build` の警告とその案内（`serviceHints`）はこの issue が変える。トップレベルの `name` も今は未対応のキーとして警告される。
- `0016`（完了 2026-12-28）: 変数展開。`.env` と `--env-file` は `--interpolate` を付けたときだけ読む。この issue も、トップレベルの `name` の変数は `--interpolate` のときだけ展開し、`COMPOSE_PROJECT_NAME` を `.env` と `--env-file` から読むのは `--interpolate` のときだけにする（2027-01-01 のユーザーの判断）。
- `0018`（完了 2026-12-29）: `--pull`。この issue は、イメージ名を補ったサービスについて `--pull` の効き方を変える。
- `0022`（完了 2026-12-30）: 利用者向けの文書。docs/compose.md の「対応しない項目」の表の `build` の行を書き直す。
- `0026`（open）: docker compose 用の compose ファイルを書き換えずに流用する方法の検討。この issue は、`build` だけを書いたサービスのために `image` を書き足す手間をなくすので、流用の手段の 1 つになる。この issue が `build` の警告をなくすので、0026 の検討対象 A（警告を出さない動作）の対象から `build` の警告が外れる（2027-01-01 のユーザーの判断）。
- `0031`（完了 2026-12-30）: docker CLI の接続先が podman の場合のローカルのイメージの読み出し。イメージ名の補い方は docker compose に合わせるので、podman-compose がビルドしたイメージは対象にしない（スコープ外）。

## 目的

compose ファイルに `build` だけを書き `image` を書かなかったサービスについて、docker compose がビルドしてローカルの Docker に置いたイメージを使って統合イメージを作れるようにする（2027-01-01 のユーザーの依頼）。
今はこのサービスが 1 つでもあるとビルドが `image is required` のエラーで止まる。
docker compose でアプリケーションをビルドしている compose ファイルを流用するには、`image` を書き足す必要がある。

## 優先度根拠

アプリケーションのサービスを `build` で作る compose ファイルは多い。
そうしたファイルは今は警告ではなくエラーで止まるので、`--strict` を付けなくても統合イメージを作れない。
回避策はあり、`image: <プロジェクト名>-<サービス名>` を書き足せばローカルの Docker のイメージを使える。
ただし、回避策は流用する compose ファイルの書き換えになり、プロジェクト名の決まり方を利用者が知っている必要がある。
実現には既存のローカルの Docker からの取得（0018）をそのまま使えるので、変更は compose ファイルの解析とイメージ名の決定が中心になる。
そのため Medium とする。

## 現状

### ocicompose の `build` の扱い

- `internal/compose/compose.go` の `(*decoder).service` は、`image` が書かれていないか空文字列なら `services.<name>.image: image is required` のエラーを返す。`build` があってもエラーになる。
- `build` は `serviceHints` に案内つきで登録された未対応のキーであり、`unsupportedKey` が次の警告を出す：`"build" is not supported by ocicompose and is ignored; build the image beforehand and refer to it with "image"`。`build` の中身は読まない。
- トップレベルの `name` は `project` の `default` に落ちて、未対応のキーとして警告される。ocicompose はプロジェクト名を持たない。
- `Service.Image` のコメントは「空にはならない」と定めている。
- docs/compose.md の「対応しない項目」の表は、`build` の代わりの方法を「事前に `docker build` で作り、`image` にそのタグを書く。既定の `--pull missing` はローカルの Docker のイメージを使う」と書いている。docs/design.md の「対応しない項目」も `build` を警告して無視する項目に挙げている。

2027-01-01 に手元で確かめた結果は次のとおりである（ocicompose は main 4d10d72 を `go build` したもの）。

```
$ cat compose.yml
services:
  web:
    build: .
  api:
    build: .
    image: example/api:dev
$ ocicompose build -f compose.yml -t x -o /tmp/x.tar
build: compose.yml:3:5: services.web.image: image is required
```

`web` を除いて `api` だけにすると、`build` の警告が出たあと `example/api:dev` の取得に進む。

### ocicompose のイメージの取得

- 接頭辞なしの参照は `internal/image/pull.go` の `(*Fetcher).fetchUnprefixed` が `--pull` に従って取得する。`missing` はローカルの Docker を先に探し、なければレジストリから取得する。`never` はローカルの Docker だけを探す。`always` は docker CLI を起動せずにレジストリから取得する。
- ローカルの Docker にあるかは `findLocal` が `docker image inspect` で調べ、あれば `dockerSave` が `docker save` で読む。classic と containerd のどちらの image store でも動く（0018、0031）。
- ローカルのイメージに対象のプラットフォームがない場合のエラーは、``pull it for the target platform with `docker pull --platform <target> <ref>` `` と案内する。
- `internal/image/fetch.go` の `Fetch` は参照の接頭辞で経路を分け、接頭辞なしの参照には `Fetcher.Pull` がビルド全体で効く。参照ごとに取得の仕方を変える手段はない。
- `--pull never` でローカルにない場合のエラーは `not found in the local Docker, and --pull never does not pull from the registry; build or pull the image into the local Docker, or use --pull missing` である。
- プラットフォームがない場合のエラーは、`Pull` が `PullMissing` のときだけ `, or use --pull always to pull it from the registry` を加える。
- `cmd/ocicompose/build.go` の `fetchImages` は、サービスごとに `fetching image <ref> for service <name>` と `fetched ... from <取得元>` をログに書き、取得のエラーを `service <name>: ` で包む。

### 引数と環境変数の渡し方

- `parseBuildArgs` は標準ライブラリの `flag` で、`-f`、`-t`、`--load`、`-o`、`--platform`、`--pull`、`--strict`、`--interpolate`、`--bake-binds`、`--no-bake-env`、`--env-file` を受け付ける。`-p` はない。書式の行は定数 `buildSynopsis`、使い方は定数 `buildUsage` にある。
- `build` は `--interpolate` を付けたときだけ `compose.LoadOptions.Environ` に `os.Environ()` を渡す。`Environ` のコメントは「Interpolate が false なら使わない」と定めている。
- `--interpolate` では、`internal/compose/interpolate.go` の `loadProjectEnv` が `projectEnv` を作る。`projectEnv.lookup` はシェルの環境変数、`.env` か `--env-file` のファイルの順に探す。compose-go と同じ順序である。
- `compose.Parse(data, filename, ParseOptions)` はほかのファイルを読まず、`ParseOptions` は `Vars`、`BakeBinds`、`DiscardEnvValues` を持つ。`internal/compose` のテストは `Parse` を直接呼ぶものが多い。
- 文字列の値は `optionalString` が読む。`--interpolate` では `Parse` が読む前にファイル全体を展開し、`--interpolate` なしでは `checkSyntax` が変数の記法を警告する。
- compose-go から import しているのは `template` パッケージだけである（`internal/compose/interpolate.go`）。docs/design.md の主な判断の表も「変数展開の実装」を「compose-go の `template` パッケージを使う」としている。

### docker compose のイメージ名

docker compose v5.8.1 のソースで確かめた。

- `pkg/api/api.go` の `GetImageNameOrDefault` は、`image` が空なら `projectName + Separator + service.Name` をイメージ名にする。`Separator` は `"-"` である。タグは付けないので、`latest` になる。
- `pkg/compose/pull.go` の `mustPull` は `image` が空のサービスをレジストリから取得しない。`image` と `build` の両方を書いたサービスは、既定の `pull_policy`（`missing`）ではローカルになければ取得を試みる。

プロジェクト名は compose-go v2.17.0 が決める（`cli/options.go` の `withNamePrecedenceLoad` と `loader/loader.go` の `projectName`）。優先順位は次のとおりである。

1. `-p`（`--project-name`）
2. 環境変数 `COMPOSE_PROJECT_NAME`。compose-go の `Environment` から読むので、シェルの環境変数と `.env`（`--env-file`）の両方が出どころになる
3. compose ファイルのトップレベルの `name`。変数を展開したあと `NormalizeProjectName` で正規化する
4. プロジェクトディレクトリ（既定は compose ファイルのディレクトリ）の絶対パスの最後の要素を `NormalizeProjectName` で正規化したもの。シンボリックリンクは解決しない

- `NormalizeProjectName` は小文字にし、`[a-z0-9_-]` 以外の文字を取り除き、先頭の `_` と `-` を取り除く。
- 1 と 2 は正規化せず、正規化した結果と一致しなければ `invalid project name` のエラーにする。
- `name` の値は、サービスの解析とは別の簡易な解析で YAML から読む。

2027-01-01 に Docker 29.10.2（containerd image store）、Docker Compose v5.8.1、buildx v0.39.1 で確かめた結果は次のとおりである。`FROM scratch` の Dockerfile を使った。

- ディレクトリ `My_App.Dir` の上の compose ファイルを `docker compose build` すると、`web` は `my_appdir-web:latest`、`api` は `example/api:dev` として置かれた。
- ビルドしたイメージには、ラベル `com.docker.compose.project`（`my_appdir`）、`com.docker.compose.service`（サービス名）、`com.docker.compose.version`（`5.8.1`）が付いた。`image` を書いた `api` にも同じラベルが付いた。
- トップレベルに `name: named-proj` を書くと `named-proj-web`、さらに `COMPOSE_PROJECT_NAME=envproj` を付けると `envproj-web` になった。
- イメージのプラットフォームはホストと同じ `linux/amd64` だった。

## 設計方針

### イメージ名を補う条件

- `build` を書き、`image` を書かなかったサービスに、docker compose と同じイメージ名 `<プロジェクト名>-<サービス名>` を補う。`image` の値が空文字列（変数展開の結果を含む）の場合も、書かなかったものとして扱う。docker compose の `GetImageNameOrDefault` と `mustPull` が、空の `image` を書かなかった場合と区別しないためである。
- `build` の値は読まない。文字列とマップのどちらでもよく、中身の検査もしない。ocicompose はビルドせず、できあがったイメージだけを使うためである。
- `build` も `image` もないサービスは今と同じく `image is required` のエラーにする。メッセージに `build` でもよいことを加え、`image or build is required` とする。
- `image` と `build` の両方を書いたサービスは今と同じく `image` を使う。docker compose もそのタグでビルドするので、イメージ名は一致する。
- `compose.Service` に、イメージ名を補ったかどうかを表すフィールド（例：`ImageFromBuild bool`）を加える。`Image` には補った名前を入れるので、「空にはならない」というコメントは変えない。

### プロジェクト名の決め方

compose-go v2.17.0 と同じ優先順位で決める。

1. `build` に新しく加える `-p`（`--project-name`）
2. 環境変数 `COMPOSE_PROJECT_NAME`。シェルの環境変数からは常に読み、`.env` と `--env-file` からは `--interpolate` を付けたときだけ読む（2027-01-01 のユーザーの判断）
3. トップレベルの `name`。`--interpolate` を付けていれば変数を展開する。付けていなければ、ほかの値と同じく変数の記法を警告し、書かれたまま使う。そのあと `NormalizeProjectName` と同じ規則で正規化する
4. `-f` で指定した compose ファイルのディレクトリの絶対パスの最後の要素を正規化したもの。シンボリックリンクは解決しない

- 1 と 2 の値が正規化した結果と一致しなければ、compose ファイルか引数の誤りとして終了コード 2 で終える。
- 決まった名前が空文字列なら、同じく終了コード 2 で終える。
- `COMPOSE_PROJECT_NAME` を `.env` から `--interpolate` のときだけ読むのは、0016 の「`.env` と `--env-file` は `--interpolate` を付けたときだけ読む」を保つためである。`.env` にだけ `COMPOSE_PROJECT_NAME` を書いたプロジェクトで `--interpolate` を付けないと、プロジェクト名がディレクトリ名になり docker compose と食い違う。この場合も、ローカルにないエラー（「取得」）がプロジェクト名の出どころを示すので、利用者は原因を探せる。
- プロジェクト名はイメージ名を補うサービスが 1 つでもあるときだけ決める。`build` を使わない compose ファイルのビルドが、シェルに残った `COMPOSE_PROJECT_NAME` の誤りで失敗しないようにするためである。`-p` の値は利用者が明示したものなので、この条件によらず検査する（「実装の分担」）。
- 正規化は、`internal/compose` に `NormalizeProjectName` と同じ 3 つの手順の関数（例：`normalizeProjectName`）を置いて行う。compose-go の `loader` パッケージは import しない。4 行の処理のために、YAML の読み込みを含む `loader` とその依存をホスト用 CLI に加えないためである。規則が compose-go と一致することは、単体テストが `loader.NormalizeProjectName` と結果を突き合わせて確かめる（テストだけが import する）。
- トップレベルの `name` は未対応のキーの警告から外す。
- docker compose の `--project-directory` に当たるオプションは加えない。プロジェクトディレクトリを変えたい場合は `-p` で名前を直接指定すればよく、ocicompose がプロジェクトディレクトリを使うのはプロジェクト名だけだからである。

### 実装の分担

`internal/compose`：

- `LoadOptions` に `-p` の値を渡すフィールド（例：`ProjectName string`）を加える。
- `LoadOptions.Environ` は、`Interpolate` によらず `COMPOSE_PROJECT_NAME` を探すのにも使うと改める。`build` は常に `os.Environ()` を渡す。
- `Load` は、優先順位の 1 と 2（明示した名前）と 4（ディレクトリ名）を決めて `Parse` に渡す。`COMPOSE_PROJECT_NAME` は、`--interpolate` なら `projectEnv.lookup` で、そうでなければ `Environ` だけから探す。ディレクトリ名は `filepath.Abs(filepath.Dir(path))` の `filepath.Base` である。
- `ParseOptions` に、明示した名前とその出どころ、ディレクトリ名を渡すフィールドを加える。
- `Parse` はトップレベルの `name` を `optionalString` で読み、イメージ名を補うサービスがあれば優先順位で名前を決め、そのサービスの `Image` を埋める。`Parse` のあとに `Image` が空のサービスを残さず、`Service.Image` の「空にはならない」を保つためである。
- `Project` に、決めたプロジェクト名とその出どころ（例：`Name` と `NameSource`）を加える。イメージ名を補うサービスがなければ空にする。
- `COMPOSE_PROJECT_NAME` の誤りと、ディレクトリ名から空の名前になった場合は、名前を補う最初のサービス（サービス名の昇順）の `build` のキーの位置の `*Error` にする。`name` から空の名前になった場合は、`name` の位置の `*Error` にする。

`internal/image`：

- `Fetcher` に、`Pull` によらずローカルの Docker だけから読むメソッド（例：`FetchLocal(ctx, ref)`）を加える。中身は `findLocal` と `dockerSave` である。
- ローカルにない場合と対象のプラットフォームがない場合は、`errors.Is` で見分けられるエラー（例：`ErrNotInLocalDocker` と `ErrPlatformNotInLocalDocker`）を返す。案内の文は `cmd/ocicompose` が付ける。`--pull never` の文言と `--pull always` の案内を含めないためである。
- docker CLI が見つからない場合は、`dockerNotFoundText` に、docker compose がビルドしたイメージを読むには docker CLI が要ることを添えたエラーにする。

`cmd/ocicompose`：

- `parseBuildArgs` に `-p` と `--project-name` を同じ値を指す 2 つのフラグとして加える。値が正規化した結果と一致しなければ `usageError` にする。`-p` は利用者が明示した値なので、イメージ名を補うサービスがない compose ファイルでも検査する。
- `--pull always` の検査は、`build` が警告を処理したあと、イメージ内用バイナリを読む前に行う。誤りは `usageError` で包む。
- `fetchImages` は、`ImageFromBuild` のサービスに `FetchLocal` を使い、`ErrNotInLocalDocker` と `ErrPlatformNotInLocalDocker` に「取得」の案内を付ける。

### 取得

- イメージ名を補ったサービスは、`--pull missing` でもローカルの Docker だけを探し、なければエラーにする（`--pull never` と同じ動作）。
  - docker compose が `image` のないサービスをレジストリから取得しないためである（`mustPull`）。
  - 補った名前は Docker Hub の `docker.io/library/<名前>` と解釈され、利用者が用意したものとは無関係のイメージを取得しうるためである。
- `--pull always` を指定した場合は、イメージ名を補ったサービスが 1 つでもあれば、イメージを取得する前にエラーにして終了コード 2 で終える（2027-01-01 のユーザーの判断）。エラーは、そのサービス名と、補った名前のイメージはローカルの Docker にしかないので `--pull always` では取得できないことを示し、`--pull missing` か `never` を使うよう案内する。
  - `--pull always` の「docker CLI を起動しない」動作を例外なく保つためである。
  - `build` だけのサービスを持つ compose ファイルは、`--pull always` では使えない。
- `image` と `build` の両方を書いたサービスは今と同じく `--pull` に従う。docker compose もローカルになければ取得を試みるためである。
- ローカルの Docker にない場合のエラーは、補ったイメージ名と、プロジェクト名をどこから決めたか（`-p`、`COMPOSE_PROJECT_NAME`、`name`、ディレクトリ名のどれか）を含め、`docker compose build <サービス名>` でビルドするよう案内する。プロジェクト名が docker compose と食い違ったときに、利用者が原因を探せるようにするためである。
- ローカルのイメージに対象のプラットフォームがない場合は、`docker pull --platform` ではなく、compose ファイルの `platform` か環境変数 `DOCKER_DEFAULT_PLATFORM` を使って `docker compose build` し直すよう案内する。
- ログは `fetching image <ref> for service <name> (built by docker compose for project <プロジェクト名>)` のように、補った名前であることが分かる形にする。
- イメージのラベル（`com.docker.compose.project` など）は検査しない。
  - ディレクトリ名が同じ別のプロジェクトは同じプロジェクト名になり、ラベルも一致するので、取り違えを防げないためである。
  - `docker tag` などで同じ名前を付けたイメージを使えなくするだけで、得るものがないためである。
- イメージが Dockerfile より古いかどうかは調べない。`--build` なしの `docker compose up` と同じく、ローカルにあるイメージをそのまま使う。

### 警告

イメージ名を補ったサービスと、`image` と `build` の両方を書いたサービスの両方で、`build` を警告しない（2027-01-01 のユーザーの判断）。

- どちらも docker compose がビルドしたイメージをそのまま使うので、無視している設定がないためである。
- `--strict` を付けても `build` を書いた compose ファイルをビルドできる。
- `serviceHints` から `build` の案内を削除する。
- 代わりに、補った名前の取得のログ（「取得」）で、docker compose がビルドしたイメージを使うことが分かるようにする。

### 文書

- docs/compose.md：「対応しない項目」の表から `build` の行を外し、`build` だけを書いたサービスの扱い、プロジェクト名の決め方、`-p`、ローカルの Docker だけを探すこと、先に `docker compose build` が要ることを書く。build の書式とオプションに `-p` を加える。
- docs/design.md：build の書式とオプションと「イメージの取得」を同じ内容に合わせ、「対応しない項目」の一覧から `build` を外す。
- `build -h` の usage に `-p` を加える。
- CODEBASE.md の `cmd/ocicompose/` と `internal/compose/` の説明に、プロジェクト名とイメージ名の補完を加える。

## 変更対象

- `internal/compose/compose.go`（`Project`、`Service`、`LoadOptions`、`ParseOptions`、`Load`、`project`、`service`、`serviceHints`、正規化の関数）
- `internal/compose/compose_test.go`、`internal/compose/interpolate_test.go`、プロジェクト名のテストのファイル（新規）、`internal/compose/testdata`
- `internal/image/pull.go`（`FetchLocal` とエラー）、`internal/image/fetch_test.go`
- `cmd/ocicompose/build.go`（`-p`、`--pull always` の検査、`fetchImages`、`buildSynopsis`、`buildUsage`）、`cmd/ocicompose/build_test.go`
- `e2e/e2e_test.go`（`setup` の docker compose の確認）、E2E テストのファイル（新規）、`e2e/testdata` の compose ファイルと Dockerfile（新規）
- docs/compose.md、docs/design.md、CODEBASE.md、CHANGELOG.md
- `go.mod` と `go.sum`（テストで compose-go の `loader` を import して依存が増える場合）

## テスト方針

### 単体テスト（`make check`）

`internal/compose` に次のテストを加える。

- `build` だけのサービスに `<プロジェクト名>-<サービス名>` が補われ、`ImageFromBuild` が true になる。`image` と `build` の両方なら `image` のまま false になる。
- プロジェクト名の優先順位（`-p`、`COMPOSE_PROJECT_NAME`、`name`、ディレクトリ名）を、1 つずつ上位を足していく表で確かめる。
- 正規化の関数の結果が、大文字、`.`、空白、先頭の `_` と `-`、日本語を含む入力の表で、compose-go の `loader.NormalizeProjectName` と一致する。
- `-p` と `COMPOSE_PROJECT_NAME` に正規化されていない値を渡すとエラーになる。
- `build` を使わない compose ファイルでは不正な `COMPOSE_PROJECT_NAME` があってもエラーにならない。
- `--interpolate` の有無で `name` の変数の展開と警告が変わる。
- `.env` の `COMPOSE_PROJECT_NAME` が、`--interpolate` を付けたときだけ使われる。シェルの環境変数の `COMPOSE_PROJECT_NAME` は、`--interpolate` の有無によらず使われる。
- イメージ名を補ったサービスと、`image` と `build` の両方を書いたサービスのどちらでも、`build` の警告が出ない。
- `build` も `image` もないサービスのエラーの文言。

`internal/image/fetch_test.go` に、`PATH` を空のディレクトリにしたときの `FetchLocal` のエラーのテストを加える。`docker-daemon:` の既存のテストと同じ方法である。

`cmd/ocicompose/build_test.go` に次のテストを加える。

- `-p` の引数の解析と usage。
- `--pull always` と `build` だけのサービスの組み合わせが、イメージを取得する前に終了コード 2 と案内つきのエラーで終わる。

### E2E テスト（`make e2e`）

`e2e/testdata` に、`build` だけを書いたサービス（`busybox` を元にした Dockerfile）を持つ compose ファイルを加え、次を確かめる。

- `docker compose build` のあと `ocicompose build --load` で統合イメージを作って起動し、そのサービスが起動して準備完了になる。
- `-p` と `COMPOSE_PROJECT_NAME` でプロジェクト名を変えた場合に、docker compose と同じイメージを使う。
- ローカルの Docker にない場合に、`--pull missing` でもレジストリに取りに行かず、案内つきのエラーで終わる。

E2E テストの準備に docker compose（`docker compose version`）の確認を加え、ない場合は飛ばさずに失敗にする。
CI の `ubuntu-26.04` と `ubuntu-26.04-arm` のランナーに docker compose が入っていることは未確認なので、実装時に確かめる。

## スコープ外

- ocicompose から `docker compose build` を呼んでビルドすること。今の ocicompose は docker compose を起動せず、docker CLI だけに頼っている。ビルドまで受け持つと docker compose とビルドの設定（`build` の中身）の扱いに依存が広がるためである。
- docker-compose v1 の `<プロジェクト名>_<サービス名>` と、podman-compose の名前の付け方。docker compose v2 以降と同じ規則だけに合わせる。
- `build` の中身（`context`、`dockerfile`、`args`、`target`、`platforms` など）の検査と警告。
- イメージが Dockerfile やビルドのコンテキストより古いかどうかの判定。

## 完了条件

- 設計方針のとおりに実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker と docker compose の版）を `## 解決方法` に書いている。
- docs/compose.md、docs/design.md、CODEBASE.md、`build -h` の usage が、設計方針の「文書」のとおりに変わっている。
- CHANGELOG.md の `## develop` の `ADD` に、次の趣旨のエントリがある：`build` だけを書いたサービスで、docker compose がビルドしたイメージ（`<プロジェクト名>-<サービス名>`）をローカルの Docker から使うようにした。プロジェクト名は docker compose と同じ規則で決め、`build` に `-p`（`--project-name`）を加えた。
- CHANGELOG.md の `## develop` の `UPDATE` に、次の趣旨のエントリがある：`build` を警告しなくなった。これまでは未対応のキーとして警告し、`--strict` ではエラーにしていた。

## 解決方法

`build` を書き `image` を書かなかったサービスに `<プロジェクト名>-<サービス名>` を補い、ローカルの Docker だけから読むようにした。
設計方針のとおりに実装し、方針から外れた点はない。

### 変更した箇所

- `internal/compose/compose.go`：`service` が `build` を読むキーにし、`image` がない（空文字列と展開の結果が空のものを含む）サービスを `Service.ImageFromBuild` にする。`build` も `image` もないサービスは `image or build is required` のエラーにする。`project` がトップレベルの `name` を `optionalString` で読む。`serviceHints` から `build` の案内を削除した。`Project` に `Name` と `NameSource`、`LoadOptions` に `ProjectName`、`ParseOptions` に `ProjectName`、`ProjectNameSource`、`DirName` を加えた。`LoadOptions.Environ` は `Interpolate` によらず `COMPOSE_PROJECT_NAME` を探すのに使う。
- `internal/compose/projectname.go`（新規）：`normalizeProjectName`、`ValidateProjectName`、`projectNameCandidates`（`Load` が `-p`、`COMPOSE_PROJECT_NAME`、ディレクトリ名を決める）、`fillBuiltImages`（`Parse` がプロジェクト名を決めて `Image` を埋める）。`COMPOSE_PROJECT_NAME` は `--interpolate` なら `projectEnv.lookup` で、そうでなければ `Environ` だけから探す。`name` は、展開する前の値が空でなければ書いたものとして扱う（compose-go と同じ）。
- `internal/image/pull.go`：`Fetcher.FetchLocal`、`ErrNotInLocalDocker`、`ErrPlatformNotInLocalDocker` を加えた。`findLocal` は対象のプラットフォームがない場合に `*localPlatformError` を返し、案内は呼び出し側が付ける。`fetchUnprefixed` のエラーの文言は変わらない。
- `cmd/ocicompose/build.go`：`-p` と `--project-name` を加え、`compose.ValidateProjectName` で検査する。`checkPullAlways` が `--pull always` の組み合わせを終了コード 2 にする。`fetchBuilt` が `FetchLocal` で読み、ローカルにない場合はプロジェクト名の出どころと `docker compose build <サービス名>` を、プラットフォームがない場合は `platform` か `DOCKER_DEFAULT_PLATFORM` での `docker compose build` を案内する。
- 単体テスト：`internal/compose/projectname_test.go`（新規。正規化を `loader.NormalizeProjectName` と突き合わせる表、優先順位、`.env` と `--interpolate`、エラーの位置）、`internal/image/fetch_test.go` の `TestFetchLocalDockerNotFound` と `TestFetchLocalInvalidReference`、`cmd/ocicompose/build_test.go` の `TestParseBuildArgsProjectName`、`TestBuildComposeBuiltImage`、`TestBuildErrors` のケース。
- E2E テスト：`e2e/compose_build_test.go` の `TestComposeBuild`（ディレクトリ名、`-p`、`COMPOSE_PROJECT_NAME`、ローカルにない場合）と `e2e/testdata/compose-build`。`setup` で `docker compose version` を確かめる。
- docs/compose.md の「build だけを書いたサービス」、docs/design.md の「イメージの取得」の「build だけを書いたサービス」、CODEBASE.md、CHANGELOG.md の `ADD` と `UPDATE`。
- `go.mod` と `go.sum`：テストで `loader` を import するので、compose-go の間接の依存が増えた。ホスト用 CLI が import するのはこれまでどおり `template` だけである（`go list -deps ./cmd/ocicompose`）。

### 検証結果

2027-01-01 に、クラウドのコンテナ（Ubuntu 24.04、x86_64）、Go 1.27.5、Docker Engine 29.10.2（containerd image store）、Docker Compose v5.8.1 で確かめた。

- `make vet` と `make test` が通った。
- `golangci-lint run` は、この環境の 2.14.0 で main と同じ `internal/supervisor/supervisor_linux.go` の nolintlint 1 件だけが出た（版の違い）。`GOOS=darwin` では 0 件だった。arbitre はこの環境にない。
- `make build` の `bin/ocicompose` で、ディレクトリ `My_App.Dir` の compose ファイルを `docker compose build` したあとにビルドし、`my_appdir-web` をローカルの Docker から読めた。`-p`、不正な `COMPOSE_PROJECT_NAME`、`--pull always`、`--platform linux/arm64`、docker CLI がない場合のエラーも手で確かめた。
- E2E テストは、runner イメージを作れないので `make e2e` のとおりには実行できなかった。この環境では `examples/runner-debian` の `apt-get` が deb.debian.org に接続できないためである。mysql と redis のクライアントを入れない runner イメージ（一時的に書き換えた Dockerfile、コミットしていない）で E2E テスト全体を実行し、`TestComposeBuild` と `TestPull` を含めて、`mysql: not found` で失敗した `TestMySQLRedis` の 2 つと `TestBakeBinds` の 1 つのサブテストを除いて通った。

2027-01-01 に、`4ebf94b`（解決方法を追記したコミット）で次のとおり確かめた。

- CI（Actions の run 53120411802）で、`check` のジョブ（`ubuntu-26.04` と `macos-26` の `make check` と `make build`）と、`e2e` のジョブ（`ubuntu-26.04` と `ubuntu-26.04-arm` の `make e2e`）がすべて成功した。`e2e` のジョブの `docker version` は、どちらも Docker Engine 29.4.2 だった。`setup` の `docker compose version` が通ったので、どちらのランナーにも docker compose がある。
- ユーザーが macOS 27.3.1（arm64）の Docker Desktop 4.103.0（Docker Engine 29.10.2、containerd image store）で `make e2e` を実行し、成功した。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/69
- マージコミット: `0ca9065` (`0034 build だけを書いたサービスで docker compose がビルドしたイメージを使う (#69)`)
