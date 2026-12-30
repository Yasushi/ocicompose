# mysql-redis

公式の `mysql:8.4` と `redis:7` を 1 つの統合イメージにまとめ、runner の rootfs から接続する結合テストの例である。

| ファイル | 内容 |
|---|---|
| `compose.yml` | サービス `db`（mysql）と `cache`（redis）、runner イメージの指定 |
| `it.sh` | テストコマンド。mysql で表を作って行を数え、redis に書いた値を読み戻す。すべて成功したら `IT OK` を出して終了コード 0 で終わる |

## ビルドと実行のコマンド

リポジトリのルートで、次の順に実行する。

1. runner イメージを作る。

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

`docker run` の終了コードは、`it.sh` の終了コードである。

`--cap-add SYS_ADMIN` は、各サービスの rootfs に `/proc` を mount するために必要である。
`--security-opt apparmor=unconfined` は、AppArmor が有効なホスト（Ubuntu など）で必要である。
SELinux が有効なホスト（macOS の podman machine など）では、`--security-opt label=disable` も付ける。
テストコマンドは、init が `CAP_SYS_ADMIN` を含むケーパビリティをすべて落としてから実行する。

## 自分の runner イメージへの差し替え

`compose.yml` の `x-ocicompose.base` は、手順 1 で作った runner イメージを指している。
自分の runner イメージを使う場合は、そのタグに書き換える。

```yaml
x-ocicompose:
  base: <自分の runner イメージのタグ>
```

`build` の既定の `--pull missing` は、手元の Docker にあるイメージを先に探し、なければレジストリから取得する。
レジストリを探さずに手元の Docker だけから読ませたい場合は、`compose.yml` と同じように、タグの前に `docker-daemon:` を付ける。
