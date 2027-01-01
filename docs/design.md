# ocicompose 設計書

この文書は、ocicompose の挙動とその理由、内部の構造を実装者に向けて定める。
サービスを chroot と mount で 1 つのコンテナに同居させる方式は、リポジトリに含めていない試作で検証したものである。
利用者向けの手順と制約は [compose.md](compose.md)、[runner.md](runner.md)、[run.md](run.md) にある。

## 目的と位置づけ

ocicompose は、compose.yml に書いた複数の OCI イメージを 1 つのイメージにまとめ、`docker run` 1 回でミドルウェア群とテストコマンドを起動するツールである。
用途は、ローカル環境と CI での結合テストに限る。
本番環境でサービスを動かす用途は想定しない。

この方式を選んだ理由は、起動オプションを書ける環境（IntelliJ の Docker Run Target、GitHub Actions のジョブコンテナなど）で、イメージ 1 つと起動 1 回だけで結合テストを完結させられるからである。
ほかの方式（Docker-in-Docker、Pod 型、proot など）との比較は [background.md](background.md) の「起動方式の比較」に、既存のツールとの比較は同じ文書の「既存ツールとの比較」にある。

## 用語

- **統合イメージ**：ocicompose が出力するイメージ。runner イメージの rootfs を `/` とし、各サービスの rootfs を `/svc/<サービス名>/` に置く。
- **サービス**：compose.yml の `services` に書いた 1 項目。統合イメージの中では、自分の rootfs に chroot して動く。
- **runner イメージ**：`x-ocicompose.base` に指定するイメージ。テストコマンドを実行する環境（JDK、ビルドツール、DB クライアントなど）を提供する。
- **テストコマンド**：`docker run` の引数として渡すコマンド。全サービスが準備完了になってから、権限を落として runner の rootfs 上で実行する。
- **init**：統合イメージの PID 1 として動くスーパーバイザー。サービスの起動、ヘルスチェック、テストコマンドの実行、停止を受け持つ。
- **準備完了**：全サービスが起動し、ヘルスチェックを持つサービスがすべて healthy になった状態。init は `/run/ocicompose/ready` を作って、この状態を示す。

## 決定事項

次の表は ocicompose の主な方針をまとめたものである。
「由来」の列は、利用者と相談して決めた項目か、設計者の判断で決めた項目かを示す。
設計者の判断で決めた項目は、異論があれば変更する。

| 項目 | 決定 | 由来 |
|---|---|---|
| runner イメージ | 要件を文書化し、Debian ベースのサンプル Dockerfile を同梱する。イメージの配布はしない | 相談 |
| ライセンス | Apache-2.0 | 相談 |
| 配布 | GitHub Releases のみ。mise でのインストールを想定する。packslip には可能な範囲で対応する | 相談 |
| 対応ランタイム | Docker（Engine、Desktop、colima）を正式に対応する。Podman などは非保証とする | 相談 |
| compose の対応範囲 | 「compose の対応範囲」の節に挙げる項目（`env_file` と `healthcheck.retries` を含む）に対応する。それ以外は警告して無視し、`--strict` でエラーにする | 相談 |
| 変数展開 | compose の変数展開（`${VAR}` など）と `.env` に対応する。既定では無効にし、`--interpolate` で有効にする | 相談 |
| bind の焼き込み | `volumes` のうちホストのファイルやディレクトリを bind するものに限り、`--bake-binds` を付けたときにサービスの rootfs へ複製する | 相談 |
| イメージの取得 | ローカルの Docker を先に探し、なければレジストリから取得する。`--pull` で切り替える | 相談 |
| 権限を落とす機能 | 安全性は保証しない。機能として提供するにとどめる | 相談 |
| テストコマンドのユーザー | `docker run` 時に環境変数 `OCICOMPOSE_USER` で上書きできるようにする | 相談 |
| サービスの起動時の環境変数 | `environment` に値なしで書いた変数は、`docker run` 時のコンテナの環境変数から値を取る | 相談 |
| ホスト OS | macOS と Linux（amd64、arm64） | 相談 |
| 文書の言語 | 日本語 | 相談 |
| モジュールパス | `github.com/Yasushi/ocicompose` | 設計者 |
| バイナリの構成 | ホスト用 CLI とイメージ内用バイナリを分け、後者を `go:embed` でホスト用 CLI に埋め込む | 設計者 |
| CLI の実装 | 標準ライブラリの `flag` で実装し、依存を増やさない | 設計者 |
| 変数展開の実装 | compose-go の `template` パッケージを使う | 設計者 |
| Docker のバージョン | CI のランナーに入っている版だけを正式対応とし、リリースごとに記載する | 相談 |
| CI | GitHub Actions。E2E テストで公式の mysql と redis を起動して確かめる | 設計者 |

## 全体構成

ocicompose は、ホストで動く**ホスト用 CLI**（`ocicompose`）と、統合イメージの中で動く**イメージ内用バイナリ**（`/.ocicompose/ocicompose`）の 2 つからなる。
両者を 1 つのバイナリにしない理由は、イメージ内用バイナリにビルド処理（go-containerregistry と YAML パーサー）を含める必要がなく、分ければ統合イメージに埋め込むバイナリを小さくできるからである。

```
ホスト                                    統合イメージ（Linux コンテナ）
┌──────────────────────┐   build    ┌─────────────────────────────────┐
│ ocicompose（CLI）     │ ─────────▶ │ /          runner の rootfs       │
│  compose.yml を解析   │            │ /svc/db/   サービス db の rootfs  │
│  イメージを取得       │            │ /svc/cache/ サービス cache の rootfs│
│  レイヤーを平坦化     │            │ /.ocicompose/ocicompose  PID 1   │
│  init を埋め込む      │            │ /.ocicompose/services.json       │
└──────────────────────┘            └─────────────────────────────────┘
```

ホスト用 CLI は、Linux 用のイメージ内用バイナリを amd64 と arm64 の両方について埋め込んで持つ。
ビルド時には `--platform` に合うほうを統合イメージに書き込む。
これにより、利用者はイメージ内用バイナリを別に用意しなくてよく、ホスト用 CLI の 1 つのファイルだけでビルドできる。

## コマンド

### ホスト用 CLI

```
ocicompose build [-f compose.yml] [-p <project>] -t <tag> (--load | -o <file.tar>) [--platform linux/<arch>] [--pull missing|always|never] [--interpolate] [--env-file <path>]... [--bake-binds] [--no-bake-env] [--strict]
ocicompose info
ocicompose version
```

`build` の各オプションの意味は次のとおりである。

- `-f`：compose ファイルのパス。既定は `compose.yml` である。`env_file` などの相対パスは、このファイルのあるディレクトリを起点に解決する。
- `-p`（`--project-name`）：プロジェクト名。`build` だけを書いたサービスのイメージ名に使う。正規化した結果と一致しない値はエラーにする。詳細は「build だけを書いたサービス」で述べる。
- `-t`：統合イメージのタグ。必須である。
- `--load`：ローカルの Docker に読み込む（`docker load` を使う）。docker CLI が見つからなければ、イメージを取得する前にエラーにする。
- `-o`：`docker load` で読める tar ファイルを書き出す。`--load` と同時に指定できる。どちらか一方は必須である。
- `--platform`：統合イメージのプラットフォーム。既定は `linux/<ホストの arch>` である。
- `--pull`：イメージの取得方法。既定は `missing` である。詳細は「イメージの取得」で述べる。
- `--interpolate`：compose の変数展開を有効にする。既定では無効である。詳細は「変数展開」で述べる。
- `--env-file`：変数展開に使う変数を読むファイル。複数回指定でき、あとに指定したものが優先する。指定すると、既定の `.env` は読まない。`--interpolate` なしで指定した場合はエラーにする。
- `--bake-binds`：ホストのファイルやディレクトリを bind する `volumes` を、サービスの rootfs に複製する。既定では複製しない。詳細は「bind の焼き込み」で述べる。
- `--no-bake-env`：`environment` と `env_file` に書いた変数の値を焼き込まず、すべて起動時のコンテナの環境変数から取る。既定では焼き込む。詳細は「起動時の環境変数」で述べる。
- `--strict`：未対応の compose 項目をエラーにする。

イメージ内用バイナリを外部から渡すオプションは設けない。
ホスト用 CLI に埋め込んでいるので不要だからである。
手元でビルドしたイメージ内用バイナリを試すために、開発者向けの環境変数 `OCICOMPOSE_INIT_BINARY` だけを設ける。
値が空でなければ、埋め込んだバイナリの代わりにそのファイルを使う。

`info` は、不具合の報告にそのまま貼れるように、次の情報を Markdown で標準出力に書く。

- ocicompose のバージョンと、バイナリの OS とアーキテクチャ
- ホスト OS の名前と版、カーネルの版。macOS では Rosetta で動いているかどうか、Linux では WSL かどうか
- コンテナランタイムの種類と、判別に使った値、`docker info` から選んだ値（ストレージドライバー、cgroup、セキュリティオプションなど）
- `docker version` の標準出力。rootless の Docker Engine が書く `StateDir` と、Podman の crun が書く `rundir` のパスだけは `(omitted)` に置き換える

ホスト名、ユーザー名、環境変数の値、プロキシとレジストリの設定、docker CLI の標準エラー出力は書かない。
`docker info` からは、書くと決めたフィールドだけを取り出す。
`DOCKER_HOST` は、設定されているかどうかだけを書く。
ホームディレクトリのパスが値に入っていた場合は、`~` に置き換える。

docker CLI がない場合やデーモンに接続できない場合も、集められなかった項目に理由を書いて終了コード 0 で終わる。
報告したい不具合の状況で、報告の材料を集めるコマンドが失敗しないようにするためである。
docker CLI の呼び出しは、1 回あたり 10 秒で打ち切る。
最初の `docker version` が打ち切られたら、デーモンが応答しないとみなし、`docker version` の節を書くための 2 回目の呼び出しは行わない。待ち時間を 10 秒の打ち切りの 2 回分にとどめるためである。

コンテナランタイムの種類は、値を実際に確かめた Docker Engine（rootless を含む）と Podman だけを判別し、ほかは `unknown` と書く。
macOS の Docker Engine は仮想マシンの中で動いているので、`Docker Engine` とは書かず `unknown` にする。

### イメージ内用バイナリ

```
ocicompose init -- [cmd...]                      PID 1。ENTRYPOINT に設定する
ocicompose wait [--timeout 3m]                   準備完了まで待つ
ocicompose run [--no-wait] [--timeout 3m] -- cmd... 権限を落としてコマンドを実行する
ocicompose exec <service> cmd...                 サービスの rootfs 内でコマンドを実行する（デバッグ用）
ocicompose version
```

統合イメージの中では、`/.ocicompose/ocicompose` のほかに、それを指すシンボリックリンク `/oc` でも呼べる。
起動中のコンテナでテストコマンドを実行する場合は、次のように書く。

```
docker exec <コンテナ> /oc run -- <cmd>
```

