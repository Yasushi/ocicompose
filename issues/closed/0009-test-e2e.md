# 公式の mysql と redis を使う E2E テストを手元で実行できるようにする

- Priority: High
- Created: 2026-11-16
- Completed: 2026-11-22
- Model: Opus 5.5
- Branch: feature/test-e2e
- Polished: 2026-11-20
- Refreshed: 2026-11-20

## 前提となる issue

- `0005`（完了 2026-11-18）: 統合イメージを作るため。
- `0007`（完了 2026-11-20）: サービスを起動するため。
- `0008`（完了 2026-11-20）: テストコマンドを、権限を落として実行するため。

## 関連 issue

- `0001`（pending）: CI を使うと判断した時点で、この E2E テストを CI に組み込む。もう一方のアーキテクチャでの確認も、そのときに行う。
- `0010`（open）、`0015`（open）、`0017`（open）: 停止処理、`docker run -e` で渡す値、`--bake-binds` の確認を、それぞれの issue でこの E2E テストに加える。
- `0014`（open）: `healthcheck.retries` の確認を、この E2E テストに加える。
- `0018`（open）: `--pull` の確認を、この E2E テストに加える。既定の `--pull missing` では、手元の Docker にイメージがあるとレジストリから取得する経路を通らなくなるので、0018 で `--pull always` でビルドする場合も加える。この issue の `docker-daemon:` の書き方は、0018 のあとも残す。

## 目的

公式の mysql と redis を使う統合イメージを手元の Docker で起動し、init（0007）と `run`（0008）の動作を確かめる E2E テストを作る。
あわせて、E2E テストの入力と利用者向けの例を兼ねる `examples/runner-debian` と `examples/mysql-redis` を用意する。

docs/design.md の「テストと CI」は、E2E テストを GitHub Actions の Ubuntu ランナーで実行すると定めている。
CI（0001）を pending にしている間は、手元の Docker で実行する。

## 優先度根拠

init と `run` の動作は、Linux のコンテナの中でしか確かめられない。
0010 以降の機能追加は、この E2E テストに確認を加えて検証する。
この E2E テストがなければ、それらの回帰を検出できない。

## 現状

- `examples/` と E2E テストは存在しない。Makefile に `e2e` ターゲットはない。
- `make check` の `go test -race ./...` は、Docker を使うテストを含まない。
- `.golangci.yml` は、ビルドタグを指定していない（`run.build-tags` がない）。
- init（`internal/supervisor`）は、ログを `[ocicompose] ` を先頭に付けて標準エラー出力に書き、サービスの出力を `<サービス名を 8 文字に左詰めしたもの>| ` を先頭に付けて標準出力に書く。テストコマンドの標準出力と標準エラー出力は、init のものをそのまま使う。
- `internal/compose` は、`healthcheck` の `retries` などの未対応のキーを、警告もエラーもなしに読み飛ばす。警告は 0011 で加える。
- docs/design.md の「サンプル」は、`examples/runner-debian/Dockerfile` の内容を定めている。Debian 13（`debian:13-slim`）に `ca-certificates`、`default-mysql-client`、`redis-tools` を入れ、uid 1000 のユーザー `runner` を作り、`USER runner` と `WORKDIR /work` を設定する。
- docs/design.md の「実装時に確かめる事項」は、Debian の `default-mysql-client`（MariaDB のクライアント）が MySQL 8.0 の既定の認証方式 `caching_sha2_password` で接続できるかを、実装時に確かめるとしている。
- docs/design.md の「テストと CI」は、権限を落とした結果として、uid、CapEff、CapBnd、NoNewPrivs、mount の可否、ほかのサービスへのシグナルの可否を確かめるとしている。

## 設計方針

### 例の構成

