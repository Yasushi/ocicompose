# compose ファイルを試作の範囲で解析する

- Priority: High
- Created: 2026-11-16
- Completed: 2026-11-18
- Model: Opus 5.5
- Branch: feature/add-compose-parser
- Polished: 2026-11-17
- Refreshed: 2026-11-17

## 前提となる issue

- `0002`（完了 2026-11-17）: 解析結果を `services.json` の型に変換するため。依存の条件は `internal/spec` の `spec.Condition` を使う。

## 目的

compose ファイルを読み、docs/design.md の「対応する項目」のうち試作で対応していた項目を、`internal/compose` パッケージで解析する。
解析結果は、build（0005）がイメージの設定と合成して `services.json` を作るための入力になる。

## 優先度根拠

build（0005）の入力になる。以降の compose の拡張（0011、0013、0014、0015、0016、0017）もこのパッケージに積む。

## 現状

- `internal/compose` は存在しない。
- `go.mod` に外部のモジュールへの依存はない。
- 解析結果の変換先の型は `internal/spec` にある（`spec.Service`、`spec.Health`、`spec.Condition`、`spec.Runner`）。`spec.Health.Test` は「compose の `CMD` と `CMD-SHELL` の形は、書き出す前に実行する引数へ解決しておく」と定めており、この解決は 0005 で行う。

## 設計方針

### 対象の項目

- サービスの `image`、`entrypoint`、`command`、`environment`、`user`、`working_dir`、`depends_on`、`healthcheck`（`test`、`interval`、`timeout`、`start_period`、`disable`）。
- トップレベルの `services` と `x-ocicompose`（`base`、`user`、`privileged`）。
- 上記以外のキーは、トップレベル、サービス、`healthcheck`、`depends_on` のマップ形式の各要素、`x-ocicompose` のどの階層でも読み飛ばす。未対応の項目の警告は 0011 で扱う。

### YAML の読み込み

- YAML のライブラリは `go.yaml.in/yaml/v4` を使う。試作が使っていた `gopkg.in/yaml.v3` は、リポジトリの README で保守の終了が明記されている。`go.yaml.in/yaml/v4` は YAML の組織が保守する後継で、0016 で使う compose-go（v2.17.0）も依存している。同じ用途のライブラリを 2 つ持たないために v4 を選ぶ。
- ファイル全体を `yaml.Node` として読み、既知のキーを辿って値を取り出す。構造体へ直接読み込む方式は採らない。0011 で未対応の項目を「既知のキーに含まれないもの」として警告するとき、読み飛ばしている箇所に警告を加えるだけで済むようにするためである。
- アンカーとエイリアスは参照先の値として扱う。マージキー `<<` は YAML 1.1 の merge の意味で展開する（そのマップに明示したキーが優先し、`<<` に列を書いた場合は先の要素が優先する）。compose ファイルでは `x-` の項目にアンカーを置いて共通の設定を流用する書き方が一般的であり、展開しないとその設定が読み飛ばされるためである。
- 同じマップの中のキーの重複はエラーにする。マージキーで取り込んだキーと明示したキーが同じ名前であることは重複として扱わない。
- 1 つのファイルに 2 つ目の YAML 文書があればエラーにする。空のファイルと、トップレベルがマップでないファイルもエラーにする。

### 解析結果の型

compose ファイルに書かれた値だけを表す。イメージの設定（`ENTRYPOINT`、`CMD`、`ENV`、`WORKDIR`、`USER`、`HEALTHCHECK`）との合成と、ヘルスチェックの既定値の適用は、イメージを取得したあとでしかできないので 0005 で行う。

