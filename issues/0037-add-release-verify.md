# リリースの公開後の確認と Docker Engine の版の読み取りをワークフローで行う

- Priority: Medium
- Created: 2027-01-01
- Completed: {YYYY-MM-DD}
- Model: Claude
- Branch: feature/add-release-verify
- Polished: 2027-01-01
- Refreshed: 2027-01-02

## 関連 issue

- `0023`（完了 2027-01-01）: リリースのワークフローと手順を作った。この issue は手順の 2 と 7 を変える。
- `0035`（完了 2027-01-02）: CI をプルリクエストと `main` への push で自動で動かすようにした。リリースの手順の 2 は、リリース用の PR で自動で動いた CI の `docker version` の出力から版を読む形になった。
- `0036`（open）: govulncheck を `release.yml` の `release` のジョブに加える。同じジョブを変えるので、どちらか先にマージしたほうにもう片方を合わせる。
- `0038`（open）: `release.yml` でタグを作ってから公開する。この issue を前提にする。

## 目的

2027.01.1 のリリース（2027-01-01）で手で行った確かめのうち、ワークフローでできるものをワークフローに移す。
対象は次の 3 つである。

- 公開したあとの確認（`gh release verify`、アセットの一覧、mise でインストールした `ocicompose version`）。2027.01.1 ではこのアプリのセッションのトークンでは `gh release verify` が 403 になり、ユーザーが手元で実行した。mise での確認も、ユーザーが手元の mise の設定を一時的に変えて行った。
- CI の E2E テストで使った Docker Engine の版の読み取り。今は `e2e` の 2 つのジョブのログを開き、`docker version` の出力から読む。
- 手元の `make build` のバージョン文字列。2027.01.1 の準備では、手元に残っていた一時的なタグ `test-0023` を `git describe` が拾い、Mac の E2E テストの版が `test-0023-7-g7358090` と表示された。

## 優先度根拠

公開したリリースは immutable なので、誤りを公開の直後に見つけても直せない。
それでも、確かめる手間を減らせば、リリースのたびにユーザーが打つコマンドが減る。
今の手順でも手で確かめられるので、急ぎではない。

## 現状

- `release.yml` の `release` のジョブは、GoReleaser で公開したあと、リリースの本文が CHANGELOG.md の節と一致するかを REST API で確かめる（#79）。ジョブの `permissions` は `contents: write` だけである。
- CODEBASE.md の「リリースの手順」の 7 は、`gh release verify <バージョン>`、4 種類のアーカイブと `checksums.txt` の有無、`mise use github:Yasushi/ocicompose@<バージョン>` でインストールした `ocicompose version` を手で確かめると書く。7 の末尾は、private の間は mise にトークンを渡すと書いていたが、この issue を起票した PR で消した。
- 2027.01.1 の確認は次のとおりだった。
  - アセット（4 種類のアーカイブと `checksums.txt`）とチェックサムの一致は、このアプリのセッションが REST API で確かめた。
  - `gh release verify` は、このアプリのセッションのトークンで attestations の API が 403 になった。ユーザーが手元で実行して成功した。
  - `mise exec github:Yasushi/ocicompose@2027.01.1 -- ocicompose version` は、ユーザーが手元の mise の公開直後の版を入れない設定を一時的に外して実行し、`2027.01.1` を表示した。
- `ci.yml` の `e2e` のジョブは `docker version` を実行してログに残す。CODEBASE.md の手順の 2 は、この出力から Docker Engine の版を読むと書く。
- `Makefile` の `VERSION` は `git describe --tags --always --dirty` である。バージョン番号の形式に合わないタグも拾う。
- `tools/checkdist` は、`make snapshot` の成果物について、アーカイブの数、チェックサム、埋め込んだバイナリのビルド情報の見出しの数、バージョン文字列を確かめる。公開したリリースは対象にしない。

## 設計方針

### 公開後の確認のジョブ

`release.yml` に、`release` のジョブの後に動く `verify` のジョブを加える。

- `needs: release` とし、`permissions` は `contents: read` と `attestations: read` にする。書き込みの権限を持つ `release` のジョブに、確認のためのツールの導入を増やさないためである。
- 次を確かめ、1 つでも満たさなければ失敗する。
  - `gh release verify "$TAG"` が成功する。
  - リリースのアセットが、4 種類のアーカイブ（`ocicompose_<版>_<os>_<arch>.tar.gz`）と `checksums.txt` のちょうど 5 つである。
  - 各アーカイブについて `gh release verify-asset "$TAG" <ファイル>` が成功する。
  - `mise exec "github:Yasushi/ocicompose@$TAG" -- ocicompose version` の出力が `$TAG` と一致する。