- `examples/runner-debian/Dockerfile` を、docs/design.md の「サンプル」のとおりに作る。
- `examples/runner-debian/README.md` に、イメージのビルドの方法と、Java や Node.js のテストに使う場合の拡張の方法（JDK を入れる、ビルドツールのキャッシュを置くなど）を書く（docs/design.md の「サンプル」）。
- `examples/mysql-redis/compose.yml` に、次のサービスを置く。
  - `db`：`mysql:8.4`。`MYSQL_ROOT_PASSWORD: root`、`MYSQL_DATABASE: app`、`MYSQL_USER: app`、`MYSQL_PASSWORD: app` を `environment` に書く。ヘルスチェックは `mysqladmin ping -h 127.0.0.1 --silent` を `CMD` の形で、`interval: 1s`、`timeout: 3s` で書く。
  - `cache`：`redis:7`。ヘルスチェックは `redis-cli ping` を `CMD` の形で、`interval: 1s` で書く。
  - `retries` は書かない。0014 まで読み飛ばされるためである。
- `examples/mysql-redis/it.sh` に、runner の rootfs から次を行う結合テストのスクリプトを置く。接続先はサービス名と既定のポートである。
  - `mysql -h db -P 3306 -u app -papp app` で表を作り、行を入れ、行の数を読む。
  - `redis-cli -h cache -p 6379` で値を書き、読み戻して一致を確かめる。
  - すべて成功したら `IT OK` を出して終了コード 0 で終わる。どれかが失敗したら、0 以外で終わる（`set -e`）。
- `examples/mysql-redis/README.md` に、ビルドと実行のコマンドを書く。必要な `docker run` のオプション（`--cap-add SYS_ADMIN --security-opt apparmor=unconfined`）を含める。
- `examples/mysql-redis/compose.yml` の `x-ocicompose.base` には、`docker-daemon:ocicompose-e2e/runner-debian:latest` を書く。0018 の前は、接頭辞なしの参照を常にレジストリから取得するので、手元で `docker build` した runner のイメージを使うには `docker-daemon:` を書く必要がある。0018 で接頭辞なしの参照がローカルの Docker を探すようになったあとも、`docker-daemon:` での取得を E2E テストで確かめるために、この書き方を残す。`examples/mysql-redis/README.md` には、利用者が自分の runner のイメージのタグに書き換える旨を書く。

### MariaDB のクライアントの確認

- `default-mysql-client` で `it.sh` が `db` に接続できるかを確かめる。
- 接続できない場合は、Oracle が配布する MySQL のクライアントを入れる手順に Dockerfile を差し替え、docs/design.md の「サンプル」の Dockerfile も同じ内容に変える（docs/design.md の「実装時に確かめる事項」）。
- 結果を `## 解決方法` と `examples/runner-debian/README.md` に書く。docs/design.md の「実装時に確かめる事項」から、この項目を消す。

### E2E テストの形

- E2E テストは、ビルドタグ `e2e` を付けた Go のテストとして `e2e/` に置く。テストは docker CLI と、`make build` で作ったホスト用 CLI（`bin/ocicompose`）を外部のコマンドとして実行し、終了コードと出力を確かめる。
  - Go のテストにするのは、確認の項目ごとに `t.Run` で分け、失敗した項目と出力を日本語のログで示せるようにするためである。シェルスクリプトでは、項目ごとの成否の集計と、出力の照合を自前で書く必要がある。
  - ビルドタグで分けるのは、`make check` の `go test ./...` に含めないためである。Docker とネットワークを必要とし、時間がかかる。
