# docker compose の env_file の扱いを調べる

- Priority: High
- Created: 2026-11-16
- Completed: 2026-11-22
- Model: Opus 5.5
- Branch: feature/investigate-env-file
- Polished: 2026-11-22

## 関連 issue

- `0013`（open）: `env_file` の解析。この調査の結果に設計方針が依存する。
- `0015`（open）: 値なしの変数の扱い。`=` を含まない行を値なしの変数として扱うかが、この調査の結果で決まる。
- `0016`（open）: 変数展開。`env_file` の中身を展開するかと、展開に使う変数の出どころが、この調査の結果で決まる。

## 目的

docs/design.md の「実装時に確かめる事項」には、`env_file` に関する未確認の事実が 2 つある。
この issue では、その 2 つと、0013 の設計方針を確定するのに必要な周辺の事実を、docker compose の実際の挙動で確かめる。
結果をもとに 0013、0015、0016 の設計方針を確定させる。

確かめる問いは次の 3 つである。

1. docker compose は、`env_file` のファイルの中身を変数展開するか。
2. docker compose は、`env_file` 中の `=` を含まない行をどう扱うか（シェルから値を取るか、無視するか、エラーにするか）。
3. docker compose は、`env_file` のファイルの書式と compose.yml での書き方を、どこまで受け付けるか。

問い 3 を加えた理由は、docs/design.md と 0013 の記述が「`KEY=VALUE` の行の並び」「文字列とリストの両方の形式」だけであり、引用符や長い書式の扱いが決まっていないためである。
これらを決めないまま 0013 を実装すると、docker compose 向けに書いた `env_file` を読んだ結果が docker compose と一致しないことがありうる。

## 優先度根拠

0013（env_file）、0015（値なしの environment）、0016（変数展開）の設計方針がこの結果で変わる。
3 つの issue はいずれもこの issue を前提にしているので、この issue が終わるまで着手できない。

## 現状

### docs/design.md の `env_file` に関する記述

- 「対応する項目」の節は、`env_file` について「文字列とリストの両方の形式を受け付ける。ファイルは `KEY=VALUE` の行の並びとして読み、`#` で始まる行と空行は無視する。値は `environment` で上書きできる」と定めている。
- 「変数展開」の節は、問い 1 について「docker compose の挙動を実装時に確かめて合わせる」と定めている。
- 「起動時の環境変数」の節は、値なしの変数として扱う書き方の 1 つに「`env_file` のファイル中で `=` を含まない行」を挙げている。
- 「実装時に確かめる事項」の節は、問い 2 について「シェルから値を取る扱いでなければ、ocicompose もそれに合わせ、値なしの変数として扱うのは `environment` の書き方だけにする」と定めている。
- 問い 1 と問い 2 は、まだ確かめていない。

### ocicompose の `env_file` の解析

- `internal/compose/compose.go` の `decoder.service` は `env_file` のキーを読まない。`switch e.key` に `env_file` の分岐はない。
- 同じファイルの `EnvVar` は、`Value` が nil のときに値なしの変数を表す。値なしの変数の起動時の扱いは 0015 で実装する。

### compose-go が `env_file` を扱う箇所

compose-go（`github.com/compose-spec/compose-go/v2`）の 2026-11-16 時点の main（コミット `3423c00`）では、次の箇所が `env_file` を扱う。
調査では、手元の docker compose が依存する版の compose-go で同じ箇所を読む。

- `types/envfile.go`：`EnvFile` 型。`path`、`required`、`format` の 3 つの欄を持つ。
- `types/project.go`：`resolveEnvironment` が、サービスの `env_file` を順に読み、`environment` と合成する。ファイルは `dotenv.ParseWithFormat` で読む。
- `dotenv/parser.go`：`parser.parse` が行を読む。`=` を含まない行（`inherited`）は、`lookupFn` で値が見つかったときだけ結果に加え、見つからなければ結果に含めない。値は `extractVarValue` で取り出し、そこで変数を展開する。
- `dotenv/format.go`：`format` に応じてパーサを切り替える。

