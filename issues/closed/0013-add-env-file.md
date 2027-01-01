# env_file に対応する

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-11-24
- Model: Opus 5.5
- Branch: feature/add-env-file
- Polished: 2026-11-22
- Refreshed: 2026-11-22

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0012`（完了 2026-11-22）: docker compose の `env_file` の挙動を確かめた結果に、この issue の設計方針が従うため。

## 関連 issue

- `0015`（open）: 0015 は、`env_file` の `=` を含まない行を、`environment` の値なしの変数と同じく起動時に値を取る変数として扱う。この issue は、その行を値なしの変数として解析結果に入れるところまでを受け持つ。
- `0016`（open）: 0016 は、`env_file` の値の変数展開を受け持つ。この issue は、展開する値としない値を区別して解析結果に入れるところまでを受け持つ。

## 目的

docs/design.md の「対応する項目」に従い、サービスの `env_file` に対応する。
docker compose 向けに書いた `env_file` を、docker compose と同じ値として読めるようにする。

## 優先度根拠

docker compose 向けの compose.yml でよく使われる項目である。

## 現状

- `internal/compose/compose.go` の `decoder.service` は `env_file` のキーを読まない。`switch e.key` に `env_file` の分岐はなく、0011 により `default` の `unsupportedKey` が `env_file` を未対応のキーとして警告する。`env_file` の分岐を加えると、この警告は出なくなる。
- `internal/compose/compose_test.go` の `TestParseWarnings` の「サービスの未対応のキー」は、`env_file` を未対応のキーの例として使っている。`env_file` に対応したら、この例から外す。
- `Load(path)` はファイルを読んで `Parse(data, filename)` に渡す。`Parse` は compose ファイルの中身だけを解析し、ほかのファイルを読まない。
- `Load` と `Parse` が返すエラーはすべて `*Error` であり、`build` は終了コード 2 で終える。`Error.Error()` の形は `<ファイル名>:<行>:<列>: <キーの位置>: <理由>` で、`Line` が 0 なら行と列を省く（`internal/compose/node.go` の `formatLocated`）。`Line` が正で `Column` が 0 の場合は `:<行>:0` と書き出す。
- 0011 により、`Parse` は ocicompose が対応しないキーを `Project.Warnings` に入れて返す。キーの位置は `services.<name>.env_file` のように `Error.Path` と同じ形で表す。
- `build` は、`docker-archive:` の相対パスを compose ファイルのあるディレクトリを起点に解決する（`cmd/ocicompose/build.go` の `image.Fetcher` の `BaseDir: filepath.Dir(opts.file)`）。
- `EnvVar` は `Name` と `Value *string` を持ち、`Value` が nil のときに値なしの変数を表す。
- `cmd/ocicompose/service.go` の `serviceEnv(cfg.Env, svc.Environment)` が、イメージの `ENV` と `environment` を合成して `services.json` の `Env` にする。
- docker compose の `env_file` の挙動は、0012 の `## 解決方法` で確かめた。docker compose v5.7.1（compose-go v2.16.2）の挙動である。

## 設計方針

### compose.yml での書き方

- 次の 3 つの書き方を受け付ける。
  - 文字列（`env_file: a.env`）
  - 文字列のリスト
  - `path`、`required`、`format` を持つマップのリスト。文字列とマップを 1 つのリストに混ぜてもよい。
- `path` は必須である。相対パスは compose ファイルのあるディレクトリを起点に解決する。
- `required` は真偽値で、既定は `true` である。`true` でファイルが存在しなければエラーにする。`false` でファイルが存在しなければ、警告せずに読み飛ばす。docker compose も警告せずに読み飛ばす（0012 の `missing.env`）。
- `format` は、省略（`.env` の書式）と `raw` だけを受け付け、それ以外の値はエラーにする。docker compose も登録されていない書式をエラーにする（compose-go の `dotenv.ParseWithFormat`）。
- 上に挙げた以外のキーをマップに書いた場合は、ほかのマップと同じく `unsupportedKey` で警告して無視する。`x-` で始まるキーは警告しない。キーの位置は `services.<name>.env_file[<添字>].<キー>` である。

### `.env` の書式（`format` を省略した場合）

compose-spec の仕様書の `### Env_file format` の節と、0012 で確かめた docker compose の挙動に従う。

