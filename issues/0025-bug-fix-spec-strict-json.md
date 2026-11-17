# services.json の読み書きを encoding/json/v2 で厳密にする

- Priority: High
- Created: 2026-11-17
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/fix-spec-strict-json
- Polished: {YYYY-MM-DD}

## 関連 issue

- `0002`（完了 2026-11-17）: `internal/spec` を実装した issue。この issue は、そのコードレビューで見つかった不備を直す。
- `0003`（open）、`0005`（open）、`0007`（open）: `internal/spec` を使う側。この issue の修正で、読み書きがエラーになる入力が増える。

## 目的

`internal/spec` の `Decode` が、0002 の設計方針では拒否するはずの入力を受け入れている。これを拒否するようにする。
あわせて、`Decode` が読めない `services.json` を `Marshal` が書き出せる状態を直す。

0002 は、「同じ `schemaVersion` のまま、書いた側と読む側でフィールドが一致しない状態を、黙って無視しない」ことを求めている。
現状の `Decode` は、次の入力をエラーにしない。

- 正しいキーと大文字と小文字だけが違うキー（`"WorkDir"`、`"SCHEMAVERSION"` など）
- 同じキーの重複。最後の値だけが残り、それより前の値は捨てられる
- `dependsOn` の値に書かれた、`service_started` と `service_healthy` 以外の条件

`Marshal` は、負の時間をそのまま書き出す。
`Decode` は負の時間をエラーにするので、build は成功するのに、起動時に init が止まる統合イメージができる。

## 優先度根拠

`services.json` の形式の検査は、書く側（0005）と読む側（0007）の両方が前提にする。
0003 以降の実装が始まってから直すと、それらの実装とテストも直すことになる。
修正の範囲は `internal/spec` に閉じていて小さい。

## 再現手順

環境: Linux x86_64、Go 1.27.0、`main` の `fd096db`。

1. 次の入力を `spec.Decode` に渡す。

   ```json
   {"SCHEMAVERSION":1,"Services":[{"NAME":"db","root":"/svc/db","argv":[],"env":[],"WorkDir":"/x","workdir":"/y","dependsOn":{"a":"bogus"}}],"runner":{}}
   ```

2. エラーにならず、次の値が返る。

   ```text
   &{SchemaVersion:1 Services:[{Name:db Root:/svc/db Argv:[] Env:[] WorkDir:/y User: DependsOn:map[a:bogus] Health:<nil>}] Runner:{User: Privileged:false}}
   ```

   - `SCHEMAVERSION`、`Services`、`NAME`、`WorkDir`、`workdir` が、それぞれのフィールドに対応付けられている。
   - `WorkDir` の `/x` は捨てられ、`/y` だけが残っている。
   - `dependsOn` の `bogus` が、そのまま `Condition` として入っている。

3. `Health.Interval` に `Duration(-2 * time.Second)` を入れた `Spec` を `spec.Marshal` に渡す。エラーにならず、`"interval": "-2s"` を書き出す。
4. 3 の出力を `spec.Decode` に渡す。`duration must not be negative` のエラーになる。

## 現状

### Decode と Marshal の実装

- `internal/spec/spec.go` は `encoding/json`（v1）で読み書きする。
- v1 は、JSON のキーと構造体のフィールド名を、大文字と小文字を区別せずに対応付ける。`DisallowUnknownFields` は、大文字と小文字だけが違うキーを未知のキーとして扱わない。
- v1 は、同じキーの重複をエラーにしない。
- `Decode` は、版の検査のために `schemaVersion` だけを持つ構造体へ `json.Unmarshal` し、そのあと `DisallowUnknownFields` を付けた `json.Decoder` で全体を読み直す。
- `Decode` の末尾のデータの検査は、入力を `json.RawMessage` に読んだあと、`dec.Token()` が `io.EOF` を返すかどうかで行う。`err` が `nil` かどうかで 2 つの分岐に分かれ、どちらもほぼ同じメッセージのエラーを返す。
- `Condition` は `string` を基にした型で、`UnmarshalJSON` を持たない。どの文字列でも読み込める。
- `Duration.UnmarshalJSON` は負の値をエラーにするが、`Duration.MarshalJSON` は値の符号を調べない。
- `Marshal` は `json.Encoder` に `SetEscapeHTML(false)` と `SetIndent("", "  ")` を設定して書き出す。v1 はマップのキーを並べ替えて書き出すので、出力は決定的である。
- `internal/spec/spec_test.go` の `TestDecodeErrors` には、大文字と小文字だけが違うキー、重複したキー、未知の `Condition` の値を確かめる場合がない。

