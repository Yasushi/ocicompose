# ocicompose

ocicompose は、compose.yml に書いた複数の OCI イメージを 1 つのイメージ（統合イメージ）にまとめ、`docker run` 1 回でミドルウェア群とテストコマンドを起動するツールである。

結合テストには、DB やキャッシュなどのミドルウェアが要る。
ところが、テストの実行環境が起動できるコンテナは 1 つだけのことがある（IntelliJ の Docker Run Target や、GitHub Actions のジョブコンテナなど）。
起動オプションを指定できる環境なら、統合イメージを 1 つ起動するだけで、ミドルウェアの準備完了を待ってからテストを実行できる。

用途は、ローカル環境と CI での結合テストに限る。
本番環境でサービスを動かす用途は想定しない。

## 現状

最初のリリース前であり、配布物はまだない。
CLI のオプションと統合イメージの構造は、リリースまでに変わりうる。
実装済みの変更は、[CHANGELOG.md](CHANGELOG.md) の `## develop` にある。

## 動作環境

| 区分 | 対象 | 扱い |
|---|---|---|
| ホスト OS | macOS（arm64、amd64）、Linux（amd64、arm64） | 正式対応 |
| コンテナランタイム | Docker Engine、Docker Desktop、colima | 正式対応 |
| コンテナランタイム | Podman、rootless Docker、OrbStack など | 非保証。`-o` で書き出した tar を読み込めば動く可能性がある |
| セキュリティモジュール | AppArmor | `--security-opt apparmor=unconfined` で動作することを確かめている |
| セキュリティモジュール | SELinux | 非保証。mount が拒否される。macOS の podman machine では、`--security-opt label=disable` を付けると拒否されないことを確かめた |

統合イメージは Linux コンテナとして動く。
macOS では、Linux コンテナを動かす環境（Docker Desktop か colima）が別に要る。

`ocicompose build` は、手元の Docker にあるイメージを先に探し、なければレジストリから取得する。
手元の Docker を調べるときと、`--load` で統合イメージを読み込むときに docker CLI を使う。
docker CLI がない環境でも、イメージをすべてレジストリから取得し、`-o` で tar に書き出すビルドはできる。

正式対応する Docker の版は、リリースのときに記載する。

## インストール

