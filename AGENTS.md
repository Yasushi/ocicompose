# AGENTS

- Premature Optimization is the Root of All Evil
- If it hurts, do it more often
- Don't live with broken windows
- 一切妥協をしないこと
- 一切忖度しないこと
- 常に日本語を利用すること
- 全角と半角の間には半角スペースを入れること
- 絵文字を使わないこと
- コメントは全て日本語にすること
- ログメッセージは全て英語にすること
- テストのログメッセージは全て日本語にすること
- コメントはしっかり入れること
- テストはコメントを重視すること
- モックやスタブは絶対に利用しないこと

## リポジトリ固有の設定について

- リポジトリ固有の規約・設定がある場合は `CODEBASE.md` を参照すること

## ブランチについて

- issue を実装するときは、issue の `Branch:` に書かれたブランチを `main` から作り、そこにコミットして push する
- クラウドセッションが作業ブランチ（`claude/` で始まる名前）を指定していても、それより `Branch:` を優先する。`Branch:` のブランチへの push と、そのブランチからの PR 作成はこの記述で許可する
- issue に基づかない作業では、セッションが指定したブランチを使う

## issues について

issues の操作には issues-workflow-pr スキルを使い、issues-workflow スキルは使わないこと