```go
// Project は compose ファイル全体の解析結果である。
type Project struct {
	Services []Service  // サービス名の昇順
	X        XOcicompose // x-ocicompose
}

type XOcicompose struct {
	Base       string
	User       string
	Privileged bool
}

type Service struct {
	Name        string
	Image       string
	Entrypoint  []string // nil は省略。長さ 0 の非 nil は空を指定したこと
	Command     []string // Entrypoint と同じ
	Environment []EnvVar // ファイルに書いた順
	User        string
	WorkingDir  string
	DependsOn   map[string]spec.Condition
	Healthcheck *Healthcheck // nil は省略
}

// EnvVar は environment の 1 要素である。Value が nil なら値なしで書いた変数である。
type EnvVar struct {
	Name  string
	Value *string
}

type Healthcheck struct {
	Test        []string      // nil は省略（イメージの HEALTHCHECK を使う）。それ以外は先頭が NONE、CMD、CMD-SHELL のどれか
	Interval    time.Duration // 0 は省略
	Timeout     time.Duration // 0 は省略
	StartPeriod time.Duration // 0 は省略
}
```

- 型名とフィールド名は実装時に変えてよいが、上のコメントにある区別（省略と空の指定、値なしと空文字列）は保つ。
- 公開する関数は `Load(path string) (*Project, error)` と `Parse(data []byte, filename string) (*Project, error)` とする。`Load` はファイルを読んで `Parse` に渡す。`filename` はエラーメッセージに使う。

### 各項目の解析

- スカラーは、YAML のタグによらず書かれた文字列のまま取り出す（`user: 1000` は `"1000"`、`command: [sleep, 10]` は `["sleep", "10"]`）。文字列を期待する位置にマップや列があればエラーにする。null は省略と同じに扱う。
- サービス名は `^[a-zA-Z0-9][a-zA-Z0-9_.-]*$` に一致しなければエラーにする。サービス名は統合イメージの中のパス `/svc/<サービス名>` と `/etc/hosts` のホスト名に使うので、`..` や `/` を含む名前を通すと rootfs の外を指せるためである。
- `services` がない場合と、サービスが 1 つもない場合はエラーにする。
- `image` がない、または空文字列のサービスはエラーにする。
- `working_dir` は、指定した場合は絶対パスでなければエラーにする。
- `entrypoint` と `command` は、文字列なら下記の単語分割で列にし、列ならそのまま使う。空文字列と空の列は、空を指定したものとして長さ 0 の非 nil の列にする。
- 単語分割は、空白（スペース、タブ、改行）で区切り、引用符とバックスラッシュを POSIX sh の規則で解釈する。シングルクォートの中はすべて文字どおり、ダブルクォートの中のバックスラッシュは `$`、`` ` ``、`"`、`\`、改行の前でだけエスケープとして働く。変数展開、コマンド置換、グロブは行わない。閉じていない引用符と、末尾のバックスラッシュはエラーにする。`""` は空文字列の単語 1 つになる。
- `environment` は次のとおりにする。
  - 列の形式は、各要素を最初の `=` で名前と値に分ける。`=` を含まない要素は値なし（`Value` が nil）にする。
  - マップの形式は、値が null の要素を値なしにし、空文字列は空文字列の値にする。
  - 名前が空の要素と、同じ名前が 2 回出てくる場合はエラーにする。マップの形式でのキーの重複は YAML の読み込みの段階でエラーになるので、列の形式でも同じ扱いに揃える。
  - 名前に `=` を含む要素はエラーにする。変数は `NAME=VALUE` の形でプロセスに渡すので、`"C=D": "2"` を通すと、プロセスからは変数 `C` の値が `D=2` に見えるためである。列の形式は最初の `=` で分けるので、この誤りはマップの形式でだけ起きる。
  - 値なしの変数の起動時の扱い（`services.json` への記録、init での値の補完）は 0015 で行う。この issue では区別して保持するだけにする。
- `depends_on` は次のとおりにする。
  - 列の形式は、各要素を `service_started` の依存にする。
  - マップの形式は、`condition` を省略した要素を `service_started` にし、`service_started` と `service_healthy` はそのまま使う。
  - `service_completed_successfully` の要素は読み飛ばす（依存に含めない）。docs/design.md はこの値を「未対応の項目と同じく警告する」としており、警告は 0011 で加える。
  - それ以外の `condition` の値はエラーにする。
  - マップの形式の `required` は真偽値として読み、省略と null は `true` とする。`required: false` の要素は、依存先が存在しなければエラーにせずに依存から外し、存在すればほかの要素と同じく依存に含める。compose の仕様は、`required: false` の依存先がないことを警告にとどめるためである。警告は 0011 で加える。
  - 存在しないサービスへの依存（`required: false` の要素を除く）と、依存の循環（自分自身への依存を含む）はエラーにする。循環のエラーには、循環をなすサービス名の並び（例：`a -> b -> a`）を含める。探索はサービス名の昇順で行い、同じ入力から同じメッセージが出るようにする。