- mise の設定で公開直後の版を入れない検査が既定で有効なら、このジョブでは環境変数で外し、理由をコメントに書く。既定で有効かは実装で確かめる。
- ランナーは `ubuntu-26.04` とする。`ocicompose version` を実行して確かめるのは、ランナーと同じ `linux_amd64` のアーカイブだけである。ほかの 3 つは `verify-asset` で確かめる。
- 確かめるコマンドは `tools/` の下に 1 つにまとめ、バージョンを引数に取る形にする。ジョブと手元の両方から同じ確かめを実行できるようにするためである。形式（Go のプログラムかシェルスクリプトか）は実装で決める。

### Docker Engine の版の読み取り

`ci.yml` の `e2e` のジョブで、`docker version --format '{{.Server.Version}}'` の値を `$GITHUB_STEP_SUMMARY` に書く。
実行の画面の summary に 2 つのジョブの版が並ぶので、ログを開かずに読める。
`docker version` の出力をログに残すステップも残す。

### 手元のバージョン文字列

`Makefile` の `VERSION` を、バージョン番号の形式に合うタグだけを使う形にする。

```make
VERSION ?= $(shell git describe --tags --match '[0-9][0-9][0-9][0-9].[0-9][0-9].[1-9]*' --always --dirty 2>/dev/null || echo dev)
```

一時的なタグが手元に残っていても、バージョン文字列はそれを基にしない。
GoReleaser は `before.hooks` で `make init VERSION={{ .Version }}` を渡すので、成果物のバージョン文字列は変わらない。

### リリースの手順

CODEBASE.md の「リリースの手順」を次のように改める。

- 2：Docker Engine の版を、CI の実行の summary から読む。
- 7：`release.yml` の `verify` のジョブが成功したことを確かめる。手で行う確かめは、mise でのインストールを各自の設定で試すことだけにする。

## 変更対象

- `.github/workflows/release.yml`
- `.github/workflows/ci.yml`
- `Makefile`
- `tools/` の下の確かめのコマンド（新規）
- CODEBASE.md：「CI」のジョブの構成、「リリース」の release.yml の表と説明、手順の 2 と 7、所要時間、「バージョン文字列」
- docs/design.md：「リリース成果物」のリリースのワークフローの説明
- CHANGELOG.md の `## develop`

## テスト方針

- `make lint` で arbitre の検査を通す。
- `verify` のジョブは公開したリリースがないと動かせない。次の 2 つで確かめる。
  - `tools/` の確かめのコマンドを、既存の 2027.01.1 に対して実行し、成功することを確かめる。このアプリのセッションのトークンでは `gh release verify` が 403 になるので、ユーザーが手元で実行する。結果を `## 解決方法` に書く。
  - 次のリリースで `verify` のジョブが成功したことを確かめる。この issue の close はそれを待たない。
- `ci.yml` の変更は PR の CI の実行の summary に 2 つの版が出ることで確かめる。
- `Makefile` の変更は形式に合わないタグ（例：`test-version`）を手元の一時的な clone で `main` の先頭に付け、`make build` のバージョン文字列がそのタグを基にしないことで確かめる。タグは push しない。

## スコープ外

- macOS のホストでの E2E テスト。手で確かめることは変えない（docs/design.md の「テストと CI」）。
- `release.yml` でタグを作ること。0038 で扱う。

## 完了条件

- `release.yml` に `verify` のジョブがあり、`gh release verify`、アセットの一覧、`verify-asset`、mise でインストールした `ocicompose version` を確かめる。
- `tools/` の確かめのコマンドが 2027.01.1 に対して成功したことを `## 解決方法` に書いている。
- `ci.yml` の `e2e` のジョブが Docker Engine の版を summary に書く。
- 形式に合わないタグがあっても、`make build` のバージョン文字列がそのタグを基にしない。
- CODEBASE.md の「リリースの手順」の 2 と 7 を改めている。
- CHANGELOG.md の `## develop` に、`ADD` として公開後の確認のジョブを加えたことと、`UPDATE` として `make build` のバージョン文字列が形式に合うタグだけを使うようにしたことを記載している。

## 解決方法
