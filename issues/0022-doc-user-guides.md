# 利用者向けの文書を docs に書く

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/doc-user-guides
- Polished: {YYYY-MM-DD}
- Refreshed: 2026-11-30

## 前提となる issue

- `0011`（完了 2026-11-22）: 文書に書く機能の挙動を確定させるため。
- `0013`（完了 2026-11-24）: 文書に書く機能の挙動を確定させるため。
- `0014`（完了 2026-11-30）: 文書に書く機能の挙動を確定させるため。
- `0015`、`0016`、`0017`、`0018`、`0019`、`0020`（いずれも open）: 文書に書く機能の挙動を確定させるため。

## 目的

docs/design.md の「リポジトリの構成」にある利用者向けの文書を書く。

## 優先度根拠

公開の前提だが、機能の実装がそろってから書くほうが正確になる。

## 現状

- docs/ には design.md だけがある。
- 起動方式の比較表は、試作に付属する `poc/静的composeの起動方式比較 - 起動方式の比較.csv`（リポジトリには含めていない）にある。

## 設計方針

- `docs/background.md`：起動方式の比較表を文書化する。
- `docs/compose.md`：compose の対応範囲、対応しない項目と代わりの方法、`healthcheck.retries` の既定値が Docker と異なること、変数展開（`--interpolate` で展開した値がイメージに平文で残ること）、bind の焼き込み（ホストの認証情報も焼き込まれうること）、値なしの `environment`（公式の mysql は初回の初期化でだけ値を使うこと）。
- `docs/runner.md`：runner イメージの役割と要件、`OCICOMPOSE_USER`、Java や Node.js のテストに使う場合の拡張方法。
- 初期状態の焼き込み（`docker commit` を使う手順）を、docs/runner.md か独立した文書に書く。置き場所は polish で決める。

## テスト方針

- 文書の issue なので、テストは追加しない。文書中のコマンドを手元で実行して確かめる。

## 完了条件

- 上記の文書があり、README.md から案内している。
- 文書中のコマンドを確かめた結果を `## 解決方法` に書いている。

## 解決方法