- Makefile に `e2e` ターゲットを加える。`build` に依存し、`go test -tags e2e -count=1 -timeout 30m ./e2e/...` を実行する。ホスト用 CLI のパスは、環境変数 `OCICOMPOSE_BIN` で渡す。
- `.golangci.yml` の `run.build-tags` に `e2e` を加え、`make lint` で `e2e/` のコードも解析する。
- 対象のアーキテクチャは、手元のホストのアーキテクチャ（`--platform` の既定値）だけにする。
- 手元の Docker（Docker Desktop か colima）を使う。docker CLI が見つからない場合と、`docker info` が失敗する場合は、テストを失敗にする。`make e2e` は Docker があることを前提に実行するものであり、成功として飛ばすと確かめていないことに気付けないためである。
- テストの最初に、`docker build -t ocicompose-e2e/runner-debian:latest examples/runner-debian` で runner のイメージを作る。
- 作るイメージとコンテナの名前は、`ocicompose-e2e` で始める。コンテナは `docker run --rm` で起動し、テストの終了時に `docker rm -f` で消す。統合イメージはテストの終了時に消す。runner のイメージと公式のイメージは、次の実行で再利用するために残す。
- 統合イメージは `bin/ocicompose build ... --load` で作り、`docker run --cap-add SYS_ADMIN --security-opt apparmor=unconfined` で起動する（代替モードの確認を除く）。

### 確かめる観点

| 観点 | 統合イメージ | テストコマンドと確かめる内容 |
|---|---|---|
| `docker-daemon:` での取得と `--load` | `examples/mysql-redis` | build が終了コード 0 で終わり、`docker image inspect` で統合イメージのラベル `io.ocicompose.services` が `db` と `cache` を含む |
| 起動と結合テスト | `examples/mysql-redis` | `./it.sh` で、終了コード 0 と `IT OK` の出力 |
| テストコマンドの終了コード | `examples/mysql-redis` | `sh -c 'exit 3'` で、終了コード 3 |
| 権限を落とした結果 | `examples/mysql-redis` | 次の節の項目 |
| 代替モード | `e2e/testdata` に置く busybox の compose ファイル | 次の節の項目 |

### 権限を落とした結果の確認

テストコマンドとして、`e2e/testdata/check.sh` を runner の rootfs で実行する。
`check.sh` は、`/work` に bind mount した `e2e/testdata` から読む。
各項目の結果を `<項目>: <値>` の 1 行で出し、テストの側で照合する。

| 項目 | 確かめ方 | 期待する結果 |
|---|---|---|
| uid | `id -u` | runner イメージの `USER`（`runner`）の uid 1000 |
| CapEff、CapBnd | `/proc/self/status` の `CapEff` と `CapBnd` の行 | どちらも `0000000000000000` |
| NoNewPrivs | `/proc/self/status` の `NoNewPrivs` の行 | `1` |
| mount の可否 | `mount -t tmpfs tmpfs <一時ディレクトリ>` | 失敗する |
| ほかのサービスのファイルへの書き込みの可否 | `mysqld` が所有し、その他のユーザーに書き込みの権限がないファイル（候補は `/svc/db/var/lib/mysql/auto.cnf`）に追記する | 失敗する |
| ほかのサービスへのシグナルの可否 | `/proc/*/comm` が `mysqld` のプロセスに `kill -0` | 失敗する |

- 書き込みの対象は、ディレクトリへのファイルの作成ではなく、既存のファイルへの追記にする。公式の `mysql:8.4` のイメージでは、`/var/lib/mysql` が `mysql:mysql` の所有で、パーミッションが 1777（`drwxrwxrwt`）であることを確かめた（初期化の前のイメージを `docker run --entrypoint /bin/bash` で起動し、`ls -la /var/lib/mysql` で確認）。このパーミッションでは、ディレクトリへのファイルの作成は、権限を落としても成功する。対象のファイルの所有者とパーミッションは実装時に確かめ、`## 解決方法` に書く。
- `mysqld` の pid は `/proc/*/comm` から探す。`debian:13-slim` には `pgrep`（procps）が入っていないためである。
- `x-ocicompose.user` を指定しない場合（uid 1000）と、`x-ocicompose.user: "0"` を指定した場合（uid 0）の両方で確かめる。uid 0 でも、ケーパビリティがないので mount、書き込み、シグナルが失敗することを確かめるためである。uid 0 の場合の uid の期待値は 0 である。
- `x-ocicompose.user` は compose ファイルの値なので、uid 0 の場合は `examples/mysql-redis/compose.yml` を書き換えた compose ファイルを、テストの一時ディレクトリに作って使う。

