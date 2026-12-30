# build に compose の環境変数の値を焼き込まない --no-bake-env を加える

- Priority: Low
- Created: 2026-11-30
- Completed: 2026-12-30
- Model: Opus 5.5
- Branch: feature/add-no-bake-env
- Polished: 2026-12-20
- Refreshed: 2026-12-30

## 前提となる issue

- `0013`（完了 2026-11-24）: `env_file` のファイルから変数名を読むため。
- `0015`（完了 2026-12-04）: 値なしの変数を起動時のコンテナの環境変数から渡す仕組み（`spec.Service.RuntimeEnv`、init での適用、`exec` のファイル、一覧のラベル、ビルドのログ）を使うため。

## 関連 issue

- `0016`（完了 2026-12-28）: 変数展開。このオプションを付けると `environment` と `env_file` の値を捨てるので、それらの値の展開と、変数の記法の警告が要らなくなる。組み合わせたときの動作と、0016 と 0027 のどちらで実装するかは、設計方針の「`--interpolate` との組み合わせ」で定める。
- `0017`（完了 2026-12-29）: `--bake-binds`。このオプションの名前は `--bake-binds` と対にした（設計方針の「`--no-bake-env` の名前と書式」）。どちらも `build` のオプションと `servicesOf` の引数を変える。0017 が先に完了したので、この issue が 0017 の変更に合わせる。
- `0022`（open）: 利用者向けの文書。このオプションの使い方と、起動時に渡すべき変数の確かめ方を書く。

## 目的

`build` に `--no-bake-env` を加える。
このオプションを付けると、compose ファイルの `environment` と `env_file` に書いたすべての変数を値なしとして扱い、値を統合イメージに焼き込まない。
変数の値は、すべて起動時のコンテナの環境変数から取る（0015）。

docker compose 向けに書いた compose.yml には、パスワードなどの値を `environment` や `env_file` に書いたものがある（例：`examples/mysql-redis/compose.yml` の `MYSQL_ROOT_PASSWORD: root`）。
このオプションを使えば、compose.yml を書き換えずに、それらの値をイメージに入れずにビルドできる。

## 優先度根拠

compose.yml で変数を値なしに書けば、同じことを変数ごとに実現できる。
このオプションは、compose.yml を書き換えたくない場合の手段なので、Low とする。

## 現状

build の引数（`cmd/ocicompose/build.go`）：

- `parseBuildArgs` は `-f`、`-t`、`--load`、`-o`、`--platform`、`--pull`、`--interpolate`、`--env-file`、`--bake-binds`、`--strict` を受け付け、結果を `buildOptions` に入れる。真偽値のオプションは `fs.Bool` で定義している。
- `buildUsage` の書式の行は `ocicompose build [-f compose.yml] -t <tag> (--load | -o <file.tar>) [--platform linux/<arch>] [--pull missing|always|never] [--interpolate] [--env-file <path>]... [--bake-binds] [--strict]` である。
- `build` は `compose.Load(opts.file, loadOpts)` を呼び、`scanBinds` で bind のソースを走査し（0017）、`reportWarnings` で警告を書いてから、イメージを取得する。取得したあとに `servicesOf(ctx, project, images, bakes, workDir, log)` で起動設定を作り、`reportRuntimeEnv(s.Services, log)` を呼ぶ。

サービスの環境変数（`cmd/ocicompose/service.go`）：

- `serviceSpec(svc, cfg)` は `serviceEnv(cfg.Env, svc.EnvFileVars, svc.Environment)` の結果を `spec.Service` の `Env` と `RuntimeEnv` に入れる。
- `serviceEnv` は 2 段で合成する。
  1. `env_file` の変数を読んだ順に並べ、`environment` の変数を書いた順に重ねる。同じ名前の変数は、最初に現れた位置で値を置き換える。値なしの変数（`Value` が nil）も、値のある変数と同じく置き換える。
  2. 1 の結果をイメージの `ENV` に重ねる。値なしの変数は `Env` に加えず、イメージの `ENV` に同じ名前があればその値を残す。