この節は、調査の手がかりとしてソースを読んだ範囲の要約であり、docker compose の実際の挙動とは照合していない。

## 設計方針

### 挙動の観察と根拠の取り方

- 手元の docker compose で、下に挙げる場合を書いた compose.yml と env ファイルを用意する。それぞれについて、`docker compose config` の出力と `docker compose run --rm <service> env` の出力を確かめる。
- 各場合について、シェルの環境変数と `.env` の有無を変えて実行し、値の出どころを切り分ける。
- compose-spec の仕様書（`env_file` の節と、env ファイルの書式の節）を読み、挙動が仕様で定められたものか、実装に固有のものかを区別する。
- compose-go の、上の「現状」に挙げた箇所を読み、観察した挙動の根拠にする。読む compose-go の版は、docker compose のソースの `go.mod` から特定する。
- 確かめた docker compose の版（`docker compose version` の出力）、Docker Engine の版、compose-go の版を記録する。

### 問いごとに確かめる場合

問い 1（変数展開）について、次を確かめる。

- `${VAR}` と `$VAR` を、引用符なし、二重引用符、一重引用符の値に書いた場合。
- `${VAR:-default}` などの既定値の記法を書いた場合。
- `$$` を書いた場合。
- 展開に使う変数の出どころ。シェルの環境変数、`.env`、同じ env ファイルの前の行、`environment` のどれを参照するか。
- `docker compose --env-file` を指定した場合に、`env_file` の中身の展開に影響するか。

問い 2（`=` を含まない行）について、次を確かめる。

- シェルに同名の変数がある場合とない場合。ない場合に、変数を渡さないのか、空文字列で渡すのかを区別する。
- `.env` に同名の変数がある場合に、それを参照するか。
- `KEY=` と書いた行（空文字列の値）との違い。

問い 3（書式と書き方）について、次を確かめる。

- 行頭の `export `、`=` の前後の空白、行末のコメント（`KEY=value # comment`）。
- 二重引用符の中のエスケープ（`\n` など）と、引用符で囲んだ複数行の値。
- 同じファイルに同じキーを 2 回書いた場合と、複数のファイルに同じキーを書いた場合に、どちらが優先するか。
- `environment` と `env_file` に同じキーを書いた場合に、`environment` が優先すること。
- 長い書式（`path`、`required`、`format`）。`required: false` で存在しないファイルを指定した場合と、`format` の値として受け付けるもの。
- 文法に合わない行（キーに空白を含む行など）を書いた場合のエラーの有無。

### 0013、0015、0016 と docs/design.md への反映

- 結果は `## 解決方法` に、問いごとに「挙動」「根拠（観察した出力と、仕様書または compose-go の該当箇所）」の形で書く。
- 結果をもとに、0013、0015、0016 の設計方針への反映案を書く。ocicompose の変数展開は既定で無効（docs/design.md の「変数展開」）なので、docker compose が `env_file` の中身を展開する場合は、`--interpolate` を付けないときの扱いも反映案に含める。
- 反映案が設計方針の変更を含む場合は、その issue を polish として扱い、確定前にユーザーの承認を得る。事実の追随だけなら refresh とする。
- docs/design.md の「対応する項目」「変数展開」「起動時の環境変数」の各節のうち、結果と食い違う記述を直す。問い 1 と問い 2 を「実装時に確かめる事項」から削除する。

## テスト方針

- 調査の issue なので、コードもテストも追加しない。
- 確かめに使った compose.yml と env ファイルの中身、実行したコマンド、その出力を `## 解決方法` に残し、同じ版の docker compose で再現できるようにする。

## スコープ外

- `env_file` の解析の実装。0013 で行う。
- docker compose が `.env`（プロジェクトの env ファイル）を compose ファイルの展開に使う挙動そのもの。0016 の範囲であり、この issue では `env_file` の中身の展開に関わる範囲だけを確かめる。

## 完了条件

