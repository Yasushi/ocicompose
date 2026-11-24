# 値なしで書いた environment を起動時のコンテナの環境変数から渡す

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-runtime-env
- Polished: 2026-11-22
- Refreshed: 2026-11-24

## 前提となる issue

- `0003`（完了 2026-11-18）: compose ファイルの解析に加えるため。
- `0007`（完了 2026-11-20）: init がサービスに環境変数を渡すため。
- `0012`（完了 2026-11-22）: `env_file` 中の `=` を含まない行を値なしの変数として扱うかを確定させるため。0012 の調査で、docker compose はこの行を `environment` の値なしの変数と同じくシェルなどから値を取る行として扱うと確かめた。
- `0013`（完了 2026-11-24）: `env_file` の `=` を含まない行を、`Value` が nil の `compose.EnvFileVar` として解析結果に入れるため。

## 目的

docs/design.md の「起動時の環境変数」に従い、`environment` に値なしで書いた変数を、`docker run` 時のコンテナの環境変数からサービスに渡す。
パスワードなどをイメージに焼き込まずに済むようにする。

## 優先度根拠

公式の mysql の `MYSQL_ROOT_PASSWORD` のような値を、イメージに焼き込まずに渡すための機能である。

## 現状

- 0003 の解析は、`environment` の値なしの変数を `compose.EnvVar` の `Value` が nil の要素として返す（リスト形式で `=` を含まない要素と、マップ形式で値が null の要素）。マップ形式の空文字列は、空文字列を指す `Value` になる。
- 0013 により、`compose.Load` は `env_file` のファイルから読んだ変数を `Service.EnvFileVars`（`compose.EnvFileVar` の並び）に入れる。`=` を含まない行は、`Value` が nil の要素になる。
- `cmd/ocicompose/service.go` の `serviceEnv` は、`env_file` の変数と `environment` を先に 1 つの並びに合成する。同じ名前の変数は、値なしの変数も含めて、あとのもので置き換える。その結果のうち `Value` が nil の変数を読み飛ばし、残りをイメージの `ENV` に重ねる。
- 値なしの変数を `services.json` に記録する処理と、init が起動時に値を補う処理はない。
- 0007 の init（`internal/supervisor/supervisor_linux.go`）は、サービスとヘルスチェックに `services.json` の `Env` だけを渡す（`HOME` がなければ、解決したユーザーのホームディレクトリを加える）。init のコンテナの環境変数は渡さない。

## 設計方針

- 値なしとして扱う書き方は、`environment` のリスト形式で `=` を含まない要素、`environment` のマップ形式で値が null の要素、`env_file` の `=` を含まない行の 3 つである。判定は 0003 と 0013 の解析で行い、この issue では `serviceEnv` が `env_file` と `environment` を合成した結果のうち、`Value` が nil の要素を値なしの変数として受け取る。マップ形式の空文字列と、`env_file` の `KEY=` の行は、空文字列の値として焼き込む。
- `env_file` の `=` を含まない行を値なしの変数として扱う根拠は、0012 で確かめた docker compose の挙動である。docker compose はこの行の値を、`environment` の値なしの変数と同じくシェル（次に `.env`）から取り、見つからなければ変数を渡さない。ocicompose は、`environment` と同じく、これを起動時のコンテナの環境変数から値を取る扱いに読み替える。
- `environment` に値なしで書いた変数と同じ名前の変数が `env_file` に値付きで書かれている場合は、`environment` を優先して値なしの変数とし、`env_file` の値を焼き込まない。docker compose は値なしの `environment` で `env_file` の値を上書きし、値が見つからなければ変数を渡さない（0012 の出力 A の `NULLOVR`）。この合成は 0013 で `serviceEnv` に実装した。この issue では、合成後に `Value` が nil の要素を値なしの変数として扱う。
- 値なしの変数の名前を `services.json` に記録し、ビルドのログに出す。
- init は起動時にコンテナの環境変数を読み、定義されている値なしの変数をそのサービスとヘルスチェックの環境変数に加える。定義されていない変数は渡さない。
- 決まった環境変数をサービスごとに `/run/ocicompose/env/<サービス名>.json`（root 所有、0600）に書き、`exec` もそれを使う。

## テスト方針

- 単体テスト：値なしの変数の `services.json` への記録（空文字列の値は値なしとして記録しないこと）、起動時の環境変数との合成、`env_file` の `=` を含まない行から来た値なしの変数の記録、値なしの `environment` が `env_file` の値を焼き込まないこと。値なしの判定（リスト、null、空文字列）は 0003 の単体テストで、`env_file` の行の判定は 0013 の単体テストで確かめる。
- E2E テスト：`docker run -e MYSQL_ROOT_PASSWORD=...` で渡した値で mysql に接続できること。

## 完了条件

- 上記が実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として値なしの変数の扱いを記載している。

## 解決方法

