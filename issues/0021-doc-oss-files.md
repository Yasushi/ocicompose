# OSS として公開するための付帯ファイルを用意する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/doc-oss-files
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-22

## 関連 issue

- `0010`（完了 2026-11-22）: 停止の処理と `OCICOMPOSE_STOP_TIMEOUT` を実装する。README.md の `docker stop` の猶予の記載は、0010 の動作を前提にする。

## 目的

docs/design.md の「OSS としての付帯ファイル」の表にあるファイルを用意する。

## 優先度根拠

公開の前提だが、実装の進行を妨げない。README の内容は機能がそろうほど正確に書ける。

## 現状

- LICENSE、README.md、CONTRIBUTING.md、SECURITY.md、`.github/ISSUE_TEMPLATE` は存在しない。
- CHANGELOG.md はある。
- 開発環境とビルドの手順は CODEBASE.md に書いている。

## 設計方針

- LICENSE：Apache License 2.0 の全文を、apache.org が配布する原文のとおりに置く。
- README.md：概要、インストール（mise）、最初の例、必要な起動オプション（`--cap-add SYS_ADMIN`、`--security-opt apparmor=unconfined`）、制約（同じポートで待ち受けるサービスは置けない、など）、文書への案内。
  - `docker stop` の猶予についての注意も書く。Docker Desktop は、デーモンの `default-stop-timeout` を 3 秒に設定することがある。この場合、`-t` を付けない `docker stop` は、init の待ち時間（既定 8 秒、`OCICOMPOSE_STOP_TIMEOUT`）に届く前にコンテナを強制終了する。そのため、テストコマンドとサービスが SIGTERM で終わらないことがあり、終了コードは 137 になる。init の停止の処理を最後まで動かすには、`docker stop -t 10` のように猶予を明示する。docs/design.md の「停止」に同じ内容がある。
- CONTRIBUTING.md：開発環境の用意、ビルド、テストの実行方法、コミットとプルリクエストの方針。CODEBASE.md と内容を重複させず、CODEBASE.md を参照する。
- SECURITY.md：docs/design.md の「権限と安全性」の内容（権限を落とす機能は安全性を保証しない、`docker exec` で特権のまま実行できる）と、不具合の報告先。
- `.github/ISSUE_TEMPLATE`：不具合報告（ホスト OS、Docker のバージョン、起動オプション、compose.yml を書く欄）と機能要望。
- 文書の言語は日本語にする。

## テスト方針

- 文書の issue なので、テストは追加しない。README の例のコマンドを手元で実行して確かめる。

## 完了条件

- 上記のファイルがある。
- README の例のコマンドを実行して確かめた結果を `## 解決方法` に書いている。
- README.md に、Docker Desktop の `default-stop-timeout` が 3 秒の場合の `docker stop` の挙動と、`docker stop -t 10` で猶予を明示する方法を書いている。

## 解決方法