- `#` で始まる行と空行は無視する。行頭の空白は読み飛ばす。
- 行頭の `export ` は取り除く。
- キーの終わりは `=`、`:`、改行のどれかである。キーの後ろの空白と、区切りの後ろの空白は取り除く。
- キーに使える文字は、英字、数字、`_`、`.`、`-`、`[`、`]` である。それ以外の文字を含む行と、キーが空の行はエラーにする。エラーには行番号を含める。
- 引用符なしの値は、行末まで読み、空白に続く `#` から後ろを取り除いたうえで、末尾の空白を取り除く。空白を前に置かない `#` は値の一部である。エスケープは処理しない。
- 二重引用符の値は、閉じ引用符まで読む。改行をまたいでよい。`\n`、`\r`、`\t`、`\\` などのエスケープを処理し、`\"` は `"` にする。`\$` は、展開で `$` そのものになるように `$$` にする（compose-go の `expandEscapes` と同じ）。
- 一重引用符の値は、閉じ引用符まで読む。改行をまたいでよい。`\'` は `'` にし、それ以外のエスケープは処理しない。
- 閉じ引用符の後ろは、空白を読み飛ばしたうえで、次の定義の始まりとして読む。`#` で始まればコメントとして行末まで読み飛ばす。それ以外の文字があれば、同じ行に書いた次の定義として読む（0012 の出力 E で、`A="a" B=b` は `A` と `B` を定義し、`C="c" JUNK` の `JUNK` は値なしの変数になった）。
- 閉じていない引用符はエラーにする。エラーには行番号を含める。
- `=` と `:` を含まない行は、値なしの変数（`Value` が nil の `EnvVar`）にする。起動時の扱いは 0015 で実装する。
- `KEY=` と書いた行は、空文字列の値にする。

### `raw` の書式

docker compose は `raw` を docker CLI の `kvfile.ParseFromReader`（`docker run --env-file` と同じ解析）で読む。
docker/cli v29.9.3 の `pkg/kvfile/kvfile.go` の `parseKeyValueFile` に合わせる。

- 1 行目の UTF-8 の BOM を取り除く。UTF-8 として正しくない行はエラーにする。
- 行頭の空白を取り除き、`#` で始まる行と空行を無視する。
- 最初の `=` でキーと値に分ける。値は、引用符や `#` を含めて、行末までそのまま使う。末尾の空白も残す。
- キーが空の行と、キーに空白を含む行はエラーにする。
- `=` を含まない行は、値なしの変数にする。

### 変数展開との分担

- この issue では変数を展開しない。値は書いたとおりに（引用符を外し、エスケープを処理したうえで）解析結果に入れる。
- 値ごとに、展開の対象かどうかを解析結果に記録する。展開の対象は、`.env` の書式の引用符なしの値と二重引用符の値である。一重引用符の値と、`raw` の書式の値は展開の対象にしない。
- 実際の展開、`--interpolate` を付けないときの警告、値を探す順は 0016 で実装する。

compose-go の `dotenv` パッケージは使わない。
このパッケージは読みながら必ず値を展開し（`extractVarValue` が `expandVariables` を呼ぶ）、展開を止める手段を持たないので、`--interpolate` を付けないときに値を書いたとおりに残せないためである。

### 解析結果の形と合成