### encoding/json/v2 の動作の確認結果

Go 1.27 では、`GOEXPERIMENT` を指定しなくても `encoding/json/v2` を使える。
この作業環境（Linux x86_64、Go 1.27.0）で、次のことを確かめた。

- `json.Unmarshal(..., json.RejectUnknownMembers(true))` は、`{"WorkDir":"/x"}` を `unknown object member name "WorkDir"` でエラーにする。
- 同じキーの重複を `duplicate object member name` でエラーにする。
- 末尾に続く値を `invalid character '{' after top-level value` でエラーにする。

作業用のディレクトリで、`internal/spec/spec.go` を設計方針のとおりに v2 へ置き換える試作もした。試作はリポジトリに入れていない。

- `privileged` と `startPeriod` を `omitzero` にすれば、`testdata/full.json` と `testdata/omitted.json` を変えないまま、既存のテストがすべて通る。
- `Services` が nil の `Spec` を書き出すと、`"services": []` になる。

## 設計方針

### encoding/json/v2 への移行

`internal/spec` の JSON の読み書きを、`encoding/json/v2` と `encoding/json/jsontext` に移す。
大文字と小文字の違い、キーの重複、末尾のデータの 3 つは、v2 の標準の動作で拒否される。

v1 のまま検査を書き足す案は採らない。
v1 で大文字と小文字の違いと重複を検出するには、トークン列を辿り、各オブジェクトのキーを位置ごとに許可するキーの一覧と照合する処理が要る。
その一覧は構造体のタグと同じ内容になり、フィールドを足すたびに両方を直す必要がある。

読み込みは次のようにする。

- `json.UnmarshalRead` に `json.RejectUnknownMembers(true)` を付けて読む。キーは大文字と小文字を区別して対応付けられ、重複したキーと末尾に続くデータはエラーになる。
- `json.RawMessage` と `dec.Token()` による末尾の検査は要らなくなるので消す。2 つに分かれた分岐もこれで消える。
- 版を未知のキーより先に検査するという 0002 の順序は保つ。入力を一度 `[]byte` に読み、`schemaVersion` だけを持つ構造体に `RejectUnknownMembers` を付けずに読む。版が一致したら、`RejectUnknownMembers(true)` を付けて全体を読む。
- 1 回目の読み込みも v2 で行い、大文字と小文字を区別させる。`"SchemaVersion": 1` は、版がないものとして `ErrUnsupportedSchemaVersion` になる。

書き出しは次のようにする。

- `json.Marshal` に `json.Deterministic(true)` と `jsontext.WithIndent("  ")` を付けて書き出し、末尾に改行を付ける。
- v2 は、標準の動作ではマップのキーを並べ替えない。`json.Deterministic(true)` はそのために付ける。
- v2 は、標準の動作で HTML 向けのエスケープをしない。`SetEscapeHTML(false)` に当たる設定は要らない。

v2 では `omitempty` の意味が v1 と違う。v2 の `omitempty` は JSON として空の値（`""`、`null`、`[]`、`{}`）だけを省き、`false`、`0`、`"0s"` は省かない。
0002 の JSON の形を変えないように、タグを次のように付け直す。

- `privileged`（`bool`）と `startPeriod`（`Duration`）には `omitzero` を付ける。
- `workDir`、`user`、`dependsOn`、`health` は、`omitempty` と `omitzero` のどちらでも同じ出力になる。どちらに揃えるかは実装時に決め、理由を `## 解決方法` に書く。

v2 は、nil のスライスとマップを、標準の動作では `null` ではなく `[]` と `{}` で書き出す。この動作をそのまま使い、`json.FormatNilSliceAsNull(true)` は付けない。

