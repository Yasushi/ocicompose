# 値なしで書いた environment を起動時のコンテナの環境変数から渡す

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-12-04
- Model: Opus 5.5
- Branch: feature/add-runtime-env
- Polished: 2026-11-30
- Refreshed: 2026-11-30

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0007`（完了 2026-11-20）: init がサービスに環境変数を渡すため。
- `0008`（完了 2026-11-20）: `exec` サブコマンドがサービスの環境変数を使うため。
- `0012`（完了 2026-11-22）: `env_file` 中の `=` を含まない行を値なしの変数として扱うかを確定させるため。0012 の調査で、docker compose はこの行を `environment` の値なしの変数と同じくシェルなどから値を取る行として扱うと確かめた。
- `0013`（完了 2026-11-24）: `env_file` の `=` を含まない行を、`Value` が nil の `compose.EnvFileVar` として解析結果に入れるため。

## 関連 issue

- `0016`（open）: 変数展開。値なしの変数は展開せず、起動時の扱いはこの issue に従う。`--interpolate` の有無で扱いを変えない。
- `0022`（open）: 利用者向けの文書。`docs/compose.md` に値なしの `environment` の扱いを書く。
- `0027`（open）: compose のすべての環境変数を値なしとして扱う build のオプション。この issue の `RuntimeEnv` と一覧のラベルを使う。

## 目的

docs/design.md の「起動時の環境変数」に従い、`environment` に値なしで書いた変数を、`docker run` 時のコンテナの環境変数からサービスに渡す。
パスワードなどをイメージに焼き込まずに済むようにする。

## 優先度根拠

公式の mysql の `MYSQL_ROOT_PASSWORD` のような値を、イメージに焼き込まずに渡すための機能である。

## 現状

compose の解析：

- 0003 の解析は、`environment` の値なしの変数を、`compose.EnvVar` の `Value` が nil の要素として返す。リスト形式で `=` を含まない要素と、マップ形式で値が null の要素がこれにあたる。マップ形式の空文字列は、空文字列を指す `Value` になる。
- 0013 により、`compose.Load` は `env_file` のファイルから読んだ変数を `Service.EnvFileVars`（`compose.EnvFileVar` の並び）に入れる。`=` を含まない行は、`Value` が nil の要素になる。
- 変数名は、空でなく `=` を含まないことを解析で確かめている（`EnvVar.Name` のコメント）。

build の合成（`cmd/ocicompose/service.go`）：

- `serviceEnv` は、`env_file` の変数と `environment` を先に 1 つの並びに合成する。同じ名前の変数は、値なしの変数も含めて、最初に現れた位置で値を置き換える。
- その結果をイメージの `ENV` に重ねる。値なしの変数は加えず、イメージの `ENV` に同じ名前があればその値を残す。関数のコメントに「起動時に値を補う処理は 0015 で加える」とある。
- 値なしの変数の名前は、`services.json` にも build のログにも出ない。`spec.Service` に名前を記録する欄はない。

init（`internal/supervisor/`）：

- `startService`（`supervisor_linux.go`）は、`services.json` の `Env` に `withHome` で `HOME` を補った値を `serviceState.env` とし、サービスとヘルスチェックの両方に渡す。init のコンテナの環境変数は渡さない。
- `prepare` は `/run/ocicompose`（`spec.RunDir`）を 0755 で作り、前回の実行の準備完了のファイルを消す。`/run/ocicompose/env/` は作らない。

`exec` と `run`（`internal/runner/`）：

- `Exec` は `services.json` を読み、`execInService`（`runner_linux.go`）がサービスの `Env` だけで、root のままコマンドを実行する。`HOME` は補わない。
- `run` はテストコマンドに init のコンテナの環境変数（`os.Environ()`）を渡すので、`docker run -e` で渡した値はすでにテストコマンドに届く。

統合イメージのラベル（`internal/image/assemble.go`）：

- `Assemble` は、`io.ocicompose.services`（`LabelServices`）と `io.ocicompose.version`（`LabelVersion`）を付ける。runner イメージのラベルは残し、同じ名前のラベルは上書きする。
- `AssembledService` に、値なしの変数を渡す欄はない。

E2E テスト：

- `examples/mysql-redis/compose.yml` は、`MYSQL_ROOT_PASSWORD: root` のように値を焼き込んでいる。値なしの変数を使う E2E テストはない。

## 設計方針

### 値なしの変数の範囲

- 値なしとして扱う書き方は、次の 3 つである。判定は 0003 と 0013 の解析で行う。
  - `environment` のリスト形式で `=` を含まない要素
  - `environment` のマップ形式で値が null の要素
  - `env_file` の `=` を含まない行
- マップ形式の空文字列と、`env_file` の `KEY=` の行は、空文字列の値として焼き込む。
- `env_file` の `=` を含まない行を値なしの変数として扱う根拠は、0012 で確かめた docker compose の挙動である。docker compose はこの行の値を、`environment` の値なしの変数と同じくシェル（次に `.env`）から取り、見つからなければ変数を渡さない。ocicompose は、`environment` と同じく、これを起動時のコンテナの環境変数から値を取る扱いに読み替える。
- `environment` に値なしで書いた変数と同じ名前の変数が `env_file` に値付きで書かれている場合は、`environment` を優先して値なしの変数とし、`env_file` の値を焼き込まない。docker compose は値なしの `environment` で `env_file` の値を上書きし、値が見つからなければ変数を渡さない（0012 の出力 A の `NULLOVR`）。この合成は 0013 で `serviceEnv` に実装済みである。この issue では、合成後に `Value` が nil の要素を値なしの変数として扱う。

### `services.json`

- `spec.Service` に `RuntimeEnv []string` を加える。JSON のキーは `runtimeEnv` で、空なら書き出さない。値なしの変数の名前を、`serviceEnv` の 1 段目の合成で最初に現れた順に並べる。
- `Env` には、これまでどおり値なしの変数を含めない。イメージの `ENV` に同じ名前の変数があれば、その値が `Env` に残る。起動時に変数が定義されていなければ、この値をサービスに渡す（docs/design.md の「起動時の環境変数」）。
- `spec.Marshal` と `spec.Decode` は、`RuntimeEnv` の名前が空の場合、`=` を含む場合、同じサービスの中で重複する場合をエラーにする。
- `SchemaVersion` は上げない。追加する欄は省略できるので、新しい init は `runtimeEnv` のない `services.json` を読める。統合イメージには、`services.json` を書いたホスト用 CLI と同じビルドのイメージ内用バイナリを入れるので、古い init が新しい `services.json` を読むことはない。

### build

- `serviceEnv` は、合成した `Env` に加えて、値なしの変数の名前の並びを返す。`serviceSpec` はそれを `RuntimeEnv` に入れる。
- `build` は、`RuntimeEnv` が空でないサービスごとに、`service <サービス名>: environment variables taken from the container at startup: <名前>, <名前>` をビルドのログに出す。どの変数を起動時に変えられるかを、利用者がログから確かめられるようにするためである（docs/design.md の「起動時の環境変数」）。

### 必要な変数の一覧のラベル

- 統合イメージに、`RuntimeEnv` が空でないサービスごとのラベル `io.ocicompose.runtime-env.<サービス名>` を付ける。値は `RuntimeEnv` の名前をカンマでつないだ文字列である。起動時に渡すべき変数を、コンテナを起動せずに `docker image inspect` で確かめられるようにするためである。
- 定数 `LabelRuntimeEnvPrefix`（`io.ocicompose.runtime-env.`）を `internal/image` に置き、`AssembledService` に `RuntimeEnv []string` を加える。
- runner イメージのラベルのうち、`io.ocicompose.runtime-env.` で始まるものは消す。runner イメージが統合イメージから作られていた場合に、統合イメージにないサービスのラベルが残らないようにするためである。

### init

- 起動時の環境変数の適用は、ビルドタグのない `internal/supervisor/supervisor.go` に、サービスの `Env`、`RuntimeEnv`、コンテナの環境変数を引数で受け取る関数として置く。macOS でも単体テストで確かめるためである（CODEBASE.md の「コードの配置」の `internal/supervisor/` の約束）。
  - `RuntimeEnv` の各名前を、コンテナの環境変数から探す。同じ名前が複数あれば、`lookupEnv` と同じく最初のものを使う。
  - 値が空文字列の変数も、定義されている変数として扱う。`docker run -e NAME=` で空文字列を渡せるようにするためである。
  - 定義されている変数は、`Env` に同じ名前があればその位置で値を置き換え、なければ末尾に加える。`Env` に同じ名前が複数あれば、最後のものを置き換える。`serviceEnv` がイメージの `ENV` に重ねるときと同じ規則である。
  - 定義されていない変数は加えない。`Env` に同じ名前があれば、その値が残る。
  - 定義されていなかった変数の名前も返す。
- `supervisor_linux.go` は、init の起動時に `os.Environ()` を 1 回だけ読む。サービスごとに上の関数で環境変数を決め、`startService` は `services.json` の `Env` の代わりにその結果を `withHome` に渡す。ヘルスチェックは `serviceState.env` を使うので、同じ環境変数になる。
- init のログには変数の名前だけを出し、値は出さない。パスワードを含みうるためである。
  - 定義されていた変数：`<サービス名>: environment variables from the container: <名前>, <名前>`
  - 定義されていなかった変数：`<サービス名>: <名前> is not set in the container environment`
- テストコマンドの環境変数は変えない。`run` はすでにコンテナの環境変数をそのまま渡しているためである。

### 決まった環境変数のファイルと `exec`

- ファイルのパスは `spec.ServiceEnvPath(<サービス名>)`（`/run/ocicompose/env/<サービス名>.json`）とする。中身は `{"env": ["KEY=VALUE", ...]}` の JSON である。型と読み書きの関数は `internal/spec` に置き、init と `exec` で共有する。
- init は `prepare` で `/run/ocicompose/env/` を消してから 0700 で作り直し、すべてのサービスのファイルを 0600 で書く。init は root で動くので、ファイルは root 所有になる。前回の実行のファイルを消すのは、準備完了のファイルと同じく、`docker commit` で焼き込んだイメージに残ったファイルを使わないためである。
- ファイルに書くのは、起動時の環境変数を適用したあとで、`withHome` で `HOME` を補う前の値である。現在の `exec` は `HOME` を補わないので、その動作を変えない。
- すべてのサービスのファイルを、どのサービスも起動する前に書く。値なしの変数がないサービスのファイルも書く。
- ファイルは通常のディレクトリに書く。`docker commit` で初期状態を焼き込むと、ファイルとその中の値もイメージに入るので、文書でその旨を注意する。tmpfs を mount してファイルを `docker commit` の対象から外す案は採らない。docker は `docker run -e` で渡した値をコンテナの設定に記録し、`docker commit` はその設定を新しいイメージに引き継ぐと推定され、その場合は tmpfs にしても値がイメージに残るためである。この推定は未確認なので、実装時に確かめる（テスト方針）。
- `Exec` は、ファイルがあればその `env` を使う。ファイルがない場合は、`RuntimeEnv` が空なら `services.json` の `Env` を使い、空でなければ終了コード 126（`ExitCannotExecute`）で終わる。メッセージは `environment of service <サービス名> is not prepared by init` とする。値なしの変数を欠いたままコマンドを実行しないためである。
- この選択は、ファイルの有無と中身を引数で受け取る関数として、ビルドタグのない `internal/runner/runner.go` に置き、単体テストで確かめる。

### 文書

- docs/design.md の「起動時の環境変数」に、次を書き足す。
  - ビルドのログの形式と、一覧のラベル
  - `exec` がファイルのないときに終わる条件
  - 初期状態を `docker commit` で焼き込むと、`/run/ocicompose/env/` のファイルの値がイメージに入ること。`docker commit` がコンテナの設定の環境変数を引き継ぐと確かめた場合は、そのことも書く
- docs/design.md の「統合イメージの構造」のラベルの一覧に、`io.ocicompose.runtime-env.<サービス名>` を加える。
- CODEBASE.md の `e2e/` の説明に、追加する `e2e/testdata/runtime-env/` を加える。

## テスト方針

単体テストで合成と選択の規則を、E2E テストで init と `exec` が起動時の値を使うことを確かめる。

- `services.json`：`runtimeEnv` の書き出しと読み込み、空なら書き出さないこと、空の名前、`=` を含む名前、重複を `Marshal` と `Decode` がエラーにすること。
- build：`serviceEnv` が返す名前の並び。次を確かめる。
  - `environment` のリスト形式の `=` なし、マップ形式の null、`env_file` の `=` を含まない行を、名前として返すこと。
  - マップ形式の空文字列と `env_file` の `KEY=` は、名前として返さず、空文字列の値として焼き込むこと。
  - 値なしの `environment` が `env_file` の値を焼き込まず、名前として返すこと。
  - `env_file` の値なしの行を `environment` の値で上書きした場合は、名前として返さないこと。
  - イメージの `ENV` に同じ名前があれば、その値を `Env` に残し、名前も返すこと。
  - build のログに名前が出ること（`TestBuildFull` などの既存のテストに、値なしの変数を持つサービスを加える）。
- ラベル：`RuntimeEnv` が空でないサービスだけにラベルが付くこと、値が名前をカンマでつないだ文字列であること、runner イメージの `io.ocicompose.runtime-env.` で始まるラベルが消えること。
- init：起動時の環境変数を適用する関数について、定義されている変数、空文字列で定義されている変数、定義されていない変数、`Env` の値の置き換えと末尾への追加、コンテナの環境変数と `Env` の名前の重複を確かめる。
- `exec`：ファイルがある場合、ファイルがなく `RuntimeEnv` が空の場合、ファイルがなく `RuntimeEnv` が空でない場合を確かめる。
- E2E テスト：busybox のサービスを持つ compose ファイルを `e2e/testdata/runtime-env/` に置き、`docker run -e` で値を渡して次を確かめる。
  - サービスのプロセスが起動時の値を受け取ること。サービスのコマンドで値をファイルに書き、`exec` で読む。
  - ヘルスチェックが起動時の値を受け取ること。値を確かめるヘルスチェックが成功し、準備完了になる。
  - `exec` が起動時の値を使うこと（`exec <サービス名> printenv <名前>`）。
  - `/run/ocicompose/env/<サービス名>.json` が root 所有で 0600 であること。
  - 定義しなかった変数はサービスに渡らず、init のログに `is not set in the container environment` が出ること。
  - `docker image inspect` で、統合イメージに `io.ocicompose.runtime-env.<サービス名>` のラベルがあること。
- 手動の確認：`docker run -e` で値を渡したコンテナを `docker commit` し、作ったイメージの `Config.Env` に値が残るかを確かめる。結果を `## 解決方法` に書き、文書の注意に反映する。