ソースからビルドする。
開発ツールの導入に [mise](https://mise.jdx.dev/) を使う。

```sh
git clone https://github.com/Yasushi/ocicompose.git
cd ocicompose
mise trust
mise install
mise exec -- make build
```

`bin/ocicompose` ができるので、PATH の通ったディレクトリに置く。

`go install` ではビルドできない。
ホスト用の CLI は、統合イメージに入れるバイナリを先にビルドして埋め込むためである。

開発ツールの版と `make` のターゲットは、[CODEBASE.md](CODEBASE.md) にある。

## 使い方

公式の `mysql:8.4` と `redis:7` を使う例 [examples/mysql-redis](examples/mysql-redis/README.md) を、リポジトリのルートで次の順に実行する。

1. runner イメージ（テストコマンドを実行する環境になるイメージ）を作る。

   ```sh
   docker build --load -t ocicompose-e2e/runner-debian:latest examples/runner-debian
   ```

2. 統合イメージを作り、手元の Docker に読み込む。

   ```sh
   ocicompose build -f examples/mysql-redis/compose.yml -t mysql-redis-it --load
   ```

3. 統合イメージを起動し、`it.sh` をテストコマンドとして実行する。

   ```sh
   docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
     -v "$PWD/examples/mysql-redis:/work" mysql-redis-it ./it.sh
   ```

mysql と redis の準備が完了すると `it.sh` が動き、`IT OK` を出して終了コード 0 で終わる。
`docker run` の終了コードは、テストコマンドの終了コードになる。

例の詳しい説明は [examples/mysql-redis/README.md](examples/mysql-redis/README.md) に、自分の runner イメージの作り方は [examples/runner-debian/README.md](examples/runner-debian/README.md) にある。
`build` のオプションは `ocicompose build -h` で表示する。

## 必要な起動オプション

| オプション | 必要な場合 | 理由 |
|---|---|---|
| `--cap-add SYS_ADMIN` | mysql や redis などの公式イメージを動かす | 各サービスの rootfs に `/proc` を mount する |
| `--security-opt apparmor=unconfined` | 上に加えて、ホストで AppArmor が有効である（Ubuntu など） | AppArmor が mount を拒否する |
| `--security-opt label=disable` | 上に加えて、ホストで SELinux が有効である（macOS の podman machine など） | SELinux が mount を拒否する |

付け忘れて mount に失敗すると、統合イメージの PID 1 として動く init が、付けるべきオプションをログで案内する。
`/proc` を使わないイメージだけで構成する場合は、どれも付けなくてよい。
この場合、init は `/proc` を mount しない代替モードで動く。

## 制約と注意

- 全サービスがコンテナのネットワーク名前空間を共有する。同じポートで待ち受けるサービスを 2 つ置くことはできない。サービス名は `127.0.0.1` に解決される。
- compose の項目のうち、対応するのは一部である。対応しない項目は警告して無視し、`--strict` を付けるとエラーにする。`volumes` は、`--bake-binds` を付けたときに、ホストのファイルやディレクトリの bind だけを扱う。このとき、中身はビルド時に統合イメージへ複製するので、起動後の変更はホストに反映されない。対応範囲は、[docs/design.md](docs/design.md) の「compose の対応範囲」にある。
- compose の変数展開（`${VAR}` など）は、`build` に `--interpolate` を付けたときだけ行う。付けなければ、書いたとおりの文字列を統合イメージに焼き込み、変数の記法を書いた箇所を警告する。既定で展開しないのは、ビルドしたシェルの環境変数が意図せず統合イメージに残るのを防ぐためである。書き方と変数を探す順序は、[docs/design.md](docs/design.md) の「変数展開」にある。
- `environment` と `env_file` の値は、`--interpolate` で展開した値を含めて、統合イメージの中に平文で残る。統合イメージをレジストリに push する場合は、パスワードなどが含まれていないか確かめる。焼き込みたくない値は、`environment` に変数名だけを書き（例：`- MYSQL_ROOT_PASSWORD`）、起動時に `docker run -e` で渡す。`build` に `--no-bake-env` を付けると、compose.yml を変えずに、すべての変数をこの扱いにできる。
- `--bake-binds` で複製したファイルも、統合イメージの中に残る。`~/.aws` や `~/.ssh` などの認証情報を bind している compose.yml には付けない。複製したファイルとディレクトリは、ビルドのログで確かめられる。
- Linux のホストで作業ディレクトリを bind mount すると、テストコマンドが作るファイルの所有者が、ホストのユーザーと一致しないことがある。`docker run` に `-e OCICOMPOSE_USER="$(id -u):$(id -g)"` を付けると揃う。詳しくは [examples/runner-debian/README.md](examples/runner-debian/README.md) にある。
- テストコマンドの権限を落とす機能は、安全性を保証しない。保証しない範囲は [SECURITY.md](SECURITY.md) にある。

## コンテナの停止

`docker stop` でコンテナを止めるときは、`docker stop -t 10` のように猶予を明示する。

init は、停止の処理に入ると、先にテストコマンド、次にサービスへ SIGTERM を送り、既定で 8 秒を過ぎても残っているものを SIGKILL で止める。
Docker Engine の `docker stop` の既定の猶予は 10 秒なので、SIGKILL までの処理が間に合う。
ところが、Docker Desktop はデーモンの `default-stop-timeout` を 3 秒に設定することがある。
この場合、`-t` を付けない `docker stop` は、init の処理の途中でコンテナを強制終了することがあり、そのときの終了コードは 137 になる。

init の待ち時間は、環境変数 `OCICOMPOSE_STOP_TIMEOUT`（例：`20s`）で変えられる。
`-t` で猶予を延ばすときは、`OCICOMPOSE_STOP_TIMEOUT` も `-t` の値より短い範囲で延ばす。

## 文書

- [docs/design.md](docs/design.md)：設計書。未実装のもの（GitHub Releases での配布など）を含むので、実装済みかどうかは CHANGELOG.md で確かめる。
- [examples/mysql-redis/README.md](examples/mysql-redis/README.md)：公式の mysql と redis を使う結合テストの例
- [examples/runner-debian/README.md](examples/runner-debian/README.md)：runner イメージのサンプルと、Java や Node.js に使う場合の拡張方法
- [CONTRIBUTING.md](CONTRIBUTING.md)：不具合の報告と機能の要望の出し方
- [SECURITY.md](SECURITY.md)：安全性を保証しない範囲と、脆弱性の報告方法
- [CHANGELOG.md](CHANGELOG.md)：変更履歴

## ライセンス

[Apache License 2.0](LICENSE) で提供する。