各サブコマンドの動作は次のとおりである。
利用者向けの使い方は [run.md](run.md) の「テストコマンドの実行と終了コード」と「常駐させて使う方法」にある。

- `init`：PID 1 として動き、「サービスの起動」で述べる手順でサービスを起動する。準備完了になったら、`--` のあとのコマンドをテストコマンドとして `run` 経由で実行する。コマンドがなければ、停止のシグナルを受け取るまでサービスを動かし続ける。
- `wait`：準備完了（`/run/ocicompose/ready` の作成）まで待つ。`--timeout`（既定 3 分）を過ぎたら終了コード 1 で終わる。
- `run`：準備完了まで待ってから、ケーパビリティを落とし、`/run/ocicompose/runner.json` のユーザーに切り替えて、runner の rootfs でコマンドを実行する。`--no-wait` を付けると準備完了を待たない。
- `exec`：サービスの rootfs に chroot し、そのサービスの環境変数で root のままケーパビリティを保ってコマンドを実行する。

`exec` はデバッグ用の機能であり、テストコマンドに使わせないことは docs/run.md に書いてある。

### 終了コード

| 状況 | 終了コード |
|---|---|
| テストコマンドが終了した | テストコマンドの終了コード（シグナルで終了した場合は 128 + シグナル番号） |
| サービスが起動に失敗した、準備完了前に異常終了した、準備完了を待つ時間を超えた、`run` と `wait` が準備完了のファイルの有無を確かめられなかった | 1 |
| compose ファイルや引数の誤り、`OCICOMPOSE_READY_TIMEOUT`、`OCICOMPOSE_STOP_TIMEOUT`、`OCICOMPOSE_USER` の誤り | 2 |
| `run` と `exec` が権限を落とす処理やコマンドの探索に失敗した、`run` が `/run/ocicompose/runner.json` を読めなかった、`exec` がサービスの環境変数を決められなかった | 126 |
| `run` と `exec` に渡したコマンドが見つからない | 127 |
| テストコマンドを指定し、それが終了する前に SIGTERM か SIGINT で停止した | 128 + 受け取ったシグナルの番号 |
| テストコマンドを指定せず、SIGTERM か SIGINT で停止した | 0 |

## compose の対応範囲

### 対応する項目

対応する項目は次のとおりである。

- `image`、`entrypoint`、`command`、`environment`、`user`、`working_dir`
- `build`：ビルドはせず、docker compose がビルドしたイメージを使う。値は文字列とマップのどちらでもよく、中身は読まない。`image` を書かなかったサービスのイメージ名の決め方は「build だけを書いたサービス」で述べる。`image` と `build` の両方を書いたサービスは `image` を使う
- トップレベルの `name`：`build` だけを書いたサービスのプロジェクト名に使う
- `depends_on`（リスト形式と、`condition` が `service_started` または `service_healthy` のマップ形式）
- `healthcheck`（`test`、`interval`、`timeout`、`start_period`、`disable`）。`test`、`interval`、`timeout`、`start_period` は項目ごとに、省略した場合はイメージの `HEALTHCHECK` の値を使う。Docker Engine と同じ扱いである。`CMD-SHELL` の形の `test`（文字列で書いた `test` を含む）は、Docker Engine と同じく、サービスのイメージの `SHELL` で実行し、`SHELL` がなければ `/bin/sh -c` で実行する。どちらにもない時間は、`interval` を 2 秒、`timeout` を 5 秒、`start_period` を 0 にする。Docker の既定値（30 秒）より短くし、準備完了までの時間を縮めるためである。
- `volumes` のうち、ホストのファイルやディレクトリを bind するもの（`--bake-binds` を付けたときだけ）。詳細は「bind の焼き込み」で述べる。
- `env_file`：文字列、文字列のリスト、`path`、`required`、`format` を持つマップのリストを受け付ける。`required: false` のファイルが存在しなければ読み飛ばす。パスは bind のソースと同じ規則（「bind の焼き込み」）で解決し、`~` だけか `~/` で始まるパスはホームディレクトリを起点にする。`format` は省略（`.env` の書式）と `raw` だけを受け付ける。ファイルの書式は、compose-spec の仕様書の「Env_file format」と docker compose の挙動に合わせる（引用符、エスケープ、行末のコメント、行頭の `export ` などを含む）。`export` だけの行は docker compose と同じくエラーにする。`raw` は `docker run --env-file` と同じく、`=` の後ろを行末までそのまま値にする。同じ名前の変数は、あとに読んだものが優先し、値は `environment` で上書きできる。`environment` に値なしで書いた変数も、`env_file` の値を上書きする。
- `healthcheck.retries`：`start_period` を過ぎてから連続で失敗した回数がこの値に達したら、そのサービスを unhealthy とみなし、init は準備完了を待たずに終了コード 1 で終わる。値は 0 以上の 10 進数の整数で書く。0 は省略と同じ扱いである。省略した場合は、`interval` などの時間と同じく、イメージの `HEALTHCHECK` の `Retries` を使う。Docker Engine と同じ扱いである。これにより、イメージの作者が `interval` や `start_period` と合わせて決めた回数を、そのまま使える。

`environment` に値なしで書いた変数の意味は「起動時の環境変数」の節で定める。

compose にもイメージの `HEALTHCHECK` にも `retries` がない場合の扱いは、Docker と異なる。
Docker はこの場合の回数を 3 とするが、ocicompose は回数の上限を設けず、準備完了を待つ時間（既定 180 秒）まで試し続ける。
Docker と同じ既定値にすると、`start_period` を書いていない既存の compose.yml で、初期化に時間のかかる DB（公式の mysql など）が準備完了前に unhealthy と判定されてしまう。

`depends_on` の `condition: service_completed_successfully` には対応しない。
ocicompose はサービスが終了することを異常として扱うため、この条件とは考え方が合わないからである。
この値を書いた場合は、未対応の項目と同じく警告する。

### 対応しない項目

上に挙げた以外の項目（`ports`、`networks`、`restart`、`tmpfs`、`profiles` など）は、警告を出して無視する。
`volumes` のうち、名前付きボリュームと `type: volume`、`type: tmpfs` などの bind 以外のもの、および `--bake-binds` を付けていないときの bind も、同じく警告して無視する。
`volumes` の警告は要素ごとに出す。
短い書式の 3 つ目の区間に書く指定のうち、`rw`、`nocopy`、伝播（`rprivate` など）、SELinux（`z`、`Z`）、整合性（`cached`、`delegated`、`consistent`）は、焼き込みに意味を持たないので警告しない。
長い書式の `consistency` と、`type: bind` の `bind` のマップ（`propagation`、`create_host_path`、`selinux`、`recursive`）も同じく警告しない。
それ以外の指定は書き損じとみなし、`--bake-binds` で焼き込む bind について警告する。
トップレベルの `volumes`、`networks`、`configs`、`secrets` も同じ扱いとする。
`healthcheck` と、`depends_on` をマップで書いたときの各依存の中でも、ocicompose が読まないキー（`healthcheck.start_interval`、`depends_on` の `restart` など）は同じく警告して無視する。
`depends_on` に `required: false` と書いた依存で、依存先のサービスがファイルにない場合は、compose の仕様どおりその依存を外し、警告する。
`x-ocicompose` の中の未知のキーも警告して無視する。`x-ocicompose` は ocicompose 自身の設定なので、未知のキーは書き損じとみなすためである。
一方、`x-ocicompose` 以外の `x-` で始まるキーは、どの階層に書いても警告しない。
`--strict` を付けた場合は、警告の代わりにエラーにしてビルドを止める。
エラーにする場合も、警告に当たる箇所をすべて表示してから、イメージを取得する前に終了コード 2 で終わる。

警告には、項目の名前と、ocicompose で同じ目的を果たす方法があればその方法を含める。
たとえば `ports` に対しては、「統合イメージは各イメージの EXPOSE を引き継ぐので、`docker run -P` または `-p` で公開する」と案内する。

警告して無視する方式を選んだ理由は、docker compose で使っている compose.yml をそのまま流用できるようにするためである。
無視するだけでなく警告を出すのは、黙って無視すると、書いた設定が効いていないことに利用者が気付けないからである。

### 変数展開

ocicompose は、compose の仕様が定める変数展開に対応する。
docker compose で変数を使っている compose.yml を流用できるようにするためである。

変数展開は既定では無効であり、`--interpolate` を付けたときだけ行う。
既定で無効にする理由は、ビルドを実行したシェルの環境変数（認証情報などを含みうる）が、利用者の意図しないまま統合イメージに焼き込まれるのを防ぐためである。
docker compose は変数を実行のたびに展開するので値はどこにも残らないが、ocicompose は展開した結果をイメージに書き込む。
この違いがあるので、docker compose と同じく常に展開する方式にはしない。

変数展開が無効のときに、compose ファイルの値に変数の記法（`$VAR`、`${...}`、`$$`）が含まれていれば、該当する箇所を挙げて警告し、`--interpolate` を案内する。
値は展開せず、文字列のまま使う。
`--strict` を付けた場合は、この警告もエラーにする。
変数を書いた compose.yml を `--interpolate` なしでビルドすると、`${...}` という文字列がそのままサービスに渡り、原因の分かりにくい失敗になるからである。
`$$` も警告の対象にするのは、docker compose が `$$` を `$` にするので、展開しないと値が docker compose と一致しないからである。

対応する書き方は、compose の仕様と同じである。

| 書き方 | 意味 |
|---|---|
| `$VAR`、`${VAR}` | 変数の値。未定義なら空文字列にして警告する |
| `${VAR:-default}`、`${VAR-default}` | 未定義または空なら（`-` は未定義のときだけ）`default` |
| `${VAR:?message}`、`${VAR?message}` | 未定義または空なら（`?` は未定義のときだけ）`message` を表示してエラーにする |
| `${VAR:+alt}`、`${VAR+alt}` | 定義済みで空でなければ（`+` は定義済みなら）`alt` |
| `$$` | `$` そのもの |

未定義の変数の警告の条件は、docker compose と同じである。
評価された参照のうち、修飾子（`:-`、`-`、`:+`、`+`、`:?`、`?`）で未定義の場合を扱っていないものを警告する。
既定値などの中に入れ子で書いた参照も、評価されたものは警告の対象になる。
たとえば `${A:-${B}}` は、`A` が未定義なら `B` を評価するので、`B` が未定義であれば `B` を警告する（`A` は警告しない）。
`A` が定義されていれば `B` を評価しないので、警告しない。
1 つの値の中で同じ変数を何度参照しても、警告は 1 つである。
`--strict` を付けた場合は、この警告もエラーにする。
`${VAR:?message}` が満たされない場合と、閉じていない `${` のような記法の誤りは、値の位置を挙げたエラーにする。

変数の値は、次の順で探す。
先に見つかったものを使う。

1. ocicompose を実行したシェルの環境変数
2. `--env-file` で指定したファイル。指定がなければ、compose ファイルと同じディレクトリにある `.env`（存在する場合）

