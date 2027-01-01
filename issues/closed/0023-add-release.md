# GoReleaser で GitHub Releases に配布する

- Priority: Medium
- Created: 2026-11-16
- Completed: 2027-01-01
- Model: Opus 5.5
- Branch: feature/add-release
- Polished: 2027-01-01
- Refreshed: 2027-01-01

## 前提となる issue

- `0001`（完了 2026-12-31）: リリースのワークフローを、CI と同じく手動で開始するワークフローとして加えるため。
- `0005`（完了 2026-11-18）: 配布する build サブコマンドを持たせるため。

## 関連 issue

- `0024`（pending）: packslip による署名付きの配布。この issue で作るリリースのワークフローに Action を加える。immutable releases を前提にするので、`packslip.sigstore.json` も公開の前に draft のリリースへ上げる必要がある。
- `0021`（完了 2026-12-30）: README.md のインストールの節に mise の手順を加えるのを、この issue の範囲に送った。

## 目的

docs/design.md の「配布」に従い、GitHub Releases に成果物を公開して、`mise use github:Yasushi/ocicompose` でインストールできるようにする。
あわせて、リリースのバージョン番号の形式と、リリースの手順を決める。公開したリリースを immutable releases で固定し、release attestation で確かめられるようにする。

## 優先度根拠

公開の前提だが、機能がそろうまでリリースはしない。
この issue の完了はリリースを行うことを含まない（「スコープ外」を参照）。

## 現状

- `.goreleaser.yaml` とリリースのワークフローは存在しない。リポジトリにタグは 1 つもない（2027-01-01 に `gh api repos/Yasushi/ocicompose/tags` で確かめた）。
- リリースのバージョン番号の形式は、issue、docs、CHANGELOG.md、Makefile、コードのどこにも定義されていない。
  - docs/design.md の「リリース成果物」は、成果物の名前を `ocicompose_<version>_<os>_<arch>.tar.gz` とだけ書いている。
  - Makefile は `VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)` を `internal/version.Version` に埋め込む。タグがない今はコミットの短縮ハッシュになる。
  - `internal/version` の `resolve` は、埋め込んだ値、ビルド情報のメインモジュールのバージョン（`(devel)` を除く）、`dev` の順に使う。テストの `v1.2.3` などは入力の例であり、形式の定義ではない。
- docs/design.md の「リリース成果物」は、タグの push で GitHub Actions が GoReleaser を動かすと書いている。
- CI は `.github/workflows/ci.yml` にあり、`workflow_dispatch` で手動で開始したときだけ動く。`check`（`ubuntu-26.04`、`macos-26`）と `e2e`（`ubuntu-26.04`、`ubuntu-26.04-arm`）の 2 つのジョブがあり、`e2e` のジョブは `docker version` の出力をログに残す。2026-12-31 の実行では、両方の Ubuntu の Docker Engine は 29.4.2 だった。
- docs/design.md の「動作環境」は、リリースのたびに CI で検証した Docker Engine の版を README と CHANGELOG に記載すると定めている。「テストと CI」は、macOS のホストでの E2E テストをリリース前に手動で確かめると定めている。
- Makefile の `init` と `build` が、イメージ内用バイナリを先にビルドしてからホスト用 CLI に埋め込む。
- README.md の「現状」は「最初のリリース前であり、配布物はまだない」と書き、「インストール」はソースからのビルドだけを書いている。0021 は、成果物がない間は mise の手順を書いても動かないので書かないとした。
- CHANGELOG.md はリリース前の変更を `## develop` の下に書く。
- リポジトリは private である。private リポジトリの GitHub Releases の成果物は、アクセス権のあるトークンがないと取得できない。
- `.gitignore` に `dist/` はない。
- リポジトリの immutable releases は有効である。ユーザーが 2027-01-01 に有効にし、同じ日に `gh api repos/Yasushi/ocicompose/immutable-releases` が `{"enabled":true,"enforced_by_owner":false}` を返すことを確かめた。private のリポジトリでも設定できる。

## 設計方針

### バージョン番号の形式

ユーザーが 2027-01-01 に指定した形式 `yyyy.mm.patch` を使う。