- `Service` に、`env_file` から読んだ変数を、読んだ順に並べた欄を加える。リストのあとのファイルの変数は、前のファイルの変数の後ろに並ぶ。同じ名前の変数が複数あっても、この欄では 1 つにまとめない。0016 の展開が「先に読んだ変数」を探すのに、読んだ順の並びが要るためである。
- この欄の各変数は、名前、値（値なしの変数は nil）、展開の対象かどうか、読んだファイルのパス、定義が始まる行の番号を持つ。ファイルのパスと行の番号は、0016 が変数の記法の警告と展開のエラーに `env_file` のファイル名と行番号を含めるために使う。
- `env_file` のファイルは `Load` で読む。`Parse` は compose ファイルの中身だけを扱う現状の役割を保ち、`env_file` の書き方の検査と、compose ファイルに書いた宣言（パス、`required`、`format`、宣言の位置）の記録までを行う。`Parse` の結果では、`env_file` から読んだ変数の欄は空である。
- `Load` は、`Parse` が成功したあとに、サービス名の昇順、各サービスの中ではリストの順に、宣言したファイルを読む。相対パスは `Load` に渡したパスのディレクトリ（`filepath.Dir(path)`）を起点に解決し、絶対パスはそのまま使う。
- `services.json` の `Env` を作るときの優先順位は、低い順に、イメージの `ENV`、`env_file`（同じ名前ならあとに読んだもの）、`environment` とする。
- `environment` に同じ名前の変数があれば、値なしで書いた場合も含めて `environment` が優先する。値なしの `environment` は、`env_file` の値を焼き込まない。docker compose の `resolveEnvironment` が `OverrideBy(spec.Environment)` で値なしを含めて上書きする挙動に合わせる。
- 現行の `serviceEnv` は `Value` が nil の変数を読み飛ばすので、`env_file` の値を先に加えると、値なしの `environment` で取り除かれない。`env_file` と `environment` を先に 1 つの並びに合成し、値なしの変数が勝った名前は `env_file` の値を落としてから、イメージの `ENV` と合成する。イメージの `ENV` に同じ名前の変数があれば、その値は残す。docs/design.md の「起動時の環境変数」が、起動時に定義されていない値なしの変数について、イメージの `ENV` の値が残ると定めているためである。

### `env_file` の誤りの報告

`env_file` の誤りは、ほかの compose ファイルの誤りと同じく `*Error` で返し、`build` は終了コード 2 で終える。

- 書き方の誤り（`path` がないマップ、`format` の値、`required` の型など）：`File` は compose ファイル、位置は誤りのある値のノード、`Path` は `services.<name>.env_file[<添字>]` から辿るキーの位置にする。
- `required: true` のファイルを読めない場合：`File` は compose ファイル、位置はその宣言（文字列か `path` の値）のノード、`Path` は `services.<name>.env_file[<添字>]` にする。`Reason` には、解決したパスと、読めなかった原因（`open: no such file or directory` など）を含める。
- ファイルの中身の誤り（キーに使えない文字、空のキー、閉じていない引用符、UTF-8 として正しくない行）：`File` は解決した `env_file` のパス、`Line` は誤りのある定義が始まる行、`Column` は 0、`Path` は `services.<name>.env_file[<添字>]` にする。
  - `Column` を 0 にするのは、compose-go と docker CLI の解析が列を報告せず、行の中の位置を決める規則がないためである。
  - `Error.Error()` は、`Column` が 0 なら列を省き、`<ファイル名>:<行>: <キーの位置>: <理由>` の形にする。`formatLocated` と `Error` の型のコメントを、この規則に合わせて書き換える。
  - 閉じていない引用符は、開き引用符のある行を報告する。docker compose は 0012 の `err3` で `line 2: unterminated quoted value "abc` と、ファイルの末尾の行を報告したが、直す箇所は開き引用符のある行だからである。

## テスト方針

単体テストで確かめる。
期待値には、0012 の `## 解決方法` の出力 A から E で docker compose が返した値を使い、docker compose と同じ値になることを確かめる。

- 書き方：文字列、文字列のリスト、マップのリスト、文字列とマップを混ぜたリスト。`path` がないマップのエラー。マップの未対応のキーの警告と、`x-` で始まるキーを警告しないこと。
- `required`：`true` で存在しないファイルのエラー、`false` で存在しないファイルの読み飛ばし。
- `format`：省略、`raw`、それ以外の値のエラー。
- `.env` の書式：0012 の `a.env` と `c.env` の各行（`export `、`:` の区切り、行末のコメント、二重引用符のエスケープ、一重引用符、複数行、`\$`）と、ディレクトリ C の `e.env`（閉じ引用符の後ろの次の定義）の各行。キーに空白を含む行と、閉じていない引用符のエラー（行番号を含むこと）。
- `raw` の書式：0012 の `raw.env` の各行。BOM、UTF-8 として正しくない行、キーに空白を含む行。
- 展開の対象かどうかの記録：引用符なし、二重引用符、一重引用符、`raw` のそれぞれ。
- `=` を含まない行が値なしの変数になること。`KEY=` が空文字列の値になること。
- 合成：同じファイルと複数のファイルでの重複、`environment` による上書き（値なしの `environment` が `env_file` の値を焼き込まないことを含む）、イメージの `ENV` との優先順位。
- 相対パスが compose ファイルのあるディレクトリを起点に解決されること。絶対パスがそのまま使われること。
- `Parse` が `env_file` のファイルを読まないこと（存在しないファイルを宣言しても `Parse` はエラーにならないこと）。
- 誤りの報告：存在しないファイルのエラーの位置と `Reason`、ファイルの中身の誤りが `<env_file のパス>:<行>: services.<name>.env_file[<添字>]: <理由>` の形になること。`Column` が 0 で `Line` が正の `Error` の書き出し。
- 変数ごとに、読んだファイルのパスと定義が始まる行の番号が記録されること（複数行の値を含む）。
- `TestParseWarnings` の「サービスの未対応のキー」から `env_file` を外し、`env_file` が警告されないこと。

