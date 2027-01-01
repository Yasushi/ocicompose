# release.yml でタグを作ってから公開する

- Priority: Low
- Created: 2027-01-01
- Completed: {YYYY-MM-DD}
- Model: Claude
- Branch: feature/add-release-tagging
- Polished: {YYYY-MM-DD}
- Refreshed: {YYYY-MM-DD}

## 前提となる issue

- `0037`（open）: `release.yml` に公開後の確認のジョブを加え、リリースの手順を改める。この issue も同じワークフローと手順を変えるので、0037 の完了を待つ。

## 関連 issue

- `0023`（完了 2027-01-01）: `release.yml` を作った。入力（`inputs`）を設けず、選んだ ref の種類で動作を分けるのはユーザーの指定（2027-01-01）である。この issue はその形を変える提案であり、マージをもってユーザーの承認とする。

## 目的

リリースのタグを手で作って push する手順をなくし、`release.yml` を 1 回開始するだけで公開できるようにする。
2027.01.1 の公開（2027-01-01）では、ユーザーが次の 6 つのコマンドを順に打った。

```sh
git switch main
git pull --ff-only
git log -1 --oneline
git tag 2027.01.1
git push origin 2027.01.1
gh workflow run release.yml --ref 2027.01.1
```

タグを付けるコミットの確認（`git log -1`）と、その月の `patch` の番号を決めるのも手で行った。
タグを間違ったコミットに付けて公開すると、immutable releases のためにタグもアセットも直せない。

あわせて、公開前のセキュリティレビュー（2027-01-01）が任意の対処として挙げた、リリースのタグを守る ruleset を加える。

## 優先度根拠

今の手順でも公開できる。
減るのはリリース 1 回ごとに 5 つのコマンドであり、リリースの頻度が低い間は効果が小さい。

## 現状

- `release.yml` の `on` は `workflow_dispatch` だけで、`inputs` はない。タグを選んで開始すると `release` のジョブが、ブランチを選ぶと `snapshot` のジョブが動く。
- `release` のジョブは、タグの形式（`^[0-9]{4}\.(0[1-9]|1[0-2])\.[1-9][0-9]*$`）、タグのコミットが `origin/main` から辿れること、CHANGELOG.md の節を検査してから公開する。`GORELEASER_CURRENT_TAG` に `github.ref_name` を渡す。
- バージョン番号の年月はタグを作る日の日本時間で決め、`patch` は同じ年月のリリースの連番で、月が変わったら 1 に戻す（docs/design.md の「リリース成果物」）。ワークフローはこの規則を検査しない。
- リポジトリのタグは `2027.01.1` だけで、軽量タグ（`git/refs/tags/2027.01.1` の `object.type` が `commit`）である。
- リポジトリの ruleset は `main` のブランチに対する 1 つ（id 27429431）だけで、タグの ruleset はない（2027-01-01 に `gh api repos/Yasushi/ocicompose/rulesets` で確かめた）。公開したリリースのタグは immutable releases が守るが、公開の前のタグと、公開に失敗したタグは守られない。
- CODEBASE.md の「リリースの手順」は、5 でタグを付けて push し、6 で `release.yml` を開始すると書く。

## 設計方針

### 開始の方法

`release.yml` に入力 `version`（文字列、省略可）を加え、開始したときの ref と入力で動作を分ける。

| 選んだ ref | `version` | ジョブ | 動作 |
|---|---|---|---|
| ブランチ | なし | `snapshot` | 今と同じく `make snapshot` |
| `main` | あり | `release` | 検査のあと `main` の先頭にタグを作り、公開する |
| `main` 以外のブランチ | あり | `release` | 失敗する |
| タグ | なし | `release` | 今と同じく、そのタグで公開する。公開に失敗したあとのやり直しに使う |

開始のコマンドは次のようになる。

```sh
gh workflow run release.yml --ref main -f version=2027.02.1
```

### タグを作る前の検査

`main` と `version` で開始したときは今の検査に加えて次を確かめる。

- `version` の年月が、ジョブが動いている時点の日本時間の年月と一致する。
- `version` の `patch` が、同じ年月のタグの最大の `patch` に 1 を足した値である。その年月のタグがなければ 1 である。
- 同じ名前のタグがない。
- チェックアウトしたコミット（`github.sha`）が `origin/main` の先頭である。開始してからジョブが動くまでに `main` が進んだ場合に、確かめていないコミットにタグを付けないためである。

### タグの作り方

検査を通ったら、REST API（`POST /repos/{owner}/{repo}/git/refs`）で `refs/tags/<version>` を `github.sha` に作る。
2027.01.1 と同じ軽量タグにする。
`actions/checkout` の `persist-credentials: false` は変えず、API には `GITHUB_TOKEN` を使う。
作ったあと、ランナーの clone にも同じタグを作り、`GORELEASER_CURRENT_TAG` に `version` を渡して GoReleaser を動かす。

`GITHUB_TOKEN` で作ったタグはほかのワークフローを開始しない。
このリポジトリのワークフローはタグの push では動かないので、影響はない。

GoReleaser が途中で失敗したときは、タグが残り、draft のリリースも残ることがある。
draft を消してから、タグを選んで `release.yml` を開始し直す（上の表の最後の行）。
CODEBASE.md の「失敗したとき」にこの手順を書く。

### タグの ruleset

`20*` に合うタグについて、更新と削除を禁じる ruleset を加える。
作成は禁じない。
`release.yml` が `GITHUB_TOKEN` でタグを作るので、作成を禁じると bypass に GitHub Actions を加える必要があり、ワークフローの外からの作成を防ぐ効果がなくなるためである。
bypass は置かない。
ruleset の変更はユーザーが行い、CODEBASE.md の「リリース」に設定の内容を書く。

## 変更対象

- `.github/workflows/release.yml`
- CODEBASE.md：「リリース」の release.yml の表と説明、手順の 5 と 6、失敗したときの手順、タグの ruleset
- docs/design.md：「リリース成果物」のリリースのワークフローの説明
- CHANGELOG.md の `## develop`

## テスト方針

- `make lint` で arbitre の検査を通す。
- タグを作る前の検査は公開せずに確かめる。実装のブランチで開始し、`main` 以外のブランチで `version` を渡したときに失敗することを確かめる。年月と `patch` の検査は、検査のコマンドを手元で入力を変えて実行して確かめる。
- タグの作成と公開は次のリリースで確かめる。この issue の close はそれを待たない。
- タグの ruleset はユーザーが設定したあと、`gh api repos/Yasushi/ocicompose/rulesets` で規則を読んで確かめる。

## スコープ外

- CHANGELOG.md の `## develop` の見出しをバージョンに改める作業と、README.md の Docker Engine の版の更新。リリースの PR で人が確かめる内容なので、手で行う今の手順を変えない。
- `version` の自動での決定。検査で誤りは止まるので、番号は開始するときに人が渡す。

## 完了条件

- `main` と `version` で開始した `release.yml` が、検査のあとにタグを作ってから公開する。
- `main` 以外のブランチで `version` を渡すと失敗することを確かめ、結果を `## 解決方法` に書いている。
- タグを選んで開始したときと、ブランチを選んで `version` なしで開始したときの動作が今と変わらない。
- タグの ruleset の設定を CODEBASE.md に書き、ユーザーが設定したことを `## 解決方法` に書いている。
- CODEBASE.md の「リリースの手順」の 5 と 6 を、`release.yml` の 1 回の開始に改めている。
- CHANGELOG.md の `## develop` に、`UPDATE` として `release.yml` がタグを作ってから公開するようにしたことを記載している。

## 解決方法
