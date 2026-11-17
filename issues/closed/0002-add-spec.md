# services.json の型を internal/spec に定義する

- Priority: High
- Created: 2026-11-16
- Completed: 2026-11-17
- Model: Opus 5.5
- Branch: feature/add-spec
- Polished: 2026-11-16

## 目的

統合イメージの起動設定 `/.ocicompose/services.json` の型と、その読み書きの処理を `internal/spec` に定義する。

`services.json` は、ホスト用 CLI（`cmd/ocicompose`）が `build` のときに統合イメージへ書き込み、イメージ内用バイナリ（`cmd/ocicompose-init`）が `init`、`run`、`exec` のときに読む。
書く側と読む側が別のバイナリなので、両者が同じ型と同じパスを使うように、共有のパッケージに置く。

docs/design.md の「統合イメージの構造」は、この型について次の 2 点を求めている。

- `services.json` に `schemaVersion` を持たせ、イメージ内用バイナリは自分の知らない版を読んだらエラーで止まる。
- 入力が同じなら、統合イメージのレイヤーの中身を同じにする。`services.json` を収めるレイヤーも対象なので、同じ値からは同じバイト列を書き出す必要がある。

## 優先度根拠

build（0005）が書き出し、init（0007）と run、wait、exec（0008）が読み込む。
compose の解析（0003）も、この型への変換を前提にしている。
これらはすべて High なので、その前提として最初に用意する。

## 現状

- `internal/spec` は存在しない。docs/design.md の「リポジトリの構成」は、`internal/spec` を「services.json の型（両バイナリで共有）」と定めている。
- リポジトリにある Go のパッケージは `cmd/ocicompose`、`cmd/ocicompose-init`、`internal/embedded`、`internal/version` だけで、どれも `services.json` を扱わない。
- `services.json` に書くべき内容は、docs/design.md の「compose の対応範囲」「x-ocicompose」「実行時の動作」から次のとおり決まる。
  - サービスごとに、名前、rootfs の位置（`/svc/<サービス名>`）、起動するコマンドの引数、環境変数、作業ディレクトリ、ユーザー、`depends_on` の条件（`service_started` か `service_healthy`）、ヘルスチェック（コマンド、`interval`、`timeout`、`start_period`）。
  - テストコマンドについて、ユーザーと、ケーパビリティを落とさないかどうか（`x-ocicompose.privileged`）。

## 設計方針

### 型

パッケージ名は `spec` とし、次の型を定義する。

| 型 | フィールド | 意味 |
|---|---|---|
| `Spec` | `SchemaVersion int` | `services.json` の版 |
| | `Services []Service` | サービスの一覧 |
| | `Runner Runner` | テストコマンドの実行方法 |
| `Runner` | `User string` | テストコマンドのユーザー。空なら root（ケーパビリティなし） |
| | `Privileged bool` | true ならテストコマンドのケーパビリティを落とさない |
| `Service` | `Name string` | サービス名 |
| | `Root string` | サービスの rootfs の位置（例：`/svc/db`） |
| | `Argv []string` | 起動するコマンドの引数。イメージの `ENTRYPOINT` と `CMD` を compose の値で上書きした結果 |
| | `Env []string` | `KEY=VALUE` の形の環境変数。イメージの `ENV` に compose の `environment` を重ねた結果 |
| | `WorkDir string` | 作業ディレクトリ |
| | `User string` | サービスを動かすユーザー |
| | `DependsOn map[string]Condition` | 依存するサービス名と、起動を待つ条件 |
| | `Health *Health` | ヘルスチェック。nil ならヘルスチェックなし |
| `Health` | `Test []string` | ヘルスチェックのコマンドの引数。`CMD` と `CMD-SHELL` は書き出す前に解決しておく |
| | `Interval Duration` | 実行の間隔 |
| | `Timeout Duration` | 1 回の実行の制限時間 |
| | `StartPeriod Duration` | 失敗を数えない起動直後の猶予 |

- 現在の版を定数 `SchemaVersion = 1` とする。
- `Condition` は文字列の型とし、定数 `ConditionStarted`（`service_started`）と `ConditionHealthy`（`service_healthy`）を持つ。
- `Duration` は `time.Duration` を基にした型とし、JSON では `time.Duration.String` の形式の文字列（例：`"2s"`、`"1m30s"`）で書く。読み込みは `time.ParseDuration` で行い、解析できない値と負の値はエラーにする。`services.json` を人が読んで、どのような設定で作ったイメージかを調べられるようにするためである。
- 値なしの環境変数（0015）、`healthcheck.retries`（0014）、決まったテストコマンドのユーザー（0019）で増えるフィールドは、それぞれの issue で加える。

