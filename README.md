# ocicompose

ocicompose は compose.yml に書いた複数の OCI イメージを 1 つのイメージ（統合イメージ）にまとめ、`docker run` 1 回でミドルウェア群とテストコマンドを起動するツールである。

結合テストには DB やキャッシュなどのミドルウェアが要る。
ところが、テストの実行環境が起動できるコンテナは 1 つだけのことがある（IntelliJ の Docker Run Target や GitHub Actions のジョブコンテナなど）。
起動オプションを指定できる環境なら、統合イメージを 1 つ起動するだけでミドルウェアの準備完了を待ってからテストを実行できる。

用途はローカル環境と CI での結合テストに限る。
本番環境でサービスを動かす用途は想定しない。

## 現状

2027.01.1 から GitHub Releases で配布している。
各リリースの変更点は [CHANGELOG.md](CHANGELOG.md) にあり、後方互換のない変更は CHANGE に分類する。
バージョン番号は `yyyy.mm.patch`（リリースした日本時間の年月と、その月の連番）であり、semver ではない。
番号からは後方互換の有無を読めないので、CHANGELOG.md で確かめる。

## 動作環境

| 区分 | 対象 | 扱い |
|---|---|---|
| ホスト OS | macOS（arm64、amd64）、Linux（amd64、arm64） | 正式対応 |
| コンテナランタイム | Docker Engine、Docker Desktop、colima | 正式対応 |
| コンテナランタイム | Podman、rootless Docker、OrbStack など | 非保証。`-o` で書き出した tar を読み込めば動く可能性がある |
| セキュリティモジュール | AppArmor | `--security-opt apparmor=unconfined` で動作することを確かめている |
| セキュリティモジュール | SELinux | 非保証。mount が拒否される。macOS の podman machine では `--security-opt label=disable` を付けると拒否されないことを確かめた |

統合イメージは Linux コンテナとして動く。
macOS では Linux コンテナを動かす環境（Docker Desktop か colima）が別に要る。

`ocicompose build` は手元の Docker にあるイメージを先に探し、なければレジストリから取得する。
手元の Docker を調べるときと `--load` で統合イメージを読み込むときに docker CLI を使う。
docker CLI がない環境でも、イメージをすべてレジストリから取得して `-o` で tar に書き出すビルドはできる。

正式対応する Docker Engine の版は 29.4.2 である。
2027.01.1 の CI で E2E テストを実行した GitHub Actions の Ubuntu のランナー（amd64 と arm64）の版であり、それより古い版と新しい版は非保証とする。

## インストール

