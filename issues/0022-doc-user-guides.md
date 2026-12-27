# 利用者向けの文書を docs に書く

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/doc-user-guides
- Polished: 2026-12-27
- Refreshed: 2026-12-27

## 前提となる issue

- `0007`（完了 2026-11-20）: docs/run.md に書く init の起動の手順、代替モード、`OCICOMPOSE_READY_TIMEOUT` を確定させるため。
- `0008`（完了 2026-11-20）: docs/run.md に書く `wait`、`run`、`exec` の挙動と終了コードを確定させるため。
- `0010`（完了 2026-11-22）: docs/run.md に書く停止の処理と `OCICOMPOSE_STOP_TIMEOUT` を確定させるため。
- `0011`（完了 2026-11-22）: docs/compose.md に書く未対応の項目の警告と `--strict` を確定させるため。
- `0013`（完了 2026-11-24）: docs/compose.md に書く `env_file` の扱いを確定させるため。
- `0014`（完了 2026-11-30）: docs/compose.md に書く `healthcheck.retries` の扱いを確定させるため。
- `0015`（完了 2026-12-04）: docs/compose.md と docs/run.md に書く値なしの `environment` の扱いを確定させるため。
- `0016`（open）: docs/compose.md に書く `--interpolate` と `--env-file` を確定させるため。
- `0017`（open）: docs/compose.md に書く `--bake-binds` を確定させるため。
- `0018`（open）: docs/compose.md に書く `--pull` と、ローカルの Docker から先に探す動作を確定させるため。
- `0019`（open）: docs/runner.md に書く `OCICOMPOSE_USER` を確定させるため。
- `0020`（open）: docs/runner.md に書く runner イメージの検査のエラーと警告を確定させるため。
- `0021`（open）: README.md を作るため。この issue は、README.md の文書を案内する節に利用者向けの文書を加え、docs/design.md への案内を利用者向けの文書への案内に変える。

## 関連 issue

- `0009`（完了 2026-11-22）: `examples/runner-debian/README.md` に、Java と Node.js のテストに使う場合の拡張の方法と、bind mount したファイルの所有者と uid を書いた。docs/runner.md との分担を、この issue の設計方針で決める。
- `0026`（open）: docker compose 用の compose ファイルを書き換えずに流用する方法の検討。結論によっては、docs/compose.md に書く未対応の項目の扱いや `x-ocicompose` の渡し方が変わる。0026 の結論がこの issue の着手より前に出れば、0026 がこの issue を polish して流用の手順を加える。後に出れば、結論を実装する issue が docs/compose.md を更新する。
- `0027`（open）: `--no-bake-env`。この issue より先に完了していれば、docs/compose.md に書く。後に完了するなら、0027 が docs/compose.md を更新する。前提にしないのは、0027 が Low であり、利用者向けの文書を 0027 の完了まで待たせないためである。

## 目的

docs/design.md の「リポジトリの構成」にある利用者向けの文書を書く。
docs/design.md は実装の設計を定める文書であり、試作との違いや内部の構造を含む。
利用者が ocicompose を使うのに要る挙動、手順、制約を、設計書を読まずに分かる形でまとめる。
docs/design.md が「文書に明記する」「文書で案内する」とした事項を、利用者向けの文書で満たす。

## 優先度根拠

利用者向けの文書は、リポジトリを OSS として公開するのに要る（公開の前提である）。
ここでいう公開は、リリース（0023）ではなくリポジトリの公開を指す。
0021 は、リポジトリを公開したときに利用者がリポジトリの中の文書だけで使い方を知れるようにすることを目的としている。
0023 は優先度根拠で「公開の前提だが、機能がそろうまでリリースはしない」として、公開とリリースを分けている。
ただし、機能の実装がそろってから書くほうが正確になる。
前提の issue がすべて完了するまで着手しない。

## 現状

文書：

