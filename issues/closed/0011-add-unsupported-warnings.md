# 未対応の compose 項目を警告して --strict でエラーにする

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-11-22
- Model: Opus 5.5
- Branch: feature/add-unsupported-warnings
- Polished: 2026-11-22
- Refreshed: 2026-11-18

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に警告を加えるため。
- `0005`（完了 2026-11-18）: `--strict` を build に加えるため。

## 関連 issue

- `0013`（open）: `env_file` を対応する項目に加える。`env_file` のマップに未知のキーを書いた場合の扱いを、この issue の警告に任せている。
- `0014`（open）: `healthcheck.retries` を対応する項目に加える。
- `0016`（open）: 変数の記法の警告と未定義の変数の警告を、この issue の警告と同じ仕組みで出し、`--strict` でエラーにする。
- `0017`（open）: `volumes` のうち bind を `--bake-binds` で対応する項目に加え、bind 以外の `volumes` と `--bake-binds` なしの bind を、この issue の警告で扱う。

## 目的

docs/design.md の「対応しない項目」に従い、未対応の compose 項目を警告して無視し、`--strict` を付けたらエラーにする。
試作は未対応の項目を黙って無視していたため、利用者は設定が効いていないことに気付けなかった。

## 優先度根拠

docker compose 向けの compose.yml を流用したときに、効いていない設定に気付けるようにする。
ビルドと起動の動作には必須ではない。

## 現状

- `internal/compose/compose.go` のパッケージコメント（7 行目）に「ocicompose が対応しない項目は、どの階層にあっても読み飛ばす（警告は 0011 で加える）」とある。解析の各関数は、知らないキーを `switch` の `default` なしで読み飛ばす。
  - `(*decoder).project`（156 行目）：トップレベルの `services` と `x-ocicompose` だけを読む。
  - `(*decoder).service`（220 行目）：`image`、`entrypoint`、`command`、`environment`、`user`、`working_dir`、`depends_on`、`healthcheck` だけを読む。
  - `(*decoder).healthcheck`（574 行目）：`test`、`disable`、`interval`、`timeout`、`start_period` だけを読む。
  - `(*decoder).dependencyEntry`（451 行目）：`condition` と `required` だけを読む。コメントに「condition と required 以外のキー（restart など）は読み飛ばす」とある。
  - `(*decoder).xOcicompose`（693 行目）：`base`、`user`、`privileged` だけを読む。
- `depends_on` の `condition: service_completed_successfully` は、`dependency.skipped` を立てて `Service.DependsOn` から外す（`conditionCompletedSuccessfully` の定義は 112 行目、コメントに「警告は 0011 で加える」とある）。
- `required: false` の依存で依存先のサービスがファイルにない場合は、`(*decoder).resolveDependencies`（502 行目）がエラーにせず `Service.DependsOn` から外す（510 行目）。`dependency.optional` のコメント（383 行目）に「警告は 0011 で加える」とある。
- `Parse` と `Load` は `*Project` とエラーだけを返し、警告を返す手段がない。
- `cmd/ocicompose/build.go` の `parseBuildArgs`（74 行目）は `-f`、`-t`、`--load`、`-o`、`--platform` だけを受け付け、`--strict` がない。`buildUsage`（41 行目）にも `--strict` がない。
- `build`（172 行目）は `compose.Load` のエラーを `usageError` で包み、`runBuild` が終了コード `exitUsage`（2）で終える。
- docs/design.md の「ホスト用 CLI」の節は、`build` の書式に `--strict` を含めている。「対応しない項目」の節は、`required: false` の依存先がない場合と、`x-ocicompose` の中の未知のキーの扱いを定めていない。

## 設計方針

### 警告の対象

解析が読むキーの一覧を、マップの種類ごとに 1 か所で持ち、一覧にないキーを警告の対象にする。
未対応のキーの一覧は持たない。
未対応のキーの一覧で判定すると、compose の仕様に項目が増えたときに黙って無視するためである。
対応するキーの一覧は、実装する時点で解析が読むキーと一致させる。
0013、0014、0017 がこの issue より先に完了していれば、その issue が加えたキーも一覧に含める。

