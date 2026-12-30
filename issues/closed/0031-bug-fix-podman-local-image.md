# podman でローカルのイメージを使うビルドが失敗しないようにする

- Priority: Medium
- Created: 2026-12-30
- Completed: 2026-12-30
- Model: Opus 5.6
- Branch: feature/fix-podman-local-image
- Polished: 2026-12-30
- Refreshed: {YYYY-MM-DD}
- Reporter: @Yasushi

## 前提となる issue

- `0018`（完了 2026-12-30）: 接頭辞なしの参照をローカルの Docker から先に探す `--pull` を加えた（https://github.com/Yasushi/ocicompose/pull/31 ）。この issue が直す `dockerSave` と `findLocal` は、0018 で加わった。

## 関連 issue

- `0009`（完了）: `make e2e` を加えた。今回の失敗は、podman で `make e2e` を実行して見つかった。

## 目的

docker CLI の接続先が podman のときも、ローカルのイメージを使って統合イメージをビルドできるようにする。
今は、`docker-daemon:` の参照を必ず読めない。
ローカルにない接頭辞なしの参照も、既定の `--pull missing` で失敗する。

## 優先度根拠

podman では、runner イメージに `docker-daemon:` を使う `examples/mysql-redis` と `make e2e` が動かない。
0018 が入ってからは、レジストリのイメージだけを使う compose ファイルも、既定の設定では失敗する。
一方で、podman は docs/design.md で非保証としており、「回避策」もある。
そのため Medium とする。

## 再現手順

### 報告された環境

macOS と podman で `make e2e` を実行すると、`TestMySQLRedis` などが統合イメージのビルドで失敗する。

```text
build: fetch image "docker-daemon:ocicompose-e2e/runner-debian:latest": docker save failed: exit status 1: "--platform" requires API version 1.48, but the Docker daemon API version is 1.44
```

### クラウド環境での再現

2026-12-30 に、Ubuntu 24.04（x86_64）、docker CLI 29.10.2、podman 4.9.3（Docker 互換 API 1.41）で確かめた。
`podman system service` のソケットを `DOCKER_HOST` に指定した。

| 操作 | 結果 |
|---|---|
| 0018 が入る前の `main`（`58d5543`）で、サービスの `image` を `docker-daemon:busybox:latest` にして `build` | 終了コード 1。上と同じエラー（API の版は 1.41） |
| `docker save` から `--platform` を除いて同じ `build` を実行 | 終了コード 0。`-o` と `--load` がどちらも成功する |
| 0018 の実装（PR 31 のブランチの `f09dd62`）で、ローカルにない `busybox:1.36` を `--pull missing` で `build` | 終了コード 1。`look up the image in the local Docker: docker image inspect failed: ...: No such image; start Docker or check the docker context, ...` |
| 同じ compose ファイルを `--pull always` で `build` | 終了コード 0 |

podman がなくても、1 行目の失敗は Docker Engine に対して `DOCKER_API_VERSION=1.44` を設定すれば再現できる。

podman で統合イメージを起動できるかは確かめていない。
上の環境の podman では、busybox だけのコンテナでもプロセスを fork できず、ocicompose の動作を調べられなかった。

### 回避策

- `docker save -o runner.tar <ref>` で書き出し、`docker-archive:runner.tar` と書く。podman から書き出した tar でビルドできることを確かめた。
- 接頭辞なしの参照には、`--pull always` を付ける。

## 現状

### `docker save --platform`

- `dockerSave`（`internal/image/fetch.go`）は、常に `docker save --platform <os>/<arch> -o <tar> -- <ref>` を実行する。`docker-daemon:` の参照と、ローカルの Docker にある接頭辞なしの参照の両方が使う。
- `docker save --platform` は API 1.48（Docker Engine 28.0）以降を要する。docker CLI は、デーモンとの間で決めた API の版がそれより古ければ、デーモンに要求を送らずにエラーにする。
- podman の Docker 互換 API の版は、podman 5.7.0 までは 1.41、5.8.0 から 6.0.0 までと、2026-12-30 時点の `main` では 1.44 である（containers/podman の `version/version.go`）。podman を更新しても解決しない。
- Docker Engine 27 以前でも、同じ理由で失敗する。
- 取得したイメージの `os` と `architecture` は、`Fetch` が `checkPlatform` で確かめる。`--platform` を付けずに読んでも、対象と異なるプラットフォームのイメージを使うことはない。

### ローカルにイメージがないことの判定

- `findLocal`（`internal/image/pull.go`）は、`docker image inspect` の標準エラー出力が `No such image:` を含めば「ローカルにない」と判定する（定数 `noSuchImage`）。
- podman の文言は `failed to find image <ref>: docker.io/<ref>: No such image` で、末尾にコロンがない。そのため「ローカルの Docker を調べられない」と判定し、レジストリに切り替えずにエラーにする。

