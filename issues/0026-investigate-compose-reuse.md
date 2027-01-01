# docker compose 用の compose ファイルを書き換えずに流用する方法を検討する

- Priority: Medium
- Created: 2026-11-22
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/investigate-compose-reuse
- Polished: 2026-12-20
- Refreshed: 2027-01-01

## 関連 issue

- `0011`（完了 2026-11-22）: 未対応の compose 項目を警告し、`--strict` でエラーにする。検討対象 A（警告を出さない動作）は、0011 の警告と `--strict` の上に加える仕組みになる。
- `0016`（完了 2026-12-28）: 変数展開。`x-ocicompose` の値も展開の対象にしている。スコープ外に「`x-ocicompose` を compose ファイルの外から渡す場合の展開。0026 で検討する」とある。変数の記法と未定義の変数の警告を加えるので、検討対象 A の対象になる警告が増える。
- `0017`（完了 2026-12-29）: `--bake-binds`。`volumes` の警告を要素ごとに分け、bind 以外の `volumes`、`--bake-binds` なしの bind、焼き込みで無視する指定の警告を加えた。検討対象 A の対象になる警告の形が変わった。
- `0019`（完了 2026-12-29）: テストコマンドのユーザーを `docker run` 時の `OCICOMPOSE_USER` で上書きする。検討対象 B で `x-ocicompose.user` を外から渡せるようにする場合、ユーザーを決める順序に段が増える。
- `0020`（完了 2026-12-30）: runner イメージの要件をビルド時に検査する。`x-ocicompose.user` を名前で指定した場合の検査を含む。検討対象 B で外から渡した値も、同じ検査の対象になる。0020 の警告（runner イメージの `ENTRYPOINT`）は `--strict` でもエラーにしない。検討対象 A の対象に含めるかは、観点の「対象にする警告の範囲」で決める。
- `0022`（完了 2026-12-30）: 利用者向けの文書。compose ファイルの書き方と build のオプションは docs/compose.md にある。採る方式に応じて、流用の手順をこの文書に書くことになる。
- `0027`（完了 2026-12-30）: `--no-bake-env`。compose ファイルを書き換えずに、`environment` と `env_file` の値を焼き込まないようにする build のオプションである。「書き換えずに流用する」ための手段を build のオプションと `x-ocicompose` のどちらに置くかについて、検討対象 B と同じ問いを含む。
- `0034`（完了 2027-01-01）: `build` だけを書いたサービスで、docker compose がビルドしたイメージ（`<プロジェクト名>-<サービス名>`）を使う。`build` とトップレベルの `name` は対応する項目になり、警告しなくなった。そのため、検討対象 A の対象から `build` と `name` の警告が外れる（`build` は 2027-01-01 のユーザーの判断）。`build` だけを書いたサービスのために `image` を書き足す手間がなくなるので、流用の手段の 1 つでもある。

## 目的

docker compose ですでに使っている compose ファイルを、書き換えずに ocicompose でビルドできるようにする方法を検討し、採る方式を決める。
検討の対象は次の 2 つである。

- 検討対象 A：ビルドの警告を出さない動作。主な対象は未対応のキーの警告（0011）であり、ほかの警告をどこまで含めるかは、観点の「対象にする警告の範囲」で決める。
- 検討対象 B：`x-ocicompose` の設定を、compose ファイルの外から渡す仕組み。

結論が成果物であり、実装は結論に基づいて別の issue で行う。
この issue では、何をどの手順で調べ、どの観点で比べて決めるかを定める。

## 優先度根拠

docs/design.md は、警告して無視する方式を「docker compose で使っている compose.yml をそのまま流用できるようにするため」に選んでいる。
現在の設計では、runner イメージなどの設定を compose ファイルの `x-ocicompose` に書く必要があり、流用する compose ファイルを書き換えることになる。
compose ファイルを書き換える必要があることは、流用という目的に直接関わる。
ただし、`x-ocicompose` を書き足せば、ビルドは通る。未対応のキーは 0011 により警告して無視されるので、`--strict` を付けなければビルドを止めないからである。
また、docker compose は `x-` で始まるキーを拡張として扱うので、書き足したファイルを docker compose でも使い続けられる。
書き換えの必要は残るが、ビルドを通すことと、同じファイルを docker compose と併用することは当面できるので、Medium とする。

## 現状

### `x-ocicompose` の読み取り（`internal/compose/compose.go`）