- docs/ には design.md だけがある。
- README.md、LICENSE、CONTRIBUTING.md、SECURITY.md はない（0021 で作る）。
- docs/design.md の「リポジトリの構成」は、docs/ に `background.md`（起動方式の比較）、`runner.md`（runner イメージの作り方）、`compose.md`（compose の対応範囲）を置くとしている。この 3 つに、統合イメージの起動の仕方を書く文書はない。
- docs/design.md の「目的と位置づけ」は、ほかの方式（Docker-in-Docker、Pod 型、proot など）との比較が試作に付属する方式比較表にあるとし、その比較を docs/background.md として文書化するとしている。比較表（`poc/静的composeの起動方式比較 - 起動方式の比較.csv`）はリポジトリに含めていない。CODEBASE.md も「試作（`poc/`）はリポジトリに含めていない」としている。比較表の中身は、リポジトリ、issue、docs のどこにも転記されていない。
- docs/design.md が利用者向けの文書に書くとした事項は次のとおりである（節の名前で示す）。
  - 「イメージ内用バイナリ」：`exec` はデバッグ用の機能であり、テストコマンドに使わせないこと。
  - 「変数展開」：展開した値が統合イメージに平文で残ること。
  - 「bind の焼き込み」：ホストの認証情報も焼き込まれうること。
  - 「サービスの起動」：全サービスがネットワーク名前空間を共有するので、同じポートで待ち受けるサービスを 2 つ置けないこと。
  - 「起動時の環境変数」：公式の mysql は `MYSQL_ROOT_PASSWORD` などを初回の初期化でだけ使うので、初期状態を焼き込んだイメージでは起動時に値を変えても効果がないこと。
  - 「初期状態の焼き込み」：専用のサブコマンドは設けず、`docker commit` を使う手順を文書で案内すること。試作では準備完了までの時間が約 8.2 秒から 1.2〜2.5 秒に縮んだこと。
  - 「テストコマンドの権限を落とす機能」：この機能を補助機能と説明し、悪意のあるコードを閉じ込める用途には使えないこと（文書と SECURITY.md）。
- docs/design.md の「サンプル」は、Java や Node.js のテストに使う場合の拡張方法をサンプルの README で説明するとしている。

examples：

- `examples/runner-debian/README.md` は、イメージのビルドと `x-ocicompose.base` での指定、Dockerfile の構成、MariaDB のクライアントで MySQL 8.4 に接続する方法、Java と Node.js の Dockerfile の例、bind mount したファイルの所有者と uid を書いている。uid を揃える方法は `useradd --uid` だけで、`OCICOMPOSE_USER` に触れていない。runner イメージの要件の参照先は「docs/design.md の「runner イメージ」の節」である。
- `examples/mysql-redis/README.md` は、runner イメージのビルド、`ocicompose build -f examples/mysql-redis/compose.yml -t mysql-redis-it --load`、`docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined -v "$PWD/examples/mysql-redis:/work" mysql-redis-it ./it.sh` の手順を書いている。同じ経路を `e2e/e2e_test.go` の `TestMySQLRedis` が確かめている。
- `examples/mysql-redis/compose.yml` は `MYSQL_ROOT_PASSWORD: root` のように値を書いており、値なしの `environment` の例はない。値なしの変数の E2E テストは `e2e/testdata/runtime-env/compose.yml`（busybox）で行っている。

実装（2026-12-20 時点）：

- `cmd/ocicompose/build.go` の `buildUsage` が示す `build` のオプションは、`-f`、`-t`、`--load`、`-o`、`--platform`、`--strict` である。`--pull`（0018）、`--interpolate` と `--env-file`（0016）、`--bake-binds`（0017）、`--no-bake-env`（0027）は未実装である。`buildUsage` は、オプションとは別の `Environment:` の欄に、環境変数 `OCICOMPOSE_INIT_BINARY`（埋め込んだイメージ内用バイナリの代わりに使うファイル）を表示する。イメージ内用バイナリを埋め込まずにビルドした ocicompose で `build` を実行すると、`loadInitBinary` のエラーも、`make build` でビルドするか `OCICOMPOSE_INIT_BINARY` を設定するよう案内する。docs/design.md の「ホスト用 CLI」と `envInitBinary` のコメントは、この変数を開発者向けの「隠しオプション」と呼んでいるが、使い方の表示から隠れてはいない。
- `internal/compose/compose.go` は、未対応のキーを警告して無視し、`version`、`ports`、`networks`、`build` の警告には代わりの方法か削除してよいことを添える。たとえば `ports` には `the integrated image inherits EXPOSE from each image, so publish ports with "docker run -P" or "-p"` を添える。`profiles` も警告して無視するので、`profiles` を書いたサービスも統合イメージに入る。
- `cmd/ocicompose-init/main.go` の `usage` は、`init`、`wait`、`run`、`exec`、`version` を示し、`exec` に `debug only; do not use for test commands` と添えている。
- `OCICOMPOSE_USER`（0019）と runner イメージの検査（0020）は未実装である。
- `internal/supervisor/supervisor_linux.go` の `prepare` は、起動のたびに `/run/ocicompose/ready` を消し、`writeServiceEnvs` が `/run/ocicompose/env/` を作り直す。どちらも、`docker commit` で焼き込んだイメージに前回の実行のファイルが残っている場合に備えたものである。
- `internal/supervisor/supervisor_linux.go` の `killRemaining` は、停止の処理の待ち時間（`OCICOMPOSE_STOP_TIMEOUT`、既定 8 秒）を過ぎると `stop timeout <時間> exceeded` と、SIGKILL を送ったテストコマンドとサービスごとに `<名前>: SIGKILL` をログに出す。
- `internal/image/assemble.go` の `Assemble` は、runner イメージの設定を複製して統合イメージの設定を作る。サービスのイメージの `VOLUME` は統合イメージに引き継がない。runner イメージの `VOLUME` は残る。