- `serviceEnv` が返す `runtimeEnv` は、1 の結果のうち値なしの変数の名前を、1 の結果の順（最初に現れた順）に並べたものである。イメージの `ENV` に同じ名前があっても含める。値なしの変数がなければ nil である。
- `serviceEnv` は引数のスライスを書き換えない（`TestServiceEnvDoesNotModifyImage`）。

ビルドのログとラベル：

- `reportRuntimeEnv`（`cmd/ocicompose/build.go`）は、`RuntimeEnv` が空でないサービスごとに `service <サービス名>: environment variables taken from the container at startup: <名前>, <名前>` を 1 行書く。
- `servicesOf` は `spec.Service` の `RuntimeEnv` を `image.AssembledService` の `RuntimeEnv` に渡す。`image.Assemble`（`internal/image/assemble.go`）は、`RuntimeEnv` が空でないサービスごとに、ラベル `io.ocicompose.runtime-env.<サービス名>` を付ける。ラベルの名前の接頭辞は `LabelRuntimeEnvPrefix`、値は名前をカンマでつないだ文字列である。runner イメージのラベルのうち、`LabelRuntimeEnvPrefix` で始まるものは消す。

compose の解析（`internal/compose/`）：

- `Service.Environment` は `[]EnvVar` で、ファイルに書いた順に並ぶ。リスト形式は最初の `=` で名前と値に分け、`=` のない要素は `Value` が nil になる。マップ形式は null が nil、`""` が空文字列である。リスト形式で同じ名前を 2 回書くとエラーになる（`decoder.environment`）。名前は空でなく `=` を含まない。
- `Service.EnvFileVars` は `[]EnvFileVar` で、`Load` の `loadEnvFiles` が `EnvFiles` の宣言の順に、各ファイルの中では定義の順に入れる。同じ名前を 1 つにまとめない。`=` を含まない行は `Value` が nil である。
- `readEnvFile` は、`required: false` のファイルが存在しなければ、警告せずに変数を返さない。存在しないこと以外の理由で読めない場合と、ファイルの中身の誤りは、`required` によらずエラーにする。
- `compose.Load(path, LoadOptions)` は、`LoadOptions.Interpolate` が true なら compose ファイルと `env_file` の値を展開し、false なら展開せずに変数の記法を警告する（0016、完了 2026-12-28）。0016 が先に完了したので、「`--interpolate` との組み合わせ」はこの issue が実装する。`LoadOptions` に `DiscardEnvValues` はまだない。

起動設定と init：

- `spec.Service.RuntimeEnv`（`internal/spec/spec.go`）は JSON の `runtimeEnv` で、空なら書き出さない。`Marshal` と `Decode` は、空の名前、`=` を含む名前、同じサービスの中での重複をエラーにする。コメントは「compose に値なしで書いた変数の名前である」としている。
- init の `applyRuntimeEnv`（`internal/supervisor/supervisor.go`）は、`RuntimeEnv` の名前のうちコンテナの環境変数で定義されているものを、`Env` の同じ名前の位置で置き換えるか末尾に加える。定義されていないものは加えず、`Env` に同じ名前があればその値が残る。
- `exec` の `execEnv`（`internal/runner/runner.go`）は、init が環境変数のファイルを書く前に呼ばれた場合、`RuntimeEnv` が空でないサービスでは終了コード 126 で終わる。
- init が読むコンテナの環境変数は、統合イメージの `ENV`（runner イメージの `ENV` を引き継いだもの）、`docker run -e` の値、Docker と runc が加える変数である。
  - moby v28.5.2 の `Container.CreateDaemonEnvironment` は、`PATH`（既定のパス）と `HOSTNAME`（コンテナのホスト名）を、tty を割り当てた場合（`docker run -t`）は `TERM=xterm` も並べ、統合イメージの `ENV` と `-e` の値で同じ名前の値を置き換える（`ReplaceOrAppendEnvValues`）。そのため、`PATH` と `HOSTNAME` は必ず定義され、統合イメージの `ENV` か `-e` にあればその値、なければ Docker の値になる。`TERM` も、tty を割り当てた場合は同じである。
  - runc v1.3.0 の `prepareEnv` は、`HOME` がないか空なら、プロセスのユーザーのホームディレクトリを `/etc/passwd` から加える（エントリがなければ `/`）。そのため、`HOME` は必ず定義される。
  - どちらもソースで確かめた。2026-12-20 に `docker run --rm busybox env`（tty なし）を実行し、`PATH`、`HOSTNAME`、`HOME` が入ることを確かめた。