- `x-ocicompose` は compose ファイルのトップレベルからだけ読む。`(*decoder).project` が `services` と `x-ocicompose` の 2 つのキーを読み、`x-ocicompose` を `(*decoder).xOcicompose` に渡す。
- 解析の結果は `Project.X`（`XOcicompose` 型）に入る。フィールドは `Base`、`User`、`Privileged` の 3 つである。
- `base` と `user` は `(*decoder).optionalString` で読む。null は空文字列になる。`optionalString` は書いたかどうかを `ok` で返すが、`xOcicompose` はその `ok` を捨てる。そのため、`base` を書かない場合、`base: null` と書いた場合、`base: ""` と書いた場合を区別しない。
- `privileged` は `(*decoder).optionalBool` で読む。引用符なしの `true` と `false`（大文字と小文字の変化を含む）だけを受け付け、null は false になる。
- `x-ocicompose` の中の未知のキーは、`x-` で始まるものも含めて、`unknown key %q in x-ocicompose is ignored` で警告する。
- `compose.Load(path string, opts LoadOptions)` と `compose.Parse(data []byte, filename string, opts ParseOptions)` は、1 つの compose ファイルだけを扱う。オプションは変数展開（0016）、bind の焼き込み（0017）、環境変数の値を捨てること（0027）の指定であり、ほかのファイルから `x-ocicompose` の値を受け取る口はない。環境変数の値は、compose ファイルに変数を書いて `--interpolate` を付けた場合にだけ入る。

### build での使い方（`cmd/ocicompose/build.go`）

- `build` は `project.X.Base` が空でなければ runner イメージを取得し、空なら `empty.Image` を使う。docs/design.md の「役割」のとおり、`base` を省略すると runner の `/` が空になり、テストコマンドを実行できない。テストコマンドを実行する用途では、`base` の指定が事実上必須である。
- `spec.Runner` の `User` は `cmp.Or(project.X.User, runnerCfg.Config.User)`、`Privileged` は `project.X.Privileged` である。`User` の値は、サービスのイメージを取得する前に `checkRunner`（`cmd/ocicompose/runner.go`）が runner イメージの `/etc/passwd` と `/etc/group` で解決できるかを検査し、解決できなければ終了コード 2 で終わる（0020）。`base` を省略した場合は、名前のユーザーはエラーになり、数値のユーザーは通る。
- `image.Fetcher` の `BaseDir` は `filepath.Dir(opts.file)` である。`base` に書いた `docker-archive:` の相対パスは、compose ファイルのあるディレクトリを起点に解決する。
- `examples/mysql-redis/compose.yml` と、`e2e/testdata/` の 6 つの compose ファイル（`bake-binds`、`fallback`、`runtime-env`、`stop`、`stop-kill`、`unhealthy`）は、どれも `x-ocicompose.base` を書いている。

### build のオプションと compose ファイルの指定

- `parseBuildArgs` は `-f`、`-t`、`--load`、`-o`、`--platform`、`--pull`、`--interpolate`、`--env-file`、`--bake-binds`、`--no-bake-env`、`--strict` を受け付ける（`--interpolate` と `--env-file` は 0016 で、`--bake-binds` は 0017 で、`--pull` は 0018 で、`--no-bake-env` は 0027 で加えた）。
- `-f` は `flag.String` であり、既定は `compose.yml` である。`-f` を 2 回指定すると、エラーにならずに後の値だけを使う（確かめた）。
- `-f -` は標準入力として扱わない。`build: -: cannot read file: open: no such file or directory` で終了コード 2 になる（確かめた）。
- `compose.yaml`、`docker-compose.yml` などの既定の名前の探索、`compose.override.yml` の自動読み込み、環境変数 `COMPOSE_FILE` は、どれも実装していない。
- 0016 のスコープ外は、`include`（トップレベル）と `extends`（サービス）を、docs/design.md の「対応しない項目」の規則で未対応のキーとして警告して無視するとしている。複数の compose ファイルの合成は、`build` の `-f` が 1 つのファイルだけを読むのでしないとし、流用の方法は 0026 で検討するとしている。
- docs/design.md の「対応しない項目」は、`include` と `extends` を名指ししていないが、「上に挙げた以外の項目」として警告の対象に含む。現行の実装でも、トップレベルの `include` とサービスの `extends` は、未対応のキーとして警告される（確かめた）。複数の compose ファイルの合成には、docs/design.md のどの節も触れていない。

### 警告と `--strict`（0011）