`docker commit` の挙動（moby v28.5.2 の `daemon/commit.go` のソースで確かめた）：

- 新しいイメージの設定は、コンテナの設定（`docker run` の引数で決まった `Cmd`、`-e` で渡した値を含む `Env`、ラベル）に `--change` を適用したものである。統合イメージは `ENTRYPOINT` を持つので、`--change` で `CMD` を変えなければ、`docker run` に渡したテストコマンドが新しいイメージの `CMD` になる。
- 0015 の手動の確認で、`docker run -e` で渡した値が `Config.Env` と `/run/ocicompose/env/<サービス名>.json` に残ることを確かめている（issues/closed/0015-add-runtime-env.md の「解決方法」）。

## 設計方針

### 利用者向けの 4 つの文書と対象の場面

利用者向けの文書を次の 4 つにする。
docs/design.md の「リポジトリの構成」にある 3 つに、統合イメージの起動の仕方を書く `docs/run.md` を加える。

| 文書 | 対象の場面 | 内容 |
|---|---|---|
| `docs/background.md` | ocicompose を使うかを決める | 解く問題、ほかの方式との比較、この方式の制約 |
| `docs/compose.md` | 統合イメージを作る（`ocicompose build`） | `build` のオプション、compose の対応範囲、統合イメージに残る値 |
| `docs/runner.md` | runner イメージを作る | runner イメージの役割と要件、テストコマンドのユーザー |
| `docs/run.md` | 統合イメージを起動する（`docker run`） | 起動のオプション、終了コード、環境変数、常駐させる使い方、停止、権限を落とす機能、初期状態の焼き込み |

- `docs/run.md` を加える理由は、起動時の挙動（終了コード、`OCICOMPOSE_READY_TIMEOUT`、`OCICOMPOSE_STOP_TIMEOUT`、`docker stop` の猶予、`wait` と `exec`）と初期状態の焼き込みが、既存の 3 つのどれの主題にも当たらないためである。docs/compose.md に入れるとビルドと起動の話が混ざり、README.md に入れると README.md が長くなる。
- 初期状態の焼き込み（`docker commit` の手順）は `docs/run.md` に置く。統合イメージを起動したコンテナを焼き込む手順であり、runner イメージの作り方（docs/runner.md）ではないためである。独立した文書にしないのは、手順が起動のオプション、終了コード、停止の処理、起動時の環境変数を前提にしており、これらの説明と同じ文書にあるほうが参照が少なくて済むためである。
- 文書の言語は日本語にする（docs/design.md の「決定事項」）。文体は docs/design.md と同じである調にする。

### docs/design.md との役割分担

- docs/design.md は、実装者に向けて、挙動とその理由、内部の構造、試作から変えた点を定める。挙動の正は docs/design.md とコードである。
- 利用者向けの文書は、利用者が使うのに要る挙動、手順、制約だけを書き、docs/design.md を読まなくても分かるように自己完結させる。docs/design.md へのリンクで説明を代えない。docs/design.md は試作（リポジトリにない `poc/`）を前提に書いた箇所を含み、利用者が読む文書として書いていないためである。
- 挙動は利用者向けの文書にも書く（重複させる）が、理由は利用者の判断に要るものだけを書く。たとえば、`--interpolate` を既定で無効にした理由（シェルの環境変数がイメージに残る）と、`healthcheck.retries` の既定値が Docker と違う理由（初期化の遅い DB が準備完了前に unhealthy になる）は書く。`services.json` の構造、chroot と mount の手順、パッケージの構成、試作との違い、「決定事項」の表の由来は書かない。
- 書くときに docs/design.md とコードの食い違いを見つけたら、コードを確かめて正しいほうに合わせる。docs/design.md が誤っていれば、docs/design.md も直す。
- 重複した記述が後の変更で食い違わないように、CODEBASE.md に規則を加える（後述の「CODEBASE.md」）。

### docs/background.md

章立てを次のとおりにする。

1. ocicompose が解く問題：起動オプションしか書けない環境（IntelliJ の Docker Run Target、GitHub Actions のジョブコンテナなど）で、イメージ 1 つと `docker run` 1 回で、ミドルウェアとテストコマンドを動かす。用途はローカル環境と CI の結合テストに限り、本番環境でサービスを動かす用途は想定しない。
2. 起動方式の比較：試作の方式比較表をもとに、Docker-in-Docker、Pod 型、proot など、比較表にある方式と ocicompose（chroot と mount による同居）を表で比べる。比較の観点と評価は比較表のとおりにし、比較表にない評価を書き足さない。材料の扱いは「判断待ち」の Q1 で決める。
3. この方式の制約：全サービスがネットワーク名前空間を共有するので同じポートで待ち受けるサービスを置けないこと、`CAP_SYS_ADMIN` が要ること、テストコマンドの権限を落とす機能は隔離を保証しないこと。詳細は docs/run.md と docs/compose.md の該当の節へリンクする。

