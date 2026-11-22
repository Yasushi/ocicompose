# docker compose の env_file の扱いを調べる

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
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