- 警告は `internal/compose` の `Warning`（`File`、`Line`、`Column`、`Path`、`Reason`）であり、`Project.Warnings` に入る。
- `(*decoder).unsupportedKey` が未対応のキーを警告する。`x-` で始まるキーは警告しない。案内は `topLevelHints`（`version`）と `serviceHints`（`ports`、`networks`、`pull_policy`）にある。`build` とトップレベルの `name` は、0034 で対応する項目になったので警告しない。
- 未対応のキーのほかに、`internal/compose` は次のものを警告する（`(*decoder).warnf` を呼ぶ箇所）。どれも docs/design.md の「対応しない項目」と「対応する項目」に書かれている。
  - `x-ocicompose` の中の未知のキー（`(*decoder).xOcicompose`。「`x-ocicompose` の読み取り」を参照）。
  - `depends_on` の `condition: service_completed_successfully`（`(*decoder).dependencyEntry`、`condition %q is not supported by ocicompose and the dependency is ignored; ...`）。その依存は `Service.DependsOn` に入れない。
  - `required: false` で、依存先のサービスがファイルにない依存（`(*decoder).resolveDependencies`、`optional dependency on undefined service %q is ignored`）。その依存は `Service.DependsOn` に入れない。全サービスを読んだあとに確かめるので、`Project.Warnings` ではサービスの警告の後ろに並ぶ。
  - 変数の記法と未定義の変数、YAML 1.2 では真偽値でない値（`internal/compose/interpolate.go`。0016）。
  - サービスの `volumes` の要素（`internal/compose/volumes.go` の `classifyVolume`。0017）。bind 以外の要素と `--bake-binds` なしの bind のほか、`--bake-binds` では、無視する `:ro` と `read_only`、未知の指定、init が起動時に隠すか作り直すターゲットを警告する。
- build は、`--bake-binds` で焼き込めない項目（ソケットなどと、0030 で加えた、名前が `.wh.` で始まるもの）の警告を `scanBinds`（`cmd/ocicompose/build.go`）で作り、`Project.Warnings` の後ろに加えて `reportWarnings` に渡す（0017）。
- build は、runner イメージの `ENTRYPOINT` が空でないことの警告を `warnEntrypoint`（`cmd/ocicompose/runner.go`）で書く（0020）。`Project.Warnings` に入れず、`reportWarnings` も通さないので、`--strict` でもエラーにならない。compose ファイルの位置は持たない。
- 対応するかどうかは、解析の各関数の `switch` が読むキーかどうかで判定する。未対応のキーの一覧は持たない。パッケージのコメントに、その理由を「compose の仕様に項目が増えたときに黙って無視するため」と書いている。
- `reportWarnings` は、`--strict` なしでは各警告を `build: warning: <警告>` の形で書いてビルドを続ける。`--strict` ありでは、すべての警告を `build: <警告>` の形で書き、`the compose file has N warning(s), which are errors with --strict` を返して終了コード 2 で終わる。
- 警告を個別に、または一括で抑止する手段はない。
- docker compose 向けによくある書き方（`version`、`name`、`restart`、`container_name`、`ports`、`networks`、名前付きボリュームの `volumes`、トップレベルの `networks` と `volumes`）を含む 2 サービスの compose ファイルでは、警告が 11 件出た。`version`、`ports`、`networks` の警告にだけ案内が付き、`name`、`restart`、`container_name`、`volumes` には付かない。イメージ内用バイナリを埋め込まずにビルドした CLI で、警告を書いたあとの `init binary is not embedded` で止まるところまで確かめた。この件数は 0017 より前のものである。0017 で、サービスの `volumes` の警告はサービスごとに 1 件から要素ごとに 1 件になり、`--bake-binds` なしの bind の警告には `--bake-binds` の案内が付くようになった。名前付きボリュームの警告には、今も案内が付かない。

### 設定を置く場所についての既存の方針

- docs/design.md の「bind の焼き込み」は、`--bake-binds` を `x-ocicompose` の設定にせずコマンドラインのオプションにした理由を、「`--interpolate` と同じく、ホストのものをイメージに取り込むかどうかをビルドのたびに明示させるため」としている。
- 0027 の `--no-bake-env` も build のオプションであり、名前を `--bake-binds` と対にしている。
- docs/design.md の「実行時にユーザーを変える」は、ユーザーを `OCICOMPOSE_USER`、`x-ocicompose.user`、runner イメージの `USER`、root の順で決める（0019 で実装した）。`x-ocicompose.user` と runner イメージの `USER` は、build が `services.json` の `runner.user` の 1 つの値にまとめる。
  同じ節で、`x-ocicompose.privileged` は `OCICOMPOSE_USER` で上書きできないとしている。理由は「ケーパビリティを残すかどうかはビルド時に決める設定であり、実行時の環境変数で緩められるようにすると、ビルド時の設定の意味がなくなるから」である。この理由が対象にしているのは `docker run` 時の上書きであり、ビルド時に compose ファイル以外から渡すことには触れていない。
