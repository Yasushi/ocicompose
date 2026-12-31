# 統合イメージの起動

この文書は、`ocicompose build` で作った統合イメージを `docker run` で起動するときのオプション、終了コード、環境変数、停止の扱いと、初期化済みの状態を焼き込む手順を記す。
統合イメージの作り方は [compose.md](compose.md) に、テストコマンドを動かす環境の作り方は [runner.md](runner.md) にある。

基本の形は次のとおりである。

```sh
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -v "$PWD":/work <統合イメージ> ./it.sh
```

`<統合イメージ>` の後ろがテストコマンドである。
`-v` で渡すディレクトリは runner イメージの作業ディレクトリ（サンプルでは `/work`）に合わせる。

## 起動のオプション

| オプション | 必要な場合 | 理由 |
|---|---|---|
| `--cap-add SYS_ADMIN` | mysql や redis などの公式イメージを動かす | init が、各サービスの rootfs に `/proc` を mount する |
| `--security-opt apparmor=unconfined` | 上に加えて、ホストで AppArmor が有効である（Ubuntu など） | AppArmor が mount を拒否する |
| `--security-opt label=disable` | 上に加えて、ホストで SELinux が有効である（macOS の podman machine など） | SELinux が mount を拒否する |

AppArmor のないホストで `--security-opt apparmor=unconfined` を付けても害はない。
SELinux が有効なホストと Podman は、正式な対応の対象ではない。

### mount できない場合の代替モード

mount できないと、init は `/proc` と `/sys` を用意せずに、`/dev` の基本的なデバイスだけを作って起動を続ける。
付けるべきオプションは init のログに出る。

```text
[ocicompose] db: mount proc on /svc/db/proc: operation not permitted; falling back to device nodes without /proc and /sys (add --cap-add SYS_ADMIN to docker run)
[ocicompose] db: rootfs prepared in fallback mode
```

代替モードで動くのは `/proc` を使わないイメージだけである。
公式の mysql は次のように起動の途中で終わる。

```text
db      | error: stat /proc/self/exe: no such file or directory
[ocicompose] db: exited unexpectedly (1)
```

`/proc` を使わないイメージだけで構成するなら、上の表のオプションはどれも付けなくてよい。

## サービスへの接続とポート

全サービスとテストコマンドはコンテナのネットワーク名前空間を共有する。
サービス名は `127.0.0.1` に解決されるので、テストコマンドからもサービスどうしでも、`db:3306` のようにサービス名とコンテナ側のポートで接続する。

共有しているので、同じポートで待ち受けるサービスを 2 つ置くことはできない。
たとえば `redis:7` のサービスを 2 つ書くと、片方が待ち受けに失敗し、`docker run` は終了コード 1 で終わる。
片方の `command` を `redis-server --port 6380` にするなどして、待ち受けるポートを分ける。

ホストから接続する場合は `docker run` でポートを公開する。

- `-p 13306:3306`：ホストのポートを決めて公開する。
- `-P`：各イメージの `EXPOSE` にあるポートをすべてホストの空きポートに割り当てる。割り当ては `docker port <コンテナ>` で確かめる。

compose ファイルの `ports` は使わない。

## テストコマンドの実行と終了コード

init はすべてのサービスを起動し、ヘルスチェックを持つサービスがすべて healthy になった時点を**準備完了**とする。
テストコマンドは準備完了のあとに実行される。
ヘルスチェックのないサービスは起動しただけで準備ができたとみなされる。
接続を受け付けるまでに時間のかかるサービスには compose ファイルで `healthcheck` を書く。

テストコマンドが終わると、init はサービスを止め、テストコマンドの終了コードで終わる。

| 状況 | `docker run` の終了コード |
|---|---|
| テストコマンドが終了した | テストコマンドの終了コード。シグナルで終了した場合は 128 + シグナル番号 |
| サービスが起動に失敗した、異常終了した、準備完了を待つ時間を超えた | 1 |
| `OCICOMPOSE_READY_TIMEOUT`、`OCICOMPOSE_STOP_TIMEOUT`、`OCICOMPOSE_USER` の値が誤っている | 2 |
| テストコマンドの権限を落とせなかった、コマンドを実行できなかった | 126 |
| テストコマンドが見つからない | 127 |
| テストコマンドが終わる前に、SIGTERM か SIGINT で停止した | 128 + 受け取ったシグナルの番号（SIGTERM なら 143） |
| テストコマンドを指定せずに起動し、SIGTERM か SIGINT で停止した | 0 |

init のログは `[ocicompose]` で、サービスの出力は `db      |` のようなサービス名で始まる。
テストコマンドの出力には何も付かない。

## 起動時の環境変数

init の動作は `docker run -e` で渡す次の環境変数で変えられる。