`.env` と `--env-file` のファイルは、`env_file` と同じ書式（compose-spec の「Env_file format」）で読む。
引用符なしの値と二重引用符の値は、シェルの環境変数、同じファイルの前の行と前のファイルの順で値を探して展開する。
`=` を含まない行（値なしの変数）は、同じ順で値を探し、見つからなければ定義しない。
`--env-file` に指定したファイルがない場合と読めない場合はエラーにする。
`.env` がない場合は、読まずに続ける。
`--interpolate` なしでは、`.env` を読まない。

展開の対象は、compose ファイルの値（YAML のスカラーのうち文字列のもの）だけであり、キーは展開しない。
`x-ocicompose` の値も展開する。
ocicompose が無視するキー（未対応のキーと `x-` で始まるキー）の値も展開する。
docker compose はファイル全体を展開するので、`${VAR:?message}` のエラーと未定義の変数の警告を docker compose とそろえるためである。
アンカーで共有した値は、最初に現れた位置で 1 回だけ展開し、警告する。

展開した値は文字列である。
ただし、`healthcheck.retries`、`healthcheck.disable`、`depends_on` の各依存の `required`、長い書式の `volumes` の `read_only` に変数の記法を書いた場合は、docker compose と同じく、展開した文字列を整数か真偽値に変換する。
整数は `strconv.Atoi` で読み、真偽値は `true` と `false` を大文字と小文字を区別せずに受け付ける。
`y`、`yes`、`on`、`n`、`no`、`off` も真偽値として受け付け、YAML 1.2 では真偽値ではないことを警告する。
変数の記法を含まない値は、展開するかどうかによらず YAML の型で判定する。
引用符で囲んだ `"3"` は、`--interpolate` を付けても `retries` の誤りである。
`env_file` の `required`、`x-ocicompose.privileged`、`volumes` の `bind.create_host_path` は、docker compose でも変換の対象ではないので、変数の記法で書くと真偽値の誤りになる。
`env_file` で読み込むファイルの中身も、docker compose と同じく展開する。
展開するのは引用符なしの値と二重引用符（`"`）の値であり、一重引用符（`'`）の値と `format: raw` のファイルの値は展開しない。
`env_file` の値の展開に使う値は、次の順で探す。

1. 上に挙げた変数（シェルの環境変数、次に `--env-file` のファイルまたは `.env`）
2. 同じサービスの `environment` で値を持つ変数
3. 同じサービスの `env_file` で先に読んだ変数（同じファイルの前の行と、リストの前のファイル）

この順序は docker compose（compose-go）の実装に合わせたものである。
シェルに同じ名前の変数があれば、同じファイルの前の行の値ではなくシェルの値を使う。
変数展開が無効のときは、`env_file` の値も展開せずにそのまま使い、compose ファイルの値と同じく、変数の記法を含む箇所を警告する。

展開の処理には、compose-spec の参照実装である compose-go の `template` パッケージを使う。
自前で実装しない理由は、既定値や入れ子の記法の細部まで docker compose と同じ結果にするためである。
このパッケージは Apache-2.0 で提供されており、ocicompose のライセンスと競合しない。

変数展開はビルド時に一度だけ行い、展開した結果を `services.json` に書き込む。
`docker run` 時の環境変数でサービスの設定を変えることはできない。
展開した値（パスワードなど）は統合イメージの中に平文で残るので、統合イメージをレジストリに push する場合は注意が要る。
この点は docs/compose.md に書いてある。
`--interpolate` を付けたビルドでは、展開に使った変数の名前（値は出さない）をビルドのログに出し、何が焼き込まれたかを利用者が確かめられるようにする。
ログの行は `interpolated variables: <名前>, <名前>` の形であり、名前は昇順に並べる。
対象は、compose ファイルの値と `env_file` の値の展開に使い、定義されていた変数である。
未定義だった変数は、警告で別に出るので含めない。
展開に使った変数がなければ、この行は出さない。

`--no-bake-env`（「起動時の環境変数」を参照）を付けた場合は、`environment` と `env_file` の値を捨てるので、これらの値を展開しない。
`${VAR:?message}` のエラーも、未定義の変数の警告も、`--interpolate` なしの変数の記法の警告も出さない。
パスワードを `${PASSWORD:?...}` で必須にした compose.yml を、ビルドする環境にパスワードを置かずにビルドできるようにするためである。
捨てた値だけに現れた変数は、`interpolated variables:` の行に含めない。
`image` や `command` など、ほかの項目の展開と警告は変わらない。
アンカーで共有した値は、`environment` 以外の位置（`x-` で始まるキーの下など）にも現れれば、その位置では展開し、エラーと警告も出す。

リスト形式の `environment` では、docker compose は要素を展開してから名前と値に分ける。
`- ${PREFIX}_HOST=db` のように名前の部分（最初の `=` より前、`=` がなければ要素の全体）に変数を書いた要素は、展開しないと名前が docker compose と一致しない。
そのため、`--no-bake-env` と `--interpolate` を同時に付けたときは、名前の部分に `$` を含む要素をエラーにする。
`--interpolate` なしでは、名前の部分に書いた変数の記法だけを警告する。

### bind の焼き込み

`--bake-binds` を付けると、`volumes` のうちホストのファイルやディレクトリを bind するものを、ビルド時にサービスの rootfs へ複製する。
公式イメージの使い方としてよくある、初期化スクリプトや設定ファイルを bind する compose.yml（mysql の `/docker-entrypoint-initdb.d` など）を、書き換えずに使えるようにするためである。

```yaml
services:
  db:
    image: mysql:8.4
    volumes:
      - ./initdb:/docker-entrypoint-initdb.d:ro   # 焼き込む
      - ./my.cnf:/etc/mysql/conf.d/my.cnf         # 焼き込む
      - dbdata:/var/lib/mysql                     # 名前付きボリュームなので警告して無視する
```

焼き込みの対象になるのは、次のどちらかに当たるものだけである。

- 短い書式で、ソースがパス（`.`、`/`、`~` のどれかで始まる）であるもの。compose の仕様では、それ以外のソースは名前付きボリュームとして扱われる。
- 長い書式で、`type: bind` のもの。`./` で始まらない相対パス（`source: initdb`）も、docker compose と同じく bind である。

短い書式の分け方と分類は、docker compose（compose-go の `format.ParseVolume`）と同じ規則で行う。
`\\` か Windows のドライブ文字（`C:` など）で始まるソースも compose-go の規則では bind になるが、ocicompose のホストは macOS と Linux だけなので、`--bake-binds` ではエラーにする。
同じサービスに同じターゲット（`/data` と `/data/` も同じとみなす）の要素が複数あれば、docker compose と同じく最後の要素だけを残し、前の要素は警告せずに捨てる。

ソースのパスは次のとおりに解決する。

- 相対パスは、compose ファイルのあるディレクトリを起点にする。
- `~` だけか `~/` で始まるソースは、ビルドを実行したユーザーのホームディレクトリに残りをつなぐ。`~foo/x` は展開せず、相対パスとして compose ファイルのあるディレクトリを起点にする。docker compose（compose-go の `paths.ExpandUser`）と同じ結果である。ホームディレクトリが分からなければエラーにする。
- ソースが存在しない場合は、エラーにする。docker compose は存在しないソースにディレクトリを作るが、焼き込みでは空のディレクトリを作っても意味がなく、パスの書き間違いである可能性が高いからである。長い書式の `create_host_path: true` も、この扱いを変えない。存在しない先を指すシンボリックリンクも同じである。
- ソースがシンボリックリンクなら、リンクの先を焼き込む。bind mount もリンクの先を mount するためである。

ターゲットは、サービスのイメージの中でシンボリックリンクを解決して決める。
最後の要素も解決する。
runc が mount の先を、コンテナの rootfs の中でシンボリックリンクを解決して決めるのに合わせるためである。
たとえば、イメージの `/var/run` が `/run` へのリンクなら、`/var/run/x` へのターゲットは `/run/x` に焼き込む。

- 同じサービスの bind は、ターゲットの階層の浅い順（同じなら書いた順）に処理する。Docker が mount を浅い順に行うのに合わせるためである。あとに処理した bind は、解決したターゲットとその下にある、先の bind の内容を置き換える。先の bind が置いたシンボリックリンクも、あとの bind のターゲットの解決でたどる。
- ターゲットの祖先がディレクトリでない場合、ディレクトリのソースのターゲットがディレクトリでない場合、ファイルのソースのターゲットがディレクトリである場合は、エラーにする。ターゲットがサービスの rootfs の `/` に解決される場合と、たどるシンボリックリンクが 40 個を超えた場合もエラーにする。いずれも Docker では起動時に mount が失敗する組み合わせである。
- ターゲットが `/proc`、`/dev`、`/sys` かその下にある場合と、`/etc/hosts` か `/etc/resolv.conf` である場合は、警告してその bind を無視する。init が起動時にこれらに mount するか作り直すので、焼き込んでも見えないためである。この判定は、compose ファイルに書いたターゲットで行う。
- 上の理由で無視しないターゲットに、`.wh.` で始まる名前の要素がある場合は、エラー（終了コード 2）にする。イメージのレイヤーでは、`.wh.` で始まる名前は下のレイヤーの項目を消す印（whiteout）であり、その名前のファイルやディレクトリを表せないためである。
- シンボリックリンクを解決したターゲットに、`.wh.` で始まる名前の要素がある場合も、エラー（終了コード 1）にする。イメージか先の bind のシンボリックリンクが `/.wh.hidden` を指していると、そのまま書いたときに無関係の `/hidden` が警告なしに消えるためである。

焼き込みの規則は次のとおりである。

- 焼き込んだ内容は、サービスごとに 1 枚のレイヤーにまとめ、サービスのイメージを平坦化したレイヤーの上に置く。イメージのレイヤーと分けるのは、ホストのファイルを変えたときに、イメージのレイヤーのキャッシュを捨てずに済ませるためである。
- ディレクトリを焼き込むときは、ターゲットのディレクトリに opaque whiteout を置き、イメージにもともとあった中身を隠す。bind mount したときと同じく、ターゲットにはソースの中身だけが見えるようにするためである。ファイルを焼き込むときは whiteout を置かない。
- ターゲットの祖先のうち、イメージにないディレクトリは、パーミッション 0755、所有者 root で作る。runc が mount の先のディレクトリを作るときと同じである。イメージにある祖先のディレクトリはレイヤーに書かない。書くと、イメージのディレクトリ（`/tmp` の 1777 など）のパーミッションと所有者を変えてしまうためである。
- ファイルの所有者は root（uid 0、gid 0）にし、パーミッションはホストのもの（setuid、setgid、sticky を含む）を引き継ぎ、更新時刻は固定値にする。ホストの uid はコンテナ内では意味を持たず、更新時刻を固定すればソースの中身が同じ限りレイヤーのダイジェストが変わらないからである。
- シンボリックリンクはリンクのまま複製する。リンク先はサービスの rootfs の中で解決される。パーミッションは、macOS と Linux で値が異なり意味も持たないので、0777 にそろえる。
- ホストでハードリンクになっているファイルは、それぞれ独立したファイルとして複製する。
- 通常のファイル、ディレクトリ、シンボリックリンク以外（ソケット、デバイスファイル、名前付きパイプ）は、警告して複製しない。`/var/run/docker.sock` の bind などがこれに当たる。ソースはイメージを取得する前に走査するので、`--strict` ではこの警告もイメージを取得する前にエラーになる。
- ディレクトリのソースの中で、名前が `.wh.` で始まる通常のファイル、ディレクトリ、シンボリックリンクも、警告して複製しない。ディレクトリなら、その下の項目も複製しない。レイヤーに書くと whiteout として解釈され、ファイルが欠けるか、起動できない統合イメージができるためである。ターゲットと異なりエラーにしないのは、コンテナのレイヤーを展開した残骸のような、利用者が意図しない項目が混ざりうるためである。止めたい場合は `--strict` を付ける。ソースのパスそのものの名前は、レイヤーに書かないので判定しない。
- `:ro` と `read_only: true` は警告して無視する。焼き込んだファイルは通常のファイルとして書き込めるが、変更はホストに反映されない。

