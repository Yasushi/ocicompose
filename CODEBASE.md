# CODEBASE

このリポジトリ固有の開発環境、ビルド手順、コードの配置の約束を記す。
ツールは mise で版を固定し、ビルドとテストは `make` で行う。
ホスト用 CLI はイメージ内用バイナリを埋め込むので、`go build` を直接実行しただけでは配布用のバイナリにならない。
実装の対象と方針は [docs/design.md](docs/design.md) にあり、この文書はそれを実装するための作業上の約束だけを扱う。

## 開発ツールの導入

開発に使うツールの版は [mise.toml](mise.toml) で固定している。

| ツール | 版の指定 | 用途 |
|---|---|---|
| `go` | `1.27`（1.27 系の最新） | ビルドとテスト |
| `golangci-lint` | `2.16.0` | Go のコードの静的解析と整形 |
| `arbitre` | `3.2.0` | GitHub Actions のワークフローと dependabot.yml の静的解析 |
| `shellcheck` | `0.12.0` | arbitre が `run` のステップのシェルスクリプトを検査するのに使う |
| `goreleaser` | `2.20.7` | リリースの成果物のビルドと GitHub Releases への公開 |
| `govulncheck` | `1.11.0` | 依存ライブラリの既知の脆弱性の検査 |

初回は次のコマンドで導入する。

```sh
mise trust
mise install
```

govulncheck は公式の配布物がないので、mise の go バックエンド（`go:golang.org/x/vuln/cmd/govulncheck`）で導入する。
go バックエンドは `go install` でビルドする。
mise は mise.toml の go を先に導入し、その go でビルドする。

`go.mod` の `go` ディレクティブは `1.27.0` である。
mise.toml の Go の系列を上げるときは、`go.mod` の `go` ディレクティブも同じ系列に揃える。

golangci-lint は、パッチまで版を固定する。
版によって指摘が変わり、`nolintlint` が使われていない `nolint` ディレクティブも指摘するので、版が違うと同じコードでも `make lint` の結果が変わるためである。
版を上げるときは、次の手順を 1 つの変更で行う。

1. `mise.toml` と上の表の版を変え、`mise install` を実行する。
2. `GOOS=linux mise exec -- golangci-lint run` と `GOOS=darwin mise exec -- golangci-lint run` の両方を実行する。片方だけでは、もう片方の OS だけでビルドするファイルを解析しないためである。
3. 新しい指摘と、使われなくなった `nolint` ディレクティブに対応する。

mise を有効にしていないシェルで `make lint` を実行すると、PATH にある別の版の golangci-lint が使われ、失敗することがある。
その場合は `mise exec -- make check` のように、mise を通して実行する。
クラウドのセッションのコンテナには別の版の golangci-lint が入っているので、必ず mise を通す。

## ビルドとテストのタスク

タスクは [Makefile](Makefile) に定義している。
mise を有効にしたシェル（`mise activate`）で実行するか、`mise exec -- make <ターゲット>` で実行する。

| ターゲット | 内容 |
|---|---|
| `make build` | イメージ内用バイナリをビルドし、それを埋め込んだホスト用 CLI を `bin/ocicompose` に出力する |
| `make init` | イメージ内用バイナリだけを linux/amd64 と linux/arm64 向けにビルドし、`internal/embedded/bin/` に置く |
| `make test` | `go test -race ./...` を実行する |
| `make vet` | `go vet ./...` を実行する |
| `make lint` | `golangci-lint run` と `arbitre` を実行する |
| `make fmt` | `golangci-lint fmt` でコードを整形する |
| `make vuln` | `GOOS=linux` と `GOOS=darwin` で `govulncheck ./...` を実行する（「脆弱性の検査」） |
| `make check` | `vet`、`lint`、`test` を順に実行する |
| `make all` | `check` と `build` を実行する（既定のターゲット） |
| `make e2e` | `build` のあと、手元の Docker で E2E テスト（`go test -tags e2e ./e2e/...`）を実行する |
| `make snapshot` | 公開せずにリリースの成果物を `dist/` に作り（`goreleaser release --snapshot --clean`）、`tools/checkdist` で検査する |
| `make clean` | `bin/`、`dist/` と、埋め込み用にビルドしたイメージ内用バイナリを消す |

`go build` には、`make` 経由で常に次のオプションを付ける。

- `CGO_ENABLED=0`：静的リンクにする。イメージ内用バイナリは任意の runner イメージの上で動く必要があり、libc に依存できないためである。
- `-trimpath`：ビルドしたマシンのパスをバイナリに残さない。
- `-buildvcs=false`：VCS の情報をバイナリに記録しない。リポジトリの外側にある別の VCS を `go build` が検出し、「multiple VCS detected」でビルドが失敗する環境があるためである。バージョン文字列は次節のとおり `-ldflags` で埋め込むので、VCS の情報には頼らない。

`make` を経由せずに `go build` を実行する場合も、上の環境ではエラーになるので `-buildvcs=false` を付ける。

## E2E テストの実行（make e2e）

E2E テストは、公式の mysql と redis を使う統合イメージを手元の Docker で起動し、init と `run` の動作を確かめる。
テストはビルドタグ `e2e` を付けた Go のテストとして `e2e/` に置き、`make e2e` で実行する。