- `privileged` の値は `services.json` の `runner.privileged` にだけ残る。統合イメージのラベル（`io.ocicompose.services`、`io.ocicompose.version`、`io.ocicompose.runtime-env.<サービス名>`）には含まれない。
- docs/design.md の「変数展開」と 0016 は、`x-ocicompose` の値も展開の対象にする。0016 は `x-ocicompose.privileged` を展開後に真偽値へ変換しない。

### この環境での docker compose の挙動

確かめた環境は次のとおりである。

- ホスト：Linux x86_64。docker CLI 29.10.1。Docker デーモンは動いていない。
- `docker compose version`：`Docker Compose version v5.8.1`。
- compose-go：v2.17.0。`go version -m /usr/libexec/docker/cli-plugins/docker-compose` の `dep github.com/compose-spec/compose-go/v2 v2.17.0` で特定した。0012 と 0016 が根拠にした docker compose v5.7.1（compose-go v2.16.2）とは版が異なる。
- docker buildx：v0.39.1。

`docker compose config` はデーモンなしで動く。確かめた挙動は次のとおりである。

- 複数の `-f` で `x-ocicompose` を書いた場合、マップはキーごとに合成される。`base` と `user` を書いたファイルに、`privileged: true` だけを書いたファイルを重ねると、3 つのキーがすべて残る。同じキーは後のファイルの値になる。
- 後のファイルに `base: null` と書いても、前のファイルの値が残る。キーを消すには `!reset` を、マップ全体を置き換えるには `!override` を使う。
- `x-` で始まるキーのリストは、重複を除いて連結される（`[a, b]` に `[b, c]` を重ねると `[a, b, c]`）。
- compose-go v2.17.0 の `override/merge.go` の `MergeYaml` は、`x-` で始まるキーに特別な規則を持たない。マップは再帰的に合成し、リストは `appendWithoutDuplicates` で連結し、スカラーは後の値で置き換え、後の値が nil なら前の値を残す。この規則は、上の 3 項目の観察と一致する。
- `x-ocicompose` だけを書いたファイル（`services` なし）も、`-f` で単独でも重ねても受け付ける。単独で渡すと `services: {}` として出力する。
- 別のディレクトリに置いた上書き用のファイルの中の相対パス（`env_file`）は、そのファイルのディレクトリではなく、最初の `-f` のファイルのディレクトリを起点に解決された。
- `-f` を指定しなければ、環境変数 `COMPOSE_FILE` のファイルを読む。区切りは既定で `:`（`os.PathListSeparator`）であり、`COMPOSE_PATH_SEPARATOR` で変えられる。`COMPOSE_FILE` は `.env` に書いても効く。`-f` を指定すると `COMPOSE_FILE` は使わない。
- `-f` も `COMPOSE_FILE` もなければ、`compose.yaml`、`compose.yml`、`docker-compose.yml`、`docker-compose.yaml` の順に探し（compose-go の `cli.DefaultFileNames`）、`compose.override.yml` など 4 つの名前の上書き用のファイル（`cli.DefaultOverrideFileNames`）があれば自動で重ねる。`-f` を指定すると自動では重ねない。
- `docker compose config` の既定の出力は、次のように入力と形が変わる。
  - トップレベルに `name` を加える。トップレベルの `networks.default` と、サービスの `networks: default: null` を加える（`--no-normalize` で消える）。
  - `ports` を長い書式にする。
  - 変数を展開する（`--no-interpolate` で止まる）。未定義の変数は空文字列にして警告する。
  - `env_file` のファイルを読み、その値を `environment` に入れて `env_file` を消す（`--no-env-resolution` か `--no-interpolate` で止まる）。
  - 相対パスを絶対パスにする（`--no-path-resolution` で止まる）。
  - `profiles` で有効にしていないサービスを出力しない。
  - `-f -` で標準入力から読める。
- `name`、トップレベルの `networks`、サービスの `networks` の行の数は、既定で 3、`--no-normalize` で 1（`name` だけ）、`--no-interpolate` で 3、`--no-normalize --no-interpolate` で 0 だった。
- `docker compose config` の出力を ocicompose の `build -f` に渡すと、既定の出力では `name`、トップレベルの `networks`、`services.db.networks`、`services.db.ports` の 4 件、`--no-normalize` の出力では `name` と `services.db.ports` の 2 件が警告になった。`user: 1000:1000`（引用符なしで出力される）は文字列として読めた。
  - 0034 のあとの main（`0ca9065`）では `name` を警告しない。`ports` を書いたサービス `db` だけの compose ファイルの出力で確かめると、既定では `networks`、`services.db.networks`、`services.db.ports` の 3 件、`--no-normalize` では `services.db.ports` の 1 件になった（2027-01-01 に確かめた）。