- `argv` と `env` が nil の `Spec` の出力は、0002 の `null` から `[]` に変わる。読み込んだ結果も、nil から空のスライスに変わる。
- nil と空のスライスを区別する用途はない。`null` は、人が読んだときに「値がない」のか「空」なのかで迷わせる。
- `json.FormatNilSliceAsNull(true)` を付けて 0002 と同じく `null` で書き出す案は、上の理由で採らない。
- 統合イメージの書き出しは 0005 で初めて行うので、既存のイメージとの互換性には影響しない。

`testdata/full.json` と `testdata/omitted.json` は変えない。0002 の JSON の形を保ったことは、この 2 つが変更の前後で同じバイト列であることで確かめる。

### Condition の値の検査

- `Condition` に `UnmarshalJSON` を持たせ、`service_started` と `service_healthy` 以外の値をエラーにする。エラーメッセージには、読んだ値と受け入れる値の両方を含める。
- `Condition` に `MarshalJSON` を持たせ、`Marshal` も同じ条件でエラーにする。

### Duration の書き出しの検査

- `Duration.MarshalJSON` で、負の値をエラーにする。読む側と同じ条件を書く側でも確かめ、読めない `services.json` を build の時点で拒否する。

### 意味の検査と形の検査の境界

- 0002 の「中身の意味の検査はしない」という方針は変えない。サービス名の重複や、`dependsOn` の未知のサービスは、引き続き検査しない。
- `Condition` の値と時間の符号は、1 つの値だけを見て判定できるので、形の検査として扱う。`Decode` がすでに行っている時間の文字列の解析と同じ種類の検査である。サービス名の重複のように、複数の値を突き合わせる検査は意味の検査として扱う。

## テスト方針

`internal/spec` の単体テストに加える。モックは使わない。

- `TestDecodeErrors` に次の入力を加え、エラーになること、そのエラーが `ErrUnsupportedSchemaVersion` ではないことを確かめる。
  - 最上位のキーの大文字と小文字だけが違う（`"Services"`）
  - サービスのキーの大文字と小文字だけが違う（`"WorkDir"`）
  - ヘルスチェックのキーの大文字と小文字だけが違う（`"Interval"`）
  - 同じキーが重複している（`"workDir"` を 2 回）
  - `dependsOn` の値が未知の条件である（`"bogus"`、空文字列）
- `"SchemaVersion": 1`（大文字と小文字だけが違う）だけを持つ入力が、`ErrUnsupportedSchemaVersion` になることを確かめる。
- 次の `Spec` が、`Marshal` でエラーになることを確かめる。
  - `Interval`、`Timeout`、`StartPeriod` のいずれかが負である
  - `DependsOn` の値が未知の条件である
- 既存のテスト（往復、決定性、`testdata/` との比較、省略キー）が、`testdata/` を変えずに通ることを確かめる。
- `argv` と `env` が nil の `Spec` を `Marshal` すると `"argv": []` と `"env": []` になり、それを `Decode` すると空のスライスになることを確かめる。

## 完了条件

- `internal/spec` が `encoding/json`（v1）を使わず、`encoding/json/v2` と `encoding/json/jsontext` で読み書きしている。
- 再現手順の 1 の入力が、`Decode` でエラーになる。
- 負の時間を持つ `Spec` と、未知の `Condition` を持つ `Spec` が、`Marshal` でエラーになる。
- `testdata/full.json` と `testdata/omitted.json` を変えずに、既存のテストと追加のテストが通り、`make check` が通る。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- `CHANGELOG.md` の `## develop` に、FIX のエントリ「`services.json` の読み込みで、大文字と小文字だけが違うキー、重複したキー、未知の依存の条件を拒否するようにした。負の時間を書き出さないようにした」を加えている。

## スコープ外

- サービス名の重複、`dependsOn` の未知のサービス、`Health.Test` が空であることなど、中身の意味の検査。0002 の方針どおり、書き出す側の compose の解析（0003）で検査する。
- 時間が 0 であること（`interval: 0s` など）の扱い。compose での意味が絡むので、0003 と 0014 で扱う。

## 解決方法