- 問い 1、2、3 のそれぞれについて、挙動とその根拠を `## 解決方法` に書いている。
- 確かめた docker compose、Docker Engine、compose-go の版を `## 解決方法` に書いている。
- 確かめに使ったファイル、コマンド、出力を `## 解決方法` に書いている。
- 結果に合わせて、0013、0015、0016 を refresh または polish している。polish の場合は、ユーザーの承認を得ている。
- docs/design.md の該当箇所を結果に合わせて直し、「実装時に確かめる事項」から問い 1 と問い 2 を削除している。

## 解決方法

### 確かめた環境と版

- ホスト：macOS（Apple Silicon）、Docker Desktop
- `docker compose version`：`Docker Compose version v5.7.1`
- Docker Engine：29.9.3（linux/arm64）
- compose-go：v2.16.2（コミット `ddbe099`）。docker compose v5.7.1 のソース（コミット `fb1fd12`）の `go.mod` にある `github.com/compose-spec/compose-go/v2 v2.16.2` から特定した。
- compose-spec の仕様書：main のコミット `6b3a2a9`（2026-11-17）の `spec.md` の `## env_file` の節（`### Env_file format` を含む）。

### 結論

1. docker compose は `env_file` の中身を変数展開する。対象は引用符なしの値と二重引用符の値で、一重引用符の値と `format: raw` のファイルは展開しない。展開に使う値は、プロジェクトの環境（シェルの環境変数、次に `.env` または `--env-file` のファイル）、サービスの `environment` の値、同じ env ファイルとそれより前の env ファイルで先に定義した変数の順に探す。
2. `=` を含まない行は、1 と同じ出どころ（プロジェクトの環境、次にサービスの `environment`）から値を取る。見つかればその値（空文字列を含む）で渡し、見つからなければ変数を渡さない。無視もエラーもしない。
3. ファイルの書式は compose-spec の `### Env_file format` の節のとおりに解釈する。仕様書にない挙動として、`:` を区切りとして受け付けることと、閉じ引用符の後ろを同じ行の次の定義として読むことがある。compose.yml では、文字列、文字列のリスト、`path`、`required`、`format` を持つマップのリストを受け付ける。

問い 2 の結果は「シェルから値を取る扱い」に当たるので、`env_file` の `=` を含まない行を値なしの変数として扱うという docs/design.md の「起動時の環境変数」の方針は、そのまま成り立つ。

### 問い 1：変数展開の挙動

挙動は次のとおりである。下の出力 A から出力 D で確かめた。

