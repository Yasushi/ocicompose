# 変更履歴

- UPDATE
  - 後方互換がある変更
- ADD
  - 後方互換がある追加
- CHANGE
  - 後方互換のない変更
- FIX
  - バグ修正

## develop

- ADD
  - 統合イメージの起動設定 `/.ocicompose/services.json` の型と読み書きを `internal/spec` に定義した
  - compose ファイルの解析を `internal/compose` に実装した。試作で対応していた項目（`image`、`entrypoint`、`command`、`environment`、`user`、`working_dir`、`depends_on`、`healthcheck`、`x-ocicompose`）を読み、誤りを位置つきのエラーとして返す
- FIX
  - `services.json` の読み込みで、大文字と小文字だけが違うキー、重複したキー、未知の依存の条件を拒否するようにした。負の時間と未知の依存の条件を書き出さないようにした。読み込みと書き出しで、UTF-8 として不正なバイト列を U+FFFD に置き換えずに拒否するようにした