## 完了条件

- 上記の設計方針のとおりに `env_file` が解析され、単体テストが `make check` で通る。
- `Error` の型のコメントと `formatLocated` が、`Column` が 0 の場合の書き出しに合わせて更新されている。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `env_file` を記載している。

## 解決方法

設計方針のとおりに `env_file` を解析し、`services.json` の `Env` に合成するようにした。
変数展開は行わず、値ごとに展開の対象かどうかを記録した。
単体テストと `build` の結合テストは `make check` で通った。

### 変更したファイル

- `internal/compose/envfile.go`（新規）
  - `decoder.envFiles` と `decoder.envFileEntry` が compose.yml の 3 つの書き方を読み、宣言を `Service.EnvFiles`（型 `EnvFile`）に記録する。
  - `parseDotenv` が `.env` の書式を、`parseRawEnv` が `raw` の書式を解析する。前者は compose-go v2.16.2 の `dotenv/parser.go` に、後者は docker/cli v29.9.3 の `pkg/kvfile/kvfile.go` の `parseKeyValueFile` に合わせた。
  - `loadEnvFiles` と `readEnvFile` がファイルを読み、変数を `Service.EnvFileVars`（型 `EnvFileVar`）に入れる。`EnvFileVar` は、名前、値（値なしの変数は nil）、展開の対象かどうか（`Expand`）、読んだファイルの解決したパス、定義が始まる行の番号を持つ。
- `internal/compose/compose.go`：`decoder.service` に `env_file` の分岐を加えた。`Load` は、`Parse` が成功したあとに `loadEnvFiles` を呼ぶ。
- `internal/compose/node.go`：`formatLocated` は、`Line` が正で `Column` が 0 なら列を省く。`Error` の型のコメントを、この規則に合わせて書き換えた。
- `cmd/ocicompose/service.go`：`serviceEnv` に `env_file` の変数を渡すようにした。`env_file` と `environment` を先に 1 つの並びに合成し、値なしの変数も含めてあとのもので置き換える。その結果をイメージの `ENV` に重ね、値なしの変数は加えない。
- `CHANGELOG.md`：`## develop` の `ADD` に `env_file` を記載した。
- `CODEBASE.md`：`internal/compose/` の説明に、`env_file` のファイルを読むのは `Load` であることを書き足した。

### 設計方針に書いていない細部の決定