- docker buildx bake は、compose ファイルを読み、サービスの `build` の `x-bake` を設定として使う。HCL のファイルを `-f` で重ね、`--set` で値を上書きできる。`docker buildx bake --print -f compose.yml -f override.hcl --set app.args.A=1` で、3 つの出どころの値が合成されることを確かめた。

確かめていないことは次のとおりである。

- 複数の `-f` で、変数展開とファイルの合成のどちらが先か。compose-go の `loader/loader.go` では、ファイルごとの処理のあとに `override.Merge` を呼ぶ箇所があるが、全体の流れは読んでいない。
- macOS と Docker Desktop の docker compose で同じ結果になるか。

## 設計方針

### 調査の進め方

調査は次の 4 段で進める。

1. docker compose の挙動を確かめる。「現状」で確かめた事実も、調査の時点の環境で実行し直す。`## 解決方法` に再現できる形（ファイル、コマンド、出力）で残すためである。
2. 検討対象 A と B のそれぞれについて、下に挙げる案を、下に挙げる観点で比べる。比べた結果は案と観点の表にし、各欄に評価と一行の理由を書く。
3. 検討対象ごとに採る方式を 1 つ決め、採らなかった案とその理由を書く。複数の案を組み合わせてもよい。結論は「現状のまま変えない」でもよく、その場合も比べた結果と理由を書く。
4. 結論をユーザーに示して承認を得たあと、docs/design.md と後続の issue に反映する（「結論の反映」を参照）。

試作のコードを書いて確かめる場合は、リポジトリの外に置き、コミットしない。
この issue ではコードを変えないためである。

### 確かめる docker compose の挙動

次の項目を確かめる。各項目について、使った compose ファイルの中身、コマンド、出力を `## 解決方法` に残す。

- D1 複数の `-f` での `x-ocicompose` の合成：キーごとの合成、同じキーの上書き、後のファイルの null、`!reset`、`!override`、`x-` で始まるキーのリスト。docker compose が `x-ocicompose` の値の型を検査しないこと（`privileged: "yes"` のような値を受け付けるか）も確かめる。
  - 手順：`compose.yml`（`x-ocicompose` に `base` と `user`）と、上書き用のファイルを組み合わせを変えて用意し、`docker compose -f compose.yml -f <上書き用> config --no-normalize --no-interpolate` の `x-ocicompose` を比べる。
- D2 上書き用のファイルの相対パスの起点：別のディレクトリに置いた上書き用のファイルに `env_file` と bind の `volumes` を書き、`config --no-interpolate` の出力の絶対パスで起点を確かめる。`x-` で始まるキーの値（例：`base: docker-archive:./runner.tar`）は、docker compose にとってパスではないので解決されないことも確かめる。
- D3 `COMPOSE_FILE` と `COMPOSE_PATH_SEPARATOR`：シェルの環境変数と `.env` のそれぞれに書いた場合、`-f` と同時に指定した場合、`--project-directory` を指定した場合。
- D4 既定の名前と上書き用のファイルの自動読み込み：`-f` なしで `compose.yaml` と `compose.override.yml` を置いた場合と、`-f compose.yml` を指定した場合。
- D5 変数展開とファイルの合成の順序：上書き用のファイルに `${VAR}` を書き、`.env` と `--env-file` のどちらから値を取るか、展開してから合成するか。compose-go v2.17.0 の `loader/loader.go` の `loadYamlModel` と `loadYamlFile` を読んで根拠にする。0016 の `x-ocicompose` の展開と照らし合わせるためである。
- D6 `docker compose config` の出力：既定、`--no-normalize`、`--no-interpolate`、`--no-env-resolution`、`--no-path-resolution`、`--format json` とその組み合わせ、`--profile`。各出力を ocicompose の `build -f` に渡し、警告の件数と内容、`services.json` に入る値（`environment` の値、値なしの変数、`env_file`、相対パス）が、元の compose ファイルを直接渡した場合と変わるかを比べる。`services.json` の比較には、イメージ内用バイナリを埋め込んだ CLI（`make build`）と `docker-archive:` の入力を使う。Docker デーモンなしでビルドできるからである。
- D7 確かめた環境：`docker compose version`、`go version -m` で読んだ compose-go の版、ホストの OS とアーキテクチャ。macOS の Docker Desktop で確かめられる場合は、D1 と D6 だけでも確かめ、結果が一致するかを書く。

### 検討対象 A：ビルドの警告を出さない動作

案を比べる前に、警告を出さない動作の必要性を、次の手順で確かめる。

