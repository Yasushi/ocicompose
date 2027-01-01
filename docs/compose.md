# compose ファイルと ocicompose build

この文書は `ocicompose build` で統合イメージを作るときのオプション、対応する compose の項目、統合イメージに残る値を記す。
作った統合イメージの起動の仕方は [run.md](run.md) に、テストコマンドを動かす環境の作り方は [runner.md](runner.md) にある。

## build の書式とオプション

```text
ocicompose build [-f compose.yml] [-p <project>] -t <tag> (--load | -o <file.tar>) [--platform linux/<arch>] [--pull missing|always|never] [--interpolate] [--env-file <path>]... [--bake-binds] [--no-bake-env] [--strict]
```

| オプション | 意味 |
|---|---|
| `-f <file>` | compose ファイル。既定は `compose.yml`。`env_file` などの相対パスはこのファイルのあるディレクトリを起点にする |
| `-p <project>`、`--project-name <project>` | プロジェクト名。`build` だけを書いたサービスのイメージ名に使う。「[build だけを書いたサービス](#build-だけを書いたサービス)」を参照 |
| `-t <tag>` | 統合イメージのタグ。必須 |
| `--load` | 統合イメージをローカルの Docker に読み込む |
| `-o <file.tar>` | `docker load` で読める tar ファイルに書き出す。`--load` と `-o` は少なくとも一方が必須で、両方を付けてもよい |
| `--platform linux/<arch>` | 統合イメージのプラットフォーム。`linux/amd64` か `linux/arm64`。`linux/arm64/v8` も受け付ける。既定はホストのアーキテクチャ |
| `--pull <policy>` | イメージの取得元。既定は `missing`。「[イメージの参照と取得](#イメージの参照と取得)」を参照 |
| `--interpolate` | `${VAR}` などの変数を展開する。「[変数展開](#変数展開)」を参照 |
| `--env-file <path>` | 変数展開に使う変数を読むファイル。「[変数展開](#変数展開)」を参照 |
| `--bake-binds` | bind するホストのファイルを統合イメージに複製する。「[bind の焼き込み](#bind-の焼き込み)」を参照 |
| `--no-bake-env` | `environment` と `env_file` の値を焼き込まない。「[すべての値を焼き込まないビルド](#すべての値を焼き込まないビルド)」を参照 |
| `--strict` | compose ファイルに警告があれば、エラーにして止める。「[対応しない項目と代わりの方法](#対応しない項目と代わりの方法)」を参照 |

終了コードは、引数か compose ファイルの誤りなら 2、イメージの取得の失敗などなら 1 である。
runner イメージの検査のエラーは [runner.md の「runner イメージの要件」](runner.md#runner-イメージの要件)にある。

`ocicompose build -h` の `Environment:` の欄に出る `OCICOMPOSE_INIT_BINARY` は、ocicompose の開発者向けの変数であり、設定しなくてよい。
次のエラーが出た場合は `make build` でビルドした ocicompose を使う。

```text
build: init binary is not embedded: linux/amd64; build ocicompose with `make build`, or set OCICOMPOSE_INIT_BINARY to an init binary for linux/amd64
```

## 対応する項目

compose ファイルのトップレベル要素のうち、`services`、`name`、`x-ocicompose` に対応する。
`name` は `build` だけを書いたサービスのイメージ名を決めるのに使う（「[build だけを書いたサービス](#build-だけを書いたサービス)」）。
`x-ocicompose` は ocicompose に固有の設定であり、「[x-ocicompose](#x-ocicompose)」で説明する。
`networks` や `volumes` などほかのトップレベル要素の扱いは「[対応しない項目と代わりの方法](#対応しない項目と代わりの方法)」にある。

`services` に書く各サービスでは、次の項目に対応する。

| 項目 | docker compose と違う点と注意 |
|---|---|
| `image` | `build` を書かないサービスでは必須。「[イメージの参照と取得](#イメージの参照と取得)」を参照 |
| `build` | ocicompose はビルドせず、docker compose がビルドしたイメージを使う。値の中身は読まない。「[build だけを書いたサービス](#build-だけを書いたサービス)」を参照 |
| `entrypoint`、`command` | 違いはない。`entrypoint` を書くと、イメージの `CMD` は使わない |
| `environment` | 値を書いた変数はビルド時に焼き込み、値なしの変数は起動時に値を受け取る。「[環境変数](#環境変数)」を参照 |
| `env_file` | ビルド時に読んで焼き込む。「[環境変数](#環境変数)」を参照 |
| `user`、`working_dir` | 違いはない。`working_dir` は絶対パスで書く |
| `depends_on` | `condition` は `service_started` と `service_healthy` だけに対応する。`service_completed_successfully` には対応しない |
| `healthcheck` | `test`、`interval`、`timeout`、`start_period`、`retries`、`disable` に対応する。既定値が違う。「[healthcheck の既定値](#healthcheck-の既定値)」を参照 |
| `volumes` | `--bake-binds` を付けたときに、ホストを bind するものだけを焼き込む。「[bind の焼き込み](#bind-の焼き込み)」を参照 |

`service_completed_successfully` に対応しないのは、ocicompose がサービスの終了を異常として扱うためである。
マイグレーションのように 1 回で終わる処理は、サービスにせずテストコマンドの中で実行する。

### healthcheck の既定値

`interval` などを compose ファイルに書かなければ、サービスのイメージの `HEALTHCHECK` の値を使う。
そこにもない場合の値が、Docker と違う。

| 項目 | ocicompose | Docker |
|---|---|---|
| `interval` | 2 秒 | 30 秒 |
| `timeout` | 5 秒 | 30 秒 |
| `start_period` | 0 | 0 |
| `retries` | 上限なし | 3 回 |

間隔が短いのは準備完了までの時間を縮めるためである。
`retries` に上限を設けないのは、初期化に時間のかかる DB が準備できる前に異常と判定されるのを防ぐためである。
上限がない場合は準備完了を待つ時間（`OCICOMPOSE_READY_TIMEOUT`、既定 180 秒）まで試し続ける。
`retries` を書いた場合は、`start_period` を過ぎてからその回数だけ続けて失敗するとテストコマンドを実行せずに終了コード 1 で終わる。

`retries` は整数で書く。
引用符で囲んだ `"3"` はエラーになる。

```text
build: compose.yml:7:16: services.a.healthcheck.retries: must be a non-negative integer
```

## 対応しない項目と代わりの方法

対応しない項目は警告して無視する。
docker compose で使っている compose ファイルを、できるだけ書き換えずに使えるようにするためである。

```text
build: warning: compose.yml:4:5: services.cache.ports: "ports" is not supported by ocicompose and is ignored; the integrated image inherits EXPOSE from each image, so publish ports with "docker run -P" or "-p"
```

`--strict` を付けると、すべての警告を表示し、イメージを取得する前に終了コード 2 で終わる。
CI では `--strict` を付けておくと、設定が効いていないことに気付ける。

```text
build: the compose file has 1 warning(s), which are errors with --strict
```

| 項目 | 代わりの方法 |
|---|---|
| `ports` | `docker run -p` か `-P` で公開する（[run.md の「サービスへの接続とポート」](run.md#サービスへの接続とポート)） |
| `networks` | 不要。全サービスが 1 つのネットワーク名前空間を共有し、サービス名で互いに接続できる |
| `pull_policy` | `ocicompose build --pull` ですべてのイメージについて指定する |
| 名前付きボリューム、`tmpfs` | サービスのデータはコンテナの中に置かれ、コンテナを消すとなくなる。初期化済みのデータから始めたい場合は [run.md の「初期状態の焼き込み」](run.md#初期状態の焼き込み)を使う |
| ホストを bind する `volumes` | `--bake-binds` で焼き込む（「[bind の焼き込み](#bind-の焼き込み)」） |
| `profiles` | 無視するので、`profiles` を書いたサービスも統合イメージに入る。入れたくないサービスは compose ファイルから外す |
| `depends_on` の `condition: service_completed_successfully` | その依存を無視する。終わるのを待ちたい処理はテストコマンドの中で実行する |
| トップレベル要素の `version` | 削除してよい |

表にない項目（`restart` など）も警告して無視する。
`x-` で始まる項目は警告しない。
ただし、`x-ocicompose` の中の知らないキーは書き間違いとみなして警告する。

## イメージの参照と取得

`image` と `x-ocicompose.base` には、次の 3 種類の参照を書ける。

| 書き方 | 取得元 |
|---|---|
| `mysql:8.4` のような接頭辞なしの参照 | `--pull` の値で決まる |
| `docker-daemon:<参照>` | ローカルの Docker だけ |
| `docker-archive:<パス>` | `docker save` で作った tar ファイル |

`--pull` は接頭辞なしの参照だけに効く。

| `--pull` | 動作 |
|---|---|
| `missing`（既定） | ローカルの Docker にあれば使い、なければレジストリから取得する |
| `always` | 常にレジストリから取得する |
| `never` | ローカルの Docker だけを探し、なければエラーにする |

docker compose と同じく、手元でビルドしたイメージをそのまま使える。
その代わり、`missing` ではローカルにある古いイメージも使われる。
どこから取得したかはビルドのログで確かめられる。

```text
fetched image mysql:8.4 for service db from the local Docker
```

`missing` で docker コマンドが見つからない場合は、レジストリから取得する。
docker コマンドはあるがデーモンに接続できない場合は、エラーにする。

ローカルのイメージのアーキテクチャが `--platform` と違う場合は、レジストリに切り替えずにエラーにする。
メッセージのとおり、対象のプラットフォームのイメージを取得し直すか、`--pull always` を付ける。

```text
build: service a: fetch image "busybox": the local Docker has the image for linux/amd64 but not for the target platform linux/arm64; pull it for the target platform with `docker pull --platform linux/arm64 busybox`, or use --pull always to pull it from the registry (docker image inspect --platform linux/arm64: Error response from daemon: image with reference busybox was found but does not provide the specified platform (linux/arm64))
```

## build だけを書いたサービス

`build` を書き `image` を書かなかったサービスでは、docker compose がビルドしてローカルの Docker に置いたイメージを使う。
`image` に空文字列を書いた場合（変数展開の結果を含む）も書かなかったものとして扱う。
ocicompose はビルドしないので、先に `docker compose build` を実行しておく。

```sh
docker compose build
ocicompose build -t example/it:latest --load
```

イメージ名は docker compose と同じ `<プロジェクト名>-<サービス名>` である。
タグは付けないので `latest` になる。
`image` と `build` の両方を書いたサービスはほかのサービスと同じく `image` のイメージを使う。
docker compose もそのタグでビルドするので、同じイメージを指す。
どちらのサービスでも `build` は警告しないので、`--strict` を付けてもビルドできる。

### プロジェクト名の決め方

プロジェクト名は docker compose と同じ規則で、次の順に最初に決まったものを使う。

1. `-p`（`--project-name`）
2. 環境変数 `COMPOSE_PROJECT_NAME`。シェルの環境変数からは常に読む。`.env` と `--env-file` のファイルからは `--interpolate` を付けたときだけ読む
3. トップレベルの `name`。`--interpolate` を付けていれば変数を展開する。付けていなければ変数の記法を警告し、書いたまま使う
4. compose ファイルのディレクトリの名前。シンボリックリンクは解決しない

`name` とディレクトリの名前は docker compose と同じく正規化して使う。
小文字にし、英小文字、数字、`_`、`-` 以外の文字を取り除き、先頭の `_` と `-` を取り除く。
たとえばディレクトリ `My_App.Dir` のプロジェクト名は `my_appdir` になる。
`-p` と `COMPOSE_PROJECT_NAME` の値は正規化せずに使い、正規化した結果と一致しなければ終了コード 2 で終わる。
正規化した結果が空文字列になる場合も終了コード 2 で終わる。

```text
build: invalid -p value: invalid project name "My.App": must consist only of lowercase alphanumeric characters, hyphens, and underscores as well as start with a letter or number
```

プロジェクト名は `build` だけを書いたサービスがあるときだけ決める。
そのため、このサービスがない compose ファイルではシェルの `COMPOSE_PROJECT_NAME` が不正でもエラーにならない。
`-p` の値はこのサービスがなくても検査する。

`.env` にだけ `COMPOSE_PROJECT_NAME` を書いたプロジェクトで `--interpolate` を付けないと、プロジェクト名がディレクトリの名前になり、docker compose と食い違う。
この場合は `--interpolate` か `-p` を付ける。

### 取得元

`build` だけを書いたサービスのイメージは `--pull` の値によらずローカルの Docker だけを探す。
`--pull missing` でもレジストリからは取得しない。
docker compose も `image` のないサービスのイメージをレジストリから取得せず、補った名前は Docker Hub の無関係のイメージを指しうるためである。
どこから取得したかはビルドのログで確かめられる。

```text
fetching image my_appdir-web for service web (built by docker compose for project my_appdir)
fetched image my_appdir-web for service web (built by docker compose for project my_appdir) from the local Docker
```

ローカルの Docker にない場合はプロジェクト名をどこから決めたかを添えてエラーにする。
`docker compose build` を実行するか、docker compose と同じプロジェクト名を `-p` か `COMPOSE_PROJECT_NAME` で指定する。

```text
build: service web: fetch image "other-web": not found in the local Docker; the image name is filled in for a service with only "build" from the project name "other", which comes from -p; build the image with `docker compose build web`, or set the same project name as docker compose with -p or COMPOSE_PROJECT_NAME
```

ローカルのイメージが `--platform` と違うプラットフォームの場合は、compose ファイルのサービスの `platform` か環境変数 `DOCKER_DEFAULT_PLATFORM` で対象のプラットフォームを指定して、`docker compose build` し直す。

`--pull always` では `build` だけを書いたサービスがあると、イメージを取得する前に終了コード 2 で終わる。
`--pull always` は docker CLI を起動せずにレジストリから取得するので、ローカルの Docker にしかないイメージを取得できないためである。

```text
build: the images of services with only "build" are built by docker compose and exist only in the local Docker, so --pull always cannot get them: web (my_appdir-web); use --pull missing or --pull never
```

イメージが Dockerfile より古いかどうかは調べない。
`--build` を付けない `docker compose up` と同じく、ローカルにあるイメージをそのまま使う。
イメージのラベル（`com.docker.compose.project` など）も検査しない。

## x-ocicompose

ocicompose に固有の設定はトップレベル要素の `x-ocicompose` に書く。
docker compose はこの要素を無視するので、同じ compose ファイルを両方で使える。

```yaml
x-ocicompose:
  base: my-runner:latest
  user: "1000:1000"
  privileged: false
```

| 項目 | 意味 | 省略した場合 |
|---|---|---|
| `base` | テストコマンドを動かす runner イメージ。[runner.md](runner.md) を参照 | テストコマンドを実行できず、サービスを常駐させる使い方だけになる |
| `user` | テストコマンドのユーザー。[runner.md の「テストコマンドのユーザー」](runner.md#テストコマンドのユーザー)を参照 | runner イメージの `USER` |
| `privileged` | `true` にすると、テストコマンドのケーパビリティを落とさない。[run.md の「テストコマンドの権限」](run.md#テストコマンドの権限)を参照 | `false` |

## 環境変数

サービスの環境変数は次の 3 つを重ねたものになる。
同じ名前の変数はあとのものが優先する。

1. サービスのイメージの `ENV`
2. `env_file` のファイルの変数。複数のファイルにあれば、あとに書いたファイルの値
3. `environment` の変数

1 から 3 の値はビルド時に統合イメージへ平文で焼き込まれる。

### env_file の書式

`env_file` は、文字列、文字列のリスト、マップのリストのどれでも書ける。

```yaml
env_file:
  - common.env
  - path: local.env
    required: false
  - path: raw.env
    format: raw
```

| キー | 意味 |
|---|---|
| `path` | ファイルのパス。相対パスは compose ファイルのあるディレクトリを起点にする。`~` だけか `~/` で始まるパスは、ビルドを実行したユーザーのホームディレクトリを起点にする |
| `required` | `false` ならファイルがなくても続ける。既定は `true` |
| `format` | 省略すると `.env` の書式（引用符、エスケープ、行末のコメントを解釈する）で読む。`raw` では、`docker run --env-file` と同じく、`=` の後ろを行末までそのまま値にする |

### 値を起動時に渡す変数

パスワードのように焼き込みたくない値は名前だけを書いて値を省く。
その変数の値は統合イメージを起動するときに `docker run -e` で渡す。

```yaml
services:
  db:
    image: mysql:8.4
    environment:
      MYSQL_DATABASE: app
      MYSQL_ROOT_PASSWORD:
    healthcheck:
      test: mysqladmin ping -h 127.0.0.1 --silent
x-ocicompose:
  base: my-runner:latest
```

```sh
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -e MYSQL_ROOT_PASSWORD=secret -v "$PWD":/work <統合イメージ> ./it.sh
```

docker compose は、値なしの変数の値を `docker compose` を実行したシェルから取る。
ocicompose ではビルドと起動が分かれているので、起動時のコンテナの環境変数から取る。
ビルドしたシェルに同じ名前の変数があっても使わない。

値なしになる書き方は次の 3 つである。

- リスト形式の `environment` で `=` のない要素（`- MYSQL_ROOT_PASSWORD`）
- マップ形式の `environment` で値のない要素（`MYSQL_ROOT_PASSWORD:`）
- `env_file` のファイルで `=` のない行（`MYSQL_ROOT_PASSWORD`）

`MYSQL_ROOT_PASSWORD: ""` は値なしではなく、空文字列を焼き込む。
起動時に渡さなかった変数はサービスに渡らない。
イメージの `ENV` に同じ名前の変数があれば、その値が残る。

ビルドのログには起動時に渡す変数の名前が出る。

```text
service db: environment variables taken from the container at startup: MYSQL_ROOT_PASSWORD
```

同じ一覧は統合イメージのラベル `io.ocicompose.runtime-env.<サービス名>` にも入る。
確かめ方は [run.md の「サービスに渡す値」](run.md#サービスに渡す値)にある。

初期状態を焼き込んだ mysql のイメージでは、起動時に `MYSQL_ROOT_PASSWORD` を変えても効果がない。
理由は [run.md の「mysql のパスワードと初期化スクリプト」](run.md#mysql-のパスワードと初期化スクリプト)にある。

### すべての値を焼き込まないビルド

パスワードを書いた docker compose 向けの compose ファイルを、書き換えずに使いたい場合もある。
`--no-bake-env` を付けると、`environment` と `env_file` のすべての変数を値なしとして扱う。

```text
service db: environment variables taken from the container at startup: MYSQL_ROOT_PASSWORD, MYSQL_DATABASE, MYSQL_USER, MYSQL_PASSWORD
```

パスワード以外の変数も焼き込まれなくなるので、起動時にはログに出た変数をすべて `-e` で渡す。
サービスのイメージの `ENV` は `--no-bake-env` を付けても統合イメージに入る。

`PATH`、`HOSTNAME`、`HOME` と、runner イメージの `ENV` にある変数は、`-e` で渡さなくてもコンテナに定義されている。
compose ファイルにこれらの名前の変数を書いていると、サービスにはコンテナの値が渡る。

## 変数展開

docker compose は `${VAR}` のような変数を常に展開するが、ocicompose は `--interpolate` を付けたときだけ展開する。
ocicompose では展開した値がイメージに残るので、ビルドしたシェルの環境変数が、意図せず焼き込まれるのを防ぐためである。

`--interpolate` を付けずに変数を書くと、書いたとおりの文字列を使い、該当する箇所を警告する。

```text
build: warning: compose.yml:7:17: services.a.environment.PASSWORD: contains variable syntax "${PASSWORD}" but --interpolate is not set; the value is used as written
```

使える書き方は次のとおりである。

| 書き方 | 展開した値 |
|---|---|
| `$VAR`、`${VAR}` | 変数の値。未定義なら空文字列にして警告する |
| `${VAR:-default}` | 未定義か空なら `default` |
| `${VAR-default}` | 未定義なら `default` |
| `${VAR:?message}` | 未定義か空なら、`message` を表示してエラーにする |
| `${VAR?message}` | 未定義なら `message` を表示してエラーにする |
| `${VAR:+alt}` | 定義済みで空でなければ `alt`。それ以外は空文字列 |
| `${VAR+alt}` | 定義済みなら `alt`。それ以外は空文字列 |
| `$$` | `$` そのもの |

compose ファイルの値と、`env_file` のファイルの値を展開する。
キーは展開しない。
`env_file` のファイルでは、一重引用符で囲んだ値と `format: raw` のファイルの値も展開しない。

### 変数を探す順序

変数の値は次の順に探し、最初に見つかったものを使う。

1. `ocicompose build` を実行したシェルの環境変数
2. `--env-file` で指定したファイル。複数あれば、あとに指定したものが優先する。指定がなければ、compose ファイルと同じディレクトリの `.env`

`env_file` のファイルの値を展開するときは、見つからなければ次も探す。

3. 同じサービスの `environment` で値を書いた変数
4. 同じサービスの `env_file` で先に読んだ変数

`--env-file` は `--interpolate` と一緒に指定する。
指定したファイルがなければエラーになる。

### 展開した変数の確認

展開に使った変数の名前はビルドのログに出る。
値は出ない。

```text
interpolated variables: HOST, PASSWORD
```

展開した値は統合イメージの中に平文で残る。
この行にパスワードなどの名前があれば、`${VAR}` ではなく値なしの変数にすることを検討する。
`${MYSQL_ROOT_PASSWORD}` はビルド時の値を焼き込み、値なしの `MYSQL_ROOT_PASSWORD:` は起動時の値を使う。
値なしの変数の扱いは `--interpolate` を付けても変わらない。

`--no-bake-env` を同時に付けると、`environment` と `env_file` の値は捨てるので展開しない。
`${PASSWORD:?...}` と書いた compose ファイルも、`PASSWORD` を定義せずにビルドできる。

## bind の焼き込み

mysql の初期化スクリプトのようにホストのファイルを bind する `volumes` は、`--bake-binds` を付けると統合イメージに複製される。

```yaml
services:
  db:
    image: mysql:8.4
    volumes:
      - ./initdb:/docker-entrypoint-initdb.d:ro   # 焼き込む
      - ./my.cnf:/etc/mysql/conf.d/my.cnf         # 焼き込む
      - dbdata:/var/lib/mysql                     # 名前付きボリュームなので、警告して無視する
```

対象になるのは次の 2 つである。

- 短い書式でソースが `.`、`/`、`~` のどれかで始まるもの
- 長い書式で `type: bind` のもの

焼き込んだソースとターゲットはビルドのログにすべて出る。

```text
service db: baked directory /home/u/app/initdb into /docker-entrypoint-initdb.d (1 entry, 75 bytes)
```

### 焼き込みの規則

- ソースがなければエラーになる。docker compose のように空のディレクトリを作ることはない。
- ディレクトリを焼き込むと、イメージのその場所にもとからあったファイルは見えなくなる。bind mount と同じである。
- 所有者は root になる。パーミッションはホストのものを引き継ぐ。
- `:ro` は警告して無視する。コンテナの中で書き込めるが、変更はホストに反映されない。
- ソケット、名前付きパイプ、デバイスファイルは警告して焼き込まない。`/var/run/docker.sock` がこれに当たる。
- ソースのディレクトリの中のファイルやディレクトリのうち、名前が `.wh.` で始まるものは警告して焼き込まない。この名前は、イメージのレイヤーではファイルを消す印として扱われるためである。ターゲットのパスに `.wh.` で始まる名前があれば、エラーになる。
- ターゲットが `/proc`、`/dev`、`/sys` の下、`/etc/hosts`、`/etc/resolv.conf` なら、警告して無視する。init が起動時に用意し直す場所だからである。

### 認証情報の焼き込み

`~/.aws` や `~/.ssh` を bind している compose ファイルに `--bake-binds` を付けると、認証情報もイメージに入る。
初めて `--bake-binds` を付けるときは、ログの `baked` の行を見て、入れるつもりのないファイルがないかを確かめる。

## 統合イメージに残る値

統合イメージをレジストリに push する前に、次の値が入っていないかを確かめる。
どれも平文で残り、イメージを取得できる人なら読める。

| 残る値 | 残る場所 | 確かめ方 | 残さない方法 |
|---|---|---|---|
| `environment` と `env_file` に書いた値 | `/.ocicompose/services.json` | 下のコマンドで表示する | 値なしの変数にするか、`--no-bake-env` を付ける |
| `--interpolate` で展開した値 | `environment`、`env_file`、`command` などに書いたものは `/.ocicompose/services.json` | ビルドのログの `interpolated variables:` の行と、下のコマンド | 値なしの変数にするか、`--no-bake-env` を付ける。`command` などに書いた変数にはどちらも効かない |
| `--bake-binds` で焼き込んだファイル | `/svc/<サービス名>/` の下 | ビルドのログの `baked` の行 | 該当する `volumes` を外すか、`--bake-binds` を付けない |
| 初期状態の焼き込みで `docker run -e` に渡した値 | イメージの環境変数と `/run/ocicompose/env/` | `docker image inspect -f '{{json .Config.Env}}' <イメージ>` | [run.md の「焼き込まれるものと、焼き込まれないもの」](run.md#焼き込まれるものと焼き込まれないもの)を参照 |

`services.json` はサービスを起動せずに取り出せる。

```sh
id=$(docker create <統合イメージ>)
docker cp "$id":/.ocicompose/services.json - | tar -xO
docker rm "$id"
```