- `yyyy` は西暦の 4 桁、`mm` は月の 2 桁（1 月は `01`）、`patch` は同じ年月のリリースの連番である。
- `patch` は 1 から始め、月が変わったら 1 に戻す。例：`2027.01.1`、`2027.01.2`、`2027.02.1`。
- 年月はタグを作る日の日本時間で決める。
- タグの名前はバージョン番号そのものとし、`v` を付けない。Go のツールは `v` で始まるタグをモジュールのバージョンとして扱い、`v2027.01.1` は major が 2 以上なのでモジュールのパスに `/v2027` を要求するためである。`go install` には対応しないので、Go のツールにタグを読ませる理由もない。
- 形式は次の正規表現で検査する：`^[0-9]{4}\.(0[1-9]|1[0-2])\.[1-9][0-9]*$`
- CHANGELOG.md のリリースの見出しは `## <バージョン>`（例：`## 2027.01.1`）とする。

この形式は先頭に 0 のある `01` を含むので、semver としては正しくない。
GoReleaser はタグを `github.com/Masterminds/semver/v3` の `NewVersion`（厳密でない解析）で読むので受け付ける。
2027-01-01 に GoReleaser v2.20.7 の `internal/pipe/semver/semver.go` と `internal/pipe/git/git.go` を読み、次の 2 点を確かめた。

- `NewVersion("2027.01.1")` は成功し、major 2027、minor 1、patch 1 になる。`StrictNewVersion` は「version segment starts with 0」で失敗するが、GoReleaser は使っていない。
- テンプレートの `{{ .Version }}` はタグから `v` を取り除いた文字列であり、`2027.01.1` のまま 0 を保つ。試作の `.goreleaser.yaml` でタグ `2027.01.1` を付けて `goreleaser release --snapshot --clean` を実行し、成果物の名前と `ocicompose version` の出力が `2027.01.1-SNAPSHOT-<短縮ハッシュ>` になることを確かめた。

### immutable releases

ユーザーの指定（2027-01-01）により、GitHub の immutable releases を有効にしたリポジトリでリリースすることを前提にする。

- 公開したリリースのアセットとタグは変えられず、消せない。公開の時点で、GitHub がタグ、コミット、アセットを記録した release attestation を作る。リリースは `gh release verify <タグ>` で、手元のファイルがアセットと一致するかは `gh release verify-asset <タグ> <ファイル>` で確かめられる。
- 有効にすると、それ以後に公開するリリースにだけ効く。このリポジトリはリリースの前に有効にしてある（「現状」）。設定はリポジトリの Settings の「Releases」にある「Enable release immutability」で切り替わるので、リリースのたびに有効なままかを確かめる（リリースの手順の 1）。
- 公開の後にアセットを足せないので、すべてのアセットを draft のリリースに上げてから公開する。GoReleaser v2.20.7 は、設定を足さなくてもこの順で動く。2027-01-01 に `internal/client/github.go` の `CreateRelease` と `PublishRelease`、`internal/pipe/release/release.go` の `doPublish` を読み、次を確かめた。
  - `CreateRelease` は `release.draft` の値によらず、リリースを常に draft で作る（コメント「Always start with a draft release while uploading artifacts.」）。
  - `doPublish` はすべてのアーティファクトを上げ終えてから `PublishRelease` を呼ぶ。`PublishRelease` は `release.draft` が false なら draft を外す。
  - 同じタグの immutable なリリースがすでにあれば、`createOrUpdateRelease` が「already exists and is immutable」のエラーで止まる。
- そこで `release.draft` は既定の false のままにし、`release.preflight.fail_on_error` を true にする。preflight は、トークンの権限と、タグがすでに immutable なリリースとして公開されていないかを、ビルドの前に確かめる。既定では失敗しても警告だけで続けるので、ビルドの前に止めるために true にする。
- アセットの途中で失敗すると、draft のリリースが残る。draft はまだ immutable ではないので、消してから `release.yml` を開始し直す。公開した後に成果物の誤りが見つかったら、そのリリースは直せないので、次の `patch` の番号でリリースし直す。

### GoReleaser の設定

`.goreleaser.yaml`（`version: 2`）に次を書く。