- 引用符なしの値（`UNQ=${SHELLVAR}`、`UNQ2=$SHELLVAR`）と二重引用符の値（`DQ="${SHELLVAR}"`）は展開する。
- 一重引用符の値（`SQ='${SHELLVAR}'`）は展開せず、`${SHELLVAR}` のまま渡す。
- 既定値の記法は compose ファイルと同じ意味になる。`${UNSET_VAR:-dflt}` は `dflt`、空文字列のシェル変数に対して `${EMPTY_SHELL-dflt}` は空文字列、`${EMPTY_SHELL:-dflt}` は `dflt` になる。
- `${NOPE:?nope is required}` は、`NOPE` が未定義なら `required variable NOPE is missing a value: nope is required` で失敗する（終了コード 1）。
- 未定義の変数（`${OPT_ONLY}`）は空文字列になり、`The "OPT_ONLY" variable is not set. Defaulting to a blank string.` と警告する。
- 引用符なしの `$$` は `$` になる（`DOLLAR=a$$b` は `a$b`）。一重引用符の中の `$$` はそのまま残る（`DOLLARSQ='a$$b'` は `a$$b`）。
- 二重引用符の中の `\$` は `$` そのものになる（`DQBSDOLLAR="\$SHELLVAR"` は `$SHELLVAR`）。引用符なしの `\$` はエスケープにならず、`\` が残ったうえで展開する（`BSDOLLAR=\$SHELLVAR` は `\shell-value`）。
- 値を探す順は次のとおりである。
  1. プロジェクトの環境。シェルの環境変数が `.env` より優先する。`--env-file` を指定すると `.env` は読まず、指定したファイルを使う（出力 C で、`DOTENVREF=${DOTENV_ONLY}` が空文字列になり、`FROMENVFILEOPT=${OPT_ONLY}` が `opt-value` になった）。
  2. サービスの `environment` で値を持つ変数（`REFENV=${OVR}` は `environment` の `OVR: from-environment` を取った）。
  3. 同じ env ファイルとそれより前の env ファイルで先に定義した変数（`REFPREV=${PREV}-x` は `first-x`）。
- 3 より 1 が優先するので、シェルに同名の変数があると、同じファイルの前の行の値ではなくシェルの値を使う（出力 B で、シェルの `SHADOW=from-shell` のもとで、`SHADOW=from-file` の次の行の `REFSHADOW=${SHADOW}` が `from-shell` になった。`--env-file` を付けてシェルの `SHADOW` を定義しない出力 C では `from-file` になった）。

根拠は compose-go v2.16.2 の次の箇所である。

- `types/project.go` の `resolveEnvironment`：env ファイルを読む `loadEnvFile` に渡す `resolve` が、`projectEnv.Resolve(k)` を先に、`spec.Environment[k]`（nil でないもの）を次に探す。読み込み先の `environment` は、`spec.Environment.ToMapping()` で初期化する。
- `dotenv/godotenv.go` の `expandVariables`：`template.Substitute` に渡す探索関数が、`lookupFn` を先に、読み込み済みの変数（`envMap`）を次に探す。
- `dotenv/parser.go` の `extractVarValue`：引用符なしの値と二重引用符の値だけ `expandVariables` を呼ぶ。二重引用符の値は先に `expandEscapes` でエスケープを処理し、`\$` を `$$` に置き換える。

compose-spec の仕様書の `### Env_file format` の節は「Unquoted and double-quoted (`"`) values have Interpolation applied.」と定めており、観察した挙動と一致する。
探索の順序は仕様書に書かれておらず、compose-go の実装に固有の挙動である。

### 問い 2：`=` を含まない行の挙動

挙動は次のとおりである。下の出力 A と出力 B で確かめた。

- シェルに定義があれば、その値を渡す（`INH_SHELL` は `shell-inh`）。シェルの値が空文字列なら、空文字列で渡す（`INH_EMPTY_SHELL` は空文字列）。
- シェルになく `.env` にあれば、`.env` の値を渡す（`INH_DOTENV` は `dotenv-inh`）。
- どこにもなければ、コンテナに変数を渡さない（`INH_UNSET` はコンテナの `env` に現れない）。空文字列で渡すのではない。
- `KEY=` と書いた行は空文字列で渡す（`EMPTYV` は空文字列）。`=` を含まない行と区別される。
- `format: raw` のファイルでも、`=` を含まない行はシェルから値を取る（`RAWINH` は `shell-inh`）。

根拠は compose-go v2.16.2 の `dotenv/parser.go` の `parser.parse` である。
`locateKeyName` が改行までに `=` と `:` を見つけなかった行を `inherited` とし、`lookupFn(key)` で値が見つかったときだけ結果に加える。
`lookupFn` は問い 1 で述べた `resolveEnvironment` の `resolve` であり、プロジェクトの環境とサービスの `environment` を探す。

compose-spec の仕様書は「`=VAL` may be omitted, in such cases the variable is unset.」と書いている。
見つからない場合に変数を渡さないという点は観察と一致する。
シェルなどから値を取ることは、仕様書のこの文には書かれていない。
この扱いは、仕様書の `## environment` の節が値なしの変数について「Compose relies on you to resolve the value」と書いている扱いと同じである。

### 問い 3：書式と書き方の挙動

ファイルの書式について、出力 A、出力 B、出力 E で次を確かめた。

