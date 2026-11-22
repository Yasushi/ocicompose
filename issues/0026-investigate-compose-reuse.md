# docker compose 用の compose ファイルを書き換えずに流用する方法を検討する

- Priority: Medium
- Created: 2026-11-22
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/investigate-compose-reuse
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-22

## 関連 issue

- `0011`（完了 2026-11-22）: 未対応の compose 項目を警告し、`--strict` でエラーにする。この issue で検討する「未対応のキーを警告せずに無視する」動作は、0011 の警告の出し方に関わる。
- `0016`（open）: `x-ocicompose` の値も変数展開の対象にしている。`x-ocicompose` を compose ファイルの外から渡す場合に、その値を展開するかが関わる。
- `0019`（open）: テストコマンドのユーザーを `docker run` 時の `OCICOMPOSE_USER` で上書きする。`x-ocicompose.user` を外から渡す仕組みと役割が重なる。

## 目的

docker compose ですでに使っている compose ファイルを、書き換えずに ocicompose でビルドできるようにする方法を検討し、採る方式を決める。
検討の対象は次の 2 つである。

- 未対応のキーを、警告を出さずに単純に無視する動作。
- `x-ocicompose` の設定を、compose ファイルの外から注入する仕組み。

結論が成果物であり、実装は結論に基づいて別の issue で行う。

## 優先度根拠

docs/design.md は、警告して無視する方式を「docker compose で使っている compose.yml をそのまま流用できるようにするため」に選んでいる。
現在の設計では、runner イメージなどの設定を compose ファイルの `x-ocicompose` に書く必要があり、流用する compose ファイルを書き換えることになる。
この点は流用という目的に直接関わるが、0011 の警告と `x-ocicompose` を書き足す運用で当面は回避できるので、Medium とする。

## 現状

- `x-ocicompose` は compose ファイルのトップレベルからだけ読む（`internal/compose/compose.go` の `(*decoder).xOcicompose`）。項目は `base`、`user`、`privileged` である。
- `x-ocicompose.base` を省略すると runner の `/` が空になり、テストコマンドを実行できない（docs/design.md の「役割」）。テストコマンドを実行する用途では、`base` の指定が事実上必須である。
- 0011 は、未対応のキーを警告し、`--strict` でエラーにする。警告を出さずに無視する動作は定めていない。
- docs/design.md は、`--bake-binds` と `--interpolate` をコマンドラインのオプションにし、`x-ocicompose` の設定にしない理由を「ホストのものをイメージに取り込むかどうかをビルドのたびに明示させるため」としている。
- `x-ocicompose.user` は、`docker run` 時に `OCICOMPOSE_USER` で上書きする設計である（0019）。`x-ocicompose.privileged` は実行時に上書きできない。

## 検討する論点

詳細は polish で詰める。現時点で挙がっている論点は次のとおりである。

- 未対応のキーを警告せずに無視する動作について
  - 必要か。0011 の警告は出るだけでビルドを止めないので、警告を消したい理由（CI のログ、警告の量など）を確かめる。
  - 無視する範囲。すべての警告か、キー単位か、`ports` や `networks` のように docker compose では必須でも ocicompose では意味を持たないキーだけか。
  - 指定の方法。コマンドラインのオプションか、設定ファイルか。
  - `--strict` との関係。
- `x-ocicompose` を外から注入する仕組みについて
  - 渡し方の候補：`build` のオプション（`--base` など）、別のファイル（docker compose の複数の `-f` のように、compose ファイルに重ねる上書き用のファイル）、環境変数。
  - compose ファイルの `x-ocicompose` と外から渡した値の両方がある場合の優先順位。
  - `privileged` を外から渡せるようにするか。docs/design.md は `privileged` を「ビルド時に決める設定」として実行時に緩められないようにしている。ビルド時のオプションで渡すことがこの方針に反しないかを確かめる。
  - 外から渡した値を 0016 の変数展開の対象にするか。
  - 0019 の `OCICOMPOSE_USER` との役割の分担。

## 設計方針

polish で決める。

## テスト方針

調査の issue なので、コードのテストはない。
docker compose の挙動を確かめる場合は、確かめた環境（docker compose の版、ホストの OS とアーキテクチャ）と手順を `## 解決方法` に書く。

## 完了条件

- 2 つの検討対象のそれぞれについて、採る方式と、採らなかった案とその理由を `## 解決方法` に書いている。
- 採る方式を docs/design.md に反映するか、反映を別の issue として起票している。
- 実装が必要な場合は、実装の issue を起票している。
- 0011、0016、0019 の方針に影響がある場合は、その issue を refresh または polish している。

## 解決方法