- 代表的な compose ファイルで、警告の件数と種類を数える。対象は、`examples/mysql-redis/compose.yml`、「現状」の 11 件の警告が出たファイル、D6 の `docker compose config` の出力の 3 種類とする。0016 と 0017 が完了したので、変数の記法を含むファイルと名前付きボリュームを含むファイルも加える。
- 警告を次の 3 つに分類する。分類ごとに、警告を出さないことの是非を判断する。
  - 分類 1：ocicompose では意味を持たず、無視すれば docker compose と同じ結果になるもの（例：`restart`、`container_name`、`version`。トップレベルの `name` は 0034 から警告しない）。
  - 分類 2：無視すると、docker compose と動作が変わりうるもの（例：名前付きボリュームの `volumes`、`tmpfs`、`profiles`、`ports`）。`profiles` は、docker compose では有効にしないサービスを起動しないが、ocicompose はすべてのサービスを入れるので、ここに入る。
  - 分類 3：書き損じの疑いがあるもの（`x-ocicompose` の中の未知のキー、依存先がない `required: false` の依存）。
- 警告を消したい理由として、次のどれが成り立つかを、件数と出力の形から判断する。CI のログでほかの出力が埋もれる、利用者が警告に慣れて読まなくなる、`--strict` を使いたいが分類 1 の警告で止まる。

比べる案は次のとおりである。オプション名は例であり、名前は結論で決める。

- A1：現状のまま。警告を出し、抑止する手段を設けない。
- A2：すべての警告を抑止するオプション（例：`--no-warnings`）。
- A3：キーの位置を指定して抑止するオプション（例：`--ignore 'services.*.ports'`）。
- A4：分類 1 のキーを、ocicompose が既定で警告しない。ocicompose が「意味を持たないキー」の一覧を持つ。
- A5：警告は出すが、同じキーの警告をまとめて 1 行にする（例：`"ports" is ignored in 2 services: cache, db`）。件数を減らして読みやすくする案であり、無視はしない。
- A6：抑止する一覧を `x-ocicompose` に書く。compose ファイルを書き換えることになるが、検討対象 B で外から渡せるなら、書き換えずに使える。

比べる観点は次のとおりである。

- 書き損じを見逃さないか。0011 の目的（設定が効いていないことに気付ける）を損なわないか。分類 3 を抑止の対象から外せるか。
- `--strict` との関係。抑止した警告を `--strict` でもエラーにしないのか。`--strict` と同時に指定できるのか。
- 分類 2 の警告を抑止した場合に、docker compose との動作の差に利用者が気付けるか。
- compose の仕様に項目が増えたときの動作。0011 が未対応のキーの一覧を持たない理由と矛盾しないか（特に A4）。
- 対象にする警告の範囲。未対応のキーの警告だけか、`internal/compose` のほかの警告（`x-ocicompose` の中の未知のキー、未対応の `condition`、依存先がない `required: false` の依存）、0016 の変数の記法と未定義の変数の警告、0017 の `volumes` の警告、0020 の runner イメージの検査の警告を含むか。
- 0027 との整合。0027 では、`--no-bake-env` を付けたときに `environment` と `env_file` の値の変数の記法を警告しない（リスト形式の `environment` の名前の部分に書いた記法は警告する）。値を捨てるので記法が結果に影響しないためである。結果に影響しない警告を出さないという考え方を、検討対象 A でも使うか。
- 実装の大きさ。`Warning` に分類を持たせる必要があるか、`reportWarnings` の変更だけで済むか。

### 検討対象 B：`x-ocicompose` を compose ファイルの外から渡す仕組み

比べる案は次のとおりである。オプション名と環境変数の名前は例であり、名前は結論で決める。

- B1：build のオプション。`x-ocicompose` の項目ごとに設ける（例：`--base`、`--user`、`--privileged`）。
- B2：ocicompose が `-f` を複数回受け付け、docker compose と同じ規則（D1 から D5 で確かめた規則）でファイルを合成する。合成の対象は compose ファイル全体である。
- B3：ocicompose 専用のファイルを別のオプションで渡す（例：`--x-ocicompose-file ocicompose.yml`）。ファイルには `x-ocicompose` だけを書き、その値だけを compose ファイルの `x-ocicompose` に重ねる。ファイルの形を docker compose の上書き用のファイルと同じにすれば、docker compose の `-f` にも渡せる（`x-ocicompose` だけのファイルを docker compose が受け付けることは確かめた）。
- B4：ビルド時の環境変数（例：`OCICOMPOSE_BASE`）。
- B5：`COMPOSE_FILE` を読み、B2 と同じく合成する。
- B6：ocicompose は変えず、`docker compose -f compose.yml -f ocicompose.yml config` の出力を一時ファイルに書いて `build -f` に渡す運用を、文書で案内する。D6 の結果によっては、`-f -` で標準入力から読むことを加える案も含める。
- B7：現状のまま。`x-ocicompose` を compose ファイルに書き足す。

