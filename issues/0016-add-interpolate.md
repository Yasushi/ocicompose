# compose の変数展開と .env に --interpolate で対応する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-interpolate
- Polished: 2026-11-22
- Refreshed: 2026-11-24

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0005`（完了 2026-11-18）: build にオプションを加えるため。
- `0012`（完了 2026-11-22）: `env_file` の中身を展開するかを確定させるため。0012 の調査で、docker compose は `env_file` の引用符なしの値と二重引用符の値を展開すると確かめた。
- `0013`（完了 2026-11-24）: `env_file` の値を、展開の対象かどうかを区別して解析結果に入れるため。

## 目的

docs/design.md の「変数展開」に従い、`--interpolate` を付けたときだけ compose の変数展開を行う。
`--env-file` で変数を読むファイルを指定できるようにする。

## 優先度根拠

変数を使っている compose.yml を流用するために必要である。既定では無効なので、ほかの機能の前提にはならない。

## 現状

- 試作は変数を展開しない。
- 0013 により、`compose.Load` は `env_file` の値を展開せずに `Service.EnvFileVars`（`compose.EnvFileVar` の並び）に入れる。並びは読んだ順であり、同じ名前の変数を 1 つにまとめない。
- `compose.EnvFileVar` は、展開の対象かどうかを `Expand` に記録する（引用符なしと二重引用符は対象、一重引用符と `format: raw` は対象外）。読んだファイルの解決したパスを `File` に、定義が始まる行の番号を `Line` に持つ。二重引用符の値の `\$` は、展開で `$` になるように `$$` にしてある。
- `cmd/ocicompose/service.go` の `serviceEnv` は、`env_file` の値を展開せずにそのまま `services.json` の `Env` に入れる。

## 設計方針

- 展開の処理には compose-go の `template` パッケージを使う。
- 変数の値は、シェルの環境変数、`--env-file` で指定したファイル（なければ compose ファイルと同じディレクトリの `.env`）の順で探す。`--env-file` は複数回指定でき、あとのものが優先する。
- 展開の対象は YAML のスカラーの値だけで、キーは展開しない。`x-ocicompose` の値も展開する。
- 未定義の変数は空文字列にして警告する。`${VAR:?message}` などはエラーにする。
- `--interpolate` なしで値に `$VAR`、`${...}`、`$$` が含まれていれば、箇所を挙げて警告し、`--interpolate` を案内する。`--strict` ではエラーにする。`$$` を警告の対象に含めるのは、docker compose が `$$` を `$` にするので、展開しないと値が docker compose と一致しないためである。
- `--interpolate` なしで `--env-file` を指定したらエラーにする。
- `--interpolate` のビルドでは、展開に使った変数の名前（値は出さない）をログに出す。

### `env_file` の値の展開

0012 で確かめた docker compose v5.7.1（compose-go v2.16.2）の挙動に合わせる。

- `--interpolate` を付けたときは、0013 が展開の対象と記録した `env_file` の値を展開する。一重引用符の値と `format: raw` の値は展開しない。
- 展開に使う値は、次の順で探し、先に見つかったものを使う。compose-go の `resolveEnvironment` が `loadEnvFile` に渡す探索関数と、`dotenv` の `expandVariables` の順序である。
  1. プロジェクトの環境。シェルの環境変数、次に `--env-file` で指定したファイル（指定がなければ `.env`）。compose ファイルの値の展開と同じものを使う。
  2. 同じサービスの `environment` で値を持つ変数。`environment` の値を展開したあとの値を使う。値なしの変数は探さない。
  3. 同じサービスの `env_file` で先に読んだ変数（同じファイルの前の行と、リストの前のファイル）。同じ名前が複数あれば、最後に読んだものを使う。展開したあとの値を使う。
- 1 が 3 より優先するので、シェルに同じ名前の変数があれば、同じファイルの前の行の値ではなくシェルの値を使う（0012 の出力 B の `REFSHADOW`）。
- 未定義の変数を空文字列にして警告すること、`${VAR:?message}` でエラーにすることは、compose ファイルの値と同じである。エラーには `env_file` のファイル名を含める。
- `env_file` の `=` を含まない行（値なしの変数）は展開しない。起動時の扱いは 0015 に従い、`--interpolate` の有無で変えない。docs/design.md の「起動時の環境変数」が、値なしの変数と `--interpolate` は互いに独立していると定めているためである。
- `--interpolate` を付けないときは、`env_file` の値を展開せずに書いたとおりに使い、展開の対象の値に変数の記法（`$VAR`、`${...}`、`$$`）があれば、compose ファイルの値と同じく警告する（`--strict` ではエラーにする）。警告の箇所には `env_file` のファイル名と行番号を含める。
- 展開に使った変数の名前をログに出すときは、`env_file` の展開に使った変数の名前も含める。

## テスト方針

- 単体テスト：docs/design.md の表の各書き方、値の探す順序、`--env-file` の優先順位、キーを展開しないこと、無効時の警告と `--strict`（`$$` を含む）、`--env-file` だけを指定したときのエラー。
- 単体テスト（`env_file`）：0012 の出力 A から C の値と一致すること。引用符なし、二重引用符（`\$` を含む）、一重引用符、`format: raw` の各値。値を探す順序（シェルが前の行より優先すること、`environment` の値を参照すること、前の行と前のファイルを参照すること）。`--env-file` を指定したときに `.env` を参照しないこと。`${VAR:?message}` のエラーにファイル名が含まれること。`--interpolate` なしの警告に、ファイル名と行番号が含まれること。

## 完了条件

- 上記が実装され、単体テストが通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `--interpolate` と `--env-file` を記載している。

## 解決方法