文書と E2E テスト：

- docs/design.md の「ホスト用 CLI」の書式は `... [--bake-binds] [--strict]` で、`--no-bake-env` はない。
- docs/design.md の「起動時の環境変数」は、値なしの変数を 3 つの書き方で定め、`--interpolate` による変数展開とは互いに独立していると書いている。
- `e2e/testdata/` には、ディレクトリごとに `compose.yml` を 1 つ置いている（`bake-binds/`、`fallback/`、`pull/`、`runner-user/`、`runner-user-privileged/`、`runtime-env/`、`stop/`、`stop-kill/`、`unhealthy/`）。`env_file` のファイルを置いたディレクトリはない。
- `e2e/e2e_test.go` の `buildImage(t, composeFile, name)` は、`build -f <composeFile> -t <tag> --load` だけを実行する。ほかのオプションは、0017 が加えた `buildImageWithLog(t, composeFile, name, extraArgs...)` で渡せる。

## 設計方針

### `--no-bake-env` の名前と書式

- `build` に `--no-bake-env`（真偽値）を加える。既定では付けない。`buildOptions` に `noBakeEnv bool` を加える。
- `buildUsage` の書式の行は `ocicompose build [-f compose.yml] -t <tag> (--load | -o <file.tar>) [--platform linux/<arch>] [--pull missing|always|never] [--interpolate] [--env-file <path>]... [--bake-binds] [--no-bake-env] [--strict]` にする。説明の行は `--no-bake-env         do not bake the values of environment and env_file; take them from the container at startup` とし、`--strict` の行の前に置く。
- docs/design.md の書式は `... [--bake-binds] [--no-bake-env] [--strict]` にする。`--bake-binds` と同じく、イメージに何を残すかをビルドのたびに明示させるため、`x-ocicompose` の設定にはしない。
- オプション名は、`--bake-binds`（ホストのファイルを焼き込む）と対になる名前にした。

### 値を捨てる処理

- 値を捨てるのは `cmd/ocicompose` であり、`internal/compose` は変えない。CODEBASE.md の約束どおり、`compose.Project` は compose ファイルと `env_file` のファイルに書かれた値だけを表すためである。
- `servicesOf` と `serviceSpec` に引数 `noBakeEnv bool` を加える。`serviceSpec` は、`noBakeEnv` が true なら、`svc.EnvFileVars` と `svc.Environment` の写しを作り、すべての要素の `Value` を nil にしてから `serviceEnv` に渡す。`svc` は書き換えない。
- `serviceEnv` は変えない。合成の規則（同じ名前の重複の除去、順序、イメージの `ENV` との重ね方）を 0015 と同じにするためである。`noBakeEnv` が true のときの結果は次のとおりになる。
  - `RuntimeEnv` は、`env_file` の変数を読んだ順、続いて `environment` の変数を書いた順に並べ、同じ名前は最初に現れた位置に 1 回だけ置く。たとえば `env_file` が `A`、`B`、`environment` が `B`、`C` なら、`RuntimeEnv` は `A`、`B`、`C` である。
  - 空文字列の値（`environment` の `- A=` と `A: ""`、`env_file` の `A=`）も捨てる。起動時に `docker run -e A=` で渡さなければ、サービスに `A` は渡らない。
  - `Env` は、イメージの `ENV` だけになる。
- 捨てる範囲は、`environment` と `env_file` の値だけである。`image`、`command`、`entrypoint`、`user`、`working_dir`、`healthcheck`、`x-ocicompose` は変えない。

### `env_file` のファイルの読み込み