警告の対象は次のとおりである。

| マップ | 対応するキー | 警告の対象 |
|---|---|---|
| トップレベル | `services`、`x-ocicompose` | それ以外のキー（`volumes`、`networks`、`configs`、`secrets`、`name`、`version` など） |
| `services.<name>` | `image`、`entrypoint`、`command`、`environment`、`user`、`working_dir`、`depends_on`、`healthcheck` | それ以外のキー（`ports`、`networks`、`build`、`restart`、`tmpfs`、`profiles`、`volumes`、`env_file` など） |
| `services.<name>.healthcheck` | `test`、`disable`、`interval`、`timeout`、`start_period` | それ以外のキー（`retries`、`start_interval` など） |
| `services.<name>.depends_on.<dep>` | `condition`、`required` | それ以外のキー（`restart` など） |
| `x-ocicompose` | `base`、`user`、`privileged` | それ以外のキー。`x-ocicompose` は ocicompose 自身の設定なので、未知のキーは書き損じとみなす |

キーのほかに、次の 2 つを警告の対象にする。

- `depends_on` の `condition: service_completed_successfully`。警告の位置は `condition` の値にする。
- `required: false` の依存で、依存先のサービスがファイルにない場合。警告の位置は依存先のサービス名のキーにする。依存は従来どおり `Service.DependsOn` から外す。compose の仕様はこの場合を警告にとどめているので、`--strict` を付けない限りビルドを止めない。

次のものは警告しない。

- `x-` で始まるキー（トップレベルの `x-ocicompose` を除く）。どの階層に書いても警告しない。`x-ocicompose` の中のキーは、上の表のとおり警告の対象にする。
- 警告の対象にしたキーの値の中身。たとえば `ports` は 1 つの警告にとどめ、要素ごとには警告しない。

マージキー（`<<`）で取り込んだキーも、直接書いたキーと同じく警告の対象にする。
警告の行と列は、取り込み元のマップに書いたキーの位置になる。
同じマップを複数のサービスで取り込んだ場合は、サービスごとにキーの位置（`Path`）が異なる警告になる。

### 警告の内容

警告には、キーの位置、項目の名前、ocicompose で同じ目的を果たす方法があればその方法を含める。
警告のメッセージは英語にする。
案内を付ける項目は次のとおりである。
ほかの項目には案内を付けず、ocicompose が対応しないことだけを書く。

| 項目 | 案内の内容 |
|---|---|
| `services.<name>.ports` | 統合イメージは各イメージの `EXPOSE` を引き継ぐので、`docker run -P` または `-p` で公開する（docs/design.md の「対応しない項目」） |
| `services.<name>.networks` | 全サービスはコンテナのネットワーク名前空間を共有し、サービス名で互いに接続できる（docs/design.md の 342 行目と 347 行目） |
| `services.<name>.build` | イメージを先にビルドし、`image` で参照する |
| トップレベルの `version` | compose の仕様では廃止された項目であり、削除してよい |
| `condition: service_completed_successfully` | ocicompose はサービスの終了を異常として扱うので、この条件に対応しない（docs/design.md の 149 行目） |

### 警告を返す API

`internal/compose` に、警告を表す型 `Warning` を加える。
フィールドは `Error` と同じく `File`、`Line`、`Column`、`Path`、`Reason` とし、`String()` は `Error.Error()` と同じ形（`<ファイル名>:<行>:<列>: <キーの位置>: <理由>`）の 1 行を返す。
`Project` にフィールド `Warnings []Warning` を加え、`Parse` と `Load` は解析に成功した場合だけ警告を入れて返す。
解析がエラーになった場合は、警告を返さずエラーだけを返す。
警告の並びは、解析が値を読む順（サービスはサービス名の昇順、マップの中はファイルに書いた順）とし、同じファイルからはいつも同じ並びになるようにする。