- `healthcheck` は次のとおりにする。
  - `test` が文字列なら `["CMD-SHELL", <文字列>]` にする。列なら、先頭が `NONE` で長さが 1、先頭が `CMD` で長さが 2 以上、先頭が `CMD-SHELL` で長さがちょうど 2 のどれかでなければエラーにする。空の列もエラーにする。
  - `CMD` に続くコマンド名が空文字列の場合と、`CMD-SHELL` のコマンド（文字列の形式を含む）が空白だけの場合はエラーにする。空白だけのコマンドを `sh -c` に渡すと何もせずに成功し、ヘルスチェックが常に成功して `service_healthy` の依存が準備の前に起動してしまうためである。
  - `disable: true` は `Test` を `["NONE"]` にする。`disable: true` と `test` を同時に書いた場合はエラーにする。`disable` に真偽値以外を書いた場合もエラーにする。
  - `interval`、`timeout`、`start_period` は `time.ParseDuration` で解析し、解析できない値と負の値はエラーにする。`0s` は省略と同じに扱う。
  - 既定値（試作の `interval` 2 秒、`timeout` 5 秒）は 0005 で適用する。
- `x-ocicompose` の `base` と `user` は文字列、`privileged` は真偽値として読む。`privileged` に真偽値以外を書いた場合はエラーにする。

### エラー

- エラーは呼び出し元に返す。試作のように `log.Fatal` で終了しない。終了コードを 2 にするのは呼び出し側（0005）の役目である（docs/design.md の「終了コード」）。`Load` が返すエラーは、ファイルを読めない場合も含めてすべて「compose ファイルや引数の誤り」にあたる。
- エラーメッセージは英語で、`<ファイル名>:<行>:<列>: <キーの位置>: <理由>` の形にする。キーの位置は `services.db.healthcheck.interval` のようにトップレベルからのキーをドットでつなぎ、サービス名を含める。行と列は、原因となった YAML のノードの位置を使う。ファイルを読めない場合など、ノードがない場合は行と列を省く。
- 最初に見つけた誤りで止めて返す。

## テスト方針

- 単体テストで確かめる。モックやスタブは使わない。
- 正常系の入力は `internal/compose/testdata/` に compose ファイルとして置き、`Load` で読む。異常系の入力は、テストの表に短い YAML を直接書き、`Parse` で読んでよい。
- 正常系で確かめること:
  - 全項目を書いたファイルの解析結果が、期待する `Project` と一致する。
  - `entrypoint` と `command` の文字列と列の両方の形式、省略（nil）と空の指定（長さ 0）の区別。
  - 単語分割の引用符（シングル、ダブル、空の引用符）とバックスラッシュ。
  - `environment` の列とマップの両方の形式、値なし（列の `=` なしの要素、マップの null）と空文字列の区別、ファイルに書いた順の保持。
  - `depends_on` の列とマップの両方の形式、`condition` の省略、`service_completed_successfully` の読み飛ばし、`required: false` の依存先が存在する場合と存在しない場合。
  - `healthcheck` の `test` の文字列と列の形式、`disable: true` が `["NONE"]` になること、時間の解析。
  - スカラーのタグによらない取り出し（数値の `user`、数値を含む `command` の列）。
  - アンカー、エイリアス、マージキーで共通の設定を流用したファイル。明示したキーがマージキーの値より優先すること。
  - サービスがサービス名の昇順に並ぶこと。
  - 未知のキーを読み飛ばすこと。