### 代替モードの確認

- `e2e/testdata/fallback/compose.yml` に、`busybox` のサービスを 1 つ置く。コマンドは `sleep 3600` で、ヘルスチェックは書かない。`x-ocicompose.base` には、`examples/mysql-redis/compose.yml` と同じく `docker-daemon:ocicompose-e2e/runner-debian:latest` を書く。
- `--cap-add SYS_ADMIN` を付けずに起動し、テストコマンド `true` で、次を確かめる。
  - 終了コード 0 で終わる。
  - init のログに、代替モードに切り替えた旨（`falling back to device nodes without /proc and /sys`）と、`--cap-add SYS_ADMIN` の案内（`add --cap-add SYS_ADMIN to docker run`）が出る。
- 別のコンテナを、同じく `--cap-add SYS_ADMIN` なしで、テストコマンドなしで起動し、`docker exec <コンテナ> /.ocicompose/ocicompose exec <サービス名> ls /dev` で `null`、`zero`、`urandom` があることを確かめる。

### 文書

- CODEBASE.md の「ビルドとテストのタスク」の表に `make e2e` を加え、前提（手元の Docker、ネットワーク、初回のイメージの取得にかかる時間）と、`make check` に含めない理由を書く。
- CODEBASE.md の「コードの配置」の表に `examples/` と `e2e/` を加える。

## テスト方針

- この issue 自体が E2E テストの追加である。手元で `make e2e` を実行して確かめる。
- E2E テストの各観点が、壊れたときに失敗することを、一度だけ手元で確かめる。`it.sh` の期待値を変える、`check.sh` の期待値を変えるなどの変更をテストの側に入れて失敗を確かめ、変更は戻す（コミットしない）。
- `make check` と `make lint` が、`e2e/` を含めて通ることを確かめる。

## 完了条件

- `examples/runner-debian` と `examples/mysql-redis` が、設計方針のとおりにある。
- MariaDB のクライアントで接続できるかの確認結果を、`## 解決方法` と `examples/runner-debian/README.md` に書いている。docs/design.md の「実装時に確かめる事項」から、この項目を消している。
- `e2e/` に、確かめる観点の表のすべての観点の E2E テストがある。
- `make e2e` が手元の Docker で通り、実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）と所要時間を `## 解決方法` に書いている。
- `make check` が通る。
- `.golangci.yml` の `run.build-tags` に `e2e` がある。
- CODEBASE.md に `make e2e` の使い方と、`examples/` と `e2e/` の配置を書いている。
- CHANGELOG.md の `## develop` の ADD に、`examples/` の例と E2E テストを追加した旨のエントリがある。

## 解決方法

### 追加したもの

- `examples/runner-debian/`：docs/design.md の「サンプル」のとおりの `Dockerfile` と、ビルドの方法と Java や Node.js のテスト向けの拡張の方法を書いた `README.md`。
- `examples/mysql-redis/`：`compose.yml`（`db` と `cache`、`x-ocicompose.base` は `docker-daemon:ocicompose-e2e/runner-debian:latest`）、`it.sh`、`README.md`。
- `e2e/e2e_test.go`（ビルドタグ `e2e`）と `e2e/doc.go`。`e2e/testdata/check.sh` と `e2e/testdata/fallback/compose.yml`。
- Makefile の `e2e` ターゲット。`.golangci.yml` の `run.build-tags` の `e2e`。
- CODEBASE.md の「E2E テストの実行（make e2e）」の節と、「コードの配置」の表の `examples/` と `e2e/`。CHANGELOG.md の ADD のエントリ。docs/design.md の「リポジトリの構成」の `e2e/`。

### MariaDB のクライアントの確認結果

Debian 13 の `default-mysql-client` は MariaDB 11.8.9 のクライアントである。
`mysql:8.4`（8.4.13）の `app` と `root` の認証方式が `caching_sha2_password` であることを `mysql.user` で確かめたうえで、次の結果を得た。
実装の途中までは `mysql:8.0`（8.0.46）を対象にしていて、そこでも同じ結果だった。