- 数値（準備完了までの時間など）を載せる場合は、測った条件（イメージ、ホスト、Docker）を添える。条件が分からない数値は載せない。
- docs/design.md の「初期状態の焼き込み」にある試作の数値（準備完了までの時間が約 8.2 秒から 1.2〜2.5 秒に縮んだ）も、docs/run.md と同じく載せない。試作が使った自作のイメージは再現できず（docs/design.md の「リポジトリの構成」）、測った条件を添えられないためである。

### docs/compose.md

章立てを次のとおりにする。

1. `build` の書式とオプション：`buildUsage` と同じ書式を示し、オプションを表にする（`-f`、`-t`、`--load`、`-o`、`--platform`、`--pull`、`--interpolate`、`--env-file`、`--bake-binds`、`--strict`、0027 が完了していれば `--no-bake-env`）。各オプションは、詳しく書いた節へリンクする。`buildUsage` の `Environment:` の欄にある環境変数 `OCICOMPOSE_INIT_BINARY` は、オプションの表には書かない。開発者が手元でビルドしたイメージ内用バイナリを試すための変数であり（docs/design.md の「ホスト用 CLI」）、利用者が使うものではないためである。代わりに、表の下に次の 2 点を一言で書く。この変数は `-h` の表示と、イメージ内用バイナリを埋め込まずにビルドした ocicompose のエラーで利用者の目に触れるためである。
   - `Environment:` の欄の `OCICOMPOSE_INIT_BINARY` は開発者向けの変数であること。
   - `build` がイメージ内用バイナリを埋め込んでいないというエラー（`loadInitBinary` が `embedded.ErrNotEmbedded` を包んで返すもの）で終わった場合は、`make build` でビルドした ocicompose を使うこと。エラーの文言は、実際の出力から写す。
2. 対応する項目：キーごとに、扱いと docker compose との違いを表にする。次の違いは必ず書く。
   - `healthcheck` の `interval`、`timeout`、`start_period` を compose にもイメージの `HEALTHCHECK` にも書かない場合の値（2 秒、5 秒、0）が、Docker の既定（`interval` と `timeout` は 30 秒）と違うこと。
   - `healthcheck.retries` を compose にもイメージの `HEALTHCHECK` にも書かない場合に、Docker（3 回）と違って回数の上限を設けず、準備完了を待つ時間（`OCICOMPOSE_READY_TIMEOUT`、既定 180 秒）まで試し続けること。`retries` に引用符で囲んだ `"3"` を書くとエラーになること。
   - `depends_on` の `condition: service_completed_successfully` に対応しないこと。
3. 対応しない項目と代わりの方法：警告して無視すること、`--strict` でエラーになること、警告の例を示す。代わりの方法を表にする。少なくとも次を含める。
   - `ports`：`docker run -p` か `-P` で公開する。
   - `networks`：全サービスが 1 つのネットワーク名前空間を共有し、サービス名で互いに接続できる。
   - `build`：事前に `docker build` で作り、`image` で参照する（`--pull missing` ならローカルの Docker のイメージを使う）。
   - 名前付きボリュームと `tmpfs`：統合イメージはデータを永続化しない。初期化済みのデータを使いたい場合は、docs/run.md の「初期状態の焼き込み」へ案内する。
   - ホストを bind する `volumes`：`--bake-binds` で焼き込む。
   - `profiles`：無視するので、`profiles` を書いたサービスも統合イメージに入る。入れたくないサービスは compose ファイルから外す。
   - トップレベルの `version`：削除してよい。