焼き込んだファイルは統合イメージの中に残る。
ホストの認証情報（`~/.aws` や `~/.ssh` など）を bind している compose.yml に `--bake-binds` を付けると、それらもイメージに入る。
この危険を利用者が確かめられるように、ビルドのログに焼き込んだソースとターゲットの組をすべて出す。
ログは焼き込んだ bind ごとに 1 行で、ソースはホストの絶対パス、ターゲットは compose ファイルに書いたものである。
シンボリックリンクを解決したターゲットが書いたものと異なる場合は、`->` のあとに解決したパスを添える。

```
service db: baked directory /home/u/app/initdb into /docker-entrypoint-initdb.d (3 entries, 1530 bytes)
service db: baked file /home/u/app/my.cnf into /etc/mysql/my.cnf -> /etc/mysql/my.cnf.fallback (120 bytes)
```

項目の数はソースのディレクトリそのものを除いて数え、大きさは通常のファイルの合計である。
どちらも焼き込まない項目（ソケットや、名前が `.wh.` で始まるものなど）を除いて数える。

`--bake-binds` をコマンドラインのオプションにし、`x-ocicompose` の設定にしない理由は、`--interpolate` と同じく、ホストのものをイメージに取り込むかどうかをビルドのたびに明示させるためである。

### x-ocicompose

ocicompose 独自の設定は、トップレベルの `x-ocicompose` に書く。
項目は次の 3 つである。

```yaml
x-ocicompose:
  base: docker.io/library/debian:13   # runner イメージ。省略すると空（scratch）
  user: "1000:1000"                   # テストコマンドのユーザー。省略すると runner イメージの USER
  privileged: false                   # true にするとテストコマンドのケーパビリティを落とさない
```

`x-ocicompose` 以外の `x-` で始まる項目は、compose の仕様どおり無視し、警告もしない。

## イメージの取得

`image` と `x-ocicompose.base` には、次の 3 種類の参照を書ける。

| 書き方 | 取得元 |
|---|---|
| `docker-daemon:<ref>` | ローカルの Docker だけ |
| `docker-archive:<path>` | `docker save` 形式の tar ファイル |
| 接頭辞なしの参照（例：`mysql:8.4`） | `--pull` の値に従う |

接頭辞なしの参照の取得元は、`--pull` の値で次のように決まる。

| `--pull` | 動作 |
|---|---|
| `missing`（既定） | ローカルの Docker にあればそれを使い、なければレジストリから取得する |
| `always` | 常にレジストリから取得する |
| `never` | ローカルの Docker だけを探し、なければエラーにする |

`--pull` は、接頭辞なしの参照だけに効く。
`x-ocicompose.base` の runner イメージも、サービスのイメージと同じ規則で探す。
`docker-daemon:` と `docker-archive:` の参照には、どの値も効かない。
たとえば `--pull always` でも、`docker-daemon:` の参照はローカルの Docker から読む。
参照ごとに接頭辞で明示した取得元のほうが、ビルド全体に効くオプションより具体的な指定だからである。

`missing` を既定にした理由は、docker compose と同じ解決順にして、ローカルでビルドしたイメージを compose.yml の書き換えなしで使えるようにするためである。

ローカルの Docker にイメージがあるかどうかは、`docker image inspect` で次のように調べる。

1. プラットフォームを指定せずに `docker image inspect` を実行する。標準エラー出力に `No such image` があれば、ローカルにないとみなす。
2. 返ったイメージの OS とアーキテクチャが `--platform` と一致すれば、そのイメージを使う。
3. 一致しなければ、`--platform` を付けて `docker image inspect` を実行し、対象のプラットフォームのイメージもあるかを調べる。containerd image store は 1 つの参照に複数のプラットフォームのイメージを持て、1 ではホストのプラットフォームのものを優先して返すためである。

1 でプラットフォームを指定しないのは、イメージがない場合と、対象のプラットフォームのものだけがない場合を区別するためである。

イメージの読み出しには `docker save` を使う。
対象のプラットフォームのイメージだけを読むために `--platform` を付けるが、デーモンの API が 1.48 より古い場合は付けない（「動作環境」）。
Docker API を直接使わず docker CLI を呼ぶ理由は、依存ライブラリを増やさず、利用者の docker context 設定（colima などの接続先）をそのまま使えるからである。

取得したイメージのアーキテクチャが `--platform` と一致しない場合は、ビルドを止める。
`missing` でローカルのイメージのアーキテクチャが一致しない場合も、レジストリへの切り替えはせずにエラーにする。
エラーメッセージでは、`docker pull --platform` で取り直すか、`--pull always` を付けるよう案内する。
`never` では、`--pull always` を案内しない。
黙ってレジストリに切り替えないのは、利用者がローカルで用意したイメージとは別のイメージが混ざるのを避けるためである。

ローカルの Docker を調べられない場合は、次のように扱う。

| 状況 | `missing` | `never` |
|---|---|---|
| docker CLI が見つからない | レジストリから取得する | エラーにする |
| docker CLI はあるが、デーモンに接続できないなどの理由で調べられない | エラーにする | エラーにする |

docker CLI が見つからないときに `missing` で続けるのは、`-o` だけを使うビルドを、Docker のない環境でも既定の設定で行えるようにするためである。
この場合は、Docker が動いていて docker CLI だけが PATH にない環境で、同じタグの別のイメージをレジストリから取得する可能性がある。
利用者が気付けるように、docker CLI が見つからなかったことをビルドのログに 1 回出し、レジストリからの取得に失敗したときのエラーにも含める。
ローカルのイメージだけを使う場合は、`--pull never` か `docker-daemon:` を指定すれば、docker CLI が見つからないことがエラーになる。
デーモンに接続できないときに `missing` でもエラーにするのは、docker CLI がある環境では、利用者がローカルにイメージを用意している可能性があるためである。
`always` は、接頭辞なしの参照のために docker CLI を起動しないので、どちらの状況でもレジストリから取得する。

ビルドのログには、runner イメージと各サービスのイメージについて、取得元（ローカルの Docker、レジストリ、`docker save` 形式の tar ファイル）を 1 行ずつ出す。

### build だけを書いたサービス

`build` を書き `image` を書かなかったサービスには、docker compose と同じイメージ名 `<プロジェクト名>-<サービス名>` を補い、ローカルの Docker だけから読む。
`image` の値が空文字列（変数展開の結果を含む）の場合も書かなかったものとして扱う。
docker compose の `api.GetImageNameOrDefault` と `mustPull` が、空の `image` を書かなかった場合と区別しないためである。
`build` も `image` もないサービスは `image or build is required` のエラーにする。

プロジェクト名は compose-go v2.17.0 と同じ優先順位で決める。

1. `-p`（`--project-name`）
2. 環境変数 `COMPOSE_PROJECT_NAME`。シェルの環境変数からは常に読み、`.env` と `--env-file` からは `--interpolate` を付けたときだけ読む
3. トップレベルの `name`。`--interpolate` を付けていれば変数を展開し、付けていなければ変数の記法を警告して書いたまま使う。展開する前の値が空でなければ、展開の結果が空でも書いたものとして扱う
4. compose ファイルのディレクトリの絶対パスの最後の要素。シンボリックリンクは解決しない

- 3 と 4 は、compose-go の `loader.NormalizeProjectName` と同じ規則で正規化する。小文字にし、`[a-z0-9_-]` 以外の文字を取り除き、先頭の `_` と `-` を取り除く。正規化は `internal/compose` に置いた同じ手順の関数で行い、compose-go の `loader` パッケージは import しない。数行の処理のために、YAML の読み込みを含む `loader` とその依存をホスト用 CLI に加えないためである。規則が一致することは、単体テストが `loader.NormalizeProjectName` と結果を突き合わせて確かめる。
- 1 と 2 は正規化せずに使い、正規化した結果と一致しなければ終了コード 2 で終える。決まった名前が空文字列の場合も終了コード 2 で終える。
- `COMPOSE_PROJECT_NAME` を `.env` から `--interpolate` のときだけ読むのは、「変数展開」の「`.env` と `--env-file` は `--interpolate` を付けたときだけ読む」を保つためである。
- プロジェクト名はイメージ名を補うサービスが 1 つでもあるときだけ決める。`build` を使わない compose ファイルのビルドが、シェルに残った `COMPOSE_PROJECT_NAME` の誤りで失敗しないようにするためである。`-p` の値は利用者が明示したものなので、この条件によらず検査する。
- docker compose の `--project-directory` に当たるオプションは設けない。ocicompose がプロジェクトディレクトリを使うのはプロジェクト名だけであり、名前は `-p` で直接指定できるためである。

イメージ名を補ったサービスのイメージは `--pull missing` でもローカルの Docker だけを探し、なければエラーにする。
docker compose も `image` のないサービスのイメージをレジストリから取得しない。
補った名前は Docker Hub の `docker.io/library/<名前>` と解釈されるので、レジストリを探すと利用者が用意したものとは無関係のイメージを取得しうる。
`--pull always` ではイメージ名を補ったサービスが 1 つでもあれば、イメージを取得する前に終了コード 2 で終える。
`--pull always` の「docker CLI を起動しない」動作を例外なく保つためである。
`image` と `build` の両方を書いたサービスはほかのサービスと同じく `--pull` に従う。
docker compose もローカルになければ取得を試みるためである。

ローカルにない場合のエラーには、補ったイメージ名、プロジェクト名の出どころ、`docker compose build <サービス名>` の案内を含める。
プロジェクト名が docker compose と食い違ったときに、利用者が原因を探せるようにするためである。
対象のプラットフォームがない場合は、`docker pull --platform` ではなく、compose ファイルの `platform` か `DOCKER_DEFAULT_PLATFORM` で `docker compose build` し直すよう案内する。
取得のログには、補った名前であることとプロジェクト名を出す。

