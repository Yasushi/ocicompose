# compose の変数展開と .env に --interpolate で対応する

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-12-28
- Model: Opus 5.5
- Branch: feature/add-interpolate
- Polished: 2026-12-27
- Refreshed: 2026-11-24

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0005`（完了 2026-11-18）: build にオプションを加えるため。
- `0011`（完了 2026-11-22）: 警告と `--strict` の仕組み（`compose.Warning`、`reportWarnings`）を、変数展開の警告にも使うため。
- `0012`（完了 2026-11-22）: `env_file` の中身を展開するかを確定させるため。0012 の調査で、docker compose は `env_file` の引用符なしの値と二重引用符の値を展開すると確かめた。
- `0013`（完了 2026-11-24）: `env_file` の値を、展開の対象かどうかを区別して解析結果に入れるため。
- `0015`（完了 2026-12-04）: 値なしの変数の起動時の扱いを確定させるため。値なしの変数は展開の対象にしない。

## 関連 issue

- `0014`（完了 2026-11-30）: `retries` に `!!int` だけを受け付けると決めた。展開した値の型の変換は、この決定の対象を変数の記法を含まない値に限る。
- `0017`（open）: `--bake-binds`。`volumes` の文字列も展開の対象になる。`volumes` を `decoder` が読むようになると、「`--interpolate` なしの警告」の対象にも入る。どちらの issue も `Parse` と `Load` にオプションを加えるので、この issue で `ParseOptions` と `LoadOptions` の構造体を導入し、0017 はそれぞれに `BakeBinds` を加える（0017 の「`--interpolate` との関係」の「0017 が先に実装された場合」と同じ形）。
- `0021`（open）: OSS の付帯ファイル。0021 が先に完了した場合、README.md の「制約と注意」にある「変数展開をしない」の項目を、この issue で書き換える。
- `0022`（open）: 利用者向けの文書。`--interpolate`、`--env-file`、焼き込んだ値がイメージに残ることを書く。
- `0026`（open）: compose ファイルの流用方法の検討。`x-ocicompose` を compose ファイルの外から渡す場合に、その値を展開するかが関わる。
- `0027`（open）: `--no-bake-env`。このオプションを付けると `environment` と `env_file` の値を捨てるので、それらの値の展開と警告が要らなくなる。組み合わせたときの動作は、0027 の「`--interpolate` との組み合わせ」に定めた。番号の順に 0016 を先に実装すれば、0027 がその節を実装する。0016 を後に実装する場合は、この issue でその節のとおりに実装する。

## 目的

docs/design.md の「変数展開」に従い、`--interpolate` を付けたときだけ compose の変数展開を行う。
`--env-file` で変数を読むファイルを指定できるようにする。
`--interpolate` なしで変数の記法を書いた compose ファイルをビルドしたときに、値が文字列のまま焼き込まれることを警告で知らせる。

## 優先度根拠

変数を使っている compose.yml を流用するために必要である。既定では無効なので、ほかの機能の前提にはならない。

## 現状

compose の解析（`internal/compose/`）：

- `compose.Load(path string)` は compose ファイルを読んで `Parse` に渡し、成功したら `loadEnvFiles` で `env_file` のファイルを読む。`Parse(data []byte, filename string)` は compose ファイルの中身だけを扱う。どちらも変数を展開せず、値を書いたとおりに返す。
- `Parse` は、`loadDocument` で YAML のノードの木を作り、`checkDuplicateKeys` のあとに `decoder` の各関数で値を読む。値の型は、YAML のライブラリが付けたタグで判定する。`retries` は `!!int` だけを、`optionalBool`（`healthcheck.disable`、`depends_on` の `required`、`env_file` の `required`、`x-ocicompose.privileged`）は `!!bool` だけを受け付ける。引用符で囲んだ `"3"` や `"true"` はエラーになる。
- 警告は `decoder.warnf` で `Warning` として集め、`Project.Warnings` に入れる。エラーは `*Error` である。どちらも `File`、`Line`、`Column`、`Path`、`Reason` を持つ。
- 0013 により、`compose.Load` は `env_file` の値を展開せずに `Service.EnvFileVars`（`compose.EnvFileVar` の並び）に入れる。並びは読んだ順であり、同じ名前の変数を 1 つにまとめない。
- `compose.EnvFileVar` は、展開の対象かどうかを `Expand` に記録する（引用符なしと二重引用符は対象、一重引用符と `format: raw` は対象外）。読んだファイルの解決したパスを `File` に、定義が始まる行の番号を `Line` に持つ。二重引用符の値の `\$` は、展開で `$` になるように `$$` にしてある。
- `.env` の書式の解析器 `parseDotenv`（`internal/compose/envfile.go`）は、compose-go v2.16.2 の `dotenv/parser.go` に合わせてある。値なしの行は、値を探さずに `Value` が nil の定義として返す。
- 次のコメントが 0016 に触れている。`internal/compose/compose.go` のパッケージのコメントと `Service.EnvFileVars`、`internal/compose/envfile.go` の `EnvFileVar.Expand` と `dotenvParser`、`cmd/ocicompose/service.go` の `serviceEnv`、`cmd/ocicompose/service_test.go` の「展開しない」のケース。

build（`cmd/ocicompose/build.go`）：

- `parseBuildArgs` は `-f`、`-t`、`--load`、`-o`、`--platform`、`--strict` だけを受け付ける。`buildUsage` にも `--interpolate` と `--env-file` はない。
- `build` は `compose.Load(opts.file)` を呼び、`reportWarnings` で警告を書く。`--strict` で警告があれば終了コード 2 で終わる。
- `serviceEnv`（`cmd/ocicompose/service.go`）は、`env_file` の値を展開せずにそのまま `services.json` の `Env` に入れる。0015 により、値なしの変数の名前を `RuntimeEnv` として返す。
- CODEBASE.md の `cmd/ocicompose/` の説明は、`--interpolate` と `--env-file` を未実装としている。

依存：

- `go.mod` に compose-go はない。`github.com/sirupsen/logrus` は go-containerregistry 経由の間接依存（v1.9.4）であり、docker/cli の `cli/config/configfile` が認証情報の取得の失敗を logrus の標準ロガーで警告する。
- compose-go v2.16.2 の `go.mod` は、`github.com/sirupsen/logrus` v1.10.1 と `go.yaml.in/yaml/v4` v4.0.0-rc.4 を要求する。追加すると logrus は v1.10.1 に上がり、yaml/v4 は v4.0.0 のままである。v2.18.0 の `go.mod` の要求も同じ（logrus v1.10.1、`go.yaml.in/yaml/v4` v4.0.0）である。

compose-go の版（2026-12-27 に確かめた）：

- 0012 で挙動を確かめた docker compose v5.7.1 は compose-go v2.16.2 を使う。この issue の polish（2026-12-04）は v2.16.2 のソースに基づく。
- docker compose v5.8.1 は compose-go v2.17.0 を使う（`go version -m` でプラグインのバイナリから確かめた）。v2.16.2 と v2.17.0 の差分を読んだところ、`template` パッケージの展開（`template.go`）と `loader/interpolate.go` の型の変換に差はない。差は `template.ExtractVariables` と `dotenv/parser.go` にある。
- v2.17.0 の `dotenv/parser.go` には 3 つの変更がある。空の変数名をエラーにする（`key cannot be empty`）。改行で終わらない最後の行の、`=` を含まない変数名を値なしの変数として扱う。値なしの行の行番号の数え方を直す。いずれも、0013 の `parseDotenv` が v2.16.2 と異なる点として `dotenvParser` のコメントに挙げた扱いと同じ向きの変更なので、ocicompose の動作を変える必要はない。`dotenvParser` のコメントの「compose-go は空の変数名を受け付け」などの記述は v2.16.2 の挙動であり、採用する版に合わせて書き直す。
- 2026-12-27 時点の最新は v2.18.0 である。v2.18.0 は `SubstituteWithOptions` が 1 つの値の中の失敗した参照をすべて集め、2 つ以上なら `errors.Join` で返す（v2.17.0 までは最初の 1 つだけ）。また、閉じ括弧のあとの残り（`${A}${B}` の `${B}` など）を、呼び出し元の設定（`WithoutLogging` を含む）を引き継いで展開する。既定値、`+` の値、`?` のメッセージの中の参照は、v2.18.0 でも `template.Substitute` で展開する。

compose-go v2.16.2 の `template` パッケージの挙動（ソースで確かめた。v2.17.0 も同じ）：

- `template.SubstituteWithOptions(value, mapping, opts...)` が値を展開する。`$$` は `$` になる。
- 未定義の変数を空文字列にするときは、logrus の標準ロガーに `The "<名前>" variable is not set. Defaulting to a blank string.` を警告として書く。`WithoutLogging` を渡すと、最上位の参照では書かない。
- 既定値（`${A:-${B}}` の `${B}`）、`+` の値、`?` のメッセージの中の参照は、`WithoutLogging` を引き継がない `template.Substitute` で展開するので、未定義なら必ず logrus に書く。
- `${VAR:?message}` と `${VAR?message}` は `template.MissingRequiredError` を、閉じていない `${` などは `template.InvalidTemplateError` を返す。
- docker compose（compose-go の `loader`）は、展開したあとの文字列を、`interpolateTypeCastMapping` の位置に限って整数や真偽値に変換する。ocicompose が読むキーのうち対象は、`healthcheck.retries`（`strconv.Atoi`）、`healthcheck.disable`、`depends_on.<名前>.required`（`toBoolean`）である。`toBoolean` は `true` と `false`（大文字と小文字を区別しない）を受け付け、`y`、`yes`、`on`、`n`、`no`、`off` は警告して受け付ける。`env_file` の `required` と `x-` で始まるキーは対象外である。
- `.env` と `--env-file` のファイルは、`dotenv.GetEnvFromFile` が読む。値の展開は、シェルの環境変数、次に先に読んだ行（前のファイルを含む）の順で探す。値なしの行は、同じ順で見つかった値を使い、見つからなければ定義しない。読んだ変数はシェルの環境変数に `Merge` するので、同じ名前ならシェルの値が優先する。

## 設計方針

### build のオプション

- `build` に `--interpolate`（真偽値）と `--env-file <path>`（複数回指定できる）を加える。`buildUsage` と docs/design.md の「ホスト用 CLI」の書式をそろえる。
- `--interpolate` なしで `--env-file` を指定したら、引数の誤りとして終了コード 2 で終わる。メッセージは `--env-file requires --interpolate` とする。
- `--env-file` の相対パスは、docker compose と同じく、ocicompose を実行した作業ディレクトリを起点に解決する。

### compose パッケージの API

- `compose.Load` を `Load(path string, opts LoadOptions) (*Project, error)` に変える。`LoadOptions` は次のフィールドを持つ。
  - `Interpolate bool`：変数を展開するかどうか。
  - `Environ []string`：シェルの環境変数（`KEY=VALUE` の並び）。build は `os.Environ()` を渡す。テストが `t.Setenv` を使わずに値を渡せるようにするためである。同じ名前が複数あれば、最初のものを使う。
  - `EnvFiles []string`：`--env-file` のパス。`Interpolate` が false なら空でなければならない（build が先に検査する）。
- `Parse` は `Parse(data []byte, filename string, opts ParseOptions) (*Project, error)` に変える。`ParseOptions` は `Vars Variables` を持つ。`Variables` は、展開に使う変数の探索関数と展開の有無を持つ型とする。`Parse` はファイルを読まない性質を保つので、`.env` と `--env-file` のファイルは `Load` が読み、その結果を `ParseOptions.Vars` として渡す。
- 引数を構造体にするのは、0017（`BakeBinds`）と 0027（`DiscardEnvValues`）が同じ関数にオプションを加えるためである。0017 と 0027 はフィールドを加えるだけにし、関数の形を変えない。`ParseOptions` のゼロ値は、展開しない（現行の `Parse` と同じ動作）とする。
- `Project` に `InterpolatedVars []string` を加える。展開に使い、定義されていた変数の名前を、重複を除いて昇順に並べる。`env_file` の展開に使った名前も含める。

### compose-go の版

- 実装するときの最新の docker compose のリリースが使う compose-go の版を使う（2026-12-27 時点では docker compose v5.8.1 の v2.17.0）。目的が docker compose と同じ展開をすることなので、compose-go の最新版ではなく、利用者が手元で使う docker compose にそろえる。
- 採用した版で「現状」の `template` と `loader/interpolate.go` の挙動を確かめ直し、異なる点があれば、設計方針との差を `## 解決方法` に書く。採用した compose-go と docker compose の版も `## 解決方法` に書く。
- 採用した版が v2.18.0 以降の場合は、展開のエラーが `errors.Join` で返ることがある。この場合は、`errors.As` で取り出した最初の `template.MissingRequiredError` か `template.InvalidTemplateError` を、これまでどおり 1 つの `*Error` として報告する。`compose.Load` は 1 つのエラーを返す現行の形を保つためである。未定義の変数の警告は、logrus の警告を受け取る方式なので、版によらず変えない。

### 変数の値を探す順序（プロジェクトの環境）

- 変数の値は、シェルの環境変数、`--env-file` で指定したファイル（指定がなければ compose ファイルと同じディレクトリの `.env`）の順で探し、先に見つかったものを使う。
- `--env-file` は複数回指定でき、同じ名前ならあとのファイルの値が優先する。指定すると `.env` は読まない。
- `.env` と `--env-file` のファイルは `parseDotenv` で解析し、compose-go の `GetEnvFromFile` と同じく次のとおりに扱う。
  - 展開の対象の値（引用符なしと二重引用符）は、シェルの環境変数、次に先に読んだ行（前のファイルを含む）の順で値を探して展開する。
  - 値なしの行は、同じ順で見つかった値を使い、見つからなければ定義しない。
- `--env-file` のファイルがない、ディレクトリである、読めない場合はエラーにする。`.env` がない場合とディレクトリである場合は読まずに続ける。`.env` を権限がなくて読めない場合は、compose-go と同じく警告して読まずに続ける。
- ファイルの中身の誤りと展開のエラーは、`env_file` のファイルと同じく、`File` をそのファイルのパス、`Line` を定義が始まる行とする `*Error` にする。
- `--interpolate` なしでは `.env` を読まない。

### compose ファイルの値の展開

- 展開は、`Parse` の中で `checkDuplicateKeys` のあと、`decoder` が値を読む前に、ノードの木を 1 回たどって行う。docker compose が型の変換とスキーマの検証の前に展開するのと同じ順序である。
- 展開の対象は、マップの値とリストの要素のスカラーのうち、タグが `!!str` のものだけである。キーは展開しない。`!!null`、`!!bool`、`!!int` などのスカラーは変数の記法を含みえないので、そのまま残す。
- ocicompose が無視するキー（未対応のキーと `x-` で始まるキー）の値も展開する。docker compose はファイル全体を展開するので、`${VAR:?message}` のエラーと未定義の変数の警告をそろえるためである。
- アンカーとエイリアスで共有したノードは、最初にたどった位置で 1 回だけ展開する。エラーと警告の `Path` は、その最初の位置である。
- 展開した結果のタグは `!!str` のまま変えない。`${X}` が空文字列になっても null にはならない。docker compose でも空文字列である。
- 展開には `template.SubstituteWithOptions` を使い、既定のパターン（`template.DefaultPattern`）を使う。`$$` は `$` になる。

### 展開した値の型

- 展開する前の値が変数の記法（`$`）を含み、キーが `healthcheck.retries`、`healthcheck.disable`、`depends_on.<名前>.required` のどれかであれば、展開した文字列を compose-go と同じ規則で変換する。
  - `healthcheck.retries`：`strconv.Atoi` で整数にする。変換できなければエラーにする。負の値は、展開しない場合と同じくエラーにする。
  - `healthcheck.disable` と `depends_on.<名前>.required`：`true` と `false` を大文字と小文字を区別せずに受け付ける。`y`、`yes`、`on`、`n`、`no`、`off` は受け付けて警告する。それ以外はエラーにする。
- 変数の記法を含まない値は、展開するかどうかによらず、これまでどおりタグで判定する。引用符で囲んだ `"3"` は、`--interpolate` を付けてもエラーのままである。0014 が `!!int` だけを受け付けると決めた理由（表記の解釈が YAML のライブラリで異なる）は、展開した文字列には当てはまらないので、展開した値だけを compose-go にそろえる。
- `env_file` の `required` と `x-ocicompose.privileged` は変換しない。compose-go の変換の対象外であり、docker compose でも展開した文字列は真偽値にならないためである。

### 未定義の変数とエラー

- 未定義の変数は空文字列にして、値のノードの位置で警告する。理由は `variable "<名前>" is not set; using an empty string` とする。
- 警告の条件は、docker compose が警告を出す条件と同じにする。既定値などの中に入れ子で書いた参照も、評価されたものは対象にし、`${A:-x}` の `A` のように修飾子で未定義を扱った参照は対象にしない。
- 検出には、compose-go が logrus の標準ロガーに書く警告を使う。compose-go は入れ子の参照を `WithoutLogging` を引き継がずに展開するので、logrus への出力を止める手段がないためである。
  - 展開している間だけ、logrus の標準ロガーの出力先を `io.Discard` にし、フックを加えて警告を受け取る。展開が終わったら、出力先とフックを元に戻す。
  - 受け取った `The "<名前>" variable is not set. Defaulting to a blank string.` から名前を取り出し、展開していた値のノードの位置の警告にする。それ以外の logrus の行は捨てる。
  - logrus の標準ロガーはプロセス全体で共有する状態である。`compose.Load` は、イメージの取得や docker の実行より前に、1 つのゴルーチンで動くので、ほかの処理の logrus の出力を捨てることはない。
  - メッセージの形は compose-go の版に依存する。形が変わった場合は、未定義の変数の警告を確かめる単体テストが失敗する。
- `Mapping` を包んで値が見つからなかった名前を記録する方法は採らない。`${A:-x}` の `A` のように修飾子で未定義を扱った参照を除く判定を ocicompose が文字列から行うことになり、入れ子の修飾子で docker compose と警告の条件が一致しない場合が残るためである。また、logrus の出力をプロセスの起動時から捨てることになり、docker/cli が logrus で出す認証情報の警告も出なくなる。
- `template.MissingRequiredError` と `template.InvalidTemplateError` は、値のノードの位置の `*Error` にする。理由には変数名とメッセージを含める。build は終了コード 2 で終わる。
- 未定義の変数の警告と、真偽値の `yes` などの警告は `Project.Warnings` に入れる。`--strict` ではエラーになる。

### `env_file` の値の展開

0012 で確かめた docker compose v5.7.1（compose-go v2.16.2）の挙動に合わせる。

- `--interpolate` を付けたときは、0013 が展開の対象と記録した `env_file` の値を展開する。一重引用符の値と `format: raw` の値は展開しない。
- 展開は `Load` の中で、`loadEnvFiles` がサービスごとにファイルを読んだあとに行う。展開した値は `EnvFileVar.Value` に入れ、`Expand` は false にする。build は展開済みの値をそのまま使う。
- 展開に使う値は、次の順で探し、先に見つかったものを使う。compose-go の `resolveEnvironment` が `loadEnvFile` に渡す探索関数と、`dotenv` の `expandVariables` の順序である。
  1. プロジェクトの環境。シェルの環境変数、次に `--env-file` で指定したファイル（指定がなければ `.env`）。compose ファイルの値の展開と同じものを使う。
  2. 同じサービスの `environment` で値を持つ変数。`environment` の値を展開したあとの値を使う。値なしの変数は探さない。
  3. 同じサービスの `env_file` で先に読んだ変数（同じファイルの前の行と、リストの前のファイル）。同じ名前が複数あれば、最後に読んだものを使う。展開したあとの値を使う。
- 1 が 3 より優先するので、シェルに同じ名前の変数があれば、同じファイルの前の行の値ではなくシェルの値を使う（0012 の出力 B の `REFSHADOW`）。
- 未定義の変数の警告、`${VAR:?message}` のエラーは、compose ファイルの値と同じである。どちらも `File` を `env_file` のファイルのパス、`Line` を定義が始まる行、`Column` を 0、`Path` を宣言の `KeyPath` にする。
- `env_file` の `=` を含まない行（値なしの変数）は展開しない。起動時の扱いは 0015 のとおりであり、`--interpolate` の有無で変えない。docs/design.md の「起動時の環境変数」が、値なしの変数と `--interpolate` は互いに独立していると定めているためである。

### `--interpolate` なしの警告

- `--interpolate` なしで、ocicompose が読む値に変数の記法（`$VAR`、`${...}`、`$$`）が含まれていれば、箇所ごとに警告し、`--interpolate` を案内する。理由は `contains variable syntax "<記法>" but --interpolate is not set; the value is used as written` とする。`<記法>` は値の中で最初に見つかった記法である。
- `$$` を警告の対象に含めるのは、docker compose が `$$` を `$` にするので、展開しないと値が docker compose と一致しないためである。
- 判定には `template.DefaultPattern` を使う。展開するときと同じ規則で記法を見つけるためである。`$` のあとに名前も `{` も続かない値（例：`price: 5$`）は警告しない。
- 対象は `decoder` が読む値だけである。無視するキーの値は、すでに無視することを警告しているので、重ねて警告しない。アンカーで共有したノードは 1 回だけ警告する。
- `env_file` の値は、展開の対象（`Expand` が true）のものだけを判定する。警告の `File` は `env_file` のファイルのパス、`Line` は定義が始まる行である。
- `--strict` ではエラーになる。

### ビルドのログ

- `--interpolate` のビルドでは、`Project.InterpolatedVars` が空でなければ、`interpolated variables: <名前>, <名前>` をビルドのログに 1 行で出す。値は出さない。
- 未定義だった変数の名前は、この行に含めない。警告で別に出るためである。

### 書き直すコメントと文書

- 「現状」に挙げた 0016 に触れるコメントを、実装に合わせて書き直す。
- docs/design.md の「変数展開」に、展開した値の型の変換、未定義の変数の警告の条件、`.env` の値なしの行と展開、ビルドのログの形式を書き足す。
- CODEBASE.md の `cmd/ocicompose/` の説明から、`--interpolate` と `--env-file` を未実装の一覧から除く。

## スコープ外

- `COMPOSE_DISABLE_ENV_FILE` などの、docker compose の動作を変える環境変数。ocicompose は `.env` を読むかどうかを `--env-file` の有無だけで決める。
- `include`、`extends`、複数の compose ファイルの合成。`include`（トップレベル）と `extends`（サービス）は、docs/design.md の「対応しない項目」の規則で未対応のキーとして警告して無視する。`build` の `-f` は 1 つのファイルだけを読むので、複数の compose ファイルの合成もしない（流用の方法は 0026 で検討する）。
- `x-ocicompose` を compose ファイルの外から渡す場合の展開。0026 で検討する。

## テスト方針

単体テストで確かめる。E2E テストは加えない。展開はビルド時に終わり、統合イメージの起動時の動作を変えないためである。

- オプション：`--interpolate` と `--env-file` の解析、`--env-file` を複数回指定した順序、`--interpolate` なしの `--env-file` のエラーと終了コード 2。
- 書き方：docs/design.md の表の各書き方（`$VAR`、`${VAR}`、`:-`、`-`、`:?`、`?`、`:+`、`+`、`$$`）と入れ子の既定値。
- 値を探す順序：シェルの環境変数が `--env-file` と `.env` より優先すること、`--env-file` の後のファイルが優先すること、`--env-file` を指定したときに `.env` を読まないこと、`.env` の値の展開と値なしの行。
- 展開の対象：キーを展開しないこと、`x-ocicompose` の値と無視するキーの値を展開すること、アンカーで共有したノードを 1 回だけ展開すること、展開した結果が空文字列でも null にならないこと。
- 型：`retries`、`disable`、`required` の変換と変換の誤り、`yes` などの警告、変数の記法を含まない `"3"` が引き続きエラーになること、`env_file` の `required` と `x-ocicompose.privileged` を変換しないこと。
- 未定義の変数：最上位と入れ子の参照で警告すること、修飾子で扱った参照で警告しないこと、logrus の標準ロガーに何も書かないこと、`--strict` でエラーになること。`${VAR:?message}` のエラーの位置と内容。
- `--interpolate` なしの警告：`$VAR`、`${...}`、`$$` で警告すること、記法でない `$` で警告しないこと、無視するキーの値で警告しないこと、`--strict` でエラーになること。
- `env_file`：0012 の出力 A から C の値と一致すること。引用符なし、二重引用符（`\$` を含む）、一重引用符、`format: raw` の各値。値を探す順序（シェルが前の行より優先すること、`environment` の値を参照すること、前の行と前のファイルを参照すること）。`${VAR:?message}` のエラーにファイル名と行が含まれること。`--interpolate` なしの警告に、ファイル名と行番号が含まれること。
- build：`TestBuildEnvFile` などに `--interpolate` を付けたケースを加え、`services.json` の値とビルドのログの `interpolated variables:` の行を確かめる。

## 完了条件

- 上記の設計方針のとおりに実装され、`make check` が通る。
- 「現状」に挙げた 0016 に触れるコメントが、実装と一致している。`dotenvParser` のコメントの compose-go の版と、compose-go と異なる点の記述が、採用した版と一致している。
- 採用した compose-go と docker compose の版と、その版で「現状」の挙動を確かめた結果を `## 解決方法` に書いている。
- 0027 より後に実装した場合は、0027 の「`--interpolate` との組み合わせ」のとおりに実装し、0027 のテスト方針の該当するテストを加えている。
- 0021 が先に完了している場合は、README.md の「制約と注意」の変数展開の項目を書き換えている。
- docs/design.md の「ホスト用 CLI」と「変数展開」、CODEBASE.md が、設計方針のとおりに更新されている。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `--interpolate` と `--env-file` を記載している。

## 解決方法

設計方針のとおりに実装した（`27f0a43`）。変更は次のとおりである。

- compose パッケージの API：`Load(path string, opts LoadOptions)` と `Parse(data []byte, filename string, opts ParseOptions)` にした。`LoadOptions` は `Interpolate`、`Environ`、`EnvFiles` を、`ParseOptions` は `Vars Variables` を持つ。`Variables` は `Interpolate bool` と `Lookup func(name string) (string, bool)` を持ち、ゼロ値は展開しないことを表す。`Project` に `InterpolatedVars` を加えた。
- 展開の本体：`internal/compose/interpolate.go` に置いた。`Parse` は `checkDuplicateKeys` のあと、`decoder.interpolate` でノードの木を 1 回たどって `!!str` のスカラーを展開し、展開する前に `$` を含んでいたノードを記録する。`retries` と、`healthcheck.disable` と `depends_on` の `required`（`interpolatedBool`）は、記録したノードだけを文字列から変換する。アンカーで共有したノードも、`decoder` が読む位置で変換される。
- 未定義の変数：`captureUnset` が、展開の間だけ logrus の標準ロガーの出力先を `io.Discard` にし、フックを差し替え、水準が警告より低ければ警告に上げる。終わったら 3 つとも元に戻す。差し替えは `sync.Mutex` で守る。1 つの値の中で同じ変数を何度参照しても、警告は 1 つにした。
- プロジェクトの環境：`loadProjectEnv` が `Environ` と、`.env` か `--env-file` のファイルを読む。`env_file` の値は `loadEnvFiles` が読んだ直後に `expandEnvFileVar` で展開し、`Expand` を false にする。
- `--interpolate` なしの警告：`decoder.checkSyntax` を `optionalString`、`argv` と `healthTest` の文字列の分岐から呼ぶ。`env_file` の値は `loadEnvFiles` が判定する。記法は `template.DefaultPattern` で見つけ、`${` で始まる一致は最初に対応の取れた閉じ括弧までに切り詰めて挙げる（`firstSyntax`）。
- build：`--interpolate` と `--env-file`（`flag.Func` で複数回）を加え、`buildUsage` を更新した。警告のあとに `interpolated variables:` の行を出す。
- コメントと文書：「現状」に挙げた 0016 に触れるコメントを書き直した。`dotenvParser` のコメントは v2.17.0 に合わせて書き直した（後述）。docs/design.md の「変数展開」に、未定義の変数の警告の条件、`.env` と `--env-file` の読み方、無視するキーとアンカーの扱い、展開した値の型の変換、ビルドのログの形式を書き足した。CODEBASE.md と CHANGELOG.md も更新した。

### 採用した compose-go と docker compose の版

- docker compose v5.8.1（2026-11-27 のリリース、2026-12-27 時点の最新）と、それが使う compose-go v2.17.0 を採用した。proxy.golang.org の `github.com/docker/compose/v5` の版の一覧と、v5.8.1 の `go.mod` の `github.com/compose-spec/compose-go/v2 v2.17.0` で確かめた。
- `go.mod` に compose-go v2.17.0 と logrus（直接の依存になった）を加えた。logrus は v1.9.4 から v1.10.1 に、`golang.org/x/sync` は v0.22.0 から v0.24.0 に上がった。`go mod tidy` で、間接依存の `gotest.tools/v3` が `go.mod` から外れた。

### v2.17.0 で「現状」の挙動を確かめた結果

v2.16.2 と v2.17.0 のソースを比べた。

- `template/template.go`、`interpolation/interpolation.go`、`dotenv/env.go`、`dotenv/godotenv.go` の `expandVariables` は同じだった。`loader/interpolate.go` の差は、型の変換の表を変数に入れておくかどうかだけで、変換の関数（`toInt`、`toBoolean`）と対象の位置は同じだった。「現状」の記述は v2.17.0 でもそのまま成り立つ。
- `template` パッケージのエラーは `*template.MissingRequiredError` と `*template.InvalidTemplateError`（ポインタ）で返る。`errors.As` でこの型を取り出す。
- `cli.WithEnvFiles` の `.env` の扱いは、`os.Stat` が権限のエラーを返したときだけ警告して読まずに続ける。`os.Stat` に成功したファイルを読めない場合は、`dotenv.GetEnvFromFile` がエラーにする。設計方針の「`.env` を権限がなくて読めない場合は、compose-go と同じく警告して読まずに続ける」を、この 2 つの区別のとおりに実装した。
- `dotenv/parser.go` の差は「現状」に書いた 3 つだった。そのうえで、ocicompose の `parseDotenv` が compose-go と異なる点を次のとおりに書き直した。
  - 空の変数名のエラーは v2.17.0 と同じになったので、異なる点から外した。空白を含む名前は、compose-go が ' ' だけを拒み、タブなどを含む名前を受け付ける点がまだ異なる。
  - 改行で終わらない最後の行の扱いは v2.17.0 と同じになったので、異なる点から外した。
  - `export` だけの行は、v2.17.0 では `key cannot be empty` のエラーになる（docker compose v5.8.1 の `docker compose config` で確かめた）。「現状」は 3 つの変更を「同じ向き」としていたが、この行だけは ocicompose（変数名 `export` の値なしの変数）と v2.17.0（エラー）で扱いが異なる。0013 で決めた扱いなので動作は変えず、コメントにこの差を書いた。2026-12-31 に、compose-go に合わせてこの行をエラーにした。
  - 閉じていない引用符の行の番号は、v2.17.0 でもファイルの末尾の行になる。ocicompose は定義が始まる行のままである。

### docker compose v5.8.1 での確認

手元の docker compose v5.8.1 の `docker compose config` で次を確かめ、単体テストの期待値と一致した。

- 未定義の変数の警告：`${U1}`、`${A1:-${U2}}` の `U2`、`${S:+${U5}}` の `U5`、無視するキー（`x-ignored`）の値の `U8` を警告し、`${S:-${U3}}`（`S` が定義済み）、`${U4:-x}`、`${U7+x}` は警告しなかった。`${U6}${U6}` は同じ警告を 2 回出す（ocicompose は 1 つにまとめる）。
- 型の変換：`retries: ${R}` に `+3`、`disable: ${D}` に `yes`、`required: ${Q}` に `NO` を受け付け、`yes` と `NO` は警告した。
- `env_file` の値の展開：プロジェクトの環境（`.env` の `A=dot`）が、同じファイルの前の行（`A=1`）より優先した。

### 設計方針で決めていなかった細部

次のとおりに決めた。

- `--env-file` の値が空文字列なら、引数の誤り（`path must not be empty`、終了コード 2）にした。
- `LoadOptions.EnvFiles` を `Interpolate` なしで渡した場合は、`*Error`（`env files are given, but interpolation is not enabled`）を返す。build が先に検査するので、プログラムの誤りのときだけ起きる。
- `Project.InterpolatedVars` に、`.env` と `--env-file` のファイルの中の値の展開に使った変数は含めない。焼き込まれるのは compose ファイルと `env_file` の値だからである。`env_file` の値の展開に使った変数は、探した先（シェル、`environment`、前の行）によらず含める。
- `.env` と `--env-file` の値の未定義の変数も、docker compose と同じく警告する。位置はファイルと行で、キーの位置はない。読めない `.env` の警告の理由は `cannot access the default env file, so it is ignored: <原因>` にした。
- `Project.Warnings` の並びは、`.env` などの警告、compose ファイルの展開の警告、解析の警告、`env_file` の警告の順にした。
- 型の変換の警告とエラーの理由は、`"yes" is read as true for compatibility with docker compose, but it is not a boolean in YAML 1.2; use true`、`must be a boolean: the interpolated value is "maybe"`、`must be an integer: the interpolated value is "x"` の形にした。
- 0012 の出力 A の `INH_SHELL` などの値なしの行は、docker compose はビルド時に値を取るが、ocicompose は 0015 のとおり起動時に値を取るので、単体テストの期待値は値なし（nil）にした。
- CODEBASE.md の `cmd/ocicompose/` の未実装の一覧から、すでに実装済みだった `--strict` も除いた。

### 関連 issue

- 0027（open）：番号の順に 0016 を先に実装したので、「`--interpolate` との組み合わせ」は実装していない。0027 がその節のとおりに `LoadOptions` に `DiscardEnvValues` を加えて実装する。
- 0017（open）：`LoadOptions` と `ParseOptions` を導入したので、0017 は `BakeBinds` を加えるだけでよい。`volumes` の値は、0017 が `decoder` で読むようになれば `optionalString` を通るので、「`--interpolate` なしの警告」の対象に入る。
- 0021（open）：まだ完了していない（README.md がない）ので、README.md は変えていない。

### 検証

- `make check`：成功した（`go vet`、golangci-lint v2.14.0 で 0 件、`go test -race ./...`）。`GOOS=darwin golangci-lint run ./...` も 0 件だった。
- `.env` の情報を権限がなくて取得できない場合のテストは、root では権限のエラーを起こせないので飛ばす。テストのバイナリを nobody で実行し、成功することを確かめた。
- E2E テストは、テスト方針のとおり加えていない。
- `make build` でビルドした CLI で、`-h` の表示、`--interpolate` なしの警告と `--strict` の終了コード 2、`--interpolate` なしの `--env-file` のエラーを確かめた。

実行した環境は次のとおりである。

- ホスト：Linux 6.18（クラウドのコンテナ）、x86_64
- Go：go1.27.5 linux/amd64

PR とマージコミット：

- PR：https://github.com/Yasushi/ocicompose/pull/21
- マージコミット：`56f910d`（`0016 compose の変数展開と .env に --interpolate で対応する (#21)`）

マージのあとに、`cmd/ocicompose/main.go` の使い方（`usage`）の `build` の書式が `buildUsage` とそろっていないことに気づき、`--interpolate` と `--env-file` を加えた（refresh の PR に含めた）。