### `--platform` を付けない `docker save` の動作

Docker Engine 29.10.2 の containerd image store で、`DOCKER_API_VERSION=1.44` を設定して確かめた。

- ホスト（amd64）と arm64 の両方のイメージがある参照では、`manifest.json` にホストのプラットフォームのイメージだけが入り、`tarball.ImageFromPath` で読める。対象が arm64 なら、`checkPlatform` のエラーになる。
- arm64 のイメージだけがある参照では、`docker save` が `unable to create manifests file: NotFound` で失敗した。

## 設計方針

### `docker save` に `--platform` を付けるかの判定

- `dockerSave` は、`docker save` の前に `docker version --format '{{.Client.APIVersion}}'` を実行し、API の版が 1.48 以上なら `--platform` を付け、1.48 より古ければ付けない。
  - この値は、docker CLI がデーモンに合わせて下げたあとの版で、`DOCKER_API_VERSION` も反映する。podman で `1.41`、`DOCKER_API_VERSION=1.44` で `1.44` になることを確かめた。`docker save --platform` を拒むかどうかを docker CLI が決めるときの版と同じである。
  - 新しい Docker で `--platform` を残すのは、1 つの参照に複数のプラットフォームのイメージがあるときに、ホストと異なるプラットフォームのイメージを読むためである。
  - 版は、メジャーとマイナーを数値として比べる。文字列として比べると、`1.100` を `1.48` より古いと判定するためである。
- 版を調べられない場合（docker CLI がない、デーモンに接続できない、版を解析できない）は、`--platform` を付けて `docker save` を実行する。続く `docker save` が同じ理由で失敗し、エラーメッセージは今と変わらない。
- 採らない案：`--platform` 付きで失敗し、標準エラー出力が `requires API version` を含むときに、付けずにやり直す。docker の起動は減るが、CLI の文言が変わると動かなくなる。

### 古い API でプラットフォームが一致しない場合

- `--platform` を付けずに読んだイメージのプラットフォームが対象と異なる場合は、`checkPlatform` のエラーに、デーモンの API の版が古いためにプラットフォームを選べなかったことを加える。`docker pull --platform` で取り直しても、複数のプラットフォームのイメージを持てる image store では解決しないためである。
- ホストと異なるプラットフォームのイメージを読めない場合があることは、古い API の制約として残す。

### 「ローカルにない」の判定

- 判定に使う文言を、末尾のコロンを除いた `No such image` にする。Docker と podman の両方の文言に一致する。デーモンに接続できないときの文言には含まれない。

podman は引き続き非保証とする。正式に対応するランタイムは変えない。

## テスト方針

- 単体テスト（`internal/image`）：
  - API の版の判定を、`1.41`、`1.44`、`1.47`、`1.48`、`1.57`、`1.100`、`2.0`、解析できない文字列で確かめる。
  - 「ローカルにない」の判定を、「再現手順」で得た podman の文言、Docker の文言、デーモンに接続できないときの文言で確かめる。判定を、文字列を受け取る関数に切り出して行う。
- E2E テスト（`make e2e`）：`DOCKER_API_VERSION=1.44` を設定した `build` で、次を確かめる。モックを使わず、手元の Docker だけで古い API の経路を通せる。
  - `docker-daemon:` の参照と、ローカルにある接頭辞なしの参照を読める。
  - `--platform` でホストと異なるプラットフォームを対象にすると、API の版が古いことを含むエラーになる。
- 手動の確認：podman に接続して、「完了条件」の 2 つのビルドを確かめる。統合イメージの起動など、ビルドより後で失敗したものは、この issue では直さずに別の issue にする。

## 完了条件

- podman に接続した環境で、`docker-daemon:` の参照を使う `build` が、`-o` と `--load` の両方で成功する。
- podman に接続した環境で、ローカルにない接頭辞なしの参照を、既定の `--pull missing` でレジストリから取得できる。
- API 1.48 以降の Docker では、`docker save` に `--platform` を付けることが変わっていない。
- 上記のテストが `make check` と `make e2e` で通る。
- podman で確かめた内容と podman の版、確かめていない内容を `## 解決方法` に書いている。
- docs/design.md の「動作環境」に、API 1.48 より古いデーモンでの `docker save` の扱いと、ホストと異なるプラットフォームのイメージを読めない制約を書いている。
- CHANGELOG.md の `## develop` の `FIX` に、次の趣旨のエントリがある：API 1.48 より古いデーモン（podman と Docker Engine 27 以前）で、ローカルのイメージを使うビルドが失敗しないようにした。

## スコープ外

- podman を正式に対応するランタイムにすること。E2E テストを継続して podman で実行する環境が要るためである。
- docker CLI を使わずに `podman` コマンドを直接呼ぶこと。

## 解決方法

`docker save` に `--platform` を付けるかをデーモンの API の版で決め、「ローカルにない」の判定を podman の文言にも一致させた。