E2E テストに公式の mysql を使わないのは、確かめたい点（サービス、ヘルスチェック、`exec`、ファイルの権限、定義しなかった変数）を busybox だけで確かめられ、mysql の初期化を待つ時間が要らないためである。
`MYSQL_ROOT_PASSWORD` を値なしにする例は、利用者向けの文書（0022）で扱う。

## 完了条件

- 上記の設計方針のとおりに実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `serviceEnv` のコメントから「起動時に値を補う処理は 0015 で加える」が除かれ、実装と一致している。
- docs/design.md の「起動時の環境変数」と「統合イメージの構造」、CODEBASE.md が、設計方針のとおりに更新されている。
- `docker commit` したイメージの `Config.Env` を確かめた結果を `## 解決方法` に書いている。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として値なしの変数の扱いを記載している。

## 解決方法

設計方針のとおりに実装した。変更は次のとおりである。

- `services.json`：`spec.Service` に `RuntimeEnv`（キー `runtimeEnv`、空なら省略）を加えた。`spec.Marshal` と `spec.Decode` は、空の名前、`=` を含む名前、同じサービスの中で重複する名前をエラーにする（`internal/spec/spec.go` の `check`）。`SchemaVersion` は 1 のままである。
- 環境変数のファイル：`internal/spec/env.go` に `EnvDir`、`ServiceEnvPath`、`ServiceEnv`、`WriteServiceEnv`（新しく 0600 で作り、既存のファイルがあればエラー）、`LoadServiceEnv`（ファイルがなければ `fs.ErrNotExist` を包んだエラー）を置いた。
- build：`serviceEnv` が値なしの変数の名前の並びも返し、`serviceSpec` がそれを `RuntimeEnv` に入れる。`reportRuntimeEnv` が `service <サービス名>: environment variables taken from the container at startup: <名前>, ...` をビルドのログに出す。`serviceEnv` のコメントから「起動時に値を補う処理は 0015 で加える」を除いた。
- ラベル：`internal/image` に `LabelRuntimeEnvPrefix` を置き、`AssembledService` に `RuntimeEnv` を加えた。`Assemble` は、runner イメージのラベルのうち `io.ocicompose.runtime-env.` で始まるものを消してから、`RuntimeEnv` が空でないサービスにラベルを付ける。
- init：`applyRuntimeEnv` を `internal/supervisor/supervisor.go` に置いた。`supervisor_linux.go` は `os.Environ()` を 1 回だけ読み、`runtimeEnvs` でサービスごとの環境変数を決めて、変数の名前だけをログに出す。`prepare` の中の `writeServiceEnvs` が `/run/ocicompose/env/` を消して 0700 で作り直し、すべてのサービスのファイルを、どのサービスも起動する前に書く。`startService` は、この環境変数に `withHome` で `HOME` を補う。
- `exec`：`internal/runner/runner.go` の `execEnv` が、ファイルの有無と `RuntimeEnv` から環境変数を選ぶ。`execInService` は選んだ環境変数を引数で受け取る。
- E2E テスト：`e2e/testdata/runtime-env/compose.yml` と `e2e/runtime_env_test.go` を加えた。`e2e/stop_test.go` の `startAndStop` から、起動して準備完了を待つ処理を `startReady` として切り出し、`TestRuntimeEnv` でも使う。
- 文書：docs/design.md の「起動時の環境変数」「統合イメージの構造」「終了コード」、CODEBASE.md の `e2e/` の説明、CHANGELOG.md の `## develop` の `ADD` を更新した。