- `#` で始まる行と空行は無視する。
- 行頭の `export ` は取り除く（`export EXPORTED=yes` は `EXPORTED=yes`）。
- キーの前後と `=` の後の空白は取り除き、引用符なしの値の末尾の空白も取り除く（` SPACED = val ` は `SPACED=val`）。
- `=` の代わりに `:` で区切った行も受け付ける（`YAMLSTYLE: yaml-value` は `yaml-value`）。仕様書には書かれていない。
- 引用符なしの値では、空白に続く `#` から行末までを取り除く（`INLINE=val # comment` は `val`）。空白を前に置かない `#` は値の一部になる（`NOINLINE=val# not` は `val# not`）。
- 引用符で囲んだ値の中の `#` は値の一部になり、閉じ引用符の後のコメントは取り除く（`DQINLINE="val # not" # comment` は `val # not`）。
- 二重引用符の中では `\t`、`\n` などのエスケープを処理する（`DQESC="a\tb\nc"` は、タブと改行を含む値になる）。一重引用符の中と引用符なしの値では処理しない（`SQESC='a\tb'` と `UNQESC=a\tb` は `a\tb` のまま）。
- 閉じ引用符の後ろの文字は、同じ行に書いた次の定義として読む（出力 E で、`A="a" B=b` は `A=a` と `B=b` を定義し、`C="c" JUNK` の `JUNK` はシェルから値を取った。`D="d"# tight comment` は `D=d` になり、`#` から後ろはコメントになった）。仕様書には書かれていない。
- 引用符は `\` でエスケープできる（`SQQUOTE='Let\'s go'` は `Let's go`）。
- 引用符で囲んだ値は改行をまたげる（`MULTI="line1` の次の行の `line2"` は、改行を含む値 `line1` と `line2` になる）。
- 同じファイルに同じキーを 2 回書くと、あとの行が優先する（`DUP` は `two`）。
- 複数のファイルに同じキーを書くと、リストのあとのファイルが優先する（`a.env` の `INFILE_DUP=a` と `b.env` の `INFILE_DUP=b` では `b`）。
- `environment` に同じキーがあれば、`environment` が優先する（`OVR` は `from-environment`）。`environment` に値なしで書いた変数も優先し、それが解決できなければ、env ファイルに値があっても変数を渡さない（`NULLOVR` は `config` の出力で `null` になり、コンテナの `env` に現れない）。

compose.yml での書き方とエラーについて、出力 B と出力 D で次を確かめた。

- `env_file` は、文字列（`env_file: c.env`）、文字列のリスト、`path` を持つマップのリストを受け付ける。
- `required: false` のファイルが存在しなければ、黙って読み飛ばす（`missing.env`）。`required` の既定は `true` であり、存在しなければ `env file .../missing.env not found: ...` で失敗する。
- `format: raw` のファイルは、展開せず、引用符も行末のコメントも値の一部として残す（`RAWUNQ=${SHELLVAR}` は `${SHELLVAR}`、`RAWDQ="quoted $SHELLVAR"` は `"quoted $SHELLVAR"`、`RAWCOMMENT=val # comment` は `val # comment`）。
- キーに空白を含む行は `line 1: key cannot contain a space` で失敗する。閉じていない引用符は `line 2: unterminated quoted value "abc` で失敗する。

根拠は次の箇所である。

- 書式：compose-spec の仕様書の `### Env_file format` の節と、compose-go v2.16.2 の `dotenv/parser.go`（`getStatementStart`、`locateKeyName`、`extractVarValue`、`expandEscapes`）。`locateKeyName` は `=`、`:`、改行をキーの終わりとし、キーに `[A-Za-z0-9_.-]` と `[`、`]` 以外の文字があればエラーにする。
- 長い書式：compose-go v2.16.2 の `types/envfile.go` の `EnvFile`（`Path`、`Required`、`Format`）と、`types/project.go` の `loadEnvFile`（`Required` が false で存在しないファイルを読み飛ばす）。
- `format`：compose-go v2.16.2 の `dotenv/format.go` の `ParseWithFormat` は、`format` が空なら `.env` の書式を使い、登録されていない書式ならエラーにする。`raw` は compose-go ではなく docker compose v5.7.1 の `cmd/compose/compose.go` が `dotenv.RegisterFormat("raw", rawEnv)` で登録する。`rawEnv` は docker CLI の `kvfile.ParseFromReader`（`docker run --env-file` と同じ解析）で読む。
- `environment` の優先：`types/project.go` の `resolveEnvironment` の最後で、`environment.ToMappingWithEquals().OverrideBy(spec.Environment)` によって `environment` の値（値なしを含む）で上書きする。仕様書の `## env_file` の節も「This holds true even if those values are empty or undefined.」と定めている。