### 変更した箇所

- `internal/image/fetch.go`：`dockerSave` が、`dockerAPITooOldForSavePlatform` で API の版を調べ、1.48 より古ければ `--platform` を付けずに `docker save` を実行する。読んだイメージのプラットフォームが対象と異なれば、API の版が古いことをエラーに加える。版の比較は `apiVersionBefore` に切り出した。
- `internal/image/pull.go`：`noSuchImage` からコロンを除き、判定を `isNoSuchImage` に切り出した。
- 単体テストに `TestAPIVersionBefore` と `TestIsNoSuchImage` を、E2E テストに `TestOldDockerAPI` を加えた。
- docs/design.md の「イメージの取得」と「動作環境」、CODEBASE.md の「E2E テストの実行」、CHANGELOG.md を合わせて直した。

### 検証結果

2026-12-30 に、Ubuntu 24.04（x86_64）、docker CLI 29.10.2 で確かめた。

- `make lint` と `make test` が通った。
- Docker Engine 29.10.2 で、`make e2e` と同じ E2E テストを 3 つに分けて並行に実行し、すべて通った。API 1.48 以降で `--platform` を付けることは、`TestPull` の「複数のプラットフォームを持つイメージ」で、ホストと異なるプラットフォームのイメージを読めることから確かめた。
- podman 4.9.3（Docker 互換 API 1.41）で、次を確かめた。
  - `docker-daemon:busybox:latest` を使う `build` が、`-o` と `--load` の両方で成功する。
  - ローカルにない `busybox:1.36` を、既定の `--pull missing` でレジストリから取得できる。`--pull never` では、ローカルにないことのエラーになる。
  - `--platform linux/arm64` では、API の版が古いことを含むエラーになる。

PR 32（0019）がマージされた `main`（`cfe7da0`）を取り込んだあとに、`make lint`、`make test`、E2E テスト（4 つに分けて並行に実行）、podman での `docker-daemon:` と `--pull missing` の `--load` のビルドをやり直し、すべて通った。

### podman での E2E テスト

macOS の podman（Docker 互換 API 1.44）で `make e2e` を実行すると、`docker save --platform` のエラーは出なくなったが、runner イメージが `image not known` になった。
原因は E2E テストの準備にあった。
接続先が podman のとき、`docker build`（buildx）は docker-container ドライバーを使い、`--load` がなければ結果をビルドキャッシュにだけ残す。
次のとおり直した。

- E2E テストの `docker build` と、`examples/` の README の手順に `--load` を付けた。
- 代替モードのテストで `--cap-add MKNOD` を明示した。podman は `CAP_MKNOD` を既定で付けず、代替モードが `/dev` のデバイスを作れないためである。docs/design.md にも書いた。
- `TestOldDockerAPI` で、メッセージの API の版の値を確かめないようにした。API が 1.44 より古いデーモンでは、docker CLI がさらに版を下げるためである。

macOS の podman 6.2.0（docker CLI 29.10.2）で、上の修正を入れて `make e2e` を実行すると、runner イメージの取得と統合イメージのビルドは通り、次の 2 つの原因で失敗が残った。

- `/proc` の mount が `permission denied` になり、mysql と redis が終了した。`--security-opt label=disable` を付けると拒否されなくなったので、podman machine の SELinux による拒否と判断した。E2E テストの起動オプションに加え、docs/design.md と `examples/mysql-redis/README.md` に書いた。
- `docker exec` が `ExecInspectResponse.DetachKeys` のエラーで終了コード 1 になった。`~/.docker/config.json` に `detachKeys` を設定すると、クラウド環境の podman 4.9.3 でも同じエラーを再現できた。podman は受け取った値を文字列のまま返し、docker CLI 29 以降は base64 として読む。ocicompose では直せないので、CODEBASE.md に避け方を書いた。

2 つに対応したあとに、同じ macOS の podman 6.2.0（Docker 互換 API 1.44）で `make e2e` を実行し、すべて通った（テスト本体は 261 秒）。
`detachKeys` を含まない `config.json` を `DOCKER_CONFIG` に指定した。
「複数のプラットフォームを持つイメージ」のサブテストだけを、containerd image store ではないので飛ばした。

直したあとに、クラウド環境（Ubuntu 24.04、x86_64）で、E2E テストを分けて実行し、podman 4.9.3 と Docker Engine 29.10.2 の両方ですべて通った。
podman では、「複数のプラットフォームを持つイメージ」のサブテストだけを、containerd image store ではないので飛ばした。
この環境の podman 4.9.3 は、新しい runc と組み合わせるとコンテナの中で fork できない。
podman が書く `pids.limit` の 0 を runc が上限 0 と解釈するためと推定し、この値を除くラッパーを runc に挟んで避けた。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/35
- マージコミット: `128aac1` (`0031 podman でローカルのイメージを使うビルドが失敗しないようにする (#35)`)
