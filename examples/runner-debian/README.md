# runner-debian

ocicompose の統合イメージでテストコマンドを動かす runner イメージのサンプルである。
Debian 13（`debian:13-slim`）に、`examples/mysql-redis` の結合テストに必要な mysql と redis のクライアントを入れている。

## イメージのビルドと compose ファイルでの指定

```sh
docker build --load -t ocicompose-e2e/runner-debian:latest examples/runner-debian
```

compose ファイルの `x-ocicompose.base` には、このタグを書く。

```yaml
x-ocicompose:
  base: ocicompose-e2e/runner-debian:latest
```

`build` の既定の `--pull missing` は、手元の Docker にあるイメージを先に探すので、接頭辞は要らない。
レジストリを探さずに手元の Docker だけから読ませたい場合は、`docker-daemon:ocicompose-e2e/runner-debian:latest` のように `docker-daemon:` を付ける。

## Dockerfile の構成

| 項目 | 値 | 理由 |
|---|---|---|
| ベース | `debian:13-slim` | 小さく、パッケージを apt で足せる |
| パッケージ | `ca-certificates`、`default-mysql-client`、`redis-tools` | `examples/mysql-redis/it.sh` が使う |
| ユーザー | `runner`（uid 1000、gid 1000） | テストコマンドを一般ユーザーで実行する |
| 作業ディレクトリ | `/work` | `docker run -v` でテストのファイルを bind mount する先である |

## MariaDB のクライアントで MySQL 8.4 に接続する方法

`default-mysql-client` は MariaDB のクライアント（Debian 13 では 11.8）である。
MySQL 8.4 の既定の認証方式 `caching_sha2_password` で、TLS を使う場合も使わない場合も接続できることを確かめた。

MariaDB 11.8 のクライアントは、既定でサーバーの証明書を検証する。
公式の mysql イメージは初期化のときに自己署名の証明書を作るので、そのままでは次のエラーで接続できない。

```text
ERROR 2026 (HY000): TLS/SSL error: self-signed certificate in certificate chain
```

テストの中で接続するときは、`--skip-ssl-verify-server-cert` を付ける。
通信は TLS で暗号化したまま、証明書の検証だけを外す。

```sh
mysql --skip-ssl-verify-server-cert -h db -u app -papp app
```

## 自分のテスト向けの runner イメージの作り方

このイメージは、`examples/mysql-redis` を動かすための最小の構成である。
自分のテストに使う場合は、これをもとに Dockerfile を書く。
runner イメージに求める要件は、docs/design.md の「runner イメージ」の節にある。

### Java のテストに使う場合

JDK を入れる。
Gradle と Maven のキャッシュは、`runner` のホームディレクトリ（`useradd --create-home` で作る `/home/runner`）の下にできる。

```dockerfile
FROM debian:13-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates openjdk-21-jdk-headless \
 && rm -rf /var/lib/apt/lists/*
RUN useradd --create-home --uid 1000 --user-group runner
USER runner
WORKDIR /work
```

コンテナを起動するたびに `./gradlew` が依存をネットワークから取得し直すのを避けるには、`docker run -v` でホストのキャッシュを `/home/runner/.gradle` に bind mount する。

### Node.js のテストに使う場合

Node.js と npm を入れる。

```dockerfile
FROM debian:13-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates nodejs npm \
 && rm -rf /var/lib/apt/lists/*
RUN useradd --create-home --uid 1000 --user-group runner
USER runner
WORKDIR /work
```

npm のキャッシュは `/home/runner/.npm` にできる。
ホストのキャッシュを使う場合は、`docker run -v` でそこに bind mount する。

### bind mount したファイルの所有者と uid

Linux のホストで作業ディレクトリを bind mount すると、テストコマンドが作るファイルの所有者は、テストコマンドの uid になる。
この uid がホストのユーザーの uid と一致しないと、生成物の所有者がホストのユーザーにならない。
macOS の Docker Desktop と colima では、ファイル共有の仕組みが所有者を変換するので、この問題は起きにくい。

uid を揃える方法は 2 つある。

- 起動時に揃える：`docker run` に `-e OCICOMPOSE_USER="$(id -u):$(id -g)"` を付ける。イメージを作り直さずに済む。uid が runner イメージの `/etc/passwd` になければ、`ocicompose` という名前のユーザーになり、`HOME` は `/run/ocicompose/home` になる。この場合、ホストのキャッシュは `/home/runner` ではなく `/run/ocicompose/home` の下に bind mount する。init は mount したディレクトリの所有者を変えないので、`OCICOMPOSE_USER` のユーザーが書き込めるものを使う。空の名前付きボリュームは root の所有で作られるので、書き込めない。
- ビルド時に揃える：`useradd` の `--uid` をホストのユーザーの uid にして runner イメージを作る。