- 異常系で確かめること（エラーメッセージにファイル名、行、キーの位置が含まれることも確かめる）:
  - 空のファイル、トップレベルがマップでないファイル、2 つ目の文書があるファイル、キーの重複。
  - `services` がない、サービスが 1 つもない、サービス名が規則に合わない、`image` がない。
  - `working_dir` が相対パス。
  - 閉じていない引用符、末尾のバックスラッシュ。
  - `environment` の名前が空、名前の重複、マップの形式で名前に `=` を含む。
  - `depends_on` の未知の `condition`、存在しないサービスへの依存、自分自身への依存、3 つ以上のサービスにまたがる循環（メッセージに `a -> b -> c -> a` の形の並びを含む）。
  - `healthcheck.test` の不正な列（空、先頭が不明、`NONE` に続く要素、`CMD` だけ、`CMD` のコマンド名が空、`CMD-SHELL` の要素が 3 つ以上、`CMD-SHELL` のコマンドが空）、文字列の `test` が空または空白だけ、`required` に真偽値以外、`disable` と `test` の同時指定、解析できない時間、負の時間。
  - 文字列を期待する位置のマップと列、真偽値を期待する位置の文字列。
- `Load` に存在しないパスを渡した場合のエラー。

## 完了条件

- `internal/compose` に `Load`、`Parse` と解析結果の型があり、上記の設計方針のとおりに解析し、誤りをエラーとして返す。
- `go.mod` が `go.yaml.in/yaml/v4` に依存し、`gopkg.in/yaml.v3` に依存していない。
- 上記の単体テストがあり、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- `CHANGELOG.md` の `## develop` の ADD に「compose ファイルの解析を `internal/compose` に実装した」旨のエントリがある。
- `CODEBASE.md` の「コードの配置」の表に `internal/compose/` がある。

## スコープ外

- イメージの設定との合成、ヘルスチェックの既定値の適用、`services.json` への変換（0005）。
- 未対応の項目と `service_completed_successfully` の警告、`--strict`（0011）。
- `env_file`（0013）、`healthcheck.retries`（0014）、値なしの変数の起動時の扱い（0015）、変数展開（0016）、`volumes` の bind（0017）。

## 解決方法

ブランチ `feature/add-compose-parser` の実装のコミット `a8ef027`、レビューの指摘に対応したコミット `0ddce65`、PR の確認事項への回答を受けて対応したコミット `2ba66e5`で、次のように変えた。

### 変更内容

- `go.mod` に `go.yaml.in/yaml/v4` v4.0.0 への依存を加えた。`gopkg.in/yaml.v3` には依存していない。
- `internal/compose/compose.go`
  - 解析結果の型 `Project`、`XOcicompose`、`Service`、`EnvVar`、`Healthcheck` と、`Load`、`Parse` を設計方針のとおりに定義した。省略と空の指定（`Entrypoint` と `Command` の nil と長さ 0）、値なしと空文字列（`EnvVar.Value` の nil と `""`）を区別して保持する。
  - 各項目の解析、サービス名の規則の検査、依存先の存在と循環の検査を実装した。循環の探索はサービス名の昇順で行い、`a -> b -> c -> a` の形の並びをメッセージに含める。
- `internal/compose/node.go`
  - エラーの型 `Error` を公開した。`Error()` は `<ファイル名>:<行>:<列>: <キーの位置>: <理由>` の形で、ノードがない場合は行と列を、キーの位置がない場合はキーの位置を省く。`Unwrap` で原因のエラーを返すので、`Load` がファイルを読めない場合は `errors.Is(err, fs.ErrNotExist)` で確かめられる。
  - `yaml.NewLoader` で 1 つ目の文書を読み、2 つ目の文書があればその位置でエラーにする。文書がなければ（空のファイル、コメントだけのファイル）エラーにする。
  - `yaml.Node` への読み込みはキーの重複を検出しないので、`checkDuplicateKeys` で文書全体のマップのキーの重複を確かめる。解析が読み飛ばす項目の中も確かめる。マージキーと、引用符で囲んだ文字列のキー `"<<"` は別のキーとして比べる。
  - マージキーの展開（`expand`）は、明示したキーを優先し、列では先の要素を優先する。取り込んだキーはマージキーを書いた位置に並べるので、マップの形式の `environment` もファイルに書いた順になる。展開の結果はノードごとに覚え、アンカーを倍々に取り込むファイルでも展開を繰り返さない。マージキーが自分自身を取り込む循環はエラーにする。