`build` はイメージ名を補ったサービスと、`image` と `build` の両方を書いたサービスのどちらでも警告しない。
どちらも docker compose がビルドしたイメージをそのまま使うので、無視している設定がないためである。

次のことは行わない。

- イメージのラベル（`com.docker.compose.project` など）の検査。ディレクトリ名が同じ別のプロジェクトはラベルも一致するので取り違えを防げず、`docker tag` で同じ名前を付けたイメージを使えなくするだけだからである。
- イメージが Dockerfile より古いかどうかの判定。`--build` なしの `docker compose up` と同じく、ローカルにあるイメージをそのまま使う。
- ocicompose から `docker compose build` を呼ぶこと。ビルドまで受け持つと、docker compose とビルドの設定の扱いに依存が広がるためである。
- docker-compose v1（`<プロジェクト名>_<サービス名>`）と podman-compose の名前の付け方への対応。

レジストリの認証には、go-containerregistry の既定の keychain（`~/.docker/config.json` と credential helper）を使う。
Docker Hub への接続先は `index.docker.io` から `registry-1.docker.io` に書き換えて揃える（`internal/image` の `hubTransport`）。
docker CLI と同じ接続先を使えば、docker 向けに書いた送信先の許可リストがそのまま通るからである。

## 統合イメージの構造

統合イメージのレイヤーと構成は次のとおりである。

- runner イメージのレイヤーをそのまま下に置く。
- サービスごとに、イメージを whiteout を適用して平坦化し、`/svc/<サービス名>/` の下に移した 1 枚のレイヤーを作る。
- `--bake-binds` で焼き込むものがあるサービスには、その上に焼き込みのレイヤーを 1 枚置く。
- 最後に、イメージ内用バイナリ（`/.ocicompose/ocicompose`）と起動設定（`/.ocicompose/services.json`）、`/oc` から `/.ocicompose/ocicompose` へのシンボリックリンクを収めた 1 枚のレイヤーを置く。

イメージの設定は次のように決める。

- `ENTRYPOINT` は `["/.ocicompose/ocicompose", "init", "--"]`、`CMD` は空にする。
- `USER` は空（root）にする。init が root で起動する必要があるためである。runner イメージの `USER` は、テストコマンドのユーザーとして `services.json` に移す。
- `HEALTHCHECK` と `STOPSIGNAL` は空にする。runner イメージの `HEALTHCHECK` を残すと、Docker が統合イメージのコンテナで runner のヘルスチェックを実行するためである。init は SIGTERM と SIGINT で停止の処理に入るので、runner イメージの `STOPSIGNAL` を残すと `docker stop` で init が止まらないためである。
- `ENV` と `WORKDIR` は runner イメージのものを引き継ぐ。
- `EXPOSE` は、runner イメージと全サービスのイメージのものを合わせる。
- ラベル `io.ocicompose.services`（サービス名の一覧）と `io.ocicompose.version`（ビルドした ocicompose のバージョン）を付ける。
- 値なしの変数（「起動時の環境変数」を参照）を持つサービスごとに、ラベル `io.ocicompose.runtime-env.<サービス名>`（変数の名前をカンマでつないだ文字列）を付ける。runner イメージのラベルのうち `io.ocicompose.runtime-env.` で始まるものは消す。この接頭辞は ocicompose が統合イメージのサービスに使う名前であり、runner イメージのラベルが残ると、統合イメージにないサービスの変数の一覧として読まれるためである。

`services.json` には `schemaVersion` を持たせる。
イメージ内用バイナリと `services.json` は同じビルドで書き込むので、通常は両者の版が食い違うことはない。
`schemaVersion` は、どの版の ocicompose で作ったイメージかを調べるための情報であり、イメージ内用バイナリは自分の知らない版を読んだときにエラーで止まる。

サービスのレイヤーの中身は、入力のイメージが同じなら同じになるように作る。
レイヤーのダイジェストが変わらないので、Docker のレイヤーキャッシュが効く。
平坦化の途中で作る一時ファイルは、ビルドの作業ディレクトリの下にだけ作り、ビルドの終了時に作業ディレクトリごと消す。

## 実行時の動作

### サービスの起動

init は次の手順でサービスを起動する。

1. `services.json` を読む。
2. コンテナの `/etc/hosts` と、各サービスの rootfs の `/etc/hosts` に、全サービス名を `127.0.0.1` として書き込む。各サービスの rootfs の `/etc/resolv.conf` には、コンテナのものを複製する。コンテナの `/etc/resolv.conf` がないか読めなければ、サービスのイメージのものを残す。読めない場合は、その旨をログに出す。
3. 各サービスの rootfs に `/proc`、`/dev`、`/sys` を用意する。`CAP_SYS_ADMIN` があれば mount と bind mount で用意する。なければ `/dev` の基本的なデバイスを mknod で作り、`/proc` と `/sys` なしで続ける。同じ名前で文字デバイス以外のもの（通常のファイル、シンボリックリンク、空のディレクトリ）があれば、消してから作る。
4. `depends_on` の条件が満たされたサービスから順に、rootfs に chroot して起動する。
5. 全サービスが準備完了になったら `/run/ocicompose/ready` を作り、テストコマンドを `run` 経由で実行する。

全サービスはコンテナのネットワーク名前空間を共有する。
そのため、同じポートで待ち受けるサービスを 2 つ置くことはできない。
この制約は docs/run.md に書いてある。

準備完了を待つ時間は、環境変数 `OCICOMPOSE_READY_TIMEOUT` で変えられる（既定 180 秒）。

### 起動時の環境変数

サービスの環境変数は、ビルド時に `services.json` へ書き込んだ値が基本になる。
これに加えて、`environment` に値なしで書いた変数は、`docker run` 時にコンテナへ渡した環境変数から値を取る。

```yaml
services:
  db:
    image: mysql:8.4
    environment:
      MYSQL_DATABASE: app        # ビルド時に焼き込む
      MYSQL_ROOT_PASSWORD:       # 値なし。docker run -e で渡した値を使う
```

```sh
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -e MYSQL_ROOT_PASSWORD=secret <統合イメージ> ./it.sh
```

compose の仕様では、値なしの変数は「compose を実行したシェルから値を取る」という意味である。
ocicompose ではビルドと実行が分かれるので、これを「統合イメージを起動したときのコンテナの環境変数から値を取る」と読み替える。
この読み替えにより、パスワードなどの値をイメージに焼き込まずに済む。

値なしの変数として扱う書き方は、次の 3 つである。

- リスト形式で `=` を含まない要素（`- MYSQL_ROOT_PASSWORD`）
- マップ形式で値が null の要素（`MYSQL_ROOT_PASSWORD:`）
- `env_file` のファイル中で `=` を含まない行

docker compose は、`env_file` の `=` を含まない行も、`environment` の値なしの変数と同じくシェルから値を取る行として扱う。
そのため、ocicompose はこの行も同じ読み替えの対象にする。

マップ形式で空文字列を書いた要素（`MYSQL_ROOT_PASSWORD: ""`）と、`env_file` の `KEY=` の行は、空文字列の値として焼き込む。
`environment` に値なしで書いた変数と同じ名前の変数が `env_file` にあれば、`environment` を優先して値なしの変数とし、`env_file` の値は焼き込まない。

起動時の動作は次のとおりである。

- init は起動時にコンテナの環境変数を読み、値なしの変数のうち定義されているものを、そのサービスの環境変数に加える。ヘルスチェックのコマンドにも同じ環境変数を渡す。
- 起動時に定義されていない変数は、サービスに渡さない。サービスのイメージの `ENV` に同じ名前の変数があれば、その値が残る。
- サービスに渡すのは、値なしで書いた変数だけである。コンテナの環境変数（runner イメージの `PATH` など）をまとめてサービスに渡すことはしない。
- `exec` も同じ環境変数を使えるように、init は決まった環境変数をサービスごとに `/run/ocicompose/env/<サービス名>.json` に書く。パスワードを含みうるので、このファイルは root 所有でパーミッションを 0600 にする。

値なしの変数の名前は `services.json` の `runtimeEnv` に記録し、ビルドのログにも出す。
どの変数を起動時に変えられるかを、利用者が compose.yml とログから確かめられるようにするためである。
ビルドのログには、値なしの変数を持つサービスごとに、次の形の行を出す。

```
service db: environment variables taken from the container at startup: MYSQL_ROOT_PASSWORD, MYSQL_PASSWORD
```

統合イメージには、同じ名前の一覧をラベル `io.ocicompose.runtime-env.<サービス名>` として付ける。
起動時に渡すべき変数を、コンテナを起動せずに `docker image inspect` で確かめられるようにするためである。

init のログには、変数の名前だけを出し、値は出さない。

```
[ocicompose] db: environment variables from the container: MYSQL_ROOT_PASSWORD
[ocicompose] db: MYSQL_PASSWORD is not set in the container environment
```

`exec` は、`/run/ocicompose/env/<サービス名>.json` があればその環境変数を使う。
ファイルがない場合は、値なしの変数がないサービスなら `services.json` の環境変数を使い、値なしの変数があるサービスなら終了コード 126 で終わる。
init がファイルを書く前に `exec` を実行した場合に、値なしの変数を欠いたままコマンドを実行しないためである。

初期状態を `docker commit` で焼き込むと、起動時に渡した値が 2 か所でイメージに入る。

- `/run/ocicompose/env/` のファイルとその中の値。init は起動のたびにこのディレクトリを作り直すので、焼き込んだイメージを起動したときに古いファイルの値を使うことはない。
- イメージの設定の `Env`。`docker commit` は、`docker run -e` で渡した値をコンテナの設定から新しいイメージの `Env` に引き継ぐ。焼き込んだイメージを起動すると、`-e` を付けなくても、この値がコンテナの環境変数として定義される。

`docker commit` が `-e` の値を `Env` に引き継ぐので、`/run/ocicompose/env/` を tmpfs にしても、値はイメージに残る。
値はイメージの中に平文で残るので、焼き込んだイメージをレジストリに push する場合は注意が要る。

`--no-bake-env` を付けると、`environment` と `env_file` に書いたすべての変数を値なしとして扱い、値を焼き込まない。
パスワードなどの値を書いた docker compose 向けの compose.yml を、書き換えずに、値をイメージに入れずにビルドするためである。
ビルドのログの行とラベルには、書いたすべての変数の名前が出るので、起動時に渡すべき変数をこれまでと同じ方法で確かめられる。
変数の扱いは次のとおりである。