- `env_file` のファイルは、変数名を得るためにこれまでどおり読む。`Load` を変えないので、次の動作も変わらない。
  - `required: true`（既定）のファイルがなければエラーにする。
  - 存在しないこと以外の理由で読めないファイルと、中身の誤りは、`required` によらずエラーにする。
  - `required: false` のファイルがなければ、警告せずに読み飛ばす。そのファイルに書くはずだった変数は `RuntimeEnv` に入らないので、起動時に `-e` で渡してもサービスに渡らない。利用者は、その変数がビルドのログの一覧と一覧のラベルに出ないことで、サービスに渡らないことを確かめられる。

### サービスのイメージの `ENV` と起動時に定義済みの変数

- サービスのイメージの `ENV` は焼き込む。compose ファイルではなくサービスのイメージの設定であり、`PATH` など起動に要る値を含むためである。
- compose に書いた変数と同じ名前の変数がイメージの `ENV` にあれば、0015 の規則のとおりに扱う。名前は `RuntimeEnv` に入り、`Env` にはイメージの値が残る。起動時に定義されていればその値で置き換え、定義されていなければイメージの値をサービスに渡す。compose に書いた値は使わない。
- 起動時のコンテナの環境変数には、runner イメージの `ENV` と、`PATH`、`HOSTNAME`、`HOME` が必ず含まれ、tty を割り当てた場合は `TERM` も含まれる（「現状」）。`-e` で渡さなければ、`PATH`、`HOSTNAME`、`HOME`、`TERM` の値は、統合イメージの `ENV`（runner イメージの `ENV` を引き継いだもの）にあればその値、なければ Docker と runc が加える値である。そのため、compose に `PATH` や `HOME` を書いたサービスは、このオプションを付けると、`-e` で渡さなくてもコンテナの値（runner イメージの `PATH` など）を受け取る。この動作は 0015 で値なしに書いた変数と同じであり、このオプションでは変えない。docs/design.md にこの動作を書く（「文書とコメントの更新」）。

### ビルドのログとラベル

- `reportRuntimeEnv` は変えない。このオプションを付けると、`environment` か `env_file` に変数を 1 つでも書いたサービスでは、すべての名前が `service <サービス名>: environment variables taken from the container at startup: ...` の行に出る。変数を書かなかったサービスでは、これまでどおり行を出さない。
- 一覧のラベル `io.ocicompose.runtime-env.<サービス名>` も変えない。同じ名前の一覧が付く。
- このオプションを付けたことを示す行やラベルは加えない。起動時に渡すべき変数は、既存の行とラベルで確かめられるためである。

### init、`exec`、`services.json` の動作

- init、`exec`、`services.json` の形式は変えない。`SchemaVersion` も上げない。
- `RuntimeEnv` が空でないサービスが増えるので、init が環境変数のファイルを書く前に `exec` を実行すると、終了コード 126 で終わるサービスが増える。0015 で決めた動作のままである。

### `--interpolate` との組み合わせ

組み合わせたときの動作をこの節で定める。0016 もこれを採ると決めた（0016 の「関連 issue」の 0027 の項目）。
0016 と 0027 のうち後に実装するほうが、次のとおりに実装する。0027 を先に実装する場合は、`--interpolate` がないので、0027 ではここに書くことを実装しない。

- `compose.LoadOptions` に `DiscardEnvValues bool` を加える。build は `--no-bake-env` の値を渡す。`DiscardEnvValues` が true でも、`Project` の `Environment` と `EnvFileVars` には、これまでどおり書かれた値を入れる。値を捨てるのは build である。`DiscardEnvValues` が true のとき、`compose` パッケージは次のとおりに扱う。
  - `environment` のマップ形式の値と、リスト形式の要素の最初の `=` より後ろを、展開しない。`--interpolate` なしの変数の記法の警告もしない。値を捨てるので、記法が結果に影響しないためである。`${VAR:?message}` のエラーも出さない。パスワードを `${PASSWORD:?...}` で必須にした compose.yml を、ビルドする環境にパスワードを置かずにビルドできるようにするためである。
  - `env_file` の値を展開せず、変数の記法の警告もしない。
  - リスト形式の要素の名前の部分（最初の `=` より前、`=` がなければ要素全体）は、`--interpolate` を付けたときに `$` を含めばエラーにする。展開しないと、名前が docker compose と一致しないためである。docker compose はリスト形式の要素を展開してから名前と値に分ける（docker compose v5.8.1 の `docker compose config` で、`- ${P}_HOST=x` が `DB_HOST` になることを確かめた）。エラーの位置は要素、理由は `variable name "<名前>" contains "$", but environment is not interpolated with --no-bake-env` とし、build は終了コード 2 で終わる。`--interpolate` なしでは、0016 の変数の記法の警告を、名前の部分にだけ適用する。
  - マップ形式のキーは、0016 のとおり展開しない。docker compose もキーを展開しない（同じく `docker compose config` で確かめた）。
  - アンカーで共有したノードは、`environment` 以外の位置からたどった場合は 0016 のとおり展開する。展開した値は、`environment` の位置では捨てる。