- `before.hooks` で `make clean` と `make init VERSION={{ .Version }}` を実行し、linux/amd64 と linux/arm64 のイメージ内用バイナリを `internal/embedded/bin/` にビルドする。`make clean` は、手元に残った古いイメージ内用バイナリを埋め込まないためである。`VERSION` を渡すのは、ホスト用 CLI とイメージ内用バイナリのバージョン文字列を揃えるためである。
- ホスト用 CLI（`./cmd/ocicompose`）を darwin と linux の amd64、arm64 向けにビルドする。`env` に `CGO_ENABLED=0`、`flags` に `-trimpath` と `-buildvcs=false`、`ldflags` に Makefile と同じ `-s -w -X github.com/Yasushi/ocicompose/internal/version.Version={{ .Version }}` を書く。
- アーカイブは tar.gz とし、名前を `ocicompose_{{ .Version }}_{{ .Os }}_{{ .Arch }}` にする。中身はバイナリと、GoReleaser が既定で含める README.md、LICENSE、CHANGELOG.md である。
- `checksum.name_template` を `checksums.txt` にする。
- `changelog.disable` を true にし、リリースノートには CHANGELOG.md のそのバージョンの節を使う（次節）。コミットの一覧ではなく、CHANGELOG.md の分類（UPDATE、ADD、CHANGE、FIX）で変更点を示すためである。
- `.gitignore` に `/dist/` を加える。GoReleaser は作業ツリーが汚れていると失敗するためである。
- `release.preflight.fail_on_error` を true にする（前節）。

GoReleaser はほかのツールと同じく `mise.toml` にパッチまで版を固定して加える。
版は実装の時点の最新とし、CI 専用には版を書かない。
手元では `make snapshot` で `goreleaser release --snapshot --clean` と成果物の検査（テスト方針を参照）を行う。

### リリースのワークフロー

`.github/workflows/release.yml` を作る。
ユーザーの指定（2027-01-01）により、`on` には `workflow_dispatch` だけを書き、タグの push では動かさない。
入力（`inputs`）は設けず、開始するときに選んだ ref の種類で動作を分ける。

| 選んだ ref | ジョブ | 動作 | `permissions` |
|---|---|---|---|
| ブランチ | `snapshot` | `make snapshot`。公開しない | `contents: read` |
| タグ | `release` | 形式と CHANGELOG.md の検査のあと、`goreleaser release --clean --release-notes <節のファイル>` で公開する | `contents: write` |

- ジョブの選択は `if: github.ref_type == 'branch'` と `if: github.ref_type == 'tag'` で行う。公開する権限を、タグで開始したときのジョブにだけ与えるためである。ワークフローの既定の `permissions` は `contents: read` にする。
- `release` のジョブは GoReleaser を動かす前に次を検査し、1 つでも満たさなければ失敗する。
  - タグの名前がバージョン番号の形式に合う。
  - タグのコミットが `origin/main` から辿れる。ブランチの途中のコミットを公開しないためである。
  - CHANGELOG.md に `## <タグの名前>` の見出しがある。その見出しから次の `## ` の見出しの手前までを、リリースノートのファイルに書き出す。
- 同じコミットに複数のタグがあっても選んだタグで公開するように、`GORELEASER_CURRENT_TAG` に `github.ref_name` を渡す。
- 公開には `GITHUB_TOKEN` を使う。`actions/checkout` は `fetch-depth: 0` と `persist-credentials: false` を指定する。履歴は `origin/main` からの到達の検査と、GoReleaser が前のタグを探すのに要る。
- ランナーは `ubuntu-26.04`、`timeout-minutes` は 15 とする。ツールは `jdx/mise-action` が `mise.toml` の版で導入する。アクションは ci.yml と同じくコミットハッシュで固定する。
- 開始は `gh workflow run release.yml --ref <ブランチかタグ>` か、Actions の画面で行う。

ブランチで開始したときにスナップショットを作るのは、公開せずにワークフローと `.goreleaser.yaml` を GitHub のランナーで確かめるためである。
スナップショットを ci.yml のジョブにしなかったのは、CI を開始するたびに利用枠を消費するためである。

### リリースの手順

CODEBASE.md に「リリース」の節を加え、次の手順を書く。