- `internal/compose/words.go`：`entrypoint` と `command` の単語分割 `splitWords` を、設計方針の POSIX sh の規則で実装した。
- テスト
  - 正常系は `internal/compose/testdata/` の `full.yml`（全項目）、`forms.yml`（形式の違い、省略と空の指定、スカラーの取り出し、単語分割、未知のキー）、`merge.yml`（アンカー、エイリアス、マージキー）を `Load` で読む。
  - 異常系は `TestParseErrors` の表に短い YAML を書き、エラーメッセージの全体を比べる。テスト方針に挙げた入力をすべて含む。
  - `TestSplitWords` と `TestSplitWordsErrors` で、単語分割を文字列から直接確かめる。
  - `TestParseAccepts` で、誤りと紛らわしいが正しい入力（`service_completed_successfully` の要素が循環をなさないこと、`required: false` の依存、文字列のキー `"<<"` とマージキーの併記）を確かめる。
  - `TestParseMergeExponential` で、アンカーを 40 段にわたって倍々に取り込むファイルを解析できることを確かめる。
  - `TestLoadNotExist` で、存在しないパスを `Load` に渡した場合のエラーを確かめる。
- `CHANGELOG.md` の `## develop` の ADD にエントリを加え、`CODEBASE.md` の「コードの配置」の表に `internal/compose/` を加えた。

### 設計方針に書かれていない点の決め方

- `depends_on` の列の形式で同じサービスを 2 回書いた場合はエラーにした。compose の仕様の JSON Schema が、この列に `uniqueItems` を課しているためである。
- `service_completed_successfully` の要素は依存に含めないが、依存先が存在することは確かめる。依存先の名前の書き損じを、ほかの条件と同じくエラーにするためである。循環の探索では、この要素を辿らない。
- `services` が null の場合は、サービスが 1 つもない場合と同じエラーにした。サービスの値が null の場合は、空のマップとして扱い、`image` がないエラーになる。
- 列の要素が null の場合（`command: [a, ~]` など）は、文字列でないとしてエラーにした。列の要素には省略の意味がないためである。

### 設計方針に加えた規則

`/code-review high` の指摘のうち、次の 3 件は設計方針の変更や追加が必要なので、いったん対応せずに PR の確認事項に挙げた。
この PR で対応するとの回答を受け、設計方針とテスト方針に規則を加えて実装した。

- `depends_on` のマップの形式の `required: false` を読み飛ばしていたので、存在しないサービスへの依存が `required: false` でもエラーになっていた。`required` を読み、`required: false` の依存先がなければ依存から外すようにした。
- マップの形式の `environment` で、`=` を含む変数名（`"C=D": "2"`）を受け付けていた。エラーにした。
- `healthcheck.test` の空文字列（`test: ""` と `[CMD-SHELL, ""]`）を受け付けていた。空白だけのコマンドもあわせてエラーにした。`[CMD, ""]` も、実行できないコマンドなのでエラーにした。

### 検証結果

- `make check`（`go vet`、`golangci-lint run`、`go test -race ./...`）が通った。実行環境は Linux amd64（クラウドの Claude Code のコンテナ）、Go 1.27.0、golangci-lint 2.15.0（go1.27.0 でビルドしたもの）である。
- この環境には mise がなく、導入済みの golangci-lint 2.5.0 は go1.25 でビルドされていて Go 1.27 のモジュールを解析できなかった。このため `go install` で golangci-lint 2.15.0 を go1.27.0 でビルドして使った。

### PR とマージコミット

- ブランチ：`feature/add-compose-parser`
- PR：https://github.com/Yasushi/ocicompose/pull/5
- マージコミット：`6187835`（`0003 compose ファイルを試作の範囲で解析する (#5)`）