- `image`、`command` など、ほかの項目の展開と警告は変えない。
- `Project.InterpolatedVars` には、捨てた値だけに現れた変数の名前を含めない。展開していないためである。
- docs/design.md の「変数展開」と「起動時の環境変数」に、この組み合わせを書く。「起動時の環境変数」の「`--interpolate` による変数展開とは、互いに独立している」の段落は、`--no-bake-env` を付けた場合は `${MYSQL_ROOT_PASSWORD}` と書いても値を焼き込まないことを加えて書き直す。

### 文書とコメントの更新

- docs/design.md の「ホスト用 CLI」の書式に `[--no-bake-env]` を加え、オプションの説明に `--no-bake-env` を加える。
- docs/design.md の「起動時の環境変数」に、次を書く。
  - `--no-bake-env` を付けると、`environment` と `env_file` のすべての変数を値なしとして扱い、空文字列を含めて値を焼き込まないこと。
  - イメージの `ENV` は焼き込み、同じ名前の変数は起動時に定義されていなければイメージの値が残ること。
  - runner イメージの `ENV` にある変数と、`PATH`、`HOSTNAME`、`HOME`（tty を割り当てた場合は `TERM` も）は、`-e` で渡さなくても起動時に定義されているので、その値がサービスに渡ること。値は、runner イメージの `ENV` になければ Docker と runc が加える値であること。
  - `required: false` で存在しなかった `env_file` の変数は、起動時に渡してもサービスに渡らないこと。
- `spec.Service` の `Env` と `RuntimeEnv` のコメントに、`--no-bake-env` を付けた場合を加える。`serviceSpec` のコメントに、`noBakeEnv` の扱いを書く。
- CODEBASE.md の `e2e/` の説明の `e2e/testdata/` の一覧に、`--no-bake-env`（`no-bake-env/`）を加える。CODEBASE.md の `cmd/ocicompose/` の説明は、オプションを挙げていないので、変えない。

## スコープ外

- 変数ごとに焼き込むかを選ぶ指定（名前の一覧を渡すオプションなど）。compose.yml で変数を値なしに書けば同じことができるためである。
- runner イメージの `ENV` や Docker が加える変数と同じ名前の値なしの変数を、ビルドのときに警告すること。0015 で値なしに書いた変数にも同じことが起きるので、このオプションだけでなく両方を対象に、別の issue で検討する。

## テスト方針

`make check` の単体テストと結合テスト（`cmd/ocicompose` の、Docker を使わない build のテスト）で値を捨てる規則を、E2E テストで起動時に値が渡ることを確かめる。
モックとスタブは使わない。

- 引数（`cmd/ocicompose/build_test.go`）：`--no-bake-env` で `noBakeEnv` が true になること、付けなければ false であること、`buildUsage` に書式と説明があること。
- `serviceSpec`（`cmd/ocicompose/service_test.go`）：`noBakeEnv` を true にして次を確かめる。
  - `environment` のリスト形式の値のある要素、`- A=`、`=` のない要素、マップ形式の値、`""`、null が、すべて `RuntimeEnv` に入り、`Env` に入らないこと。
  - `env_file` の値のある行、`KEY=` の行、`=` を含まない行、`format: raw` の行が、すべて `RuntimeEnv` に入り、`Env` に入らないこと。
  - `env_file` と `environment` に同じ名前があれば、`RuntimeEnv` に 1 回だけ、最初に現れた位置に入ること。`env_file` の中の重複も同じであること。
  - イメージの `ENV` が `Env` に残ること。イメージの `ENV` と同じ名前の変数は、`Env` にイメージの値が残り、`RuntimeEnv` にも入ること。
  - `svc` の `Environment` と `EnvFileVars` の値を書き換えないこと。
  - `noBakeEnv` が false の場合の結果が変わらないこと。既存の `TestServiceEnv` と build のテストは、`serviceSpec` と `servicesOf` の呼び出しに false を渡す以外は変えずに通す。