4. イメージの参照と取得：`image` と `x-ocicompose.base` に書ける 3 種類の参照（`docker-daemon:`、`docker-archive:`、接頭辞なし）と、`--pull` の `missing`、`always`、`never`。アーキテクチャが一致しない場合のエラーと案内（`docker pull --platform` か `--pull always`）。
5. `x-ocicompose`：`base`、`user`、`privileged`。`base` と `user` の詳細は docs/runner.md へリンクする。
6. 環境変数：`environment` と `env_file` の書き方と優先順位（イメージの `ENV`、`env_file`、`environment` の順に強い）、`env_file` の書式（`format` の省略と `raw`、`required`）。値なしの変数（`environment` のリスト形式で `=` を含まない要素、`environment` のマップ形式で値が null の要素、`env_file` のファイル中で `=` を含まない行の 3 つの書き方）について、起動時のコンテナの環境変数から値を取ること、ビルドのログの行、ラベル `io.ocicompose.runtime-env.<サービス名>`。公式の mysql の `MYSQL_ROOT_PASSWORD` を値なしにして `docker run -e` で渡す例を載せる（0015 が 0022 で扱うとした例）。公式の mysql は `MYSQL_ROOT_PASSWORD` などを初回の初期化でだけ使うので、初期状態を焼き込んだイメージでは起動時に値を変えても効果がないことを書き、docs/run.md の「初期状態の焼き込み」へリンクする。0027 が完了していれば `--no-bake-env` も書く。
7. 変数展開：`--interpolate` と `--env-file`、書き方の表、変数を探す順序（`env_file` の値の展開の順序を含む）、未定義の変数の警告、`--interpolate` なしで変数の記法を書いた場合の警告、ビルドのログの `interpolated variables:` の行。既定で無効にした理由と、展開した値が統合イメージに平文で残ることを書く。`--interpolate` と値なしの変数が互いに独立していること（`${VAR}` はビルド時の値を焼き込み、値なしは起動時の値を使う）を書く。
8. bind の焼き込み：`--bake-binds` の対象（短い書式でソースが `.`、`/`、`~` で始まるものと、`type: bind`）、焼き込みの規則（ソースがなければエラー、ディレクトリはイメージの中身を隠す、所有者は root、`:ro` は無視、ソケットなどは複製しない）、ビルドのログに出るソースとターゲットの組。ホストの認証情報（`~/.aws`、`~/.ssh` など）を bind した compose ファイルに `--bake-binds` を付けると、認証情報もイメージに入ることを書く。
9. 統合イメージに残る値：利用者が意図せず値をイメージに残す経路を 1 つの表にまとめる。行は、`environment` と `env_file` に書いた値、`--interpolate` で展開した値、`--bake-binds` で焼き込んだファイル、初期状態の焼き込みで `docker run -e` に渡した値（docs/run.md へリンク）とする。列は、残る場所、ログやラベルでの確かめ方、残さない方法（値なしの変数、0027 が完了していれば `--no-bake-env`）とする。統合イメージをレジストリに push する前に確かめるよう書く。

### docs/runner.md

章立てを次のとおりにする。

1. 役割：runner イメージが統合イメージの `/` になること、テストコマンドは runner の rootfs 上で runner の `PATH`、`ENV`、`WORKDIR` を使って動くこと、サービスのイメージにあるコマンド（`mysql`、`redis-cli` など）はテストコマンドから使えないこと、`x-ocicompose.base` を省略すると `/` が空になり、テストコマンドを実行できず常駐させる使い方だけになること。
2. 要件：docs/design.md の「要件」の表の条件ごとに、ビルド時の検査（エラー、警告、検査しない）を表にする。検査のエラーと警告のメッセージは、0020 の実装の出力から写す。
3. テストコマンドのユーザー：決まる順序（`OCICOMPOSE_USER`、`x-ocicompose.user`、runner イメージの `USER`、root）、一般ユーザーを推奨する理由、指定した uid が `/etc/passwd` にない場合に `ocicompose` のエントリーと `/run/ocicompose/home` を作ること、`x-ocicompose.privileged` は `OCICOMPOSE_USER` で上書きできないこと。
4. bind mount したファイルの所有者と uid：Linux のホストで作業ディレクトリを bind mount する場合に、`-e OCICOMPOSE_USER="$(id -u):$(id -g)"` で uid を揃える方法と、`useradd --uid` で runner イメージを作る方法。macOS の Docker Desktop と colima では起きにくいこと。
5. サンプルと拡張：`examples/runner-debian/` を紹介し、Java と Node.js の例は `examples/runner-debian/README.md` へリンクする。

- Java と Node.js の拡張方法は docs/runner.md に書き写さない。docs/design.md の「サンプル」がサンプルの README で説明するとしており、0009 で `examples/runner-debian/README.md` に書いてある。Dockerfile の例を 2 か所に置くと、片方だけが更新されて食い違うためである。
- `examples/runner-debian/README.md` は次のとおり変える。
  - 「自分のテスト向けの runner イメージの作り方」の要件の参照先を、docs/design.md から docs/runner.md に変える。
  - 「bind mount したファイルの所有者と uid」の節は、docs/runner.md の 4 に移し、README には docs/runner.md へのリンクだけを残す。uid の扱いは runner イメージに共通の話であり、`OCICOMPOSE_USER` を含めて 1 か所で説明するためである。

### docs/run.md

章立てを次のとおりにする。