### JSON の形

- キーは、docs/design.md の `schemaVersion` に合わせて、すべて lowerCamelCase にする（`schemaVersion`、`services`、`runner`、`name`、`root`、`argv`、`env`、`workDir`、`user`、`dependsOn`、`health`、`test`、`interval`、`timeout`、`startPeriod`、`privileged`）。
- 省略できるフィールド（`workDir`、`user`、`dependsOn`、`health`、`privileged`、`startPeriod`）には `omitempty` を付ける。

例：

```json
{
  "schemaVersion": 1,
  "services": [
    {
      "name": "db",
      "root": "/svc/db",
      "argv": ["docker-entrypoint.sh", "mysqld"],
      "env": ["PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "MYSQL_DATABASE=app"],
      "health": {
        "test": ["/bin/sh", "-c", "mysqladmin ping -h 127.0.0.1"],
        "interval": "2s",
        "timeout": "5s"
      }
    }
  ],
  "runner": {
    "user": "1000:1000"
  }
}
```

### パスの定数

統合イメージの中のパスを、定数として定義する。
書き込む側（ホスト用 CLI）と読む側（イメージ内用バイナリ）でパスが一致している必要があるためである。

| 定数 | 値 | 用途 |
|---|---|---|
| `Dir` | `/.ocicompose` | ocicompose が統合イメージに置くファイルのディレクトリ |
| `BinPath` | `/.ocicompose/ocicompose` | イメージ内用バイナリ |
| `SpecPath` | `/.ocicompose/services.json` | 起動設定 |
| `RunDir` | `/run/ocicompose` | init が実行時に作るファイルのディレクトリ |
| `ReadyPath` | `/run/ocicompose/ready` | 準備完了を示すファイル |

`/run/ocicompose/env/`（0015）や `/run/ocicompose/runner.json`（0019）など、あとの issue で使うパスは、それぞれの issue で加える。

### 書き出し

- `func Marshal(s *Spec) ([]byte, error)` を用意する。
- `s.SchemaVersion` が `SchemaVersion` と一致しない場合はエラーにする。呼び出し側が版を設定し忘れたイメージを作らないためである。
- 2 空白で字下げした JSON の末尾に改行を付けて返す。
- `encoding/json` はマップのキーを並べ替えて出力するので、同じ値からは同じバイト列ができる。スライスの順序は呼び出し側が決める（build はサービス名の順に並べる。0005 で扱う）。

### 読み込み

- `func Decode(r io.Reader) (*Spec, error)` と、ファイルのパスを受け取る `func Load(path string) (*Spec, error)` を用意する。
- `schemaVersion` がない、または `SchemaVersion` と一致しない場合は、エラー `ErrUnsupportedSchemaVersion` を `%w` で包んで返す。エラーメッセージには、読んだ版と対応している版を含める。
- 未知のキーはエラーにする（`json.Decoder.DisallowUnknownFields`）。同じ `schemaVersion` のまま、書いた側と読む側でフィールドが一致しない状態を、黙って無視しないためである。
  - 統合イメージにはイメージ内用バイナリと `services.json` を同じビルドで書き込むので、通常はこの不一致は起きない。起きるのは、環境変数 `OCICOMPOSE_INIT_BINARY` で別の版のイメージ内用バイナリを埋め込んだ場合であり、そのときはエラーで止める。
- 入力の末尾に JSON の値が続く場合（2 つ目のオブジェクトなど）はエラーにする。
- サービス名の重複や、`dependsOn` の未知のサービスなど、中身の意味の検査はしない。書き出す側の compose の解析（0003）で検査するためである。

## テスト方針

単体テストを `internal/spec` に置く。モックは使わない。

- 往復：全フィールドに値を入れた `Spec` を `Marshal` して `Decode` すると、元の値と一致すること。省略できるフィールドを空にした `Spec` も同様に確かめる。
- 決定性：同じ `Spec` を 2 回 `Marshal` すると同じバイト列になること。`dependsOn` に複数のキーを入れて確かめる。
- JSON の形：`Marshal` の出力に `"schemaVersion": 1` と、時間が `"2s"` の形で含まれ、空の省略できるフィールドのキーが含まれないこと。期待する JSON を `testdata/` に置いて比べる。
- `Marshal` のエラー：`SchemaVersion` が 0 や 2 の `Spec` を渡すとエラーになること。
- `Decode` のエラー：次の入力がエラーになり、版の誤りは `errors.Is(err, ErrUnsupportedSchemaVersion)` で判別できること。
  - `schemaVersion` がない
  - `schemaVersion` が 2
  - 未知のキーがある
  - 時間の文字列が解析できない、または負である
  - JSON の値が 2 つ続く