- 結合テスト（`cmd/ocicompose/build_test.go` に `TestBuildNoBakeEnv` を加える）：`TestBuildEnvFile` と同じ構成の compose ファイルとイメージを `--no-bake-env` でビルドし、次を確かめる。値には、ほかの文字列と重ならない値（`secret-from-environment` など）を使う。
  - `services.json` の `Env` がイメージの `ENV` だけであり、`RuntimeEnv` が設計方針の「値を捨てる処理」の順であること。
  - 統合イメージのラベル `io.ocicompose.runtime-env.<サービス名>` が同じ順の一覧であること。
  - ビルドのログに `environment variables taken from the container at startup:` の行が出ること。
  - compose ファイルと `env_file` に書いた値が、`spec.Marshal` で書き出した `services.json` と、統合イメージの設定ファイル（`RawConfigFile`）のどちらにも含まれないこと。tar のバイト列ではなくこの 2 つを調べるのは、tar の中のレイヤーが圧縮されていて、バイト列を探しても確かめられないためである。
  - `required: false` で存在しないファイルを書いても成功し、`required: true` で存在しないファイルは終了コード 2 になること。
- 0027 を 0016 より後に実装する場合は、`--interpolate` との組み合わせを、`internal/compose` の単体テストと `cmd/ocicompose` の結合テストで確かめる。
  - `environment` の `${VAR:?message}` がエラーにならないこと、未定義の変数を警告しないこと、`env_file` の値を展開せず警告しないこと。
  - `image` などほかの項目は展開すること。`InterpolatedVars` に捨てた値だけの変数が入らないこと。
  - リスト形式の名前の部分の `$` が、`--interpolate` ありでエラー（終了コード 2）、なしで警告になること。
  - `--interpolate` なしで、`environment` と `env_file` の値の変数の記法を警告しないこと。
- E2E テスト：
  - `e2e/testdata/no-bake-env/compose.yml` と、その `env_file` の `e2e/testdata/no-bake-env/app.env` を置く。サービス `app`（busybox）は、`runtime-env` と同じく `env > /tmp/service.env && exec sleep 3600` を実行し、`/tmp/service.env` があれば成功するヘルスチェックを持つ。`app.env` に `E2E_FROM_ENV_FILE`、`E2E_OVERRIDE`、`E2E_NOT_PASSED` を値付きで書き、`environment` に `E2E_FROM_ENVIRONMENT` と `E2E_OVERRIDE` を値付きで書く。値は `baked-` で始める。変数展開と区別するため、値に `$` を書かない。
  - `--no-bake-env` は、`e2e/e2e_test.go` の `buildImageWithLog`（0017）の `extraArgs` で渡す。`buildImage` は変えない。
  - `e2e/no_bake_env_test.go` の `TestNoBakeEnv` で、`--no-bake-env` でビルドし、`E2E_FROM_ENV_FILE`、`E2E_FROM_ENVIRONMENT`、`E2E_OVERRIDE` を `-e ...=from-run` で渡して `startReady` で起動する。次を確かめる。
    - ラベル `io.ocicompose.runtime-env.app` の値が `E2E_FROM_ENV_FILE,E2E_OVERRIDE,E2E_NOT_PASSED,E2E_FROM_ENVIRONMENT` であること。
    - サービスの環境変数に、渡した 3 つが `from-run` の値で入ること。
    - 渡さなかった `E2E_NOT_PASSED` がサービスに渡らないこと。`baked-` で始まる値がサービスの環境変数にないこと。

## 完了条件