### 確かめに使ったファイル

ディレクトリ A（`envfile-a`）の `compose.yml`：

```yaml
name: envfile-a
services:
  s:
    image: debian:13
    env_file:
      - a.env
      - b.env
    environment:
      OVR: from-environment
      NULLOVR:
```

`a.env`：

```sh
# comment line
UNQ=${SHELLVAR}
UNQ2=$SHELLVAR
DQ="${SHELLVAR}"
SQ='${SHELLVAR}'
DEF=${UNSET_VAR:-dflt}
DEFDASH=${EMPTY_SHELL-dflt}
DEFCOLON=${EMPTY_SHELL:-dflt}
DOLLAR=a$$b
DOLLARSQ='a$$b'
DOTENVREF=${DOTENV_ONLY}
PREV=first
REFPREV=${PREV}-x
REFENV=${OVR}
INH_SHELL
INH_UNSET
INH_DOTENV
INH_EMPTY_SHELL
EMPTYV=
export EXPORTED=yes
 SPACED = val 
INLINE=val # comment
NOINLINE=val# not
DQINLINE="val # not" # comment
DQESC="a\tb\nc"
SQESC='a\tb'
UNQESC=a\tb
SQQUOTE='Let\'s go'
MULTI="line1
line2"
DUP=one
DUP=two
INFILE_DUP=a
OVR=from-env-file
NULLOVR=from-env-file
```

`b.env` は `INFILE_DUP=b` の 1 行、`.env` は `DOTENV_ONLY=dotenv-value` と `INH_DOTENV=dotenv-inh` の 2 行である。

ディレクトリ B（`envfile-b`）の `compose.yml`：

```yaml
name: envfile-b
services:
  s:
    image: debian:13
    env_file: c.env
  t:
    image: debian:13
    env_file:
      - path: raw.env
        format: raw
      - path: missing.env
        required: false
```

`c.env`：

```sh
SHADOW=from-file
REFSHADOW=${SHADOW}
YAMLSTYLE: yaml-value
BSDOLLAR=\$SHELLVAR
DQBSDOLLAR="\$SHELLVAR"
FROMENVFILEOPT=${OPT_ONLY}
DOTENVREF=${DOTENV_ONLY}
```

`raw.env`：

```sh
RAWUNQ=${SHELLVAR}
RAWDQ="quoted $SHELLVAR"
RAWCOMMENT=val # comment
RAWINH
```

`.env` は `DOTENV_ONLY=dotenv-value` の 1 行、`opt.env` は `OPT_ONLY=opt-value` の 1 行である。`missing.env` は置かない。

ディレクトリ B の下の `err1` から `err4` は、いずれも `services.s` に `image: debian:13` と `env_file: e.env`（`err4` だけ `env_file: missing.env`）を書いた `compose.yml` を持つ。
`e.env` の中身は、`err1` が `REQ=${NOPE:?nope is required}`、`err2` が `BAD KEY=v`、`err3` が `UNTERM="abc` の 1 行である。`err4` には `missing.env` を置かない。

### 実行したコマンドと出力

出力 A：ディレクトリ A のコンテナの環境変数。`sed -n l` で行末を `$` で示し、タブを `\t` で示す。

```sh
env SHELLVAR=shell-value INH_SHELL=shell-inh EMPTY_SHELL= INH_EMPTY_SHELL= \
  docker compose --project-directory envfile-a run --rm --no-deps s sh -c 'env | LC_ALL=C sort | sed -n l'
```