1. `gh api repos/Yasushi/ocicompose/immutable-releases` で `enabled` が true であることを確かめる。false なら、リリースの前に有効にする。
2. `main` の最新を取り込んだリリース用のブランチを作り、`gh workflow run ci.yml --ref <ブランチ>` で CI を開始する。すべてのジョブが成功したら、`e2e` の 2 つのジョブの `docker version` の出力から Docker Engine の版を読む。
3. macOS のホストで `make e2e` を実行し、`build` が動くことを確かめる（docs/design.md の「テストと CI」）。
4. 同じブランチで CHANGELOG.md の `## develop` を `## <バージョン>` に改め、その節に 2 の Docker Engine の版を書く。README.md の Docker の版の記載を 2 の版に改める。これを PR にしてマージする。
5. マージしたコミットに `<バージョン>` のタグを付けて push する。
6. `gh workflow run release.yml --ref <バージョン>` で公開する。
7. `gh release verify <バージョン>` で、リリースが immutable であることを確かめる。GitHub Releases に 4 種類のアーカイブと `checksums.txt` があることと、`mise use github:Yasushi/ocicompose@<バージョン>` でインストールした `ocicompose version` がバージョンと一致することを確かめる。リポジトリが private の間は、mise に GitHub のトークンを渡す。

最初のリリースの PR では、README.md の「現状」を改め、「インストール」に mise の手順を加える。
0021 が、成果物がない間は書いても動かないとして見送った内容であり、この issue の完了の時点でもまだ成果物はないので、最初のリリースの PR で加える。

### 実装の進め方

`workflow_dispatch` のワークフローは、ファイルが `main` になければ開始できない。
そのため、0001 と同じく 1 issue 1 PR の例外として、次の 2 つの PR に分ける。

1. `.goreleaser.yaml`、`release.yml`、`mise.toml`、Makefile、`.gitignore`、文書を加える PR。手元で `make snapshot` と arbitre を実行して確かめる。issue は close しない。
2. マージ後に `release.yml` を `main` で開始して確かめ、close する PR。失敗したら、この PR のブランチで直し、`--ref` でそのブランチを指定して開始し直す。CODEBASE.md の所要時間の記載と、`## 解決方法` の記入もこの PR で行う。

## 変更対象

- `.goreleaser.yaml`（新規）
- `.github/workflows/release.yml`（新規）
- `mise.toml`：GoReleaser を加える。
- Makefile：`snapshot` のターゲットを加え、`clean` で `dist/` も消す。
- `.gitignore`：`/dist/` を加える。
- 成果物の検査のスクリプト（新規。置き場所は実装で決め、CODEBASE.md の「コードの配置」に書く）
- docs/design.md：「リリース成果物」の開始の方法をタグの push から手動での開始に改め、バージョン番号の形式と、immutable releases を前提にすることを加える。「リポジトリの構成」の木に `.goreleaser.yaml` と `release.yml` を加え、「次のファイルはまだない」の表から 0023 の行を消す。
- CODEBASE.md：「開発ツールの導入」の表と `make` のターゲットの表に GoReleaser と `snapshot` を加え、「リリース」の節を加える。
- CHANGELOG.md

## テスト方針

テストコードは加えない。
成果物はスクリプトで次を検査する。`make snapshot` と `release.yml` の `snapshot` のジョブは、このスクリプトを実行する。

- `dist/` に 4 種類のアーカイブと `checksums.txt` があり、`checksums.txt` のチェックサムが一致する。
- 各アーカイブのバイナリに、Go のビルド情報の見出し（`\xff Go buildinf:`）が 3 つある。ホスト用 CLI の分と、埋め込んだ 2 つのイメージ内用バイナリの分である。埋め込みに失敗したホスト用 CLI は `embedded.ErrNotEmbedded` を返すだけでビルドは通るので、この数で確かめる。
- 各アーカイブのバイナリに、`dist/metadata.json` の `version` の文字列が 3 つある。ホスト用 CLI とイメージ内用バイナリのバージョン文字列が揃っていることを確かめるためである。
- ランナーと同じ OS とアーキテクチャのバイナリは、`ocicompose version` の出力が `dist/metadata.json` の `version` と一致する。