- 上記の設計方針のとおりに実装され、単体テストと結合テストが `make check` で、E2E テストが `make e2e` で通る。
- 0016 を先に実装していた場合は、「`--interpolate` との組み合わせ」も実装され、テストで確かめている。0016 が未実装の場合は、`## 解決方法` に「`--interpolate` との組み合わせ」を実装していないことを書き、0016 の「関連 issue」の 0027 の項目が、0016 を後に実装する場合は 0016 でその節のとおりに実装すると書いたままであることを確かめている。
- docs/design.md の「ホスト用 CLI」の書式とオプションの説明、「起動時の環境変数」、CODEBASE.md の `e2e/` の説明が、設計方針のとおりに更新されている。
- `spec.Service` の `Env` と `RuntimeEnv`、`serviceSpec` のコメントが、実装と一致している。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` の `ADD` に、次の趣旨のエントリを記載している。「`build` に `--no-bake-env` を加えた。`environment` と `env_file` のすべての変数を値なしとして扱い、値を統合イメージに焼き込まずに、起動時のコンテナの環境変数から取る。サービスのイメージの `ENV` は焼き込む。」

## 解決方法

`build` に `--no-bake-env` を加えた。
0016 が先に完了しているので、「`--interpolate` との組み合わせ」もこの issue で実装した。

- 引数：`cmd/ocicompose/build.go` の `buildOptions` に `noBakeEnv` を加え、`compose.LoadOptions.DiscardEnvValues` と `servicesOf` に渡す。
- 値を捨てる処理：`cmd/ocicompose/service.go` の `serviceSpec` が、`EnvFileVars` と `Environment` の写しの値をすべて nil にしてから `serviceEnv` に渡す。`serviceEnv` は変えていない。
- `environment` の展開：`internal/compose/interpolate.go` の `interpolate` に、構造の中での位置（`position`）を渡し、サービスの `environment` をたどらないようにした。マージキーで取り込んだ `environment` も同じ扱いになる。
- `environment` の名前の部分：`internal/compose/compose.go` の `checkEnvName` が、リスト形式の要素の名前の `$` を、`--interpolate` ありではエラー、なしでは警告にする。
- `env_file`：`internal/compose/envfile.go` の `loadEnvFiles` が、値を展開も警告もせずにそのまま返す。
- テスト：`internal/compose/discard_env_test.go`、`cmd/ocicompose/no_bake_env_test.go`、`cmd/ocicompose/service_test.go` の `TestServiceSpecNoBakeEnv`、`e2e/no_bake_env_test.go`、`e2e/testdata/no-bake-env/` を加えた。結合テストは、`build_test.go` が長いので別のファイルに置いた。
- 文書：docs/design.md、CODEBASE.md、CHANGELOG.md、`spec.Service` のコメントを更新した。

設計方針に書いていない細部は、次のとおりに決めた。

- `environment` 以外の位置で展開した要素は、名前の部分も展開済みで docker compose と一致するので、`$` のエラーの対象にしない。
- `--interpolate` なしの警告は、`${P:-a=b}` のように `=` をまたぐ記法も、名前の部分から始まるので対象にする。

### 検証

- `make check`：成功した（golangci-lint は 0 件）。
- `make e2e`：成功した（356 秒）。
- 0031（PR 35）がマージされた main（`128aac1`）を取り込み、docs/design.md の衝突を解消したあとに、`make check` と `make e2e`（300 秒）をやり直し、成功した。
- macOS：ユーザーが `make test` と `make e2e` に当たるテストを実行済みである（PR 38 のコメントでの報告による）。

実行した環境は次のとおりである。

- ホスト：Ubuntu 24.04.5 LTS（クラウドのコンテナ）、x86_64
- Docker：Docker Engine 29.10.2、containerd image store
- Go：go1.27.5 linux/amd64

ユーザーが macOS で実行した環境は次のとおりである。

- ホスト：macOS 27.3.1、arm64
- Docker：Docker Desktop 4.103.0（249122）、Docker Engine 29.10.2、linux/arm64

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/38
- マージコミット: `49bba1e` (`0027 build に compose の環境変数の値を焼き込まない --no-bake-env を加える (#38)`)