- オプションなし：`ERROR 2026 (HY000): TLS/SSL error: self-signed certificate in certificate chain` で失敗する。MariaDB 11.8 のクライアントが既定でサーバーの証明書を検証し、公式の mysql イメージが初期化のときに作る自己署名の証明書を拒否するためである。
- `--skip-ssl-verify-server-cert`：TLSv1.3 で接続できる。
- `--skip-ssl`：TLS なしで接続できる。
- `FLUSH PRIVILEGES` で認証のキャッシュを消したあとも、上の 2 つで接続できる（キャッシュを使わない完全な認証でも接続できる）。

このため、Oracle が配布する MySQL のクライアントへの差し替えは行わず、`it.sh` では `--skip-ssl-verify-server-cert` を付けて TLS のまま接続する。
結果を `examples/runner-debian/README.md` と docs/design.md の「サンプル」に書き、docs/design.md の「実装時に確かめる事項」からこの項目を消した。

### 書き込みの対象のファイル

`mysql:8.4` の統合イメージで、`/svc/db/var/lib/mysql` は所有者 999:999、パーミッション 1777（`drwxrwxrwt`）だった。
`/svc/db/var/lib/mysql/auto.cnf` は所有者 999:999（`mysql`）、パーミッション 0640 であり、その他のユーザーに書き込みの権限がない。
設計方針の候補どおり、このファイルへの追記を書き込みの確認に使った。

### 実装上の判断

- `db` のイメージは、当初の設計方針では `mysql:8.0` だった。実装の途中でユーザーから `mysql:8.4` にするよう指示があったので変え、設計方針の記述も `mysql:8.4` に合わせた。
- 代替モードの `/dev` の確認では、`docker exec <コンテナ> /.ocicompose/ocicompose wait --timeout 1m` で準備完了を待ってから、`exec box ls /dev` を実行する。
- 代替モードの確認では、`--cap-add SYS_ADMIN` と `--security-opt apparmor=unconfined` のどちらも付けない。
- 統合イメージとコンテナの名前には、プロセス ID を付ける。`make e2e` を同時に実行しても名前が衝突しないようにするためである。

### 検証

- `make e2e`：すべての項目が通った。
  - 環境：macOS 27.2.1（Apple Silicon、arm64）、Docker Desktop（Docker Engine 29.9.3、aarch64）。
  - 所要時間：`go test` が 83.0 秒、`make e2e` 全体が 84.5 秒（`mysql:8.4` で実行）。公式のイメージは取得済みの状態で実行した。初回の取得にかかる時間は計測していない。
- テストの側の期待値を壊したときの失敗：ラベルのサービス名、`IT OK`、終了コード 3、uid 1000、CapEff、CapBnd、NoNewPrivs、mount、書き込み、シグナル、代替モードのログの案内、`/dev` のデバイスの 12 箇所の期待値を変え、該当するすべての項目が失敗することを確かめた。この確認は `mysql:8.0` を対象にしていたときに行った。テストのコードは `mysql:8.4` に変えたあとも同じである。変更は戻した。`it.sh` に `--skip-ssl-verify-server-cert` を付ける前の実行では、「起動と結合テスト」が失敗した。
- `make check`：通った（`golangci-lint` は `e2e/` を含めて 0 issues）。
- E2E テストのあとに、`ocicompose-e2e` で始まる統合イメージとコンテナが残っていないことを確かめた。

### 確かめていない事項

- amd64 のホストでの実行。0001 で CI に組み込むときに確かめる。
- AppArmor が有効な Linux のホストでの実行。

### PR とマージコミット

- PR：https://github.com/Yasushi/ocicompose/pull/11
- マージコミット：未マージ。squash merge 後のコミットは `0009 公式の mysql と redis を使う E2E テストを手元で実行できるようにする (#11)` になる。