- 空文字列の値（`KEY: ""`、`- KEY=`、`env_file` の `KEY=`）も捨てる。起動時に `-e KEY=` で渡さなければ、サービスに `KEY` は渡らない。
- サービスのイメージの `ENV` は、compose.yml ではなくイメージの設定であり、`PATH` など起動に要る値を含むので、焼き込む。同じ名前の変数を compose.yml に書いていて、起動時に定義されていなければ、イメージの値が残る。compose.yml に書いた値は使わない。
- runner イメージの `ENV` にある変数と、`PATH`、`HOSTNAME`、`HOME`（tty を割り当てた場合は `TERM` も）は、`-e` で渡さなくても起動時に定義されている。compose.yml にこれらの変数を書いたサービスには、その値が渡る。値は、runner イメージの `ENV` にあればその値であり、なければ Docker と runc が加える値である。`--no-bake-env` を付けずに値なしで書いた変数も、同じ扱いである。
- `env_file` のファイルは、変数の名前を得るために読む。ファイルがない場合や中身の誤りの扱いは変わらない。`required: false` で存在しなかったファイルの変数は、名前が分からないので、起動時に渡してもサービスに渡らない。

値なしの変数の扱いは、`--interpolate` による変数展開の有無によらない。
`MYSQL_ROOT_PASSWORD: ${MYSQL_ROOT_PASSWORD}` と書いて `--interpolate` を付ければ、ビルド時の値を焼き込む。
`MYSQL_ROOT_PASSWORD:` と値なしで書けば、起動時の値を使う。
`--no-bake-env` を付ければ、`${MYSQL_ROOT_PASSWORD}` と書いても値を焼き込まず、起動時の値を使う（「変数展開」を参照）。

公式の mysql イメージは、`MYSQL_ROOT_PASSWORD` などをデータディレクトリの初回の初期化でだけ使う。
そのため、初期状態を焼き込んだイメージ（「初期状態の焼き込み」を参照）では、起動時に値を変えても効果がない。
この点は docs/run.md に書いてある。

### 停止

init は、SIGTERM か SIGINT を受け取るか、テストコマンドが終了するか、サービスが異常終了したときに、停止の処理に入る。
停止の処理は、次の順に進む。

1. 実行中のヘルスチェックのプロセスグループに SIGKILL を送る。
2. テストコマンドが動いていれば、そのプロセスグループに SIGTERM を送り、終わるまで待つ。
3. 動いているサービスのうち、動いているほかのサービスから `depends_on` で依存されていないものに SIGTERM を送る。サービスが終わるたびに選び直す。これにより、サービスは `depends_on` の逆順に止まる。依存される側（DB など）が先に止まると、依存する側がエラーを出して終わることがあるからである。
4. 停止の処理に入ってから待ち時間を過ぎても 2 と 3 が終わらなければ、残っているテストコマンドとサービスのすべてのプロセスグループに SIGKILL を送る。SIGTERM をまだ送っていないサービスにも送る。

待ち時間は、手順全体で 1 つである。
既定は 8 秒で、環境変数 `OCICOMPOSE_STOP_TIMEOUT` で変えられる。
値の書き方は `OCICOMPOSE_READY_TIMEOUT` と同じで、Go の `time.ParseDuration` の書式（例：`8s`、`500ms`）の正の値である。
既定を 10 秒より短くしたのは、Docker Engine の `docker stop` の既定の猶予が 10 秒であり、init の待ち時間がそれより長いと、init が SIGKILL を送る前に Docker がコンテナごと強制終了するからである。
手順ごとに待ち時間を設けないのも、その合計が `docker stop` の猶予を超えないようにするためである。