### --strict と CLI の出力

`build` に `--strict` を加える。
`build` は `compose.Load` のあと、イメージ内用バイナリを読む前とイメージを取得する前に、警告を処理する。

- `--strict` なし：警告を 1 つずつ `build: warning: <警告>` の形で標準エラーに書き、ビルドを続ける。
- `--strict` あり：警告が 1 つでもあれば、すべての警告を `build: <警告>` の形で標準エラーに書き、警告の数を示す 1 行を書いて、終了コード 2 で終える。最初の 1 つで止めないのは、利用者が 1 回の実行で直すべき箇所をすべて把握できるようにするためである。イメージを取得する前に止めるのは、取得と平坦化の時間を無駄にしないためである。

`buildUsage` に `--strict` の説明を加える。

### コメントと文書の更新

- `internal/compose/compose.go` の「警告は 0011 で加える」とあるコメント（7 行目、111 行目、383 行目）と、`dependencyEntry` の「読み飛ばす」とあるコメントを、実装後の挙動に合わせて書き換える。
- docs/design.md の「対応しない項目」の節に、`required: false` の依存先がない場合を警告すること、`x-ocicompose` の中の未知のキーを警告すること、`x-` で始まるキーを警告しないことを書き加える。

## スコープ外

- `volumes` のうち bind を対応する項目に加えることと、bind 以外の `volumes` と `--bake-binds` なしの bind を区別した警告は、0017 で扱う。0017 より前にこの issue を実装した場合、サービスの `volumes` は書き方によらず 1 つの未対応の項目として警告する。
- 変数の記法と未定義の変数の警告は、0016 で扱う。0016 はこの issue の `Warning` と `--strict` を使う。
- runner イメージの検査の警告（0020）を `--strict` でエラーにするかは、0020 で決める。`--strict` の対象は compose ファイルの警告である。

## テスト方針

- 単体テスト（`internal/compose`）：YAML の文字列を `Parse` に渡し、`Project.Warnings` を確かめる。
  - 設計方針の表の各マップで、未対応のキーが警告になり、`Path`、行、列、`Reason` が期待どおりであること。
  - `ports`、`networks`、`build`、`version`、`condition: service_completed_successfully` の警告に案内が含まれること。
  - `required: false` の依存先がない場合に警告になり、依存が `Service.DependsOn` から外れること。依存先がある場合は警告にならないこと。
  - `x-` で始まるキーをトップレベルとサービスに書いても警告にならないこと。`x-ocicompose` の中の未知のキーは警告になること。
  - マージキーで取り込んだ未対応のキーが、取り込み元の位置で、取り込んだサービスごとに警告になること。
  - 対応する項目だけを書いたファイル（`internal/compose/testdata/full.yml` など）では警告が 0 件であること。
  - 解析がエラーになるファイルでは、警告を返さないこと。
  - 同じファイルを 2 回解析して、警告の並びが一致すること。
- 単体テスト（`cmd/ocicompose`）：`runBuild` を呼び、終了コードと標準エラーを確かめる。
  - `--strict` なしでは、警告が `build: warning:` の形で書かれ、ビルドが成功すること。
  - `--strict` ありでは、すべての警告が書かれ、終了コードが 2 になり、出力ファイルが作られないこと。
  - `--strict` ありでも警告がなければ、ビルドが成功すること。

## 完了条件