比べる観点は次のとおりである。

- 元の compose ファイルを変えずに済むか。docker compose 側に影響しないか（docker compose で同じファイルを使い続けられるか）。
- 優先順位が明確か。compose ファイルの `x-ocicompose` と外から渡した値の両方がある場合に、どちらを使うか。外から渡した値で、compose ファイルの値を消せるか（現状の `optionalString` は、書かない、null、空文字列を区別しない）。
- 相対パスの起点。外から渡した `base` に `docker-archive:` の相対パスを書いた場合に、作業ディレクトリ、compose ファイルのディレクトリ、外から渡したファイルのディレクトリのどれを起点にするか。D2 の docker compose の規則と、現状の `Fetcher.BaseDir` の扱いと比べる。
- `privileged` を外から渡せるようにするか。docs/design.md が禁じているのは `docker run` 時の上書きであり、ビルド時の指定は対象外であることを前提に、次を判断する。
  - コマンドラインで指定した `privileged` は compose ファイルに残らないので、どのイメージが `privileged` かが分かりにくくなる。ビルドのログや統合イメージのラベルに残す必要があるか。
  - `--interpolate` と `--bake-binds` と同じく「ビルドのたびに明示させる」設定として扱えるか。
- 0016 の変数展開との関係。外から渡した値を展開の対象にするか。B1 と B4 の値はシェルが展開済みである。B2、B3、B5 のファイルを compose ファイルと同じ規則で展開するのが自然かを、D5 の docker compose の順序と比べて判断する。`--interpolate` なしの変数の記法の警告を、外から渡したファイルにも出すか。
- 0019 との役割の分担。ユーザーを決める順序に、外から渡した値をどこに入れるか（例：`OCICOMPOSE_USER`、外から渡した値、`x-ocicompose.user`、runner イメージの `USER`、root）。0019 の `OCICOMPOSE_USER` がある場合にも、ビルド時に `user` を外から渡す必要が残るか。
- 0020 の検査との関係。外から渡した `user` も同じく検査する。エラーと警告の位置（`File`、`Line`）を、コマンドラインの値や環境変数でどう表すか。
- 0027 と、ほかの build のオプションとの一貫性。「書き換えずに流用する」ための手段を、build のオプションとファイルのどちらに置くかの線引き。
- `x-ocicompose` に項目が増えたときの拡張のしやすさ（B1 は項目ごとにオプションが増える）。
- docker compose の利用者にとっての分かりやすさ。docker compose の `-f`、`COMPOSE_FILE`、上書き用のファイルの慣習、docker buildx bake の `-f` と `--set` との近さ。
- B2 と B5 では、合成の実装。0016 は、`build` の `-f` が 1 つのファイルだけを読むことを理由に複数の compose ファイルの合成をしないとしているので、B2 か B5 を採る場合はその前提が変わり、0016 のスコープ外と docs/design.md の書き直しが要る（「結論の反映」を参照）。合成を自前で実装するか、compose-go の `override` パッケージを使うかと、その依存の大きさ（compose-go は 0016 で `go.mod` に入る）。
- B6 では、D6 で確かめた `config` の出力の変化が、ocicompose の設計の前提を崩さないか。特に、既定の出力は変数を展開し、`env_file` の値を `environment` に入れる。そのため、`--interpolate` を既定で無効にした理由（ビルドを実行したシェルの環境変数を意図せず焼き込まない）と、`env_file` の値なしの行を起動時の環境変数から取る規則（0015）が、そのままでは成り立たない。
- 実装の大きさと、テストのしやすさ。

### `## 解決方法` の構成

`## 解決方法` は次の構成にする。

1. 確かめた環境と版（D7）。
2. 確かめた docker compose の挙動。D1 から D6 の項目ごとに「挙動」「根拠（ファイル、コマンド、出力、compose-go の該当箇所）」を書く。
3. 検討対象 A：警告の件数と分類、必要性の判断、案と観点の表、採る方式、採らなかった案とその理由。
4. 検討対象 B：案と観点の表、採る方式（優先順位、相対パスの起点、`privileged` の扱い、変数展開の扱い、0019 の順序を含む）、採らなかった案とその理由。
5. 反映したもの（docs/design.md の節、起票した issue、更新した関連 issue）。

### 結論の反映