[mise](https://mise.jdx.dev/) の github バックエンドで GitHub Releases の成果物をインストールする。

```sh
mise use github:Yasushi/ocicompose
```

`mise use` はカレントディレクトリの mise.toml に追記する。
どのディレクトリでも使うときは `mise use -g` にする。
版を固定するときは `github:Yasushi/ocicompose@2027.01.1` のように指定する。
成果物は macOS と Linux の amd64 と arm64 向けである。

リリースは immutable releases で公開しており、`gh release verify <バージョン> -R Yasushi/ocicompose` でリリースを確かめられる。

### ソースからのビルド

開発ツールの導入に mise を使う。

```sh
git clone https://github.com/Yasushi/ocicompose.git
cd ocicompose
mise trust
mise install
mise exec -- make build
```

できあがった `bin/ocicompose` を PATH の通ったディレクトリに置く。

`go install` ではビルドできない。
ホスト用の CLI は統合イメージに入れるバイナリを先にビルドして埋め込むためである。

開発ツールの版と `make` のターゲットは [CODEBASE.md](CODEBASE.md) にある。

## 使い方

公式の `mysql:8.4` と `redis:7` を使う例 [examples/mysql-redis](examples/mysql-redis/README.md) をリポジトリのルートで次の順に実行する。

1. runner イメージ（テストコマンドを実行する環境になるイメージ）を作る。

   ```sh
   docker build --load -t ocicompose-e2e/runner-debian:latest examples/runner-debian
   ```

   タグは E2E テストと共有している `examples/mysql-redis/compose.yml` の指定に合わせている。

2. 統合イメージを作って手元の Docker に読み込む。

   ```sh
   ocicompose build -f examples/mysql-redis/compose.yml -t mysql-redis-it --load
   ```

3. 統合イメージを起動して `it.sh` をテストコマンドとして実行する。

   ```sh
   docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
     -v "$PWD/examples/mysql-redis:/work" mysql-redis-it ./it.sh
   ```

mysql と redis の準備が完了すると `it.sh` が動き、`IT OK` を出して終了コード 0 で終わる。
`docker run` の終了コードはテストコマンドの終了コードになる。

例の詳しい説明は [examples/mysql-redis/README.md](examples/mysql-redis/README.md) に、自分の runner イメージの作り方は [docs/runner.md](docs/runner.md) にある。
`build` のオプションは [docs/compose.md](docs/compose.md) にある。

## 必要な起動オプション

| オプション | 必要な場合 | 理由 |
|---|---|---|
| `--cap-add SYS_ADMIN` | mysql や redis などの公式イメージを動かす | 各サービスの rootfs に `/proc` を mount する |
| `--security-opt apparmor=unconfined` | 上に加えて、ホストで AppArmor が有効である（Ubuntu など） | AppArmor が mount を拒否する |
| `--security-opt label=disable` | 上に加えて、ホストで SELinux が有効である（macOS の podman machine など） | SELinux が mount を拒否する |

付け忘れて mount に失敗すると、統合イメージの PID 1 として動く init が必要なオプションをログで案内する。
`/proc` を使わないイメージだけで構成する場合はどれも付けなくてよい。
付けなかった場合の動作と、終了コードや環境変数の一覧は [docs/run.md](docs/run.md) にある。

## 制約と注意

- 全サービスがコンテナのネットワーク名前空間を共有する。同じポートで待ち受けるサービスを 2 つ置くことはできない（[docs/run.md](docs/run.md#サービスへの接続とポート)）。
- 対応する compose の項目は一部である。対応しない項目は警告して無視し、`--strict` を付けるとエラーにする（[docs/compose.md](docs/compose.md#対応する項目)）。
- ホストのファイルを bind する `volumes` は、`build` に `--bake-binds` を付けたときだけ統合イメージに複製する。起動後の変更はホストに反映されない（[docs/compose.md](docs/compose.md#bind-の焼き込み)）。
- compose の変数展開（`${VAR}` など）は `build` に `--interpolate` を付けたときだけ行う（[docs/compose.md](docs/compose.md#変数展開)）。
- `environment` と `env_file` の値や `--bake-binds` で複製したファイルは、統合イメージの中に平文で残る。統合イメージをレジストリに push する前に、パスワードや認証情報が含まれていないか確かめる。確かめ方と残さない方法は [docs/compose.md](docs/compose.md#統合イメージに残る値) にある。
- Linux のホストで作業ディレクトリを bind mount すると、テストコマンドが作るファイルの所有者がホストのユーザーと一致しないことがある。`docker run` に `-e OCICOMPOSE_USER="$(id -u):$(id -g)"` を付けると揃う（[docs/runner.md](docs/runner.md#bind-mount-したファイルの所有者と-uid)）。
- テストコマンドの権限を落とす機能は安全性を保証しない。保証しない範囲は [SECURITY.md](SECURITY.md) にある。

## コンテナの停止

コンテナを止めるときは `docker stop -t 10` のように猶予を明示する。
その理由、停止の順序、待ち時間の変え方は [docs/run.md](docs/run.md#停止) にある。

## 文書

使い方の文書は次の 4 つである。

- [docs/background.md](docs/background.md)：ocicompose を使うかを決める。解く問題とほかの方式との比較、制約
- [docs/compose.md](docs/compose.md)：統合イメージを作る。`build` のオプションと compose の対応範囲
- [docs/runner.md](docs/runner.md)：runner イメージを作る。要件とテストコマンドのユーザー
- [docs/run.md](docs/run.md)：統合イメージを起動する。起動のオプション、終了コード、停止、初期状態の焼き込み

そのほかの文書は次のとおりである。

- [examples/mysql-redis/README.md](examples/mysql-redis/README.md)：公式の mysql と redis を使う結合テストの例
- [examples/runner-debian/README.md](examples/runner-debian/README.md)：runner イメージのサンプル。Java や Node.js に使う場合の拡張方法も書いている
- [CONTRIBUTING.md](CONTRIBUTING.md)：不具合の報告と機能の要望の出し方
- [SECURITY.md](SECURITY.md)：安全性を保証しない範囲と脆弱性の報告方法
- [CHANGELOG.md](CHANGELOG.md)：変更履歴
- [docs/design.md](docs/design.md)：設計書。未実装のもの（packslip での配布など）を含むので、実装済みかどうかは CHANGELOG.md で確かめる

## ライセンス

[Apache License 2.0](LICENSE) で提供する。