1. 起動のオプション：`--cap-add SYS_ADMIN` が要る理由（各サービスの rootfs に `/proc` を mount する）、AppArmor が有効なホストでの `--security-opt apparmor=unconfined`、付けない場合の代替モード（`/proc` を使わないイメージだけで動く）と init のログの案内、全サービスがネットワーク名前空間を共有するので同じポートで待ち受けるサービスを置けないこと、ポートの公開（`-p`、`-P`）。
2. テストコマンドと終了コード：`docker run` の引数がテストコマンドになること、全サービスが準備完了になってから実行すること、docs/design.md の「終了コード」の表のうち起動時に関わる行。
3. 起動時の環境変数：`OCICOMPOSE_READY_TIMEOUT`、`OCICOMPOSE_STOP_TIMEOUT`、`OCICOMPOSE_USER` を表にする（書式、既定値、誤りのときの終了コード 2）。`OCICOMPOSE_USER` の詳細は docs/runner.md へリンクする。値なしの変数を `-e` で渡すこと、渡すべき変数を `docker image inspect` でラベルから確かめる方法、init のログ（変数の名前だけを出す）を書く。
4. 常駐させて使う：テストコマンドを指定せずに `docker run -d` で起動し、ホストのテストから公開ポートで接続する使い方、`docker exec <コンテナ> /.ocicompose/ocicompose wait` で準備完了を待つ方法、`docker exec <コンテナ> /.ocicompose/ocicompose run -- <コマンド>` でテストコマンドと同じく権限を落としてコマンドを実行する方法。`exec` はサービスの rootfs の中で root のままケーパビリティを保って実行するデバッグ用の機能であり、テストコマンドに使わないこと。
5. 停止：停止の処理の順序（テストコマンド、依存する側のサービスから順にサービス、停止の処理の待ち時間を過ぎたら SIGKILL）、停止の処理の待ち時間（`OCICOMPOSE_STOP_TIMEOUT`）は `docker stop` の猶予より短くすること、Docker Desktop がデーモンの `default-stop-timeout` を 3 秒にしている場合の挙動と `docker stop -t 10`。README.md（0021）の注意は要点だけにし、詳細を docs/run.md のこの節に書く。
6. テストコマンドの権限：`run` がケーパビリティを落とし、`no_new_privs` を立て、ユーザーを切り替えること。`x-ocicompose.privileged`。この機能はテストコマンドがサービスに意図せず干渉するのを防ぐための補助機能であり、`docker exec` で特権のままコマンドを実行できるので、悪意のあるコードを閉じ込める用途には使えないこと。
7. 初期状態の焼き込み：次の小節で定める。

#### docs/run.md の初期状態の焼き込みの手順と注意

手順は次の形にする。
コマンドの細部は、実装時に実行して確かめた結果に合わせる。

```sh
# 1. マイグレーションと seed を流すコマンドをテストコマンドにして起動する。--rm は付けない
docker run --name seed --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -v "$PWD":/work <統合イメージ> ./seed.sh
# 2. 終了コードが 0 で、ログに SIGKILL がないことを確かめてから、止まったコンテナを焼き込む
docker commit --change 'CMD []' seed <焼き込んだイメージ>
docker rm seed
# 3. 焼き込んだイメージでテストを実行する
docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined \
  -v "$PWD":/work <焼き込んだイメージ> ./it.sh
```

- 動いているコンテナではなく、テストコマンドが終わって init が止まったコンテナを焼き込む。init はテストコマンドが終わるとサービスを SIGTERM で順に止めるので、DB がデータを書き終えた状態で焼き込める。動いているコンテナを `docker commit` すると、DB のファイルが書きかけの状態で入りうる。
- 焼き込む前に、`docker run` の終了コードが 0 であることと、`docker logs seed` に `SIGKILL` の行がないことを確かめるよう書く。停止の処理の待ち時間（`OCICOMPOSE_STOP_TIMEOUT`）を過ぎてサービスを SIGKILL で止めた場合は、DB が正しく終了していないためである。
- `--change 'CMD []'` を付ける。付けないと、seed のテストコマンドが焼き込んだイメージの `CMD` になり、テストコマンドを指定せずに起動したときに seed を流し直すためである。`--change 'CMD []'` で `CMD` が空にならない場合は、確かめた別の書き方に改め、理由を `## 解決方法` に書く。
- `-v` で bind mount したディレクトリと、runner イメージの `VOLUME` のパスは焼き込まれないこと、サービスのデータ（`/svc/<サービス名>/` の下）は焼き込まれることを書く。
- `docker run -e` で渡した値（値なしの変数の値と `OCICOMPOSE_*` を含む）は、焼き込んだイメージの `Env` と `/run/ocicompose/env/` のファイルに平文で残り、焼き込んだイメージを起動すると `-e` を付けなくても定義されることを書く。焼き込んだイメージをレジストリに push する場合は注意が要ることも書く。
- 公式の mysql は初期化スクリプト（`/docker-entrypoint-initdb.d`）と `MYSQL_ROOT_PASSWORD` などを、データディレクトリの初回の初期化でだけ使う。焼き込んだイメージでは、初期化スクリプトと `MYSQL_ROOT_PASSWORD` などを変えても効果がないことを書く。
- 準備完了までの時間が縮む例として、試作の数値（約 8.2 秒から 1.2〜2.5 秒）は載せない。試作が使った自作のイメージは再現できないためである（docs/design.md の「リポジトリの構成」）。実装時に `examples/mysql-redis` で測った値を、測った環境とともに載せる。