- `Load`：`testdata/` に置いたファイルを読めること、存在しないパスでエラーになること。

## 完了条件

- `internal/spec` に、上記の型、定数、`Marshal`、`Decode`、`Load`、`ErrUnsupportedSchemaVersion` がある。
- 上記の単体テストがあり、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。

## スコープ外

- `services.json` を統合イメージのレイヤーに収める処理（0005）。
- compose ファイルから `Spec` への変換と、中身の意味の検査（0003、0005）。
- あとの issue で増えるフィールドとパス（0014、0015、0019）。

## 解決方法

`internal/spec` を新設し、設計方針のとおりに型、定数、`Marshal`、`Decode`、`Load`、`ErrUnsupportedSchemaVersion` を実装した。

### 実装

- `internal/spec/spec.go`
  - 型 `Spec`、`Runner`、`Service`、`Health`、`Condition`（`ConditionStarted`、`ConditionHealthy`）、`Duration` と、定数 `SchemaVersion = 1` を定義した。JSON のキーは lowerCamelCase で、省略できるフィールドに `omitempty` を付けた。
  - パスの定数 `Dir`、`BinPath`、`SpecPath`、`RunDir`、`ReadyPath` を定義した。
  - `Duration` は `time.Duration.String` の形式の文字列で書き出し、`time.ParseDuration` で読む。文字列でない値、解析できない値、負の値はエラーにする。
  - `Marshal` は `json.Encoder` に 2 空白の字下げを設定して書き出し、末尾に改行を付ける。`SetEscapeHTML(false)` により、ヘルスチェックのコマンドの `&&` などを `\u0026` に置き換えずに残す。`services.json` を人が読めるようにするという設計方針の目的に沿わせるためである。`s.SchemaVersion` が一致しない場合は `ErrUnsupportedSchemaVersion` を包んだエラーを返し、`nil` を渡した場合もエラーにする。
  - `Decode` は、入力全体を 1 つの JSON の値として読み、その後に空白以外が続けばエラーにする。次に `schemaVersion` だけを読んで版を検査し、一致した場合に限り `DisallowUnknownFields` で全体を読む。版の検査を未知のキーの検査より先にしたのは、新しい版の `services.json` を古いイメージ内用バイナリが読んだときに、未知のキーではなく版の不一致を原因として伝えるためである。
  - `Load` は `os.Open` で開いて `Decode` に渡し、エラーにパスを含める。
- `internal/spec/spec_test.go`、`internal/spec/testdata/full.json`、`internal/spec/testdata/omitted.json`：テスト方針の単体テストを置いた。加えて、`Marshal(nil)`、時間が数値の入力、末尾に空白だけが続く入力、空の入力、版の誤りのエラーメッセージ（`got 7`、`want 1` を含む）、パスの定数の値、`Duration` の値ごとの往復も確かめる。
- `CHANGELOG.md`：`## develop` に ADD のエントリを加えた。
- `CODEBASE.md`：「コードの配置」の表に `internal/spec/` を加えた。

### 検証

- 実行環境：Linux x86_64、Go 1.27.0、golangci-lint 2.15.0（Go 1.27.0 でビルドしたもの）
- `make check`（`go vet ./...`、`golangci-lint run`、`go test -race ./...`）が通った。
- 環境に入っていた golangci-lint は Go 1.25 でビルドされており、`go.mod` の `go 1.27.0` を対象にできずに失敗した。`GOTOOLCHAIN=go1.27.0 go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest` で入れ直して実行した。

### PR

- ブランチ：`feature/add-spec`
- PR：https://github.com/Yasushi/ocicompose/pull/2
  - 最初は作業環境が指定した `claude/stoic-babbage-otr6s7` で https://github.com/Yasushi/ocicompose/pull/1 を作ったが、issue の `Branch:` に合わせるため `feature/add-spec` に移し、#1 は閉じた。
- マージコミット：`650d78d`（`0002 services.json の型を internal/spec に定義する (#2)`）
