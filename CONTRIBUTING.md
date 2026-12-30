# ocicompose への報告と要望

ocicompose は不具合の報告と機能の要望を GitHub の issue で受け付ける。
コードの提供は受け付けず、外部からのプルリクエストはマージせずに閉じる。

## 受け付けるもの

次の 2 つを GitHub の issue で受け付ける。
issue は用意したテンプレートを使って作る。

- 不具合の報告
- 機能の要望

脆弱性は公開の issue に書かず、[SECURITY.md](SECURITY.md) の「報告の方法」に従って報告する。

## 受け付けないもの

コードの提供は受け付けない。
外部からのプルリクエストは受け付けず、作られた場合はマージせずに閉じる。

issue にも修正のコードや差分を貼らない。
代わりに再現の手順、期待する動作、実際の動作を書く。
issue で報告された不具合と要望は保守者が実装する。

## issue の書き方

テンプレートの欄を埋める。
不具合の報告では次の情報が要る。

- `ocicompose info` の出力（ocicompose のバージョン、ホストの OS とアーキテクチャ、Docker の種類と版を含む）
- 実行した `ocicompose build` のコマンド
- `docker run` の起動オプション（統合イメージの起動で起きた不具合の場合）
- compose.yml

`ocicompose info` はホスト名、ユーザー名、環境変数の値を出力しない。
compose.yml とログにパスワードなどの値が含まれる場合は伏せてから貼る。

## ライセンス

ocicompose は [Apache License 2.0](LICENSE) で提供する。