### README.md

- 0021 が作る README.md の、文書を案内する節に、4 つの文書へのリンクと、それぞれが答える問い（使うかを決める、統合イメージを作る、runner イメージを作る、統合イメージを起動する）を 1 行ずつ書く。0021 がすでにリンクを置いていれば、リンク先と説明が文書の内容と合っているかを確かめて直す。
- README.md のうち、利用者向けの文書で説明する事項を docs/design.md の節へ案内している箇所（compose の対応範囲など）は、案内先をその事項を説明する利用者向けの文書に変える。設計書そのものへの案内（今後の予定を知りたい読者向けなど）は残す。
- README.md の起動オプション、制約、`docker stop` の猶予の説明は、要点を残して詳細を docs/run.md へのリンクに変える。README.md と docs/run.md で同じ説明を 2 回書かないためである。README.md の「使い方」のコマンドのように、0021 が理由を付けて README.md に写すと決めたものは変えない。

### docs/design.md

- 「リポジトリの構成」の木の `docs/` に `run.md`（統合イメージの起動と初期状態の焼き込み）を加え、`compose.md` の説明を「compose の対応範囲とビルドのオプション」に、`background.md` の説明を「背景と起動方式の比較」に変える。
- 現状に挙げた「文書に明記する」「文書で案内する」の各箇所の文を、書いた文書の名前を含む形に改める（例：「この制約は docs/run.md に明記する」）。後の変更で、対応する利用者向けの文書を探せるようにするためである。
- 「目的と位置づけ」の比較表の記述は、「判断待ち」の Q1 の回答に合わせて改める。
- 「ホスト用 CLI」の、`OCICOMPOSE_INIT_BINARY` を「隠しオプション」と呼んでいる文を、「開発者向けの環境変数」と呼ぶ形に改める。`buildUsage` の `Environment:` の欄に表示され、使い方から隠れてはいないためである。`cmd/ocicompose/build.go` の `envInitBinary` のコメントも同じく改める。

### CODEBASE.md

- 「コードの配置」の `docs/` の行を「設計書（`design.md`）と利用者向けの文書（`background.md`、`compose.md`、`runner.md`、`run.md`）」に変える。
- 「利用者向けの文書」の節を加え、次を書く。
  - 各文書の役割（上の表）と、docs/design.md との役割分担（上の「docs/design.md との役割分担」の要点）。
  - 利用者から見える挙動（オプション、警告とエラーのメッセージ、ログの行、終了コード、環境変数、ラベル）を変える変更では、docs/design.md と合わせて、該当する利用者向けの文書と README.md を同じ PR で更新すること。issue の完了条件にも、文書の更新を含めること。この規則は、0026 と 0027 のように、この issue より後に実装する issue が文書を更新する根拠になる。
  - 文書に載せる出力（警告、ログの行、エラーのメッセージ）は、手で書かずに実際の出力から写すこと。

### CHANGELOG.md

- `## develop` の `ADD` に、利用者向けの文書を加えたことを書く（完了条件を参照）。

## 変更対象

- `docs/background.md`（新規）
- `docs/compose.md`（新規）
- `docs/runner.md`（新規）
- `docs/run.md`（新規）
- `README.md`（文書を案内する節、docs/design.md への案内の差し替え、起動オプションと停止の要点からのリンク）
- `examples/runner-debian/README.md`（要件の参照先と、uid の節の移動）
- `docs/design.md`（「リポジトリの構成」、文書に明記するとした各箇所、「ホスト用 CLI」の `OCICOMPOSE_INIT_BINARY` の呼び名、Q1 の回答に応じて「目的と位置づけ」）
- `cmd/ocicompose/build.go`（`envInitBinary` のコメントだけ）
- `CODEBASE.md`（`docs/` の行と「利用者向けの文書」の節）
- `CHANGELOG.md`

## スコープ外

- LICENSE、CONTRIBUTING.md、SECURITY.md、`.github/ISSUE_TEMPLATE`、README.md の本体。0021 で扱う。
- インストールの手順（mise、packslip）と、検証した Docker の版の記載。0021、0023、0024 で扱う。
- 英語の文書。docs/design.md の「決定事項」で文書の言語を日本語と決めている。
- `docker run -v <ホストのパス>:/svc/<サービス名>/<パス>` で、起動時にホストのファイルをサービスの rootfs に bind する方法。`--bake-binds` を使わずに済む可能性があるが、この方法は docs/design.md になく、動作も確かめていない。必要なら別の issue で確かめてから設計書と文書に加える。
- 初期状態の焼き込みを E2E テストで確かめること。この issue は文書だけを変える。手順を手で確かめた結果を `## 解決方法` に残す。回帰を防ぐ E2E テストが要るなら別の issue にする。
- 文書とコードの一致（オプションの一覧など）を自動で検査する仕組み。

