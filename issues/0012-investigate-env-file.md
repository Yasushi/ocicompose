# docker compose の env_file の扱いを調べる

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/investigate-env-file
- Polished: {YYYY-MM-DD}

## 目的

docs/design.md の「実装時に確かめる事項」のうち、`env_file` に関する 2 点を docker compose の実際の挙動で確かめ、0013、0015、0016 の設計方針を確定させる。

1. `env_file` のファイルの中身を変数展開するか。
2. `env_file` 中の `=` を含まない行をどう扱うか（シェルから値を取るか、無視するか、エラーにするか）。

## 優先度根拠

0013（env_file）、0015（値なしの environment）、0016（変数展開）の設計方針がこの結果で変わる。

## 現状

- docs/design.md は、1 について「実装時に確かめて合わせる」、2 について「シェルから値を取る扱いでなければ、値なしの変数として扱うのは `environment` の書き方だけにする」と定めている。
- どちらもまだ確かめていない。

## 設計方針

- 手元の docker compose で、`env_file` に `${VAR}`、`$$`、`=` を含まない行を書いた compose.yml を用意し、`docker compose config` と `docker compose run --rm <service> env` の出力を確かめる。
- compose-spec の仕様書と compose-go の実装（`dotenv` パッケージ）の該当箇所も確かめ、挙動の根拠にする。
- 確かめた docker compose の版を記録する。

## テスト方針

- 調査の issue なので、テストは追加しない。確かめた手順と出力を `## 解決方法` に残す。

## 完了条件

- 1 と 2 の挙動と、確かめた docker compose の版を `## 解決方法` に書いている。
- 結果に合わせて、0013、0015、0016 の設計方針を refresh または polish している。
- 必要なら docs/design.md の該当箇所を結果に合わせて直している。

## 解決方法