| 環境変数 | 書式 | 既定値 | 意味 |
|---|---|---|---|
| `OCICOMPOSE_READY_TIMEOUT` | `90s`、`5m` のような、単位を付けた正の時間 | `180s` | 準備完了を待つ時間 |
| `OCICOMPOSE_STOP_TIMEOUT` | 同上 | `8s` | 停止の処理で SIGKILL に切り替えるまでの時間。「[停止](#停止)」を参照 |
| `OCICOMPOSE_USER` | 名前、uid、`uid:gid` のどれか | なし | テストコマンドのユーザー。[runner.md の「テストコマンドのユーザー」](runner.md#テストコマンドのユーザー)を参照 |

値が誤っていれば、サービスを起動せずに終了コード 2 で終わる。
`180` のように単位を省いた場合も誤りである。

```text
[ocicompose] invalid arguments: OCICOMPOSE_READY_TIMEOUT: time: missing unit in duration "180"
```

### サービスに渡す値

compose ファイルに値なしで書いた変数（[compose.md の「値を起動時に渡す変数」](compose.md#値を起動時に渡す変数)）には、`docker run -e` で値を渡す。

```sh
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -e MYSQL_ROOT_PASSWORD=secret -v "$PWD":/work <統合イメージ> ./it.sh
```

どの変数を渡せばよいかは起動しなくてもラベルから分かる。
ラベルの名前は `io.ocicompose.runtime-env.<サービス名>` である。

```console
$ docker image inspect -f '{{index .Config.Labels "io.ocicompose.runtime-env.db"}}' <統合イメージ>
MYSQL_ROOT_PASSWORD
```

起動時には、値を受け取った変数と渡されなかった変数の名前がログに出る。
値は出ない。

```text
[ocicompose] db: environment variables from the container: MYSQL_ROOT_PASSWORD
[ocicompose] db: MYSQL_PASSWORD is not set in the container environment
```

サービスに渡るのは compose ファイルに値なしで書いた変数だけである。
それ以外の変数を `-e` で渡してもサービスには届かない。

## 常駐させて使う方法

テストコマンドを指定せずに起動すると、サービスだけが動き続ける。
ホストで動かすテストから、公開したポートを通じて接続する場合に使う。

```sh
docker run -d --name it --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -p 13306:3306 <統合イメージ>
docker exec it /oc wait
```

`/oc wait` は準備完了まで待ち、終了コード 0 で終わる。
既定では 3 分待っても準備が完了しなければ、終了コード 1 で終わる。
待つ時間は `/oc wait --timeout 5m` のように変えられる。
`/oc` は統合イメージに入っているイメージ内用バイナリ `/.ocicompose/ocicompose` へのシンボリックリンクである。

動いているコンテナの中でコマンドを実行する方法は 2 つある。

| コマンド | 実行する場所 | 権限 | 用途 |
|---|---|---|---|
| `docker exec it /oc run -- <コマンド>` | runner イメージの rootfs | `docker run` で渡すテストコマンドと同じく、権限を落とす | テストの実行 |
| `docker exec it /oc exec <サービス名> <コマンド>` | サービスの rootfs | root のまま、コンテナのケーパビリティを保つ | デバッグ |

`run` は準備完了を待ってからコマンドを実行する。
`exec` では `docker exec it /oc exec cache redis-cli ping` のように、サービスのイメージに入っているコマンドを使える。
`exec` は権限を落とさないので、テストコマンドの実行には使わない。

## 停止

コンテナを止めるときは `docker stop -t 10` のように猶予を明示する。
理由は「[`docker stop` の猶予との関係](#docker-stop-の猶予との関係)」にある。

init は、SIGTERM か SIGINT を受け取ったとき、テストコマンドが終わったとき、サービスが異常終了したときに、次の順で停止の処理を行う。

1. テストコマンドが動いていれば、SIGTERM を送って終わるのを待つ。
2. サービスに SIGTERM を送る。`depends_on` で依存する側から順に止める。
3. 停止の処理に入ってから `OCICOMPOSE_STOP_TIMEOUT`（既定 8 秒）を過ぎても残っているものに、SIGKILL を送る。

待ち時間は手順全体で 1 つである。
テストコマンドが SIGTERM を無視すると、1 で待ち時間を使い切り、サービスは SIGTERM を受け取らずに SIGKILL で止まる。
待ち時間を過ぎたことはログに出る。

```text
[ocicompose] stop timeout 8s exceeded
[ocicompose] db: SIGKILL
```

### `docker stop` の猶予との関係

`docker stop` は猶予を過ぎるとコンテナごと強制終了する。
init の待ち時間がこの猶予より長いと、init が処理を終える前にコンテナが消え、終了コードは 137 になる。
したがって、`OCICOMPOSE_STOP_TIMEOUT` は `docker stop` の猶予より短くする。

Docker Engine の既定の猶予は 10 秒なので、init の既定の 8 秒は収まる。
Docker Desktop では収まらないことがある。
デーモンの `default-stop-timeout` を 3 秒に設定することがあり、`-t` を付けない `docker stop` は 3 秒で打ち切られるためである。
`-t` で猶予を明示すればこの設定に左右されない。

停止に時間のかかるサービスがあれば両方を延ばす。

```sh
docker run -d --name it -e OCICOMPOSE_STOP_TIMEOUT=25s --cap-add SYS_ADMIN --security-opt apparmor=unconfined <統合イメージ>
docker stop -t 30 it
```

## テストコマンドの権限

コンテナには `CAP_SYS_ADMIN` を付けるが、テストコマンドはこの権限を持たない。
init は、テストコマンドを実行する前にケーパビリティをすべて落とし、`no_new_privs` を立て、指定のユーザーに切り替える。
`docker exec` で `/oc run` を使った場合も同じである。
ユーザーの決まり方は [runner.md の「テストコマンドのユーザー」](runner.md#テストコマンドのユーザー)にある。

テストコマンドにケーパビリティが要る場合は compose ファイルに `x-ocicompose.privileged: true` を書く。
この設定はビルド時に決まり、起動時には変えられない。

| `x-ocicompose.privileged` | テストコマンドの uid | テストコマンドの状態 |
|---|---|---|
| `false`（既定） | すべて | ケーパビリティを持たず、`no_new_privs` が立つ |
| `true` | 0 以外 | ケーパビリティを持たない。`no_new_privs` は立たない |
| `true` | 0 | ケーパビリティを持ち、`no_new_privs` は立たない |

権限を落とす機能は、テストコマンドがサービスに意図せず干渉するのを防ぐための補助機能である。
悪意のあるコードを閉じ込める用途には使えない。
`docker exec` を使える人は、`/oc run` を通さずにコンテナの特権のままコマンドを実行できるためである。

## 初期状態の焼き込み

DB の初期化、マイグレーション、seed の投入は起動のたびに繰り返される。
これらを済ませたコンテナを `docker commit` でイメージにすると、次からは初期化済みの状態で起動できる。

[examples/mysql-redis](../examples/mysql-redis/README.md) の統合イメージで起動から準備完了までの時間を 5 回ずつ測った結果は次のとおりである。
環境は、Ubuntu 24.04（x86_64、4 コア）のクラウドのコンテナと Docker Engine 29.10.2 である。

| イメージ | 準備完了までの時間 |
|---|---|
| 焼き込む前 | 8.3〜10.4 秒 |
| 焼き込んだあと | 2.3 秒 |

### 焼き込みの手順

```sh
# 1. マイグレーションと seed を流すコマンドをテストコマンドにして起動する。--rm は付けない
docker run --name seed --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -v "$PWD":/work <統合イメージ> ./seed.sh
echo $?                                # 0 であることを確かめる
docker logs seed 2>&1 | grep SIGKILL   # 何も出ないことを確かめる

# 2. 止まったコンテナを焼き込む
docker commit --change 'CMD []' seed <焼き込んだイメージ>
docker rm seed

# 3. 焼き込んだイメージでテストを実行する
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -v "$PWD":/work <焼き込んだイメージ> ./it.sh
```

- **止まったコンテナを焼き込む**：init はテストコマンドが終わるとサービスを順に止めるので、DB がデータを書き終えた状態になる。動いているコンテナを焼き込むと、DB のファイルが書きかけのまま入りうる。
- **終了コードと SIGKILL を確かめる**：`SIGKILL` の行があれば、DB は正しく終了していない。`OCICOMPOSE_STOP_TIMEOUT` を延ばして、1 からやり直す。
- **`--change 'CMD []'` を付ける**：付けないと、`./seed.sh` が焼き込んだイメージの既定のコマンドになり、テストコマンドを指定せずに起動したときに seed を流し直す。
- **`OCICOMPOSE_USER` を付けて起動した場合は、値を空にする**：`docker commit` に `--change 'ENV OCICOMPOSE_USER='` も付ける。付けないと、焼き込んだイメージを使う全員のテストコマンドが、焼き込んだ人の uid で動く。

### 焼き込まれるものと、焼き込まれないもの

サービスのデータ（統合イメージの `/svc/<サービス名>/` の下）は焼き込まれる。
`-v` で bind mount したディレクトリと、runner イメージの `VOLUME` のパスは焼き込まれない。

`docker run -e` で渡した値も焼き込まれる。
値なしの変数の値と `OCICOMPOSE_*` は、イメージの環境変数と、`/run/ocicompose/env/` のファイルに平文で残る。
焼き込んだイメージを起動すると、`-e` を付けなくてもこれらの変数は焼き込んだときの値になる。
レジストリに push する前に、`docker image inspect -f '{{json .Config.Env}}' <焼き込んだイメージ>` で確かめる。

### mysql のパスワードと初期化スクリプト

焼き込んだあとで `MYSQL_ROOT_PASSWORD` を変えても、root のパスワードは変わらない。
公式の mysql は、`MYSQL_ROOT_PASSWORD` などの環境変数と `/docker-entrypoint-initdb.d` の初期化スクリプトをデータディレクトリを最初に作るときにだけ使うためである。
変える場合は元の統合イメージから焼き込み直す。