`make e2e` の前提は次のとおりである。

- 手元で Docker（Docker Desktop か colima）が動いている。docker CLI が見つからない場合と `docker info` が失敗する場合は、テストを飛ばさずに失敗にする。
- docker compose（`docker compose` のプラグイン）が入っている。`build` だけを書いたサービスの確認（`TestComposeBuild`）で `docker compose build` を使うためである。`docker compose version` が失敗する場合も、テストを飛ばさずに失敗にする。
- Docker Hub に接続できる。初回は `debian:13-slim`、`mysql:8.4`、`redis:7`、`busybox` を取得する。`--pull always` などのレジストリから取得する経路も確かめるので、手元の Docker にイメージがある 2 回目以降も、`mysql:8.4`、`redis:7`、`busybox` を Docker Hub から取得する。2 回目以降の所要時間は、クラウドのコンテナ（Ubuntu 24.04、x86_64、Docker Engine 29.10.2）で 230 秒ほどである。
- 統合イメージを起動して確かめるのは、ホストのアーキテクチャだけである。ほかのアーキテクチャのイメージは、`--pull` の確認でプラットフォームの不一致を起こすために作るだけで、起動しない。

テストは、`examples/runner-debian` から runner イメージ `ocicompose-e2e/runner-debian:latest` を作り、`bin/ocicompose build --load` で統合イメージを作って起動する。
作るイメージとコンテナの名前は `ocicompose-e2e` で始める。
テストの準備で、runner イメージを作るのに加えて、`mysql:8.4`、`redis:7`、`busybox` を `docker pull` する。
既定の `--pull missing` のビルドが、ホストの状態によらず手元の Docker から読む経路を通るようにするためである。
統合イメージとコンテナはテストの終了時に消し、runner イメージと公式のイメージは次の実行で再利用するために残す。

`--pull` を確かめる `TestPull` は、ホストと異なるアーキテクチャのイメージを `docker build --platform` で作り、テストの終了時に消す。
`RUN` のない Dockerfile を使うので、エミュレーションは要らない。
複数のプラットフォームを持つイメージのサブテストは、containerd image store を使う Docker でだけ実行し、classic の image store では飛ばす。
classic の image store は、1 つの参照に複数のプラットフォームのイメージを持てないためである。

`info` を確かめる `TestInfo` は、応答しないデーモンの代わりに、接続を受け付けて何も返さないソケットを使う。
docker CLI の呼び出しを 10 秒で打ち切ることを 2 回分確かめるので、20 秒ほどかかる。

API の版が古いデーモンでの取得を確かめる `TestOldDockerAPI` は、`build` に環境変数 `DOCKER_API_VERSION=1.44` を渡し、手元の Docker と古い API で通信させる。
podman や古い Docker Engine を用意せずに、`docker save --platform` を使えない経路を確かめるためである。

podman に接続した docker CLI でも `make e2e` を実行できるが、正式な対象ではない。
`~/.docker/config.json` に `detachKeys` を設定していると、docker CLI 29 以降の `docker exec` が `ExecInspectResponse.DetachKeys` のエラーで失敗する。
podman が、受け取った `detachKeys` を docker CLI の期待する形式（base64）で返さないためである。
この場合は、`detachKeys` のない `config.json` を置いたディレクトリを `DOCKER_CONFIG` に指定して実行する。

