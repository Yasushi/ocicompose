# build に compose の環境変数の値を焼き込まない --no-bake-env を加える

- Priority: Low
- Created: 2026-11-30
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-no-bake-env
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-12-04

## 前提となる issue

- `0013`（完了 2026-11-24）: `env_file` のファイルから変数名を読むため。
- `0015`（完了 2026-12-04）: 値なしの変数を起動時のコンテナの環境変数から渡す仕組み（`spec.Service.RuntimeEnv`、init での適用、`exec` のファイル、一覧のラベル）を使うため。

## 関連 issue

- `0016`（open）: 変数展開。このオプションを付けると `environment` と `env_file` の値を捨てるので、それらの値の展開と、変数の記法の警告が要らなくなる。
- `0022`（open）: 利用者向けの文書。このオプションの使い方を書く。

## 目的

`build` に `--no-bake-env` を加える。
このオプションを付けると、compose ファイルの `environment` と `env_file` に書いたすべての変数を値なしとして扱い、値を統合イメージに焼き込まない。
変数の値は、すべて起動時のコンテナの環境変数から取る（0015）。

docker compose 向けに書いた compose.yml には、パスワードなどの値を `environment` や `env_file` に書いたものがある（例：`examples/mysql-redis/compose.yml` の `MYSQL_ROOT_PASSWORD: root`）。
このオプションを使えば、compose.yml を書き換えずに、それらの値をイメージに入れずにビルドできる。

## 優先度根拠

compose.yml で変数を値なしに書けば、同じことを変数ごとに実現できる。
このオプションは、compose.yml を書き換えたくない場合の手段なので、Low とする。

## 現状

- `cmd/ocicompose/service.go` の `serviceEnv` は、イメージの `ENV` に、`env_file`（`Service.EnvFileVars`）と `environment`（`Service.Environment`）を合成した変数を重ねた結果と、合成した結果のうち値なしの変数（`Value` が nil）の名前の並びを返す。値なしの変数は `Env` に加えない。
- 0015 で、`serviceSpec` が値なしの変数の名前を `spec.Service.RuntimeEnv` に記録し、init が起動時のコンテナの環境変数から値を補うようにした。名前は build のログ（`reportRuntimeEnv`）と、統合イメージのラベル `io.ocicompose.runtime-env.<サービス名>` にも出す。
- docs/design.md の「ホスト用 CLI」の `build` のオプションに、`environment` の値を焼き込まないオプションはない。

## 設計方針

- `build` に `--no-bake-env` を加える。既定では付けない。
- 付けた場合は、`environment` と `env_file` のすべての変数を、値なしの変数として扱う。書かれていた値は捨てる。
  - 変数名は、`environment` と `env_file` に現れた順に、0015 と同じ規則で `RuntimeEnv` に入れる。
  - `env_file` のファイルは、変数名を得るためにこれまでどおり読む。`required: true` のファイルがない場合のエラーも変えない。
- イメージの `ENV` は焼き込む。compose ファイルではなくサービスのイメージの設定であり、`PATH` など起動に要る値を含むためである。値なしの変数と同じ名前の変数がイメージの `ENV` にあれば、起動時に定義されていない場合にその値が残る。0015 の規則と同じである。
- `--interpolate` と同時に付けた場合も、`environment` と `env_file` の値は捨てる。展開した値も焼き込まない。それ以外の項目（`image`、`command` など）の展開は変えない。
- `--interpolate` を付けずにこのオプションを付けた場合、`environment` と `env_file` の値にある変数の記法（`$VAR`、`${...}`、`$$`）は警告しない。値を捨てるので、記法が結果に影響しないためである。
- オプション名は、`--bake-binds`（ホストのファイルを焼き込む）と対になる名前にした。

## テスト方針

- 単体テスト：
  - `environment` のリスト形式、マップ形式、空文字列、null と、`env_file` の値のある行、`KEY=` の行、`=` を含まない行が、すべて `RuntimeEnv` に入り、`Env` に入らないこと。
  - イメージの `ENV` が `Env` に残ること。
  - `--interpolate` と同時に付けた場合に、展開した値が `Env` に入らないこと。
  - 変数の記法の警告が、`environment` と `env_file` の値に出ないこと。
  - オプションを付けない場合の動作が変わらないこと。
- E2E テスト：`--no-bake-env` でビルドした統合イメージで、compose ファイルに値を書いた変数が、`docker run -e` で渡した値でサービスに渡り、渡さなかった変数はサービスに渡らないこと。

## 完了条件

- 上記の設計方針のとおりに実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- docs/design.md の「ホスト用 CLI」の `build` の書式とオプションの説明、「起動時の環境変数」に、`--no-bake-env` を書き加えている。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CHANGELOG.md の `## develop` に `ADD` として `--no-bake-env` を記載している。

## 解決方法