```text
DEF=dflt$
DEFCOLON=dflt$
DEFDASH=$
DOLLAR=a$b$
DOLLARSQ=a$$b$
DOTENVREF=dotenv-value$
DQ=shell-value$
DQESC=a\tb$
DQINLINE=val # not$
DUP=two$
EMPTYV=$
EXPORTED=yes$
HOME=/root$
HOSTNAME=17504dd00cf6$
INFILE_DUP=b$
INH_DOTENV=dotenv-inh$
INH_EMPTY_SHELL=$
INH_SHELL=shell-inh$
INLINE=val$
MULTI=line1$
NOINLINE=val# not$
OVR=from-environment$
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin$
PREV=first$
PWD=/$
REFENV=from-environment$
REFPREV=first-x$
SPACED=val$
SQ=${SHELLVAR}$
SQESC=a\\tb$
SQQUOTE=Let's go$
UNQ2=shell-value$
UNQ=shell-value$
UNQESC=a\\tb$
c$
line2$
```

末尾の `c$` と `line2$` は、`DQESC` と `MULTI` の値に含まれる改行の後の部分が、`sort` で並べ替えられたものである。
`INH_UNSET` と `NULLOVR` は現れない。
同じ条件の `docker compose config` では、`NULLOVR` は `null` になった。

出力 B：ディレクトリ B の `docker compose config`。

```sh
env SHELLVAR=shell-value SHADOW=from-shell RAWINH=shell-inh docker compose --project-directory envfile-b config
```

```text
time="2026-11-22T16:55:24+09:00" level=warning msg="The \"OPT_ONLY\" variable is not set. Defaulting to a blank string."
name: envfile-b
services:
  s:
    environment:
      BSDOLLAR: \shell-value
      DOTENVREF: dotenv-value
      DQBSDOLLAR: $$SHELLVAR
      FROMENVFILEOPT: ""
      REFSHADOW: from-shell
      SHADOW: from-file
      YAMLSTYLE: yaml-value
    image: debian:13
    networks:
      default: null
  t:
    environment:
      RAWCOMMENT: 'val # comment'
      RAWDQ: '"quoted $$SHELLVAR"'
      RAWINH: shell-inh
      RAWUNQ: $${SHELLVAR}
    image: debian:13
    networks:
      default: null
networks:
  default:
    name: envfile-b_default
```

`docker compose config` は、出力する値の `$` を `$$` と書く（出力 A のコンテナで `a$b` だった `DOLLAR` は、`config` では `a$$b` と出る）。
出力 B の `$$SHELLVAR` と `$${SHELLVAR}` は、値 `$SHELLVAR` と `${SHELLVAR}` を表す。

出力 C：ディレクトリ B で `--env-file` を指定した `docker compose config`。

```sh
env SHELLVAR=shell-value docker compose --project-directory envfile-b --env-file envfile-b/opt.env config s
```

```text
time="2026-11-22T16:55:30+09:00" level=warning msg="The \"DOTENV_ONLY\" variable is not set. Defaulting to a blank string."
name: envfile-b
services:
  s:
    environment:
      BSDOLLAR: \shell-value
      DOTENVREF: ""
      DQBSDOLLAR: $$SHELLVAR
      FROMENVFILEOPT: opt-value
      REFSHADOW: from-file
      SHADOW: from-file
      YAMLSTYLE: yaml-value
    image: debian:13
    networks:
      default: null
networks:
  default:
    name: envfile-b_default
```

出力 D：`err1` から `err4` の `docker compose config`。いずれも終了コードは 1 である。パスは一時ディレクトリの絶対パスを `.../` と略した。

```text
== err1
failed to read .../err1/e.env: required variable NOPE is missing a value: nope is required
== err2
failed to read .../err2/e.env: line 1: key cannot contain a space
== err3
failed to read .../err3/e.env: line 2: unterminated quoted value "abc
== err4
env file .../err4/missing.env not found: stat .../err4/missing.env: no such file or directory
```

出力 E：閉じ引用符の後ろに文字を書いた場合の `docker compose config`。ディレクトリ C（`envfile-c`）の `compose.yml` は `services.s` に `image: debian:13` と `env_file: e.env` を書いたもので、`e.env` は次の 3 行である。

```sh
A="a" B=b
C="c" JUNK
D="d"# tight comment
```

```sh
env JUNK=junk-value docker compose --project-directory envfile-c config s
```