- 文字列で書いた `env_file: a.env` のキーの位置は、添字を付けず `services.<name>.env_file` とした。リストで書いた場合は `services.<name>.env_file[<添字>]` である。
- 空文字列のパス（`env_file: ""`、`path: ""`）は、`Parse` の段階で `path must not be empty` のエラーにした。空文字列のパスは compose ファイルのあるディレクトリを指し、ファイルとして読めないためである。
- `format: ""` は、`format` を書かなかったこととは区別し、未知の値としてエラーにした。設計方針の「省略と `raw` だけを受け付け、それ以外の値はエラーにする」に従った。docker compose は `format: ""` を省略と同じに扱う（compose-go の `dotenv.ParseWithFormat`）ので、この点は docker compose と一致しない。
- `.env` の書式の変数名に使える文字は、compose-go の `locateKeyName` と同じく、`unicode.IsLetter` の文字、`unicode.IsNumber` の数字、`_`、`.`、`-`、`[`、`]` とした。設計方針の「英字」より広く、ASCII 以外の文字も受け付ける。
- `.env` の書式で、変数名に空白（`' '` のほかにタブなどを含む）を含む行はエラーにした。compose-go が拒むのは `' '` だけである。
- `.env` の書式で、`export` だけの行（後ろに空白だけが続く行を含む）は、変数名 `export` の値なしの変数とした。compose-go はこの行の変数名を空として値を探し、見つからないので警告なしに読み飛ばす。この扱いは 2026-12-31 に変えた。compose-go v2.17.0 がこの行をエラーにするようになった（0016 で確かめた）ので、ocicompose も compose-go に合わせてエラーにした。
- `.env` の書式で、改行で終わらない最後の行も読む。`=` も `:` も含まなければ値なしの変数とする。
- `.env` の書式でも、ファイルの先頭の UTF-8 の BOM を取り除く。
- `required: false` で読み飛ばすのは、ファイルが存在しない場合（`fs.ErrNotExist`）だけとした。存在するのに読めない場合（ディレクトリを指すなど）は、docker compose と同じくエラーにする。
- `raw` の書式では、行の長さに上限を設けない。docker CLI の上限（`bufio.Scanner` の 64 KiB）は読み込みの実装によるもので、書式の規則ではないためである。

### テスト

- `internal/compose/envfile_test.go`（新規）
  - `TestParseDotenvCompat`：0012 の `a.env`、`c.env`、ディレクトリ C の `e.env` の各行の値と、展開の対象かどうか。
  - `TestParseDotenvForms`、`TestParseDotenvErrors`：BOM、CRLF、改行で終わらない最後の行、`export`、変数名に使える文字、二重引用符と一重引用符のエスケープ、閉じ引用符の後ろの空白、複数の行にまたがる値のあとの行の番号。誤りは、変数名の空白、使えない文字、空の変数名、閉じていない引用符（開き引用符のある行を報告すること）。
  - `TestParseRawEnv`、`TestParseRawEnvErrors`：0012 の `raw.env` の各行、BOM、値の末尾の空白、CRLF、UTF-8 として正しくない行、変数名の空白。
  - `TestParseEnvFileDeclarations`、`TestParseEnvFileErrors`、`TestParseEnvFileWarnings`：書き方ごとの宣言、書き方の誤りの位置とメッセージ、マップの未対応のキーの警告、`x-` で始まるキーを警告しないこと。存在しないファイルを宣言しても `Parse` がエラーにならないこと。
  - `TestLoadEnvFile`、`TestLoadEnvFileRelativeCompose`：相対パスと絶対パスの解決、作業ディレクトリではなく compose ファイルのあるディレクトリを起点にすること、読んだ順の並び、`required: false` の読み飛ばし、ファイルのパスと行の番号の記録。
  - `TestLoadEnvFileErrors`：存在しないファイルのエラーの位置と `Reason`、ファイルの中身の誤りが `<env_file のパス>:<行>: services.<name>.env_file[<添字>]: <理由>` の形になること。
  - `TestErrorFormat`：`Column` が 0 で `Line` が正の `Error` と `Warning` の書き出し。
- `internal/compose/compose_test.go`：`TestParseWarnings` の「サービスの未対応のキー」の期待値から `env_file` の警告を外した。
- `cmd/ocicompose/service_test.go`（新規）：`TestServiceEnv` で、同じファイルと複数のファイルでの重複、`environment` による上書き、値なしの `environment` が `env_file` の値を焼き込まないこと、イメージの `ENV` との優先順位を確かめた。
- `cmd/ocicompose/build_test.go`：`TestBuildEnvFile` で、`env_file` の変数が `services.json` の `Env` に入ることを確かめた。`TestBuildErrors` に、存在しない `env_file` とファイルの中身の誤りが終了コード 2 になるケースを加えた。

### 検証した環境

`make check` を次の環境で実行し、vet、lint（0 issues）、`go test -race ./...` がすべて通った。

- ホスト：macOS 27.2.1（Darwin arm64）
- Go：go1.27.4 darwin/arm64
- golangci-lint：2.15.0

### PR とマージコミット

- PR：https://github.com/Yasushi/ocicompose/pull/15
- マージコミット：`2cf410a`（`0013 env_file に対応する (#15)`）