## テスト方針

文書の issue なので、Go のテストは加えない。
文書に載せたコマンドと出力は、すべて実際に実行して確かめる。

- 実行の環境：Docker が動く環境（Docker Desktop か colima の macOS、または Docker Engine の Linux）で実行する。`ocicompose build -o` はレジストリから取得するイメージだけなら Docker のデーモンなしでも動くので、ビルドだけで確かめられる例（警告、エラー、ビルドのログ）はデーモンのない環境で確かめてもよい。
- compose ファイルの例：文書の YAML をファイルに保存し、`ocicompose build` でビルドして、文書に書いた警告、エラー、ビルドのログ、終了コードになることを確かめる。docker compose から流用する前提の例は、`docker compose -f <ファイル> config` でも有効な compose ファイルであることを確かめる。
- 出力：文書に載せる警告、エラー、ログの行は、実際の出力から写す。値や時間など実行ごとに変わる部分だけを書き換える。
- `examples/mysql-redis` の手順：`make e2e` の `TestMySQLRedis` と同じ経路なので、`make e2e` が通ることも確かめる。
- 初期状態の焼き込み：`examples/mysql-redis` を使い、seed として表を作って行を入れるスクリプトを流して焼き込み、次を確かめる。
  - 焼き込んだイメージで起動したテストコマンドから、seed で入れた行が読めること。
  - 焼き込んだイメージの準備完了までの時間が、焼き込む前より短いこと。測り方を `## 解決方法` に書く。
  - `docker image inspect` で、焼き込んだイメージの `Config.Cmd` が空であり、`Config.Env` に `-e` で渡した値が入っていること。
  - テストコマンドを指定せずに焼き込んだイメージを起動したときに、seed を流し直さないこと。
- リンク：文書の間のリンク（相対パスと見出しのアンカー）と README.md からのリンクが、すべて存在する文書と見出しを指すことを確かめる。
- 確かめられない環境に依存する記述（AppArmor が有効なホスト、Linux のホストでの bind mount の所有者など）は、確かめた環境と確かめていない環境を `## 解決方法` に分けて書く。確かめていないコマンドは文書に載せない。

## 完了条件

- docs/background.md、docs/compose.md、docs/runner.md、docs/run.md が、設計方針の章立てと内容のとおりにある。
- 現状に挙げた、docs/design.md が「文書に明記する」「文書で案内する」とした事項が、すべていずれかの文書に書かれている。
- 利用者向けの文書が docs/design.md へのリンクで説明を代えていない。試作（`poc/`）に触れていない。
- docs/runner.md と `examples/runner-debian/README.md` で Java と Node.js の Dockerfile の例が重複せず、uid の説明が docs/runner.md にある。
- README.md の文書を案内する節から 4 つの文書へリンクしており、利用者向けの文書で説明する事項の案内先が docs/design.md のまま残っていない。
- docs/design.md の「リポジトリの構成」と、文書に明記するとした各箇所が、設計方針のとおりに更新されている。
- CODEBASE.md に「利用者向けの文書」の節があり、`docs/` の行が更新されている。
- 文書中のコマンドを確かめた結果を、コマンド、確かめた環境（ホストの OS とアーキテクチャ、Docker の種類と版）、結果の表にして `## 解決方法` に書いている。`make e2e` が通っている。
- CHANGELOG.md の `## develop` に、`ADD` として「利用者向けの文書 docs/background.md（背景と起動方式の比較）、docs/compose.md（compose の対応範囲とビルドのオプション）、docs/runner.md（runner イメージの作り方）、docs/run.md（統合イメージの起動と初期状態の焼き込み）を追加した」を記載している。
- `## 判断待ち` が残っていない。

## 判断待ち

- Q1: docs/background.md の起動方式の比較表の材料をどうするか。比較表の元の CSV（`poc/静的composeの起動方式比較 - 起動方式の比較.csv`）はリポジトリにも issue にもなく、中身が分からない。
  - A（推奨）: 着手の前に、ユーザーが CSV の中身をこの issue の「現状」に転記する（CSV のファイルはリポジトリに置かない）。docs/background.md は転記した中身をもとに書く。docs/design.md の「目的と位置づけ」は、比較を docs/background.md に書いたことを示す文に改める。設計書が約束した比較を、測った当事者の材料で書けるためである。
  - B: 比較表を書かない。docs/background.md は「解く問題」と「この方式の制約」だけにし、docs/design.md の「目的と位置づけ」から比較表への言及を除く。比較の観点と評価を推測で書き足すことはしない。
  - C: docs/background.md を別の issue に切り出し、材料がそろうまで pending にする。この issue は docs/compose.md、docs/runner.md、docs/run.md だけを扱う。
  - 影響: 設計方針（docs/background.md、docs/design.md）、変更対象、完了条件、CHANGELOG.md のエントリ
  - 回答:

## 解決方法

