# build だけを書いたサービスで docker compose がビルドしたイメージを使う

- Priority: Medium
- Created: 2027-01-01
- Completed: {YYYY-MM-DD}
- Model: Claude
- Branch: feature/add-compose-built-image
- Polished: {YYYY-MM-DD}
- Refreshed: {YYYY-MM-DD}

## 関連 issue

- `0011`（完了 2026-11-22）: 未対応のキーの警告。`build` の警告とその案内（`serviceHints`）はこの issue が変える。トップレベルの `name` も今は未対応のキーとして警告される。
- `0016`（完了 2026-12-28）: 変数展開。`.env` と `--env-file` は `--interpolate` を付けたときだけ読む。トップレベルの `name` と `COMPOSE_PROJECT_NAME` の扱いがこの規則に関わる（判断待ちの Q3）。
- `0018`（完了 2026-12-29）: `--pull`。この issue は、イメージ名を補ったサービスについて `--pull` の効き方を変える。
- `0022`（完了 2026-12-30）: 利用者向けの文書。docs/compose.md の「対応しない項目」の表の `build` の行を書き直す。
- `0026`（open）: docker compose 用の compose ファイルを書き換えずに流用する方法の検討。この issue は、`build` だけを書いたサービスのために `image` を書き足す手間をなくすので、流用の手段の 1 つになる。0026 の検討対象 A（警告を出さない動作）の対象から `build` の警告が外れるかは、判断待ちの Q1 で決まる。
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
- `cmd/ocicompose/build.go` の `fetchImages` は、サービスごとに `fetching image <ref> for service <name>` と `fetched ... from <取得元>` をログに書く。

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
2. 環境変数 `COMPOSE_PROJECT_NAME`。出どころは判断待ちの Q3 で決める
3. トップレベルの `name`。`--interpolate` を付けていれば変数を展開する。付けていなければ、ほかの値と同じく変数の記法を警告し、書かれたまま使う。そのあと `NormalizeProjectName` と同じ規則で正規化する
4. `-f` で指定した compose ファイルのディレクトリの絶対パスの最後の要素を正規化したもの。シンボリックリンクは解決しない

- 1 と 2 の値が正規化した結果と一致しなければ、compose ファイルか引数の誤りとして終了コード 2 で終える。
- 決まった名前が空文字列なら、同じく終了コード 2 で終える。
- プロジェクト名はイメージ名を補うサービスが 1 つでもあるときだけ決める。`build` を使わない compose ファイルのビルドが、シェルに残った `COMPOSE_PROJECT_NAME` の誤りで失敗しないようにするためである。
- 正規化は compose-go の `loader.NormalizeProjectName` を呼ぶ。compose-go は 0016 で依存に入っており、docker compose と規則を一致させ続けられるためである。
- トップレベルの `name` は未対応のキーの警告から外す。
- docker compose の `--project-directory` に当たるオプションは加えない。プロジェクトディレクトリを変えたい場合は `-p` で名前を直接指定すればよく、ocicompose がプロジェクトディレクトリを使うのはプロジェクト名だけだからである。

### 取得

- イメージ名を補ったサービスは、`--pull missing` でもローカルの Docker だけを探し、なければエラーにする（`--pull never` と同じ動作）。
  - docker compose が `image` のないサービスをレジストリから取得しないためである（`mustPull`）。
  - 補った名前は Docker Hub の `docker.io/library/<名前>` と解釈され、利用者が用意したものとは無関係のイメージを取得しうるためである。
- `--pull always` のときの扱いは判断待ちの Q2 で決める。
- `image` と `build` の両方を書いたサービスは今と同じく `--pull` に従う。docker compose もローカルになければ取得を試みるためである。
- ローカルの Docker にない場合のエラーは、補ったイメージ名と、プロジェクト名をどこから決めたか（`-p`、`COMPOSE_PROJECT_NAME`、`name`、ディレクトリ名のどれか）を含め、`docker compose build <サービス名>` でビルドするよう案内する。プロジェクト名が docker compose と食い違ったときに、利用者が原因を探せるようにするためである。
- ローカルのイメージに対象のプラットフォームがない場合は、`docker pull --platform` ではなく、compose ファイルの `platform` か環境変数 `DOCKER_DEFAULT_PLATFORM` を使って `docker compose build` し直すよう案内する。
- ログは `fetching image <ref> for service <name> (built by docker compose for project <プロジェクト名>)` のように、補った名前であることが分かる形にする。
- イメージのラベル（`com.docker.compose.project` など）は検査しない。
  - ディレクトリ名が同じ別のプロジェクトは同じプロジェクト名になり、ラベルも一致するので、取り違えを防げないためである。
  - `docker tag` などで同じ名前を付けたイメージを使えなくするだけで、得るものがないためである。
- イメージが Dockerfile より古いかどうかは調べない。`--build` なしの `docker compose up` と同じく、ローカルにあるイメージをそのまま使う。

### 警告

`build` の警告の扱いは判断待ちの Q1 で決める。
どちらを採っても、`serviceHints` の `build` の案内（「`image` にそのタグを書く」）は、この issue の動作に合わせて書き直す。

