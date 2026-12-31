# runner イメージの作り方

runner イメージはテストコマンドを動かす環境になるイメージである。
この文書は、runner イメージに入れておくもの、満たすべき要件、テストコマンドのユーザーの決まり方を記す。
動く例は [examples/runner-debian](../examples/runner-debian/README.md) にある。

## runner イメージの役割

compose ファイルの `x-ocicompose.base` に、runner イメージを指定する。

```yaml
x-ocicompose:
  base: ocicompose-e2e/runner-debian:latest
```

runner イメージは統合イメージの `/` になる。
テストコマンドは runner イメージのファイルだけを見て、runner イメージの `PATH`、`ENV`、`WORKDIR` で動く。
そのため、テストに要るもの（JDK、ビルドツール、DB のクライアント、シェルなど）をすべて runner イメージに入れておく。

サービスのイメージに入っているコマンドはテストコマンドからは使えない。
`mysql:8.4` のサービスがあっても、runner イメージに mysql のクライアントがなければ、テストコマンドの中の `mysql` は見つからない。

`x-ocicompose.base` を省略すると、`/` は空になる。
テストコマンドを実行できないので、[常駐させて使う方法](run.md#常駐させて使う方法)だけになる。

## runner イメージの要件

`ocicompose build` はサービスのイメージを取得する前に runner イメージを検査する。

| 要件 | 満たさないときに起きること | ビルド時の検査 |
|---|---|---|
| アーキテクチャが `--platform` と一致する | テストコマンドを実行できない | エラー（終了コード 1） |
| `/svc`、`/.ocicompose`、`/oc` を持たない。空のディレクトリならあってもよい | サービスや init のファイルと混ざるか、runner イメージのファイルが使えなくなる | エラー（終了コード 1） |
| テストコマンドのユーザーを runner イメージの `/etc/passwd` と `/etc/group` で解決できる | init がサービスを起動せずに終わる | エラー（終了コード 2） |
| `ENTRYPOINT` に頼らない | `ENTRYPOINT` は実行されない | 警告 |
| `CMD` に頼らない | `CMD` は使われない | 検査しない |
| テストコマンドに要るコマンドとライブラリが入っている | テストコマンドが失敗する | 検査しない |

`ENTRYPOINT` の警告は `--strict` を付けてもエラーにならない。

### 検査のメッセージと直し方

`/svc` などを持つ場合は、そのパスを使わない runner イメージにする。

```text
build: runner image "my-runner" contains /svc, which ocicompose reserves for the service root filesystems and its own files; use a runner image without them
```

ocicompose で作った統合イメージもこれらのパスを持つので、runner イメージには使えない。
メッセージの末尾に `the runner image looks like an integrated image built by ocicompose, which cannot be used as a runner image` と付いていれば、`x-ocicompose.base` に統合イメージを指定している。

`x-ocicompose.user` のユーザーが runner イメージにない場合は、runner イメージにユーザーを作るか、uid で指定する。
数値の uid は `/etc/passwd` になくてもエラーにならない。

```text
build: x-ocicompose.user "app" cannot be resolved in runner image "my-runner": user "app" not found in /etc/passwd
```

runner イメージの `USER` を解決できない場合は、runner イメージを直すか、`x-ocicompose.user` で上書きする。

```text
build: USER "app" of runner image "my-runner" cannot be resolved: user "app" not found in /etc/passwd; set x-ocicompose.user to a user of the runner image
```

`ENTRYPOINT` の警告が出て、その処理がテストに要る場合は、テストコマンドの中で呼び出す。

```text
build: warning: runner image "my-runner" sets ENTRYPOINT ["/bin/sh","-c"], which the integrated image does not run; the test command runs without it
```

## テストコマンドのユーザー

テストコマンドのユーザーは次の順に探し、最初に見つかったものに決まる。

1. `docker run` で渡した環境変数 `OCICOMPOSE_USER`
2. compose ファイルの `x-ocicompose.user`
3. runner イメージの `USER`
4. root

1 と 2 の値は、名前、uid、`uid:gid` のどれかで書く。
`OCICOMPOSE_USER` が空文字列なら、指定しなかったものとして扱う。
`OCICOMPOSE_USER` の値を runner イメージで解決できなければ、統合イメージはサービスを起動せずに終了コード 2 で終わる。
2 と 3 の値は `build` が runner イメージで解決できるかを確かめ、解決できなければビルドが終了コード 2 で失敗する。
ビルドを通った統合イメージでも起動時に解決できなければ（統合イメージの `/etc/passwd` を書き換えた場合など）、サービスを起動せずに終了コード 1 で終わる。

一般ユーザー（uid 0 以外）を指定することを勧める。
テストコマンドはケーパビリティを持たないが、uid が 0 のままだと、サービスの実行ファイルのような root 所有のファイルを書き換えられるためである。

補助グループは Docker と同じく、名前か uid だけで指定したときは `/etc/group` でそのユーザーをメンバーに持つグループになり、`uid:gid` のようにグループも指定したときは持たない。

どのユーザーに決まったかは init のログの最初に出る。

```text
[ocicompose] runner user "runner" from the image: uid 1000, gid 1000
```

`docker exec` で `/oc run` を使う場合も、起動時に決まったユーザーになる。
`docker exec -e OCICOMPOSE_USER=...` では変えられない。
`x-ocicompose.privileged` も、`OCICOMPOSE_USER` では変えられない（[run.md の「テストコマンドの権限」](run.md#テストコマンドの権限)）。

### uid が `/etc/passwd` にない場合

runner イメージの `/etc/passwd` にない uid に決まると、init は起動時に次の 2 つを行う。
自分のユーザー名やホームディレクトリを必要とするツール（git や ssh など）が失敗しないようにするためである。

- `/etc/passwd` に `ocicompose` という名前のユーザーを加える。
- ホームディレクトリ `/run/ocicompose/home` を作り、`HOME` に設定する。

`/etc/passwd` を書き換えられない場合（bind mount している場合など）は、警告をログに出し、ユーザー名なしで続ける。
uid が `/etc/passwd` にあれば、`HOME` はそのユーザーのホームディレクトリになる。
uid 0 の場合は `HOME` を変えない。

## bind mount したファイルの所有者と uid

Linux のホストで作業ディレクトリを bind mount すると、テストコマンドが作るファイルの所有者はテストコマンドの uid になる。
この uid がホストのユーザーの uid と違うと、テストの生成物をホストのユーザーが消せないことや、ホストのユーザーのディレクトリにテストコマンドが書き込めないことがある。
macOS の Docker Desktop と colima では、ファイル共有の仕組みが所有者を変換するので、この問題は起きにくい。

uid を揃える方法は 2 つある。

### 起動時に `OCICOMPOSE_USER` で揃える方法

イメージを作り直さずに済む。
同じ統合イメージを uid の違う複数の人や CI で使う場合に向く。

```sh
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -e OCICOMPOSE_USER="$(id -u):$(id -g)" -v "$PWD":/work <統合イメージ> ./it.sh
```

ホストのキャッシュ（`~/.gradle` など）も bind mount する場合は、次の 2 点に注意する。

- uid が runner イメージの `/etc/passwd` になければ、ホームディレクトリは `/run/ocicompose/home` になる。キャッシュは runner イメージのホームディレクトリではなくこの下に bind mount する。
- init は mount した中身の所有者を変えない。`OCICOMPOSE_USER` のユーザーが書き込めるディレクトリを使う。空の名前付きボリュームは root の所有で作られるので、書き込めない。

### ビルド時に `useradd --uid` で揃える方法

runner イメージの Dockerfile でユーザーの uid をホストのユーザーの uid にする。

```dockerfile
RUN useradd --create-home --uid 1000 --user-group runner
USER runner
```

使う人の uid が決まっている場合は起動時の指定が要らなくなる。

## サンプルと拡張の例

[examples/runner-debian](../examples/runner-debian/README.md) に、Debian 13 に mysql と redis のクライアントを入れた Dockerfile がある。
同じ README に、Java と Node.js のテストに使う場合の Dockerfile の例と、MariaDB のクライアントで MySQL 8.4 に接続する方法も載せている。