```text
name: envfile-c
services:
  s:
    environment:
      A: a
      B: b
      C: c
      D: d
      JUNK: junk-value
    image: debian:13
    networks:
      default: null
networks:
  default:
    name: envfile-c_default
```

根拠は compose-go v2.16.2 の `dotenv/parser.go` である。
`extractVarValue` は閉じ引用符の直後からの残りを返し、`parser.parse` はその残りを `getStatementStart` に渡す。
`getStatementStart` は空白を読み飛ばし、`#` で始まればその行を読み飛ばし、それ以外なら次の定義の始まりとする。

### 0013、0015、0016 と docs/design.md に反映した内容

次の反映は設計方針の変更を含むので、2026-11-22 にユーザーの承認を得て、0013、0015、0016 を polish し、docs/design.md を直した。各 issue の設計方針は次のとおりである。
0013 の polish では、反映の内容に加えて、出力 E で確かめた閉じ引用符の後ろの扱いと、現行の `serviceEnv` が値なしの変数を読み飛ばすことを踏まえた合成の順序も設計方針に書いた。

- 0013（env_file）
  - compose.yml の書き方として、文字列と文字列のリストに加え、`path`、`required`、`format` を持つマップのリストを受け付ける。`required: false` で存在しないファイルは読み飛ばす。
  - `format` は、省略（`.env` の書式）と `raw` を受け付け、それ以外はエラーにする。`raw` は docker CLI の `kvfile` と同じ解析で読み、展開しない。
  - ファイルの書式は、問い 3 で確かめた規則（`export `、`:` の区切り、行末のコメント、引用符、エスケープ、複数行、あとの定義の優先）に従う。
  - compose-go の `dotenv` パッケージは使わない。この解析は読みながら必ず展開し（`extractVarValue` が `expandVariables` を呼ぶ）、展開を止める手段がないので、`--interpolate` を付けないときに値をそのまま残せないためである。展開は 0016 の処理（compose-go の `template`）に任せる。
  - 単体テストの期待値に、この issue の出力 A から E の値を使う。
- 0015（値なしの environment）
  - `env_file` の `=` を含まない行を値なしの変数として扱う。docs/design.md の「起動時の環境変数」の方針どおりである。
  - `environment` に値なしで書いた変数は、同じ名前の `env_file` の値より優先し、`env_file` の値を焼き込まない。docker compose が値なしの `environment` で `env_file` の値を上書きする挙動に合わせる。
- 0016（変数展開）
  - `--interpolate` を付けたときは、`env_file` の引用符なしの値と二重引用符の値を展開する。一重引用符の値と `format: raw` のファイルは展開しない。
  - `env_file` の展開で値を探す順は、docker compose と同じく、プロジェクトの環境（シェル、次に `--env-file` または `.env`）、サービスの `environment` の値、先に読んだ `env_file` の変数とする。
  - `--interpolate` を付けないときは、`env_file` の値を展開せずにそのまま使い、compose ファイルの値と同じく変数の記法を含む箇所を警告する（`--strict` ではエラーにする）。
  - 変数の記法を警告する対象に `$$` を加える。docker compose は `$$` を `$` にするので、展開しないと値が docker compose と一致しないためである。この変更は compose ファイルの値にも当てはまる。
- docs/design.md
  - 「対応する項目」の `env_file` の記述を、0013 の設計方針に合わせて直した。
  - 「変数展開」の節の「`env_file` で読み込むファイルの中身を展開するかどうかは、docker compose の挙動を実装時に確かめて合わせる」を、0016 の設計方針に合わせて書き換えた。変数の記法を警告する対象に `$$` を加えた。
  - 「起動時の環境変数」の節に、`env_file` の `=` を含まない行を値なしの変数として扱う根拠と、値なしの `environment` が `env_file` の値より優先することを書き足した。
  - 「実装時に確かめる事項」の節は、問い 1 と問い 2 の 2 項目しかないので、節ごと削除した。

### PR とマージコミット

- PR：https://github.com/Yasushi/ocicompose/pull/13
- マージコミット：`5d6e475`（`0012 docker compose の env_file の扱いを調べる (#13)`）