### 文書

- docs/compose.md：「対応しない項目」の表から `build` の行を外すか書き直し（Q1 による）、`build` だけを書いたサービスの扱い、プロジェクト名の決め方、`-p`、ローカルの Docker だけを探すこと、先に `docker compose build` が要ることを書く。build の書式とオプションに `-p` を加える。
- docs/design.md：build の書式とオプション、「対応しない項目」、「イメージの取得」を同じ内容に合わせる。
- `build -h` の usage に `-p` を加える。
- CODEBASE.md の `cmd/ocicompose/` と `internal/compose/` の説明に、プロジェクト名とイメージ名の補完を加える。

## テスト方針

### 単体テスト（`make check`）

`internal/compose` に次のテストを加える。

- `build` だけのサービスに `<プロジェクト名>-<サービス名>` が補われ、`ImageFromBuild` が true になる。`image` と `build` の両方なら `image` のまま false になる。
- プロジェクト名の優先順位（`-p`、`COMPOSE_PROJECT_NAME`、`name`、ディレクトリ名）を、1 つずつ上位を足していく表で確かめる。
- ディレクトリ名と `name` の正規化（大文字、`.`、先頭の `_`）の結果が compose-go の `NormalizeProjectName` と一致する。
- `-p` と `COMPOSE_PROJECT_NAME` に正規化されていない値を渡すとエラーになる。
- `build` を使わない compose ファイルでは不正な `COMPOSE_PROJECT_NAME` があってもエラーにならない。
- `--interpolate` の有無で `name` の変数の展開と警告が変わる。
- `build` も `image` もないサービスのエラーの文言。

`cmd/ocicompose/build_test.go` に、`-p` の引数の解析と usage のテストを加える。

### E2E テスト（`make e2e`）

`e2e/testdata` に、`build` だけを書いたサービス（`busybox` を元にした Dockerfile）を持つ compose ファイルを加え、次を確かめる。

- `docker compose build` のあと `ocicompose build --load` で統合イメージを作って起動し、そのサービスが起動して準備完了になる。
- `-p` と `COMPOSE_PROJECT_NAME` でプロジェクト名を変えた場合に、docker compose と同じイメージを使う。
- ローカルの Docker にない場合に、`--pull missing` でもレジストリに取りに行かず、案内つきのエラーで終わる。
- `--pull always` の場合の動作（Q2 の回答による）。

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
- `build` の警告を変えた場合は、CHANGELOG.md の `## develop` の `UPDATE` にもエントリがある。

## 判断待ち

- Q1: `build` の警告をどうするか。
  - A（推奨）: イメージ名を補ったサービスと、`image` と `build` の両方を書いたサービスの両方で、`build` を警告しない。どちらも docker compose がビルドしたイメージをそのまま使うので、無視している設定がないためである。`--strict` でも `build` を書いた compose ファイルをビルドできる。代わりに、補った名前の取得のログで、docker compose がビルドしたイメージを使うことが分かるようにする。
  - B: 今と同じく警告する。案内の文を「docker compose でビルドしたイメージを使う」旨に書き直す。`--strict` では `build` を書いた compose ファイルがエラーになる。
  - 影響: 設計方針の「警告」、文書、テスト方針、完了条件の `UPDATE` のエントリ、0026 の検討対象 A の対象
  - 回答:
- Q2: イメージ名を補ったサービスで `--pull always` を指定したときにどうするか。
  - A: そのサービスだけローカルの Docker から取得する。補った名前のイメージはローカルにしかないためである。ただし `--pull always` の「docker CLI を起動しない」動作が崩れる。
  - B（推奨）: ビルドの初めに、`--pull always` では補った名前のイメージを取得できない旨のエラーにし、`--pull missing` か `never` を使うよう案内する。`--pull always` の動作を例外なく保てるためである。`build` だけのサービスを持つ compose ファイルは `--pull always` で使えなくなる。
  - 影響: 設計方針の「取得」、E2E テスト、文書
  - 回答:
- Q3: `COMPOSE_PROJECT_NAME` をどこから読むか。
  - A（推奨）: シェルの環境変数からは常に読み、`.env` と `--env-file` からは `--interpolate` を付けたときだけ読む。0016 の「`.env` は `--interpolate` のときだけ読む」を保てるためである。`.env` にだけ `COMPOSE_PROJECT_NAME` を書いたプロジェクトでは、`--interpolate` を付けないとプロジェクト名がディレクトリ名になり、docker compose と食い違う。この場合も、ローカルにないエラーでプロジェクト名の出どころを示す。
  - B: `--interpolate` の有無によらず、`.env`（`--env-file` は `--interpolate` が要るので対象外）から `COMPOSE_PROJECT_NAME` だけを読む。docker compose と一致しやすくなるが、`--interpolate` なしで `.env` を読む例外ができる。
  - 影響: 設計方針の「プロジェクト名の決め方」、単体テスト、文書
  - 回答:

## 解決方法