上の 2 つ目と 3 つ目の数は、2027-01-01 の試作の 4 種類のバイナリのすべてで 3 だった。

GitHub Actions の上では次を確かめる。

- 1 つ目の PR をマージしたあと、`main` を指定して `release.yml` を開始し、`snapshot` のジョブが成功し、`release` のジョブが動かないこと。
- 形式に合わない名前の一時的なタグ（例：`test-0023`）を `main` のコミットに付けて push し、それを指定して開始すると、`release` のジョブが GoReleaser を動かす前の検査で失敗し、GitHub Releases に何も公開されないこと。確かめたら、タグを消す。

## 完了条件

- バージョン番号の形式（`yyyy.mm.patch`、`v` を付けないタグ、CHANGELOG.md の見出し）が docs/design.md の「リリース成果物」に書いてある。
- `.goreleaser.yaml` と `.github/workflows/release.yml` があり、`release.yml` の `on` が `workflow_dispatch` だけである。`.goreleaser.yaml` の `release.draft` は false、`release.preflight.fail_on_error` は true である。
- docs/design.md の「リリース成果物」に、immutable releases を前提にすることが書いてある。
- `main` を指定して開始した `release.yml` で、`snapshot` のジョブが成功し、成果物の検査を通る。
- 形式に合わないタグで開始した `release.yml` が、公開せずに失敗することを確かめている。
- `make snapshot` が手元で成功する。
- `mise.toml` に GoReleaser がパッチまで固定してあり、arbitre の既定のプロファイルで `release.yml` に指摘がない。
- CODEBASE.md に、リリースの手順（immutable releases の確認と `gh release verify` を含む）と、`release.yml` の所要時間（実測）を書いている。
- CHANGELOG.md の `## develop` に、`ADD` として GitHub Releases への配布の用意を記載している。

## スコープ外

- リリースを行うこと。優先度根拠のとおり、機能がそろうまでリリースはしない。mise でのインストールは最初のリリースで確かめ、README.md の mise の手順もそのときに加える。
- リポジトリの公開。0022 の優先度根拠のとおり、リリースとは別に判断する。
- packslip による署名。0024 で扱う。
- `go install` への対応。docs/design.md の「リリース成果物」のとおり対応しない。
- プレリリースのバージョン（`-rc.1` など）。バージョン番号の形式に含めない。
- artifact attestations（`actions/attest` による build provenance）。GitHub Free、Pro、Team では public のリポジトリでしか使えず、このリポジトリは private である。packslip と同じく OIDC の身元による sigstore の署名なので、リポジトリを公開するときに 0024 と合わせて判断する。

## reopened にした理由

ユーザーが 2027-01-01 に再開を指示した。
pending にした理由は、リリースを GitHub Actions のワークフローで行う方針なのに、前提の `0001`（CI）を pending にしていたことだった。
Pending 解除条件（`0001` の pending が解除されたこと）は満たされている。
`0001` は 2026-12-30 に reopen し、2026-12-31 に完了した。

## 解決方法

2 つの PR で実装した。

1 つ目の PR で、GoReleaser の設定、手動で開始するリリースのワークフロー、成果物の検査、文書を加えた。