`docker stop -t` で猶予を延ばす場合は、`OCICOMPOSE_STOP_TIMEOUT` も、その猶予より短い範囲で延ばす。
`docker stop` の既定の猶予が init の待ち時間より短い環境では、`-t` で猶予を明示しないと、init の停止の処理が最後まで動かない。
Docker Desktop がこれに当たることと、その場合の指定の仕方は、[run.md の「`docker stop` の猶予との関係」](run.md#docker-stop-の猶予との関係)にある。

テストコマンドが SIGTERM を無視すると、2 で待ち時間を使い切るので、サービスは SIGTERM を受け取らずに 4 の SIGKILL で止まる。
サービスより先にテストコマンドを止めることを優先し、この動作を受け入れる。
停止の処理に入ったあとに受け取った SIGTERM と SIGINT は無視する。

### 初期状態の焼き込み

マイグレーションと seed を流したあとのコンテナを `docker commit` すると、初期化済みの状態を持つイメージを作れる。
専用のサブコマンドは設けない。
`docker commit` を使う手順と、準備完了までの時間の実測値は、[run.md の「初期状態の焼き込み」](run.md#初期状態の焼き込み)にある。

焼き込むコンテナを `-e OCICOMPOSE_USER=...` を付けて起動した場合は、次のように値を空にする。
空にしないと、焼き込んだイメージを使う全員のテストコマンドが、焼き込んだ人の uid で動く。

```
docker commit --change 'ENV OCICOMPOSE_USER=' <コンテナ> <イメージ>
```

## runner イメージ

### 役割

runner イメージは、統合イメージの `/` になるイメージである。
テストコマンドは、このイメージの rootfs 上で、このイメージの `PATH`、`ENV`、`WORKDIR` を使って動く。
したがって runner イメージには、テストコマンドが必要とするもの（JDK やビルドツール、DB のクライアント、シェルなど）をすべて入れておく必要がある。
サービスのイメージに入っているコマンド（`mysql` や `redis-cli` など）は、サービスの rootfs の中にあり、テストコマンドからは使えない。

`x-ocicompose.base` を省略すると、`/` は空になる。
この場合、テストコマンドは実行できないので、統合イメージを常駐させ、ホストから公開ポートを通じて接続する使い方だけになる。

### 要件

runner イメージに求める条件は次のとおりである。
ビルド時に確かめられるものは、ocicompose がビルド時に検査してエラーまたは警告にする。

| 条件 | 理由 | ビルド時の検査 |
|---|---|---|
| アーキテクチャが `--platform` と一致する | 一致しないと、テストコマンドが exec format error で失敗する | する（エラー） |
| `/svc`、`/.ocicompose`、`/oc` を、空のディレクトリ以外の形で持たない | 統合イメージがこれらのパスにサービス、init、init へのシンボリックリンクを置くため。`/svc` と `/.ocicompose` は、ファイルかシンボリックリンクがあると、サービスのレイヤーなどを書けないか別の場所に書き、中身のあるディレクトリがあると中身が混ざる。`/oc` は、runner イメージのものが置き換わって使えなくなる。空のディレクトリは、置き換わっても失うものがないので許す | する（エラー） |
| テストコマンドのユーザー（`x-ocicompose.user`、なければ runner イメージの `USER`）を、runner イメージの `/etc/passwd` と `/etc/group` で解決できる | init が起動時に同じ解決をし、失敗するとサービスを起動せずに終わるため。数値の uid が `/etc/passwd` にないことは許す | する（エラー） |
| テストコマンドに必要なコマンドとライブラリが入っている | テストコマンドは runner の rootfs 上だけで動くため | しない |
| `ENTRYPOINT` と `CMD` に頼らない | 統合イメージでは init に置き換わり、runner イメージの値は使われない | `ENTRYPOINT` が空でなければ警告する。`CMD` は警告しない。公式イメージの多くが、既定のコマンドとして `CMD` にシェルや REPL を設定しているためである |

検査は、runner イメージを取得した直後、サービスのイメージを取得する前に行う。
パスとユーザーの検査では、runner イメージの全レイヤーを whiteout を適用して重ねた、最終的なファイルシステムを見る。
下のレイヤーに `/svc` があっても、上のレイヤーで消していればエラーにしない。
終了コードは、テストコマンドのユーザーを解決できない場合は 2（`x-ocicompose.user` で直せるため）、それ以外のエラーは 1 である。
`ENTRYPOINT` の警告は、`--strict` を付けてもエラーにしない。
`--strict` の対象は compose ファイルの警告であり、この警告の原因は runner イメージにあって compose ファイルでは消せないためである。

`x-ocicompose.base` を省略した場合は、空の rootfs に対してユーザーだけを検査する。
名前のユーザーはエラーになり、数値のユーザーは通る。

検査するのは、ビルド時に決まるユーザーだけである。
`docker run` 時に `OCICOMPOSE_USER` で上書きする予定があっても、`OCICOMPOSE_USER` を省略した起動ではビルド時のユーザーを使うので、検査は省かない。

ocicompose が作った統合イメージは、runner イメージには使わない。
統合イメージは中身のある `/svc` と `/.ocicompose`、シンボリックリンクの `/oc` を持つので、上の表の検査でエラーになる。

テストコマンドのユーザーには、一般ユーザー（uid 0 以外）を指定することを推奨する。
`run` はケーパビリティをすべて落とすが、uid 0 のままでは root が所有するファイル（各サービスのバイナリなど）を書き換えられるからである。

Linux のホストで作業ディレクトリを bind mount する場合は、テストコマンドの uid をホストのユーザーの uid と揃えないと、生成物の所有者がずれる。
macOS の Docker Desktop と colima では、ファイル共有の仕組みが所有者を変換するので、この問題は起きにくい。
uid を揃える方法は、次の「実行時にユーザーを変える」で述べる。

### 実行時にユーザーを変える

テストコマンドのユーザーは、`docker run` 時に環境変数 `OCICOMPOSE_USER` で上書きできる。
値の書き方は `x-ocicompose.user` と同じ（名前、uid、`uid:gid`）である。
空文字列は、指定しなかったものとして扱う。

```sh
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -e OCICOMPOSE_USER="$(id -u):$(id -g)" -v "$PWD":/work <統合イメージ> ./it.sh
```

テストコマンドのユーザーは、次の順で決まる。

1. `docker run` 時の `OCICOMPOSE_USER`（出所は `OCICOMPOSE_USER`）
2. `x-ocicompose.user`（出所は `image`）
3. runner イメージの `USER`（出所は `image`）
4. いずれもなければ root（ケーパビリティなし。出所は `default`）

2 と 3 は build が 1 つの値にまとめて `services.json` の `runner.user` に書くので、init は区別しない。

`OCICOMPOSE_USER` でユーザーを決めるのは init だけである。
init は、サービスを起動する前に、runner の rootfs の `/etc/passwd` と `/etc/group` でユーザーを解決する。
テストコマンドを指定しない起動でも、`docker exec` で `run` を使う場合に備えて解決する。
解決できなければ、サービスを起動せずに終わる。
uid と gid の 4294967295 は、カーネルでは -1（変更しない、または無効）を表すので、解決できない値として扱う。
補助グループは、Docker（runc）と同じく、グループを書かない指定（名前か uid）では `/etc/group` でそのユーザーをメンバーに持つグループから集め、`uid:gid` のようにグループを書いた指定では持たせない。
サービスの `user` も同じ規則で解決する。
終了コードは、出所が `OCICOMPOSE_USER` なら 2（`docker run` に渡した値の誤り）、`image` なら 1（統合イメージの設定の誤り）である。

解決したユーザーは、root 所有のファイル `/run/ocicompose/runner.json`（パーミッション 0644）に書く。
`run` は、環境変数ではなくこのファイルのユーザーに切り替える。
この方式にした理由は、権限を落とされたテストコマンドが `OCICOMPOSE_USER` を書き換えて `run` を呼び直しても、ユーザーを変えられないようにするためである。
`run` 自体にもユーザーを切り替える権限はない（ケーパビリティを落としたあとの一般ユーザーは setuid できない）ので、この仕組みは誤った設定を防ぐためのものであり、安全性を保証するものではない（「権限と安全性」の節を参照）。

`runner.json` の形式は次のとおりである。

| キー | 内容 |
|---|---|
| `source` | 指定の出所。`OCICOMPOSE_USER`、`image`、`default` のどれか |
| `spec` | 解決に使った指定。出所が `default` なら空文字列 |
| `uid`、`gid`、`groups` | 解決した uid、gid、補助グループの gid の配列 |
| `name` | `/etc/passwd` のエントリーの名前。エントリーがなければ省く |
| `home` | ホームディレクトリ。なければ省く |

指定だけでなく解決した結果を書くのは、`run` が `/etc/passwd` を読み直さないようにするためである。
uid 0 のテストコマンドは、ケーパビリティがなくても root 所有の `/etc/passwd` を書き換えられるので、読み直すとユーザーを変えられる。
`runner.json` がなければ、`run` は終了コード 126 で終わる。
`services.json` の `runner.user` で代用すると、init が `runner.json` を書く前の `run --no-wait` が、`OCICOMPOSE_USER` と違うユーザーでコマンドを実行するためである。

init は、起動の最初に、前回の実行の `runner.json`、準備完了のファイル、`/run/ocicompose/env/` を消す。
コンテナを再起動した場合と、`docker commit` で焼き込んだイメージを起動した場合に、`run` が前回のユーザーでコマンドを実行せず、`exec` が前回の起動時の環境変数でコマンドを実行しないようにするためである。

`docker exec` で `run` を呼んだ場合も、`runner.json` のユーザーに切り替える。
`docker exec -e OCICOMPOSE_USER=...` のように、init がユーザーを決めるのに使わなかった値が環境変数にあれば、`run` はその値を使わないことを標準エラー出力に警告して続ける。

#### uid が `/etc/passwd` にない場合

決まった uid が runner イメージの `/etc/passwd` になく、0 でもない場合、init は次の 2 つを行う。
指定の出所にはよらない。

- `/etc/passwd` に、その uid と gid を持つ `ocicompose` という名前のエントリーを追加する。git や ssh など、自分のユーザー名を引けないと失敗するツールがあるためである。
- そのユーザーが所有するホームディレクトリ `/run/ocicompose/home`（パーミッション 0700）を作り、`HOME` に設定する。runner イメージの `HOME`（多くは `/root`）は、一般ユーザーには書き込めないことが多いからである。すでにディレクトリがあれば、中身を残し、所有者を変える。

ホームディレクトリの中身の所有者も、そのユーザーに変える。
Docker が mount の位置までの途中に root の所有で作るディレクトリと、`docker commit` で焼き込んだイメージに残る前回の uid のファイルに、テストコマンドが書き込めるようにするためである。
ただし、ホームディレクトリの下に mount したものは、ホストのファイルなので所有者を変えない。
ホームディレクトリそのものに mount した場合は、そのディレクトリの所有者だけを変え、中身は変えない。
所有者を変えられない場合（読み込み専用の mount など）は、警告をログに出して続ける。

uid が `/etc/passwd` にある場合は、エントリーのホームディレクトリを `HOME` に設定する。
uid 0 では、`/etc/passwd` にあるかどうかによらず `HOME` を変えない。

追加するエントリーは次の形である。

```
ocicompose:x:<uid>:<gid>:ocicompose runtime user:/run/ocicompose/home:/bin/sh
```

5 番目のフィールド（GECOS）の `ocicompose runtime user` は、init が追加したことを示す目印である。
init は起動のたびに、目印のある行を除いてからユーザーを解決する。
初期状態を `docker commit` で焼き込んだイメージには、前回の起動で追加した行が残っているためである。

`docker commit` は、`-e` で渡した `OCICOMPOSE_USER` の値もイメージの `Env` に引き継ぐ（「起動時の環境変数」を参照）。
そのまま起動すると、`-e` を付けなくても、焼き込んだときのユーザーになる。
避ける方法は「初期状態の焼き込み」にある。

`/etc/passwd` は、同じディレクトリの一時ファイルに書いてから `rename` で置き換える。
`docker run -v` でホストの `/etc/passwd` を bind mount している場合に、ホストのファイルを書き換えないためである。
次の場合はエントリーを追加せず、警告をログに出して続ける。
テストコマンドはユーザー名なしで動き、`HOME` は `/run/ocicompose/home` になる。

- `/etc/passwd` を置き換えられない（bind mount、読み込み専用のファイルシステムなど）。
- `/etc/passwd` がシンボリックリンクである。
- 目印のない `ocicompose` という名前のユーザーが、runner イメージにいる。

`/etc/group` には何も追加しない。
上のツールが引くのはユーザー名だけであり、gid は runner イメージの既存のグループと重なることが多いためである。

#### `x-ocicompose.privileged` との組み合わせ

`x-ocicompose.privileged` は、`OCICOMPOSE_USER` で上書きできない。
ケーパビリティを残すかどうかはビルド時に決める設定であり、実行時の環境変数で緩められるようにすると、ビルド時の設定の意味がなくなるからである。

| `x-ocicompose.privileged` | uid | テストコマンドの状態 |
|---|---|---|
| false | すべて | ケーパビリティを持たず、`no_new_privs` が立つ |
| true | 0 以外 | ケーパビリティを持たない（カーネルが `setuid` のときに消す）。`no_new_privs` は立たない |
| true | 0 | ケーパビリティを持ち、`no_new_privs` は立たない |

`x-ocicompose.privileged` が true なら、init はそのことをログに出す。

### サンプル

[examples/runner-debian](../examples/runner-debian/README.md) に、`debian:13-slim` をベースにした runner イメージのサンプルの Dockerfile と README を置いている。
このサンプルは、[examples/mysql-redis](../examples/mysql-redis/README.md) の結合テストの例（公式の mysql と redis に接続するスクリプト）を動かすための最小構成である。
mysql と redis のクライアントを入れ、uid 1000 の一般ユーザーをテストコマンドのユーザーにする。
Java や Node.js のテストに使う場合の拡張方法と、Debian の mysql のクライアント（MariaDB のクライアント）で MySQL 8.4 に接続するときの注意は、サンプルの README にある。

## 権限と安全性

### コンテナに必要な権限

公式イメージ（mysql、redis など）を動かすには、コンテナに `CAP_SYS_ADMIN` が必要である。
各サービスの rootfs に `/proc` を mount するためである。
AppArmor が有効なホスト（Ubuntu など）では、さらに `--security-opt apparmor=unconfined` が必要になる。
SELinux が有効なホスト（macOS の podman machine など）では、`--security-opt label=disable` が必要になる。

```sh
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined -v "$PWD":/work <統合イメージ> ./it.sh
```

`/proc` を使わない自作イメージだけで構成する場合は、これらのオプションなしでも動く（mknod による代替モード）。
Podman は `CAP_MKNOD` を既定で付けないので、代替モードで `/dev` のデバイスを作るには `--cap-add MKNOD` が要る。

### テストコマンドの権限を落とす機能

`run` は、テストコマンドを実行する前に、ケーパビリティをすべて落とし、`no_new_privs` を立て、指定のユーザーに切り替える。

ただし、ocicompose はこの機能による安全性を保証しない。
`docker exec` で起動したプロセスのケーパビリティは、コンテナランタイム（runc）がコンテナの起動設定に従って付けるものであり、コンテナ内の init からは制限できないからである。
コンテナの起動設定から `CAP_SYS_ADMIN` を外せば制限できるが、そうすると公式イメージが動かない。
そのため、`docker exec` を使える者は、`run` を通さずに特権のままコマンドを実行できる。

docs/run.md と SECURITY.md は、この機能を「テストコマンドがサービスに意図せず干渉するのを防ぐための補助機能」と説明し、悪意のあるコードを閉じ込める用途には使えないと書いている。
権限を落とす処理が仕様どおりに働かない不具合は、脆弱性ではなく通常の不具合として受け付ける。

## 動作環境

| 区分 | 対象 | 扱い |
|---|---|---|
| ホスト OS | macOS（arm64、amd64）、Linux（amd64、arm64） | 正式対応 |
| コンテナランタイム | Docker Engine、Docker Desktop、colima | 正式対応。CI では Linux の Docker Engine で検証する |
| コンテナランタイム | Podman、rootless Docker、OrbStack など | 非保証。`-o` で書き出した tar を読み込めば動く可能性がある |
| セキュリティモジュール | AppArmor | `--security-opt apparmor=unconfined` で動作することを確かめている |
| セキュリティモジュール | SELinux | 非保証。mount が拒否される。macOS の podman machine では、`--security-opt label=disable` を付けると拒否されないことを確かめた |

`build` はホストで動き、`init` などはコンテナ内（Linux）でだけ動く。
macOS のホストでは、Linux コンテナを動かす環境（Docker Desktop か colima）が別に必要である。

Docker のバージョンは、CI（GitHub Actions の Ubuntu ランナー）に入っている版だけを正式対応とする。
リリースのたびに、そのリリースの CI で検証した Docker Engine の版を README と CHANGELOG に記載する。
それより古い版と新しい版は非保証とする。
ocicompose が使う docker CLI の機能のうち、次の 2 つは Docker Engine の版によって使えない。

- `docker save --platform`：Docker Engine 28.0（API 1.48）以降が要る。ローカルの Docker からイメージを読むときに使う。
  API の版は `docker version` で調べ、1.48 より古いデーモン（Docker Engine 27 以前と、Docker 互換 API が 1.44 以下の Podman）では `--platform` を付けずに読む。
  この場合は、ローカルに対象のプラットフォームのイメージがあっても、ホストと異なるものは読めないことがある。読んだイメージのプラットフォームが対象と異なれば、エラーにする。
- `docker image inspect --platform`：Docker Engine 28.1（API 1.49）以降が要る。ローカルのイメージについて Docker が既定で返すプラットフォームが、`--platform` の対象と異なるときにだけ使う。

これらの版以降なら動くと見込んでいるが、確かめるのは CI の版だけである。
ランナーの更新で Docker の版が上がったときは、次のリリースで記載を改める。

## 配布

### リリース成果物

リリースのワークフロー（`.github/workflows/release.yml`）をタグを指定して手動で開始すると、GitHub Actions が GoReleaser でビルドし、GitHub Releases に次のファイルを公開する。
タグの push では動かさない。

- `ocicompose_<version>_<os>_<arch>.tar.gz`（darwin と linux の amd64、arm64 の 4 種類）
- `checksums.txt`
- `packslip.sigstore.json`（packslip に対応する場合）

バージョン番号は `yyyy.mm.patch` の形式にする。

- `yyyy` は西暦の 4 桁、`mm` は月の 2 桁（1 月は `01`）、`patch` は同じ年月のリリースの連番である。
- `patch` は 1 から始め、月が変わったら 1 に戻す。例：`2027.01.1`、`2027.01.2`、`2027.02.1`。
- 年月はタグを作る日の日本時間で決める。
- タグの名前はバージョン番号そのものとし、`v` を付けない。Go のツールは `v` で始まるタグをモジュールのバージョンとして扱い、`v2027.01.1` は major が 2 以上なのでモジュールのパスに `/v2027` を要求するためである。`go install` には対応しないので、Go のツールにタグを読ませる理由もない。
- 形式は正規表現 `^[0-9]{4}\.(0[1-9]|1[0-2])\.[1-9][0-9]*$` で検査する。
- CHANGELOG.md のリリースの見出しは `## <バージョン>`（例：`## 2027.01.1`）とする。

この形式は先頭に 0 のある `01` を含むので、semver としては正しくない。
GoReleaser はタグを厳密でない semver の解析で読むので受け付け、`{{ .Version }}` は `2027.01.1` のまま 0 を保つ。

リリースのワークフローは入力を持たず、開始するときに選んだ ref の種類で動作を分ける。

- ブランチを選ぶと、`snapshot` のジョブが公開せずに成果物を作り、検査する。ワークフローと `.goreleaser.yaml` を、公開せずに GitHub のランナーで確かめるためである。
- タグを選ぶと、`release` のジョブが次を検査し、すべて満たせば公開する。タグの名前が上の形式に合うこと、タグのコミットが `main` から辿れること、CHANGELOG.md にそのバージョンの見出しがあることである。リリースノートには、CHANGELOG.md のそのバージョンの節を使う。

リリースは、GitHub の immutable releases を有効にしたリポジトリで行う。
公開したリリースのアセットとタグは変えられず、消せない。
公開の時点で GitHub が release attestation を作るので、利用者は `gh release verify <タグ>` と `gh release verify-asset <タグ> <ファイル>` でリリースとファイルを確かめられる。
公開の後にアセットを足せないので、GoReleaser は draft のリリースにすべてのアセットを上げてから公開する。
公開した後に成果物の誤りが見つかったら、そのリリースは直せないので、次の `patch` の番号でリリースし直す。

ビルドの順序は次のとおりである。

1. イメージ内用バイナリを linux/amd64 と linux/arm64 向けにビルドする（`CGO_ENABLED=0` で静的リンク）。
2. 1 のバイナリを `go:embed` で埋め込んで、ホスト用 CLI を 4 種類のプラットフォーム向けにビルドする。

`go install` でのインストールには対応しない。
ホスト用 CLI のビルドに、事前にビルドしたイメージ内用バイナリが必要だからである。
ソースからビルドする手順は `make` で提供する。

### mise でのインストール

利用者は、mise の github バックエンドでインストールする。

```sh
mise use github:Yasushi/ocicompose
```

packslip に対応する場合は、リリースのワークフローに `jdx/packslip` の GitHub Action を加え、`packslip.sigstore.json` を生成して公開する。
この Action は、成果物のチェックサムとビルドの来歴を記録したマニフェストを、ワークフローの OIDC の身元で sigstore により署名する。
署名鍵の作成と保管は不要である。
利用者は次のコマンドでインストールし、mise が署名を検証する。

```sh
mise use packslip:Yasushi/ocicompose
```

Action に渡す入力（成果物の glob、`bin` の名前）と必要な権限（`contents: write`、`id-token: write`、`attestations: write`）は、packslip の公開手順に従う。
packslip への対応は、GitHub Releases での配布ができてから追加する。

## リポジトリの構成

```
.
├── cmd/
│   ├── ocicompose/       ホスト用 CLI
│   └── ocicompose-init/  イメージ内用バイナリ（統合イメージには ocicompose の名前で置く）
├── internal/
│   ├── compose/          compose ファイルと env_file の解析、変数展開、未対応項目の警告
│   ├── image/            イメージの取得、平坦化、bind の焼き込み、統合イメージの組み立て
│   ├── spec/             services.json と runner.json などの型、統合イメージの中のパス（両バイナリで共有）
│   ├── supervisor/       init の本体（Linux 固有の処理は supervisor_linux.go）
│   ├── runner/           run、wait、exec の本体（Linux 固有の処理は runner_linux.go）
│   ├── rootfs/           chroot 先での PATH の解決、ユーザーの解決
│   ├── embedded/         イメージ内用バイナリの埋め込み
│   └── version/          バージョン文字列（両バイナリで共有）
├── examples/
│   ├── runner-debian/    runner イメージのサンプル
│   └── mysql-redis/      公式の mysql と redis を使う結合テストの例
├── e2e/                  E2E テスト（ビルドタグ e2e）
│   └── testdata/         E2E テストの入力（compose ファイル、check.sh など）
├── tools/
│   └── checkdist/        リリースの成果物の検査（make snapshot と release.yml が使う）
├── docs/
│   ├── design.md         この文書
│   ├── background.md     背景と起動方式の比較
│   ├── runner.md         runner イメージの作り方
│   ├── compose.md        compose の対応範囲とビルドのオプション
│   └── run.md            統合イメージの起動と初期状態の焼き込み
├── issues/               issue の Markdown ファイル
├── .github/
│   ├── ISSUE_TEMPLATE/   issue のフォーム（不具合の報告、機能の要望）
│   ├── workflows/
│   │   ├── ci.yml        手動で開始する CI
│   │   └── release.yml   手動で開始するリリース
│   └── dependabot.yml    Dependabot の設定
├── .editorconfig
├── .gitignore
├── .golangci.yml         golangci-lint の設定
├── .goreleaser.yaml      GoReleaser の設定
├── mise.toml             開発ツールの版
├── go.mod
├── go.sum
├── Makefile
├── LICENSE
├── README.md
├── CONTRIBUTING.md
├── SECURITY.md
├── CHANGELOG.md
├── CODEBASE.md           開発環境、ビルド手順、コードの配置の約束
├── AGENTS.md             コーディングエージェント向けの規約
└── CLAUDE.md             コーディングエージェント向けの規約（AGENTS.md と同じ）
```

### OSS としての付帯ファイル

| ファイル | 内容 |
|---|---|
| LICENSE | Apache License 2.0 の全文 |
| README.md | 概要、インストール、最初の例、必要な起動オプション、制約、文書への案内 |
| CONTRIBUTING.md | 受け付けるもの（issue）と受け付けないもの（コードの提供、外部からのプルリクエスト）、issue の書き方 |
| SECURITY.md | 安全性を保証しない範囲（「権限と安全性」の節の内容）と、不具合の報告先 |
| CHANGELOG.md | リリースごとの変更点。各変更を UPDATE（後方互換がある変更）、ADD（後方互換がある追加）、CHANGE（後方互換のない変更）、FIX（バグ修正）のどれかに分類し、リリース前の変更は `## develop` の見出しの下に書く |
| .github/ISSUE_TEMPLATE | 不具合の報告（`ocicompose info` の出力を貼る「環境」、実行した `ocicompose build` のコマンド、統合イメージの起動のコマンド、compose.yml、起きたこと、期待した動作、ログの欄）と機能の要望のフォーム。`config.yml` で白紙の issue を許し、脆弱性は非公開の脆弱性報告に案内する |
| .github/workflows/ci.yml | 手動で開始する CI（「テストと CI」を参照） |
| .github/workflows/release.yml | 手動で開始するリリース（「リリース成果物」を参照） |
| .github/dependabot.yml | Dependabot の設定 |

依存ライブラリの更新は Dependabot で追う。
`go.mod` の依存と GitHub Actions のアクションを週 1 回確かめ、それぞれの更新を 1 つの PR にまとめる。
Dependabot の PR でも CI は自動で動かないので、PR ごとに手動で開始して確かめる。
公開された直後の版を取り込まないように、`cooldown` で 7 日待つ。

## テストと CI

| 種類 | 対象 | 実行環境 |
|---|---|---|
| 単体テスト | compose の解析、`shellSplit`、`env_file` の読み込み、変数展開の有効と無効（無効時の警告を含む）、bind の判定（短い書式と長い書式）、PATH とユーザーの解決、平坦化（whiteout、ハードリンク）、レイヤーを重ねた結果の読み出し | macOS と Linux |
| 結合テスト | 統合イメージの組み立て結果（レイヤーの中身、設定、ラベル、焼き込みのレイヤーの opaque whiteout と所有者）、runner イメージの検査のエラーと警告 | macOS と Linux。Docker なしで、`docker-archive:` の入力を使う |
| E2E テスト | 公式の mysql と redis を使った起動、`--bake-binds` で焼き込んだ初期化スクリプト（`/docker-entrypoint-initdb.d`）の実行、`docker run -e` で渡した値なしの変数の受け渡し（サービス、ヘルスチェック、`exec`）、`--no-bake-env` で焼き込まなかった変数の受け渡し、テストコマンドの終了コード、権限を落とす処理の確認、代替モード、停止処理、`healthcheck.retries` による unhealthy での終了、`--pull` の値ごとのイメージの取得元、docker compose がビルドしたイメージの使用、古い API のデーモンからのイメージの取得、`OCICOMPOSE_USER` によるユーザーの上書き、`/oc` からの呼び出し、`info` の出力 | GitHub Actions の Ubuntu ランナー（amd64、arm64）。Docker Engine を使う。手元では Docker で `make e2e` を実行する |

E2E テストでは `e2e/testdata/check.sh` で、権限を落としたテストコマンドの uid、CapEff、CapBnd、NoNewPrivs、mount の可否、ほかのサービスのファイルへの書き込みの可否、ほかのサービスへのシグナルの可否を確かめる。
mknod による代替モードは `/proc` を使わない busybox のサービスで確かめる。
macOS のホストでの E2E テストは CI に含めず、リリース前に手動で確かめる。
GitHub Actions の Apple Silicon の macOS ランナーは入れ子の仮想化に対応しておらず、Docker を動かせないからである。
macOS 上で確かめる対象は `build` の動作（イメージの取得、平坦化、`--load`）であり、コンテナ内の動作は Linux の E2E テストと変わらない。

静的解析には、Go のコードに golangci-lint を、GitHub Actions のワークフローと dependabot.yml に arbitre を使う。

CI は GitHub Actions のワークフロー（`.github/workflows/ci.yml`）で、手動で開始したときだけ動かす。
push、プルリクエスト、merge では自動で動かさない。
リポジトリが private だった間、ランナーの利用がアカウントの利用枠から引かれたので、確かめたいときだけ消費するために手動にした。
2027-01-01 に public にしてからは標準のランナーを無料で使えるので、自動で動かすことを issue 0035 で扱う。
1 回の開始で、`ubuntu-26.04` と `macos-26` での `make check` と `make build` を行い、それが成功したら `ubuntu-26.04` と `ubuntu-26.04-arm` での `make e2e` を行う。
CI の結果は必須のステータスチェックにしない。
開始しない限り結果が付かず、マージできなくなるためである。