- 設計方針の警告と `--strict` が実装され、`make check` が通る。
- テスト方針の各項目のテストがある。
- `internal/compose/compose.go` のコメントと docs/design.md が、設計方針の「コメントと文書の更新」のとおりに更新されている。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` の `ADD` に、未対応の compose 項目の警告と `build` の `--strict` を記載している。

## 解決方法

### 変更したもの

- `internal/compose/node.go`
  - 警告の型 `Warning`（`File`、`Line`、`Column`、`Path`、`Reason`）を加えた。`String()` は `Error.Error()` と同じ形の 1 行を返し、組み立ては共通の `formatLocated` で行う。
  - `decoder` に `warnings` を持たせ、警告を加える `(*decoder).warnf` を加えた。
- `internal/compose/compose.go`
  - `Project.Warnings` を加えた。`Parse` は解析に成功した場合だけ警告を入れて返す。
  - `(*decoder).unsupportedKey` を加え、`project`、`service`、`healthcheck`、`dependencyEntry` の `switch` の `default` から呼ぶ。`x-` で始まるキーは警告しない。
  - `xOcicompose` の `default` では、`x-` で始まるキーも含めて未知のキーを警告する。
  - `condition: service_completed_successfully` は `condition` の値の位置で、依存先がない `required: false` の依存は依存先のサービス名のキーの位置で警告する。
  - 案内は `topLevelHints`（`version`）と `serviceHints`（`ports`、`networks`、`build`）に置いた。`condition: service_completed_successfully` の警告には、対応しない理由を書く。
  - 「警告は 0011 で加える」とあったコメントと、「読み飛ばす」とあった関数のコメントを、実装後の挙動に合わせて書き換えた。
- `cmd/ocicompose/build.go`、`cmd/ocicompose/main.go`
  - `build` に `--strict` を加え、使い方に記載した。
  - `reportWarnings` を加え、`build` が `compose.Load` の直後（イメージ内用バイナリを読む前）に呼ぶ。`--strict` なしでは `build: warning: <警告>` を書いて続け、`--strict` ありでは `build: <警告>` をすべて書いてから `the compose file has N warning(s), which are errors with --strict` を返し、終了コード 2 で終わる。
- 単体テスト
  - `internal/compose`：`TestParseWarnings`（8 ケース）、`TestParseWarningsDeterministic`、`TestParseErrorWithoutWarnings` を加えた。`TestLoadFull` と `TestLoadMerge` で警告が 0 件であることを、`TestLoadForms` で 7 件の警告を確かめるようにした。
  - `cmd/ocicompose`：`TestBuildWarnings`（`--strict` なし、`--strict` あり、`--strict` ありで警告なしの 3 ケース）を加えた。
  - `internal/compose/testdata/full.yml` は、対応する項目だけを書いたファイルとして警告が 0 件になるように、`depends_on` の `restart: true` を `required: true` に替えた。
- docs/design.md の「対応しない項目」に、`healthcheck` と `depends_on` の各依存の未対応のキー、依存先がない `required: false` の依存、`x-ocicompose` の中の未知のキー、`x-` で始まるキーを警告しないこと、`--strict` ですべての警告を表示してから終了コード 2 で終わることを書き加えた。
- CHANGELOG.md の `## develop` の `ADD` に、警告と `--strict` を記載した。

### 検証

- `make check`：通った。
- `make e2e`：通った。所要時間は 111.7 秒だった。E2E テストは `--strict` を付けずにビルドするので、警告が出ないことまでは確かめていない。
- 環境：macOS 27.2.1（Apple Silicon、Darwin arm64）、Docker Desktop（Docker Engine 29.9.3、arm64）。
- 壊れたときに失敗するかの確認（変更は戻した）
  - `service` の `default` で警告しないように変えると、`TestLoadForms`、`TestParseWarnings`、`TestParseWarningsDeterministic` が失敗した。
  - `reportWarnings` が `--strict` でもエラーを返さないように変えると、`TestBuildWarnings` の「--strict あり」が失敗した。
  - `unsupportedKey` が `x-` で始まるキーも警告するように変えると、`TestLoadMerge` と、`TestParseWarnings` の「x- で始まるキー」と「マージキーで取り込んだ未対応のキー」が失敗した。

### 確かめていない事項

- amd64 のホストと、Docker Engine を直接使う Linux のホストでの実行。0001 で CI に組み込むときに確かめる。

### PR とマージコミット

- PR：https://github.com/Yasushi/ocicompose/pull/14
- マージコミット：`14a2c8b`（`0011 未対応の compose 項目を警告して --strict でエラーにする (#14)`）