- `.goreleaser.yaml`：`before.hooks` で `make clean` と `make init VERSION={{ .Version }}` を実行し、ホスト用 CLI を darwin と linux の amd64、arm64 向けに Makefile と同じオプション（`CGO_ENABLED=0`、`-trimpath`、`-buildvcs=false`、`-s -w -X ...Version={{ .Version }}`）でビルドする。アーカイブは `ocicompose_{{ .Version }}_{{ .Os }}_{{ .Arch }}` の tar.gz、チェックサムは `checksums.txt` である。`changelog.disable` は true、`release.draft` は false、`release.preflight.fail_on_error` は true にした。
- `.github/workflows/release.yml`：`on` は `workflow_dispatch` だけである。`github.ref_type` がブランチなら `snapshot` のジョブ（`contents: read`）が `make snapshot` を実行し、タグなら `release` のジョブ（`contents: write`）が、タグの形式、`origin/main` からの到達、CHANGELOG.md の見出しを検査してから、その節をリリースノートにして `GORELEASER_CURRENT_TAG` 付きで公開する。
- 成果物の検査は Go のプログラム `tools/checkdist/` にした。macOS と Linux で `sha256sum` や `jq` の有無に左右されず、`make lint` の対象にもなるためである。テスト方針の 4 項目を確かめ、1 つでも満たさなければ終了コード 1 で終わる。
- `release` のジョブの `jdx/mise-action` は `cache: false` にした。公開するジョブで、ほかの ref の実行が保存したキャッシュのツールを使わないためである。
- `mise.toml` に goreleaser 2.20.7（2027-01-01 時点の最新）を固定し、Makefile に `snapshot` を加えて `clean` で `dist/` も消すようにし、`.gitignore` に `/dist/` を加えた。
- docs/design.md の「リリース成果物」に手動での開始、バージョン番号の形式、immutable releases の前提を書き、「リポジトリの構成」と「OSS としての付帯ファイル」に `.goreleaser.yaml`、`release.yml`、`tools/checkdist/` を加えた。CODEBASE.md に「リリース」の節（`release.yml`、手元での確認、リリースの手順）を加え、ツールの表、`make` のターゲットの表、コードの配置、バージョン文字列を更新した。CHANGELOG.md の `## develop` の ADD に記載した。

2 つ目の PR で、`release.yml` の結果を確かめ、CODEBASE.md の「リリース」に所要時間を書いた。

### 検証結果

- 手元（クラウドのコンテナ、Ubuntu 24.04、x86_64）で `make snapshot` が成功し、checkdist の検査をすべて通った。Go のビルドキャッシュがない状態で 48 秒だった。mise がないので、mise.toml と同じ版の goreleaser、golangci-lint、arbitre、shellcheck を別に導入して使った。
- checkdist が失敗を検出することを確かめた。`before.hooks` を外してイメージ内用バイナリを埋め込まずにビルドすると、4 つのアーカイブでビルド情報の見出しとバージョン文字列が 1 つずつしかないとして失敗した。`checksums.txt` を書き換えたときも失敗した。
- 使い捨てのクローンでローカルだけにタグ `2027.01.1` を付け、`--skip=publish,announce` で実行すると、成果物の名前と `ocicompose version` が `2027.01.1` になり、checkdist を通った。同じコミットに `2027.01.2` も付けて `GORELEASER_CURRENT_TAG=2027.01.1` を渡すと、`2027.01.1` で作られた。
- `goreleaser check` が成功した。`go vet ./...`、`GOOS=linux` と `GOOS=darwin` の `golangci-lint run`、arbitre の既定のプロファイル（shellcheck による `run` のステップの検査を含む）で指摘はなく、`go test -race ./...` が成功した。
- 1 つ目の PR のマージコミット（`75a9b85`）の `main` を指定して開始した `release.yml` で、`snapshot` のジョブが成功し（2 分 3 秒）、checkdist の検査をすべて通った。`release` のジョブは skipped だった。mise の導入は 11 秒、`make snapshot` は 1 分 47 秒だった。
- 同じコミットに付けた一時的なタグ `test-0023` を指定して開始した `release.yml` で、`release` のジョブが「Check tag format」で `tag test-0023 does not match yyyy.mm.patch` を出して失敗し（9 秒）、以降のステップと `snapshot` のジョブは skipped だった。GitHub Releases のリリースは 0 件のままで、タグ `test-0023` は消してある。
- Actions の実行の一覧で、`release.yml` の実行は `workflow_dispatch` の 2 回だけだった。1 つ目の PR のマージとタグの push では動いていない。
- `gh api repos/Yasushi/ocicompose/immutable-releases` は `{"enabled":true,"enforced_by_owner":false}` を返した。
- `release.yml` の開始とタグの作成はユーザーが行った。結果は GitHub の API でジョブの時間とログを読んで確かめた。
- 公開までを行う `release` のジョブと、mise でのインストールは、まだ確かめていない。スコープ外のとおり、最初のリリースで確かめる。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/72
- マージコミット: `75a9b85` (`0023 GoReleaser で GitHub Releases に配布する (#72)`)
- PR: https://github.com/Yasushi/ocicompose/pull/73
- マージコミット: `e806a46` (`0023 GoReleaser で GitHub Releases に配布する (#73)`)