- 結論は、反映の前にユーザーに示して承認を得る。調査の issue の結論は設計の方針を決めるものであり、issues-workflow の G2 と同じく方針の確定に当たるためである。
- docs/design.md への反映はこの issue で行う。後続の実装の issue が docs/design.md を根拠にできるようにするためである。docs/design.md は、`--pull` や `--bake-binds` を実装の前から記述していたので、実装より先に書くことと矛盾しない。反映する節の候補は次のとおりである。
  - 検討対象 A：「対応しない項目」。オプションを加えるなら「ホスト用 CLI」の書式とオプションの説明。
  - 検討対象 B：「x-ocicompose」。外から渡す手段と優先順位を書く。オプションを加えるなら「ホスト用 CLI」。`user` を外から渡すなら「実行時にユーザーを変える」の順序。`privileged` の扱いを決めたら同じ節の理由の段落。
  - どちらか一方でも方式を変える場合は、「決定事項」の表に行を加え、「試作から変える点」に作業単位を加える。
  - 複数の compose ファイルの合成は、B2 か B5 を採るかどうかによらず、扱いを「対応しない項目」か「x-ocicompose」に書く。B2 か B5 を採る場合は、合成の規則も書く。docs/design.md は合成に触れておらず、0016 のスコープ外は、合成をしない理由を `build` の `-f` が 1 つのファイルだけを読むという実装の事実に置いているだけなので、設計としての扱いを docs/design.md に置くためである。
- 実装が要る場合は、検討対象ごとに実装の issue を起票する（category は `add` か `change`）。issue には、この issue の `## 解決方法` を根拠として参照し、`## 関連 issue` に `0026` を書く。起票は issues-workflow の G1 に従う。
- 関連 issue は、次のとおり更新する。事実の追随だけなら refresh、設計方針が変わるなら polish とし、polish はユーザーの承認を得る。
  - `0016`：スコープ外の「0026 で検討する」と、複数の compose ファイルの合成の記述を、結論に合わせて書き換える。外から渡した値を展開する場合は、設計方針に加える。
  - `0019`：`user` を外から渡す場合は、ユーザーを決める順序を書き換える。
  - `0020`：外から渡した値の検査と、エラーの位置の表し方を加える。検討対象 A の範囲に 0020 の警告を含める場合は、その扱いを加える。
  - `0022`：流用の手順を、0022 で作った docs/compose.md に加える。
  - `0027`：検討対象 A の結論が、`--no-bake-env` を付けたときの変数の記法の警告の扱いに影響する場合に更新する。
- CODEBASE.md と CHANGELOG.md は変更しない。この issue はソフトウェアの動作を変えないためである。変更履歴は、実装の issue で書く。

## スコープ外

- 結論に基づく実装。後続の issue で行う。
- 変数展開（0016）、bind の焼き込み（0017）、`environment` の値を焼き込まない動作（0027）そのもの。この issue では、検討対象 A と B に関わる範囲だけを扱う。
- `include` と `extends` への対応。どちらも compose ファイルを分ける仕組みであり、`x-ocicompose` を外から渡すことや警告の抑止とは別の問題だからである。現行どおり未対応のキーとして警告する。
- ocicompose の `-f` の既定の名前を、docker compose と同じく `compose.yaml` などから探すようにすること。書き換えずに流用することには関わるが、compose ファイルの中身ではなく指定の手間の問題であり、`-f` を書けば回避できる。必要なら別の issue にする。

## テスト方針

- 調査の issue なので、コードもテストも追加しない。`make check` と `make e2e` は実行しない。
- docker compose の挙動は、確かめた環境（D7）と、使ったファイル、コマンド、出力を `## 解決方法` に残し、同じ版の docker compose で再現できるようにする。
- ocicompose の動作（警告の件数、`services.json` の値）を確かめる場合は、確かめたコミットのハッシュと、ビルドの手順（`make build`）を書く。

## 完了条件

- D1 から D7 のそれぞれについて、挙動と根拠（ファイル、コマンド、出力）を `## 解決方法` に書いている。確かめられなかった項目は、確かめていないと書いている。
- 検討対象 A について、警告の件数と分類、必要性の判断、案と観点の表、採る方式、採らなかった案とその理由を `## 解決方法` に書いている。
- 検討対象 B について、案と観点の表、採る方式（優先順位、相対パスの起点、`privileged` の扱い、変数展開の扱い、0019 の順序を含む）、採らなかった案とその理由を `## 解決方法` に書いている。
- 結論をユーザーに示し、承認を得ている。
- docs/design.md を、「結論の反映」のとおりに更新している。
- 実装が要る場合は、実装の issue を起票している。
- 0016、0019、0020、0022、0027 のうち結論の影響を受けるものを、refresh または polish している。
- CODEBASE.md と CHANGELOG.md を変更していない。

## 解決方法