停止の処理を確かめるテストは、`docker stop -t 10` で猶予を明示する。
Docker Desktop のデーモンの `default-stop-timeout`（[docs/run.md](docs/run.md#docker-stop-の猶予との関係)）に左右されずに、init の既定の待ち時間（8 秒）による停止を確かめるためである。

E2E テストを `make check` に含めないのは、Docker とネットワークを必要とし、時間がかかるためである。
ビルドタグで分けているので、`go test ./...` は `e2e/` のテストをビルドしない。
`golangci-lint` は `.golangci.yml` の `run.build-tags` に `e2e` を指定しているので、`make lint` は `e2e/` のコードも解析する。

## CI

CI は GitHub Actions のワークフロー [.github/workflows/ci.yml](.github/workflows/ci.yml) で行う。
`main` に向けたプルリクエストと `main` への push で自動で動く。
0001 で作ったときは、`on` を `workflow_dispatch` だけにしていた。
リポジトリを public にして標準のランナーを無料で使えるようになったので、0035 で自動で動かすようにした。

### 開始の契機

| 契機 | 検証の対象 |
|---|---|
| `main` に向けた PR の作成と push（`pull_request`） | GitHub が作る、PR のブランチと `main` を merge したコミット |
| `main` への push（`push`） | `main` に入ったコミット |
| 手動の開始（`workflow_dispatch`） | 選んだブランチの先頭のコミット |

- `pull_request_target` は使わない。`pull_request` では fork からの PR のトークンは読み取りだけになり、secrets も渡らない。外部の contributor の PR は、リポジトリの Actions の設定で承認するまで動かない。
- `pull_request` の実行は、検証の対象の merge したコミットにある `ci.yml` で動く。`ci.yml` を変えた PR は、マージする前にその PR の中で確かめられる。
- `paths` で対象を絞らない。文書だけの PR でも 10 分ほど待つが、CI を飛ばすと必須のステータスチェックが付かず、マージできなくなるためである。
- PR のないブランチを確かめたいときは、Actions の画面で CI のワークフローとブランチを選ぶか、`gh workflow run ci.yml --ref <ブランチ>` で開始する。`main` が進んでいるときは、先にブランチに `main` を取り込む。入力（`inputs`）はなく、1 回の開始で下の表のジョブをすべて動かす。

同じ PR に続けて push すると、`concurrency` で前の実行を取り消す。
rebase して force push するたびに、古いコミットの実行がランナーを使い続けないようにするためである。
`main` への push と手動の開始は `concurrency` の group を実行ごとに分け、取り消さない。
続けてマージしても、`main` のコミットごとに結果を残すためである。
group を同じにすると、`cancel-in-progress` が false でも、待っている実行は後から来た実行に置き換えられて取り消される。

### 必須のステータスチェック

`main` の ruleset（id 27429431）で、次の 4 つを必須のステータスチェックにする。

- `check (ubuntu-26.04)`
- `check (macos-26)`
- `e2e (ubuntu-26.04)`
- `e2e (ubuntu-26.04-arm)`

チェックの名前は `ci.yml` のジョブの `name` と matrix の OS から決まる。
ジョブの名前か matrix の OS を変えるときは、ruleset の必須のステータスチェックも同じときに変える。
変えないと ruleset が求める名前のチェックが付かず、PR をマージできなくなる。

### ジョブの構成

| ジョブ | ランナー | 実行する内容 | `timeout-minutes` |
|---|---|---|---|
| `check` | `ubuntu-26.04` と `macos-26` | `make check`、`make build`、`make vuln` | 15 |
| `e2e` | `ubuntu-26.04` と `ubuntu-26.04-arm` | `docker version`、`make e2e` | 40 |

- `e2e` は `check` が両方の OS で成功したときだけ動く。lint か単体テストが失敗したときに、E2E テストの時間を消費しないためである。
- `docker version` の出力は、検証した Docker Engine の版をリリースごとに記載するために残している。
- `e2e` の `timeout-minutes` は、`make e2e` の `go test -timeout 30m` より長くしている。Go のテストが先にタイムアウトし、どのテストで止まったかを出力できるようにするためである。
- macOS では E2E テストを実行しない。理由は docs/design.md の「テストと CI」のとおりである。
- `make vuln` は `make build` の後に実行する。脆弱性のデータベースに後から加わった報告でも失敗するので、ビルドの結果を先に残すためである。
- go、golangci-lint、arbitre、shellcheck、goreleaser、govulncheck は `jdx/mise-action` が [mise.toml](mise.toml) の版で導入する。CI 専用には版を書かない。
- `make check` が `make lint` を通して arbitre を実行するので、`check` のジョブはワークフローと dependabot.yml の検査も行う。
- ワークフローの `permissions` は `contents: read` だけにし、`actions/checkout` には `persist-credentials: false` を指定している。
- Go のビルドキャッシュとモジュールのキャッシュは使っていない。`jdx/mise-action` が導入したツールは、そのアクションの既定の設定で GitHub Actions のキャッシュに残し、次の実行で再利用する。

### 所要時間

public リポジトリでは、標準の GitHub-hosted runners を無料で使える（[How use of GitHub Actions is measured](https://docs.github.com/en/billing/concepts/product-billing/github-actions)）。
`ci.yml` と `release.yml` のランナーは、どれも larger runners ではない標準のランナーである。

| ジョブ | 所要時間 |
|---|---|
| `check`（`ubuntu-26.04`） | 2 分 51 秒 |
| `check`（`macos-26`） | 1 分 0 秒 |
| `e2e`（`ubuntu-26.04`） | 6 分 29 秒 |
| `e2e`（`ubuntu-26.04-arm`） | 6 分 39 秒 |

所要時間は、2026-12-31 に `main` を指定して開始した最初の実行で測った、ジョブの開始から終了までの時間である。
`jdx/mise-action` のステップは、mise のキャッシュがなかった `check` で 8 秒から 13 秒、`check` が保存したキャッシュから復元した `e2e` で 6 秒から 9 秒だった。
実行の開始から全ジョブの終了までは 10 分ほどかかる。
4 つのジョブは必須のステータスチェックなので、PR はこの時間を待ってからマージする。
`e2e` は `check` が両方の OS で終わってから始まるので、遅いほうの `check`（`ubuntu-26.04`）の時間だけ待つ。

### ランナーとアクションの版

ランナーは `-latest` ではなく OS の版で指定している。
arm64 の Ubuntu には `-latest` のラベルがなく、`-latest` を使うと amd64 と arm64 で OS と Docker Engine の版がずれるためである。
2026-12-30 の時点で、`ubuntu-26.04` と `ubuntu-26.04-arm` の Docker Engine はどちらも 29.4.2 である。
ランナーの版を上げるときは、`ci.yml` の matrix と、上の 2 つの表と、docs/design.md の「テストと CI」と、`release.yml` の `runs-on` を同じ変更で変える。
`main` の ruleset の必須のステータスチェックの名前も変える（「必須のステータスチェック」）。
amd64 と arm64 の Ubuntu は、同じ版に揃える。

`actions/checkout` と `jdx/mise-action` は、タグの付け替えで中身が変わらないように、コミットハッシュで固定し、版をコメントで添えている。
ハッシュとコメントは Dependabot が更新する。

## リリース

リリースの成果物は GoReleaser で作り、GitHub Releases に公開する。
設定は [.goreleaser.yaml](.goreleaser.yaml) に、公開のワークフローは [.github/workflows/release.yml](.github/workflows/release.yml) に置く。
バージョン番号の形式（`yyyy.mm.patch`、`v` を付けないタグ）と、immutable releases を前提にすることは、docs/design.md の「リリース成果物」に書いている。

### release.yml

`on` には `workflow_dispatch` だけを書いており、タグの push では動かない。
入力（`inputs`）はなく、開始するときに選んだ ref の種類で動作を分ける。

| 選んだ ref | ジョブ | 動作 | `permissions` |
|---|---|---|---|
| ブランチ | `snapshot` | `make snapshot`。公開しない | `contents: read` |
| タグ | `release` | 次の検査のあと、`goreleaser release --clean --release-notes <節のファイル>` で公開する | `contents: write` |

`release` のジョブは GoReleaser を動かす前に次を検査し、1 つでも満たさなければ失敗する。

- タグの名前がバージョン番号の形式に合う。
- タグのコミットが `origin/main` から辿れる。ブランチの途中のコミットを公開しないためである。
- CHANGELOG.md に `## <タグの名前>` の見出しがある。その見出しから次の `## ` の見出しの手前までを、リリースノートにする。
- リリースノートに空白以外の文字がある。
- `make vuln` で脆弱性の報告がない。`ci.yml` の `check` のジョブが成功したコミットでも、公開の直前のデータベースで検査し直す。公開したリリースは直せないためである。

公開したあと、リリースの本文が CHANGELOG.md から取り出した節と一致するかを REST API で確かめ、一致しなければ失敗する。
比べる前に、改行の CR と、先頭と末尾の空行を取り除く。
`.goreleaser.yaml` の `changelog.disable` を true にすると、GoReleaser は `--release-notes` のファイルを読まずに本文を空にする。
2027.01.1 はこの設定のまま公開して本文が空になったので、この検査を加えた。

そのほかの設定は次のとおりである。

- 同じコミットに複数のタグがあっても選んだタグで公開するように、`GORELEASER_CURRENT_TAG` に選んだタグの名前を渡す。
- 公開には `GITHUB_TOKEN` を使う。
- `actions/checkout` には `fetch-depth: 0` と `persist-credentials: false` を指定する。履歴は `origin/main` からの到達の検査と、GoReleaser が前のタグを探すのに要る。
- `release` のジョブでは `jdx/mise-action` のキャッシュを使わない。ほかの ref の実行が保存したキャッシュのツールで公開しないためである。
- ランナーは `ubuntu-26.04`、`timeout-minutes` は 15 である。アクションは `ci.yml` と同じくコミットハッシュで固定している。

開始は、Actions の画面でワークフローと ref を選ぶか、次のコマンドで行う。

```sh
gh workflow run release.yml --ref <ブランチかタグ>
```

`workflow_dispatch` のワークフローは、`main` にあるものだけが Actions の画面に出る。
`release.yml` や `.goreleaser.yaml` を変えたときは、公開する前にそのブランチを `--ref` で指定して `snapshot` のジョブで確かめる。
0035 で CI を自動で動かすようにしたときも、ブランチでのスナップショットは `ci.yml` のジョブにしなかった。
`make snapshot` は GoReleaser の changelog の処理を飛ばすので、2027.01.1 で本文が空になった誤りは見つけられなかったためである。

### 手元での確認

`make snapshot` は公開せずに `dist/` に成果物を作り、`tools/checkdist` で次を検査する。

- `dist/` に 4 種類のアーカイブと `checksums.txt` があり、`checksums.txt` のチェックサムが一致する。
- 各アーカイブのホスト用 CLI に、Go のビルド情報の見出しが 3 つある。ホスト用 CLI の分と、埋め込んだ 2 つのイメージ内用バイナリの分である。埋め込みに失敗したホスト用 CLI も `embedded.ErrNotEmbedded` を返すだけでビルドは通るので、この数で確かめる。
- 各アーカイブのホスト用 CLI に、`dist/metadata.json` の `version` の文字列が 3 つある。ホスト用 CLI とイメージ内用バイナリのバージョン文字列が揃っていることを確かめるためである。
- 検査を実行したマシンと同じ OS とアーキテクチャのホスト用 CLI は、`ocicompose version` の出力が `version` と一致する。

GoReleaser は `.goreleaser.yaml` の `before.hooks` で `make clean` と `make init VERSION=<版>` を実行する。
手元に残った古いイメージ内用バイナリを埋め込まないためと、ホスト用 CLI とイメージ内用バイナリのバージョン文字列を揃えるためである。
`make snapshot` の所要時間は、Go のビルドキャッシュがない状態のクラウドのコンテナ（Ubuntu 24.04、x86_64）で 50 秒ほどである。

GoReleaser は版によって `.goreleaser.yaml` の解釈が変わりうるので、パッチまで版を固定している。
版を上げるときは、`mise.toml` と「開発ツールの導入」の表の版を変え、`goreleaser check` と `make snapshot` を実行する。

### 所要時間

| ジョブ | 所要時間 |
|---|---|
| `snapshot` | 2 分 3 秒 |
| `release`（タグの形式の検査で失敗） | 9 秒 |
| `release`（2027.01.1 の公開） | 1 分 51 秒 |

所要時間は、2027-01-01 の実行で測った、ジョブの開始から終了までの時間である。
`snapshot` は `main` を、1 つ目の `release` は形式に合わない一時的なタグ `test-0023` を、2 つ目の `release` は `2027.01.1` を指定して開始した。
`snapshot` のうち、`jdx/mise-action` のステップは mise のキャッシュがない状態で 11 秒、`make snapshot` は 1 分 47 秒だった。
2027.01.1 の `release` のうち、`jdx/mise-action` のステップは 12 秒、GoReleaser のステップは 1 分 33 秒だった。
この実行には、公開したあとのリリースノートの検査はまだなかった。
`release` のジョブは mise のキャッシュを使わないので、毎回ツールを導入する。

### リリースの手順

1. `gh api repos/Yasushi/ocicompose/immutable-releases` で `enabled` が true であることを確かめる。false なら、リリースの前に有効にする。設定はリポジトリの Settings の「Releases」にある「Enable release immutability」で切り替わる。
2. `main` の最新を取り込んだリリース用のブランチを作り、push して `main` に向けた PR を作る。CI が自動で動くので、すべてのジョブが成功したら、`e2e` の 2 つのジョブの `docker version` の出力から Docker Engine の版を読む。
3. macOS のホストで `make e2e` を実行し、`build` が動くことを確かめる（docs/design.md の「テストと CI」）。
4. 同じブランチで CHANGELOG.md の `## develop` を `## <バージョン>` に改め、その節に 2 の Docker Engine の版を書く。README.md の Docker の版の記載を 2 の版に改める。これを 2 の PR に push し、CI が成功したらマージする。
5. マージしたコミットに `<バージョン>` のタグを付けて push する。
6. `gh workflow run release.yml --ref <バージョン>` で公開する。
7. `gh release verify <バージョン>` で、リリースが immutable であることを確かめる。GitHub Releases に 4 種類のアーカイブと `checksums.txt` があることと、`mise use github:Yasushi/ocicompose@<バージョン>` でインストールした `ocicompose version` がバージョンと一致することを確かめる。

バージョン番号の年月は、タグを作る日の日本時間で決める。
`patch` は同じ年月のリリースの連番で、1 から始め、月が変わったら 1 に戻す。

公開したリリースは immutable なので、アセットもタグも直せない。
失敗したときは、次のとおりにする。

- `release` のジョブがアセットの途中で失敗すると、draft のリリースが残る。draft はまだ immutable ではないので、消してから 6 からやり直す。
- 公開した後に成果物の誤りが見つかったら、次の `patch` の番号でリリースし直す。
- リリースノートの検査で失敗したら、CHANGELOG.md の節を取り出して `gh release edit <バージョン> --notes-file <節のファイル>` で本文を直す。immutable なリリースでも、タイトルと本文は直せる。

## Dependabot

Dependabot の設定は [.github/dependabot.yml](.github/dependabot.yml) に置く。
`gomod`（`go.mod` の依存）と `github-actions`（`.github/workflows/` のアクション）を週 1 回確かめ、それぞれの更新を `groups` で 1 つの PR にまとめる。
どちらも `cooldown.default-days` を 7 にし、公開されてから 7 日たった版だけを取り込む。
乗っ取られた版や壊れた版は、多くが数日で取り下げられるためである。
Dependabot の PR でも CI は自動で動く。
PR をまとめるのは、PR の数を抑えて、CI の実行とレビューを 1 回で済ませるためである。
`mise.toml` の版は対象にしない。
golangci-lint、arbitre、shellcheck の版は「開発ツールの導入」と「静的解析と整形」の手順で、goreleaser の版は「リリース」の手順で上げる。

`go.mod` の `github.com/compose-spec/compose-go/v2` も `ignore` で対象から外す。
compose-go の版は、compose-go の最新版ではなく、最新の docker compose のリリースが使う版に揃えるためである（[0016](issues/closed/0016-add-interpolate.md) の「compose-go の版」）。
docker compose のリリースが compose-go を上げたら、次の手順で上げる。

1. docker compose の `go.mod` で compose-go の版を確かめる（`go mod download -json github.com/docker/compose/v5@<版>` の `GoMod` のファイルを読む）。
2. `go get github.com/compose-spec/compose-go/v2@<版>` と `go mod tidy` を実行する。
3. 0016 の「現状」と同じく、上げる前の版との差分で `template` パッケージと `dotenv` パッケージの挙動が変わっていないかを確かめ、変わっていれば `internal/compose` とその説明を直す。
4. ソースと文書に書いた compose-go の版（`v2.17.0` など）を書き換え、`make check` と `make e2e` を通す。

`ignore` で外しても、Dependabot alerts は compose-go の脆弱性を知らせる。

## イメージ内用バイナリの埋め込み

ホスト用 CLI（`cmd/ocicompose`）は、イメージ内用バイナリ（`cmd/ocicompose-init`）を `go:embed` で埋め込む。
埋め込みは `internal/embedded` パッケージが受け持ち、`internal/embedded/bin/` の下にある次のファイルを読む。

- `ocicompose-init-linux-amd64`
- `ocicompose-init-linux-arm64`

これらのファイルは `make init`（`make build` からも呼ばれる）が作り、`.gitignore` でコミットの対象から外している。
`internal/embedded/bin/` には `.gitkeep` だけをコミットし、`//go:embed all:bin` で `.gitkeep` も埋め込みの対象に含めている。
この構成により、イメージ内用バイナリをビルドしていない状態でも `go build ./...`、`go test ./...`、`go vet ./...`、`golangci-lint run` が通る。

イメージ内用バイナリを埋め込まずにビルドしたホスト用 CLI では、`embedded.InitBinary` が `embedded.ErrNotEmbedded` を返す。
`internal/embedded` のテストは、埋め込んでいない状態（`ErrNotEmbedded` を返す）と埋め込んだ状態（ELF 形式のバイナリを返す）の両方を正常として扱う。

対象のアーキテクチャは、`internal/embedded` の `SupportedArchs` と `elfMachines`（アーキテクチャから ELF のマシンの種類への対応）、Makefile の `INIT_ARCHS` の 3 箇所に書いている。
アーキテクチャを増減するときは、3 箇所を同時に変える。
`SupportedArchs` と `elfMachines` の要素が一致することは、`internal/embedded` のテストで確かめる。

## バージョン文字列

バージョン文字列は `internal/version` パッケージが提供し、ホスト用 CLI とイメージ内用バイナリの `version` サブコマンドが表示する。
値は次の順で決まる。

1. リンク時に `-X github.com/Yasushi/ocicompose/internal/version.Version=...` で埋め込んだ値。Makefile は `git describe --tags --always --dirty` の結果を、GoReleaser はタグの名前（スナップショットでは `<版>-SNAPSHOT-<短縮ハッシュ>`）を埋め込む。
2. ビルド情報に記録されたメインモジュールのバージョン。ただし `(devel)` は使わない。
3. `dev`

## 静的解析と整形

静的解析には golangci-lint v2 を使い、設定は [.golangci.yml](.golangci.yml) に置く。
standard の linter（`errcheck`、`govet`、`ineffassign`、`staticcheck`、`unused`）に加えて、`errorlint`、`gocritic`、`nolintlint`、`unconvert`、`unparam`、`gosec` を有効にしている。

- `govet` はすべての解析を有効にし、`fieldalignment` だけを外している。フィールドの並べ替えによるメモリの削減より、フィールドの並びの読みやすさを優先するためである。
- `nolintlint` は、`nolint` ディレクティブに対象の linter 名と理由の両方を求める。
- 整形は `gofmt` と `goimports` で行う。`goimports` は `github.com/Yasushi/ocicompose` のパッケージを、外部のパッケージと別のグループにまとめる。

GitHub Actions のワークフロー（`.github/workflows/`）と `.github/dependabot.yml` の静的解析には arbitre を使う。
設定ファイル（`.github/arbitre.yaml`）は置かず、既定のプロファイル（`default`）で検査する。
既定のプロファイルは、構文、式、権限の指定、アクションのコミットハッシュでの固定、`timeout-minutes`、Dependabot の cooldown などを確かめる。
ネットワークを使う検査（`--online`）は行わない。
`run` のステップのシェルスクリプトは、arbitre が PATH の shellcheck で検査する。
PATH に shellcheck がなければ、arbitre は検査を飛ばしたことを表示するだけで失敗しない。
GitHub の Ubuntu のランナーには shellcheck が入っていて macOS のランナーには入っていないので、OS で検査が変わらないように shellcheck も mise で版を固定している。
arbitre と shellcheck は、版によって指摘が変わるので、パッチまで版を固定している。
版を上げるときは、`mise.toml` と「開発ツールの導入」の表の版を変え、`mise exec -- arbitre` を実行して新しい指摘に対応する。

エディターの基本設定（文字コード、改行、インデント）は [.editorconfig](.editorconfig) に置く。
Go のファイルと Makefile はタブでインデントし、それ以外は空白 2 つでインデントする。

## 脆弱性の検査

依存ライブラリの既知の脆弱性は govulncheck で検査する（`make vuln`）。
govulncheck は脆弱性のデータベース（vuln.go.dev）の報告のうち、コードから脆弱なシンボルに到達する呼び出しがあるものを示し、0 以外で終わる。
`ci.yml` の `check` のジョブと、`release.yml` の `release` のジョブの公開の前で実行する。
2027.01.1 の公開の直前に手で実行して GO-2026-6865 を見つけたので、0036 で自動で実行するようにした。

- OS ごとにビルドするファイルが違い、解析の対象が変わるので、リリースの成果物の OS（`.goreleaser.yaml` の `goos`）ごとに `GOOS` を変えて解析する。`release` のジョブは Linux のランナーだけで動くが、`GOOS=darwin` の解析で macOS の成果物の分も検査する。
- `make check` には含めない。データベースに接続するので、ネットワークのない環境で `make check` が失敗するのを避けるためである。
- 報告を除外する仕組みは作らない。GO-2026-6865 で govulncheck が示したトレース（`internal/supervisor` の `logger.Printf` から）は実際には通らないが、ホスト用 CLI の `internal/image` で zstd のレイヤーを展開する経路では、コードを読んだ限り同じ脆弱性に到達する。示したトレースが通らないことは、報告を除外してよい根拠にならない。修正版がない脆弱性で止まったときは、その時点で対応を決める。
- データベースに報告が加わると、コードを変えていない PR でも `check` のジョブが失敗する。依存を修正版に上げてから進める。
- 公開した版の依存に後から見つかった脆弱性は、Dependabot alerts が知らせる。定期的な実行（`schedule`）はしない。

govulncheck は版によって報告の形式や解析が変わりうるので、パッチまで版を固定している。
版を上げるときは、`mise.toml` と「開発ツールの導入」の表の版を変え、`mise install` と `mise exec -- make vuln` を実行する。

## コードの配置

現時点のディレクトリ構成は次のとおりである。

| パス | 内容 |
|---|---|
| `cmd/ocicompose/` | ホスト用 CLI。`build`、`info`、`version` サブコマンドを実装している。`build` は、引数の解析（`-p` を含む）、`--pull always` と `build` だけを書いたサービスの組み合わせの検査、runner イメージの検査、サービスの起動設定の合成、統合イメージの書き出しを受け持ち、イメージの取得、平坦化、bind のソースの走査と焼き込み、統合イメージの組み立ては `internal/image` に任せる。`info` は不具合の報告に要る情報を集める。ホスト OS の情報の取り方は `info_linux.go`、`info_darwin.go`、`info_other.go` に分け、解析と判別はビルドタグのない `info.go` に置く |
| `cmd/ocicompose-init/` | イメージ内用バイナリ。統合イメージには `/.ocicompose/ocicompose` の名前で置き、`/oc` のシンボリックリンクからも呼べる。`init`、`run`、`wait`、`exec`、`version` サブコマンドを実装している。`init` は引数を `internal/supervisor` に、`run`、`wait`、`exec` は引数を `internal/runner` に渡し、その戻り値を終了コードにする |
| `internal/embedded/` | イメージ内用バイナリの埋め込み |
| `internal/version/` | バージョン文字列 |
| `internal/compose/` | compose ファイルと、`env_file` に書いたファイルの解析と、`--interpolate` の変数展開。両者に書かれた値（展開した場合は展開した値）だけを表し、イメージの設定との合成は行わない。`env_file` のファイルと、展開に使う `.env` と `--env-file` のファイルを読むのは `Load` であり、`Parse` は compose ファイルの中身だけを扱う。`--bake-binds` では、`Parse` が `volumes` から焼き込む bind を選び、`Load` がそのソースのホストの絶対パスを解決して存在を確かめる。`build` だけを書いたサービスには、`projectname.go` がプロジェクト名を docker compose と同じ規則で決め、イメージ名 `<プロジェクト名>-<サービス名>` を補う。プロジェクト名の候補（`-p`、`COMPOSE_PROJECT_NAME`、ディレクトリ名）は `Load` が決めて `Parse` に渡し、トップレベルの `name` は `Parse` が読む。展開には compose-go の `template` パッケージを使う。`loader` パッケージは、正規化の規則を突き合わせる単体テストだけが import する |
| `internal/image/` | イメージの取得、サービスのイメージの 1 枚のレイヤーへの平坦化、レイヤーを重ねた結果の読み出し（`MergedFS`。runner イメージの検査に使う）、bind のソースの走査と焼き込みのレイヤーの作成、統合イメージの組み立て。一時ファイルは、呼び出し側が渡す作業ディレクトリの下にだけ作る |
| `internal/spec/` | 統合イメージの起動設定 `services.json` と、init が決めたテストコマンドのユーザー `runner.json` の型と読み書き、統合イメージの中のパスの定数、init と `run` と `wait` が使う準備完了の待ち時間の既定値、環境変数の並びから値を引く `LookupEnv`。ホスト用 CLI とイメージ内用バイナリで共有する |
| `internal/rootfs/` | chroot 先の rootfs を起点にした、シンボリックリンクの解決、PATH の探索、ユーザーの解決。chroot する前のプロセスが使う。rootfs の中のファイルだけを読み、Linux 固有の型を使わない。シンボリックリンクの解決の規則は `ResolveFunc` に切り出してあり、build も、bind の焼き込みのターゲットと、runner イメージの `/etc/passwd` と `/etc/group` を、イメージの中で解決するのに使う |
| `internal/runner/` | イメージ内用バイナリの `run`、`wait`、`exec` サブコマンドの本体。引数の解析、準備完了を待つ処理、終了コードの決定はビルドタグのないファイルに置き、ケーパビリティ、ユーザーの切り替え、chroot、exec は `runner_linux.go` に置く |
| `internal/supervisor/` | イメージ内用バイナリの `init` サブコマンドの本体。引数と環境変数の解析、依存の検査、起動できるサービスの選択、テストコマンドのユーザーの決定、`/etc/passwd` の内容の生成と置き換え、`/etc/hosts` に書く内容の生成、終了コードの決定、サービスの出力への接頭辞の付与、rootfs の中のディレクトリとファイルの用意はビルドタグのないファイルに置き、プロセスの起動、chroot、mount、mknod、ゾンビプロセスの回収、シグナルの受信は `supervisor_linux.go` に置く |
| `examples/runner-debian/` | runner イメージのサンプルの Dockerfile と README |
| `examples/mysql-redis/` | 公式の mysql と redis を使う結合テストの例。E2E テストの入力を兼ねる |
| `e2e/` | E2E テスト。ビルドタグ `e2e` を付けたファイルにだけテストを置く。`e2e/testdata/` に、権限を落とした結果を出力する `check.sh` と、代替モード（`fallback/`）、停止の処理（`stop/`、`stop-kill/`）、unhealthy による終了（`unhealthy/`）、起動時の環境変数（`runtime-env/`）、`--no-bake-env`（`no-bake-env/`）、bind の焼き込み（`bake-binds/`）、`--pull` の値ごとの取得元（`pull/`）、`OCICOMPOSE_USER` によるユーザーの上書き（`runner-user/`、`runner-user-privileged/`）の確認に使う compose ファイルと入力を置く |
| `docs/` | 設計書（`design.md`）と利用者向けの文書（`background.md`、`compose.md`、`runner.md`、`run.md`） |
| `.github/ISSUE_TEMPLATE/` | GitHub の issue forms。不具合の報告と機能の要望のフォーム |
| `tools/checkdist/` | リリースの成果物の検査。`make snapshot` と `release.yml` の `snapshot` のジョブが、`dist/` を引数にして `go run` で実行する。検査の内容は「リリース」の「手元での確認」に書いている |
| `.github/workflows/` | GitHub Actions のワークフロー。プルリクエストと `main` への push で動く CI の `ci.yml` と、手動で開始するリリースの `release.yml` を置く |
| `.github/dependabot.yml` | Dependabot の設定 |
| `issues/` | issue の Markdown ファイル。運用は issues-workflow-pr スキルに従う |

`internal/version` はホスト用 CLI とイメージ内用バイナリが同じバージョン文字列を表示するためのパッケージである。

各 `main` パッケージは、処理の本体を `run(args []string, stdout, stderr io.Writer) int` に置き、`main` は `os.Exit(run(...))` だけを行う。
テストから引数と出力先を渡して `run` を呼び、終了コードと出力を確かめるためである。
終了コードは docs/design.md の「終了コード」の表に従い、引数と compose ファイルの誤りは 2、それ以外の失敗は 1 にする。

## 利用者向けの文書

`docs/` には、設計書のほかに利用者向けの文書を置く。

| 文書 | 対象の場面 |
|---|---|
| [docs/background.md](docs/background.md) | ocicompose を使うかを決める |
| [docs/compose.md](docs/compose.md) | 統合イメージを作る（`ocicompose build`） |
| [docs/runner.md](docs/runner.md) | runner イメージを作る |
| [docs/run.md](docs/run.md) | 統合イメージを起動する（`docker run`） |

docs/design.md は、実装者に向けて、挙動とその理由と内部の構造を定める。
利用者向けの文書は、使うのに要る挙動、手順、制約だけを書き、docs/design.md を読まなくても分かるようにする。
同じ挙動を両方に書くが、内部の構造や試作との違いは利用者向けの文書に書かない。

利用者から見える挙動（オプション、警告とエラーのメッセージ、ログの行、終了コード、環境変数、ラベル）を変えるときは、次のとおりにする。

- docs/design.md と、該当する利用者向けの文書と README.md を、同じ PR で更新する。issue の完了条件にも、文書の更新を含める。
- 文書に載せる警告、エラー、ログの行は、手で書かずに実際の出力から写す。イメージの名前やパスなど、環境によって変わる部分だけを書き換えてよい。

## 変更履歴

変更履歴は [CHANGELOG.md](CHANGELOG.md) に書く。
各変更は、次の 4 つの分類のどれかに入れる。

| 分類 | 対象 |
|---|---|
| UPDATE | 後方互換がある変更 |
| ADD | 後方互換がある追加 |
| CHANGE | 後方互換のない変更 |
| FIX | バグ修正 |

リリース前の変更は `## develop` の見出しの下に書く。
この見出しの名前はリリース前の変更を表すだけで、ブランチの名前とは関係しない。

## ブランチと issue

統合ブランチは `main` であり、`develop` ブランチは作らない。
issue の運用は issues-workflow-pr スキルの規約に従い、`main` への変更は `issues/` だけの変更も含めてすべて PR で行う。
実装は issue の `Branch:` に書いた `feature/*` ブランチで行い、1 つの issue を 1 つの PR にして squash merge する。
起票、polish、refresh、pending 化、マージコミットの追記などの `issues/` だけの変更は、実装とは別の PR にして rebase merge する。