### `docker commit` したイメージの `Config.Env`

`docker run -e E2E_SECRET=from-run -e E2E_EMPTY=` で起動して準備完了になったコンテナを `docker commit` し、作ったイメージを調べた。

- `Config.Env` は `["E2E_SECRET=from-run","E2E_EMPTY=","PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"]` だった。`docker commit` は `-e` で渡した値をイメージの `Env` に引き継ぐ。設計方針の推定は正しかった。
- `/run/ocicompose/env/app.json` も、`E2E_SECRET=from-run` を含んだままイメージに入っていた。

この結果を docs/design.md の「起動時の環境変数」に反映した。tmpfs にしても値がイメージに残ることと、焼き込んだイメージを起動すると `-e` を付けなくても値が定義されることを書いた。

### 検証

- `make check`：成功した。
- `make e2e`：成功した（120.7 秒）。`TestRuntimeEnv` で、サービス、ヘルスチェック、`exec` が起動時の値を受け取ること、定義しなかった `E2E_UNSET` がサービスに渡らずログに `is not set in the container environment` が出ること、ファイルが root 所有で 0600 であること、ラベルが付くことを確かめた。

実行した環境は次のとおりである。

- ホスト：macOS 27.2.1、arm64（Apple Silicon）
- Docker：Docker Desktop、client と server ともに 29.10.1（server は linux/arm64）

PR を作る前に `GOOS=linux golangci-lint run ./...` を実行し、`writeServiceEnvs` の `os.Chmod(spec.EnvDir, 0o700)` に対する gosec の G302 を 1 件見つけた。`make lint` は macOS 上では `supervisor_linux.go` を解析しないので、`make check` では出なかった。ディレクトリには中のファイルを開くための実行の権限が要るので、理由を付けた `nolint` で抑止した（`3c0ece3`）。抑止後の問題は 0 件である。

PR とマージコミット：

- PR：https://github.com/Yasushi/ocicompose/pull/17
- マージコミット：`fb9085e`（`0015 値なしで書いた environment を起動時のコンテナの環境変数から渡す (#17)`）
