# 利用者向けの文書を docs に書く

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-12-30
- Model: Opus 5.5
- Branch: feature/doc-user-guides
- Polished: 2026-12-27
- Refreshed: 2026-12-30

## 前提となる issue

- `0007`（完了 2026-11-20）: docs/run.md に書く init の起動の手順、代替モード、`OCICOMPOSE_READY_TIMEOUT` を確定させるため。
- `0008`（完了 2026-11-20）: docs/run.md に書く `wait`、`run`、`exec` の挙動と終了コードを確定させるため。
- `0010`（完了 2026-11-22）: docs/run.md に書く停止の処理と `OCICOMPOSE_STOP_TIMEOUT` を確定させるため。
- `0011`（完了 2026-11-22）: docs/compose.md に書く未対応の項目の警告と `--strict` を確定させるため。
- `0013`（完了 2026-11-24）: docs/compose.md に書く `env_file` の扱いを確定させるため。
- `0014`（完了 2026-11-30）: docs/compose.md に書く `healthcheck.retries` の扱いを確定させるため。
- `0015`（完了 2026-12-04）: docs/compose.md と docs/run.md に書く値なしの `environment` の扱いを確定させるため。
- `0016`（完了 2026-12-28）: docs/compose.md に書く `--interpolate` と `--env-file` を確定させるため。
- `0017`（完了 2026-12-29）: docs/compose.md に書く `--bake-binds` を確定させるため。
- `0018`（完了 2026-12-29）: docs/compose.md に書く `--pull` と、ローカルの Docker から先に探す動作を確定させるため。
- `0019`（完了 2026-12-29）: docs/runner.md に書く `OCICOMPOSE_USER` を確定させるため。
- `0020`（完了 2026-12-30）: docs/runner.md に書く runner イメージの検査のエラーと警告を確定させるため。
- `0021`（完了 2026-12-30）: README.md を作るため。この issue は、README.md の文書を案内する節に利用者向けの文書を加え、docs/design.md への案内を利用者向けの文書への案内に変える。

## 関連 issue

- `0009`（完了 2026-11-22）: `examples/runner-debian/README.md` に、Java と Node.js のテストに使う場合の拡張の方法と、bind mount したファイルの所有者と uid を書いた。docs/runner.md との分担を、この issue の設計方針で決める。
- `0026`（open）: docker compose 用の compose ファイルを書き換えずに流用する方法の検討。結論によっては、docs/compose.md に書く未対応の項目の扱いや `x-ocicompose` の渡し方が変わる。0026 の結論がこの issue の着手より前に出れば、0026 がこの issue を polish して流用の手順を加える。後に出れば、結論を実装する issue が docs/compose.md を更新する。
- `0027`（完了 2026-12-30）: `--no-bake-env`。この issue より先に完了したので、docs/compose.md に書く。
- `0029`（完了 2026-12-29）: `/oc` のシンボリックリンク。docs/run.md の `docker exec` の例を `/oc` で書き、実体のパス `/.ocicompose/ocicompose` は一度だけ書く。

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
- README.md、LICENSE、CONTRIBUTING.md、SECURITY.md は 0021 で作った。
- docs/design.md の「リポジトリの構成」は、docs/ に `background.md`（起動方式の比較）、`runner.md`（runner イメージの作り方）、`compose.md`（compose の対応範囲）を置くとしている。この 3 つに、統合イメージの起動の仕方を書く文書はない。
- docs/design.md の「目的と位置づけ」は、ほかの方式（Docker-in-Docker、Pod 型、proot など）との比較が試作に付属する方式比較表にあるとし、その比較を docs/background.md として文書化するとしている。比較表（`poc/静的composeの起動方式比較 - 起動方式の比較.csv`）はリポジトリに含めていない。CODEBASE.md も「試作（`poc/`）はリポジトリに含めていない」としている。比較表の中身は、2026-12-27 にユーザーの回答を受けて、この issue の「起動方式の比較表の写し」に転記した。
- docs/design.md が利用者向けの文書に書くとした事項は次のとおりである（節の名前で示す）。
  - 「イメージ内用バイナリ」：`exec` はデバッグ用の機能であり、テストコマンドに使わせないこと。
  - 「変数展開」：展開した値が統合イメージに平文で残ること。
  - 「bind の焼き込み」：ホストの認証情報も焼き込まれうること。
  - 「サービスの起動」：全サービスがネットワーク名前空間を共有するので、同じポートで待ち受けるサービスを 2 つ置けないこと。
  - 「起動時の環境変数」：公式の mysql は `MYSQL_ROOT_PASSWORD` などを初回の初期化でだけ使うので、初期状態を焼き込んだイメージでは起動時に値を変えても効果がないこと。
  - 「初期状態の焼き込み」：専用のサブコマンドは設けず、`docker commit` を使う手順を文書で案内すること。試作では準備完了までの時間が約 8.2 秒から 1.2〜2.5 秒に縮んだこと。`-e OCICOMPOSE_USER=...` を付けて起動したコンテナを焼き込む場合は、`docker commit --change 'ENV OCICOMPOSE_USER='` で値を空にすること。
  - 「テストコマンドの権限を落とす機能」：この機能を補助機能と説明し、悪意のあるコードを閉じ込める用途には使えないこと（文書と SECURITY.md）。
- docs/design.md の「サンプル」は、Java や Node.js のテストに使う場合の拡張方法をサンプルの README で説明するとしている。

examples：

- `examples/runner-debian/README.md` は、イメージのビルドと `x-ocicompose.base` での指定、Dockerfile の構成、MariaDB のクライアントで MySQL 8.4 に接続する方法、Java と Node.js の Dockerfile の例、bind mount したファイルの所有者と uid を書いている。uid を揃える方法は、起動時の `OCICOMPOSE_USER` と、ビルド時の `useradd --uid` の 2 つを書いている。`OCICOMPOSE_USER` では、uid が `/etc/passwd` にない場合の `HOME`（`/run/ocicompose/home`）と、そこに bind mount するキャッシュの所有者の注意も書いている。runner イメージの要件の参照先は「docs/design.md の「runner イメージ」の節」である。
- `examples/mysql-redis/README.md` は、runner イメージのビルド、`ocicompose build -f examples/mysql-redis/compose.yml -t mysql-redis-it --load`、`docker run --rm --cap-add SYS_ADMIN --security-opt apparmor=unconfined -v "$PWD/examples/mysql-redis:/work" mysql-redis-it ./it.sh` の手順を書いている。同じ経路を `e2e/e2e_test.go` の `TestMySQLRedis` が確かめている。
- `examples/mysql-redis/compose.yml` は `MYSQL_ROOT_PASSWORD: root` のように値を書いており、値なしの `environment` の例はない。値なしの変数の E2E テストは `e2e/testdata/runtime-env/compose.yml`（busybox）で行っている。

実装（2026-12-20 時点）：

- `cmd/ocicompose/build.go` の `buildUsage` が示す `build` のオプションは、`-f`、`-t`、`--load`、`-o`、`--platform`、`--pull`、`--interpolate`、`--env-file`、`--bake-binds`、`--no-bake-env`、`--strict` である（`--interpolate` と `--env-file` は 0016 で、`--bake-binds` は 0017 で、`--pull` は 0018 で、`--no-bake-env` は 0027 で加えた）。`buildUsage` は、オプションとは別の `Environment:` の欄に、環境変数 `OCICOMPOSE_INIT_BINARY`（埋め込んだイメージ内用バイナリの代わりに使うファイル）を表示する。イメージ内用バイナリを埋め込まずにビルドした ocicompose で `build` を実行すると、`loadInitBinary` のエラーも、`make build` でビルドするか `OCICOMPOSE_INIT_BINARY` を設定するよう案内する。docs/design.md の「ホスト用 CLI」と `envInitBinary` のコメントは、この変数を開発者向けの「隠しオプション」と呼んでいるが、使い方の表示から隠れてはいない。
- `internal/compose/compose.go` は、未対応のキーを警告して無視し、`version`、`ports`、`networks`、`build`、`pull_policy` の警告には代わりの方法か削除してよいことを添える。たとえば `ports` には `the integrated image inherits EXPOSE from each image, so publish ports with "docker run -P" or "-p"` を添える。`volumes` は要素ごとに警告し、`--bake-binds` なしの bind には `--bake-binds` を案内する（`internal/compose/volumes.go`）。`profiles` も警告して無視するので、`profiles` を書いたサービスも統合イメージに入る。
- イメージ内用バイナリは、統合イメージの `/.ocicompose/ocicompose` に置かれ、`/oc` のシンボリックリンクからも呼べる（0029）。
- `cmd/ocicompose-init/main.go` の `usage` は、`init`、`wait`、`run`、`exec`、`version` を示し、`exec` に `debug only; do not use for test commands` と添えている。
- `OCICOMPOSE_USER` は 0019 で実装した。init が起動時にユーザーを決めて `/run/ocicompose/runner.json` に書き、`run` がそれを読む。詳細は docs/design.md の「実行時にユーザーを変える」にある。runner イメージの検査は 0020 で実装した。`cmd/ocicompose/runner.go` の `checkRunner` が、サービスのイメージを取得する前に検査する。検査の内容と終了コードは docs/design.md の「要件」にある。
- `internal/supervisor/supervisor_linux.go` は、起動のたびに、`run` の先頭で `/run/ocicompose/runner.json` と `/run/ocicompose/ready` を消し、`prepare` で `/run/ocicompose/env/` を作り直して `runner.json` を書く。どれも、`docker commit` で焼き込んだイメージに前回の実行のファイルが残っている場合に備えたものである。
- `internal/supervisor/supervisor_linux.go` の `killRemaining` は、停止の処理の待ち時間（`OCICOMPOSE_STOP_TIMEOUT`、既定 8 秒）を過ぎると `stop timeout <時間> exceeded` と、SIGKILL を送ったテストコマンドとサービスごとに `<名前>: SIGKILL` をログに出す。
- `internal/image/assemble.go` の `Assemble` は、runner イメージの設定を複製して統合イメージの設定を作る。サービスのイメージの `VOLUME` は統合イメージに引き継がない。runner イメージの `VOLUME` は残る。

`docker commit` の挙動（moby v28.5.2 の `daemon/commit.go` のソースで確かめた）：

- 新しいイメージの設定は、コンテナの設定（`docker run` の引数で決まった `Cmd`、`-e` で渡した値を含む `Env`、ラベル）に `--change` を適用したものである。統合イメージは `ENTRYPOINT` を持つので、`--change` で `CMD` を変えなければ、`docker run` に渡したテストコマンドが新しいイメージの `CMD` になる。
- 0015 の手動の確認で、`docker run -e` で渡した値が `Config.Env` と `/run/ocicompose/env/<サービス名>.json` に残ることを確かめている（issues/closed/0015-add-runtime-env.md の「解決方法」）。

起動方式の比較表の写し（2026-12-27 に転記した。データであり、この issue の決定ではない）：

- 出典は、ユーザーの Claude Sheet「静的composeの起動方式比較」の「起動方式の比較」シート（2026-12-27 時点の revision 6）である。試作のリポジトリでの名前は `poc/静的composeの起動方式比較 - 起動方式の比較.csv` である。表の文言は写したまま変えていない。
- 列は、方式、コンテナに必要な特権、テストコマンド（エージェント）の権限、公式イメージ、イメージ 1 つと `docker run` 1 回で動くか、代償と注意点、向いている環境、検証の 8 つである。「検証」は、試作で確かめた行が「検証済み」、確かめていない行が「未検証（推測）」である。

1. ocicompose：chroot + mount（今回の PoC）
   - コンテナに必要な特権：--cap-add SYS_ADMIN --security-opt apparmor=unconfined
   - テストコマンド（エージェント）の権限：なし。ocicompose run が、ケーパビリティをすべて手放し、no_new_privs を立て、x-ocicompose.user のユーザーに切り替えてから実行する。例外は素の docker exec で、root のままケーパビリティが残る
   - 公式イメージ：○
   - イメージ 1 つ、docker run 1 回で動くか：○
   - 代償と注意点：起動オプションが要る。AppArmor のないホストなら SYS_ADMIN だけで足りる。SYS_ADMIN を使うのはミドルウェアの準備（/proc の mount）だけで、テストコマンドには渡さない
   - 向いている環境：起動オプションを書ける環境（IntelliJ の Docker Run Target、GitHub Actions のジョブコンテナ）
   - 検証：検証済み
2. ocicompose：chroot のみ（mknod、/proc なし）
   - コンテナに必要な特権：不要
   - テストコマンド（エージェント）の権限：なし（同じ run で制限。このモードでは未確認）
   - 公式イメージ：×
   - イメージ 1 つ、docker run 1 回で動くか：○
   - 代償と注意点：公式イメージが起動しない。mysql は、gosu が /proc/self/exe を、entrypoint が /dev/fd を参照して失敗する。redis は arm64 で COW バグの検査に失敗し、終了する
   - 向いている環境：/proc を使わない自作イメージだけ
   - 検証：検証済み
3. ptrace でパスを書き換える（proot など）
   - コンテナに必要な特権：不要（Docker の既定 seccomp は ptrace を許可）
   - テストコマンド（エージェント）の権限：コンテナの既定のまま。run 相当の制限は足せる
   - 公式イメージ：○（見込み）
   - イメージ 1 つ、docker run 1 回で動くか：○
   - 代償と注意点：syscall ごとに割り込むため遅くなる。I/O の多い DB ほど影響が大きい見込み。互換性の問題も出やすい
   - 向いている環境：速度を問わない軽いサービス
   - 検証：未検証（推測）
4. 1つの rootfs に重ねる（方式A）
   - コンテナに必要な特権：不要
   - テストコマンド（エージェント）の権限：コンテナの既定のまま。run 相当の制限は足せる
   - 公式イメージ：△
   - イメージ 1 つ、docker run 1 回で動くか：○
   - 代償と注意点：ベースイメージが違うと、glibc や /etc が衝突する。成り立つのはベースイメージがそろうときだけ
   - 向いている環境：ベースを自分で選べるイメージ群
   - 検証：未検証（推測）
5. イメージ側を書き換えて /proc を使わない
   - コンテナに必要な特権：不要
   - テストコマンド（エージェント）の権限：コンテナの既定のまま。run 相当の制限は足せる
   - 公式イメージ：△
   - イメージ 1 つ、docker run 1 回で動くか：○
   - 代償と注意点：gosu は、スーパーバイザーがユーザーを切り替えれば回避できる。bash の /dev/fd は回避できない。対応はイメージごとの個別作業になる
   - 向いている環境：使うイメージが少なく、固定のとき
   - 検証：未検証（推測）
6. seccomp user notification で syscall を代行
   - コンテナに必要な特権：不要
   - テストコマンド（エージェント）の権限：コンテナの既定のまま。run 相当の制限は足せる
   - 公式イメージ：○（理論上）
   - イメージ 1 つ、docker run 1 回で動くか：○
   - 代償と注意点：実装の難度が研究レベル
   - 向いている環境：特になし
   - 検証：未検証（推測）
7. Docker-in-Docker（docker:dind）
   - コンテナに必要な特権：--privileged
   - テストコマンド（エージェント）の権限：DinD のコンテナ内で実行すると --privileged のまま。中の別コンテナで実行すれば分離できる
   - 公式イメージ：○
   - イメージ 1 つ、docker run 1 回で動くか：△
   - 代償と注意点：ocicompose（chroot + mount）より強い権限（--privileged）が要る
   - 向いている環境：特になし
   - 検証：未検証（推測）
8. Pod 型（ネットワーク名前空間を共有）
   - コンテナに必要な特権：不要（起動側に Docker を操作する権限が必要）
   - テストコマンド（エージェント）の権限：テスト用コンテナの権限を個別に決められる（--cap-drop ALL も可）。ただし、ランチャーは Docker を操作する権限を持つ
   - 公式イメージ：○
   - イメージ 1 つ、docker run 1 回で動くか：×
   - 代償と注意点：コンテナが複数になり、起動用のランチャーが要る。固定アドレスは --network container: と --add-host db:127.0.0.1 で保つ。並列に起動しても衝突しない見込み
   - 向いている環境：Docker を操作できる環境。「オプションなし」が絶対条件のとき
   - 検証：未検証（推測）
9. 参考：普通の docker compose
   - コンテナに必要な特権：不要
   - テストコマンド（エージェント）の権限：ホストか別コンテナで実行するので、サービスとは分離される
   - 公式イメージ：○
   - イメージ 1 つ、docker run 1 回で動くか：×
   - 代償と注意点：準備完了まで 10.5〜12.7 秒かかった（ocicompose は初回で約 8.2 秒、焼き込み済みで 1.2〜2.5 秒）。固定ポートにすると、並列実行で衝突する
   - 向いている環境：共有の E2E 環境
   - 検証：検証済み

類似ツール調査メモの要点（2026-12-20 に調べたもの。ユーザーの Claude Doc「ocicompose 類似ツール調査メモ」）：

- 結論：既存の公式イメージをそのまま使い、特権なしの `docker run` 1 回で複数のサービスとテストを起動する汎用ツールは、調べた範囲では見つからなかった。方式が最も近いのは StartOS が内部で使う「1 つのコンテナの中でイメージごとに chroot する」仕組み（FOSDEM 2024 で docker compose の代替として発表）だが、StartOS 専用の機構で、compose.yml を読むツールとしては提供されていない。
- 比べた観点は、既存の公式イメージをそのまま使えるか、起動が `docker run` 1 回で済むか、特権やホスト側の導入が要らないか、compose.yml を入力にできるか、の 4 点である。
- 比較表の行（手法：まとめ方、起動の単位、必要な権限と前提、公式イメージ、ocicompose の用途との近さ）：
  - ocicompose：各イメージを `/svc/<名前>/` に置き init が chroot で起動、`docker run` 1 回、特権なし（/proc が要るサービスは SYS_ADMIN）、そのまま使う、基準。
  - StartOS の chroot 方式：1 コンテナ内でイメージごとに chroot、LXC コンテナ 1 つ、非特権 LXC で overlay の mount はホスト側、そのまま使う、方式はほぼ同じで製品内部の機構。
  - supervisord と s6-overlay：1 つの Dockerfile に全サービスを入れて常駐を管理、`docker run` 1 回、特権なし、使えない（入れ直す）、起動形態は同じでイメージは手書き。
  - devenv（processes コンテナ）：Nix で全プロセスを 1 イメージに、`docker run` 1 回、Nix（macOS は Linux ビルダー）、使わない（Nix パッケージ）、起動形態は同じで Nix が前提。
  - Docker-in-Docker と Sysbox：コンテナの中で dockerd を動かす、`docker run` 1 回、DinD は `--privileged` で Sysbox はホストに導入、そのまま使う、compose をそのまま使えるが重い。
  - `COPY --from` と includeimage：別イメージの rootfs を `/` に重ねる、起動の単位なし、BuildKit、重ねると衝突しやすい、起動の仕組みがない。
  - docker-merge、go-docker-melt、dazzle：レイヤーやファイルを合成、起動の単位なし、前提なし、合成のみ、ビルド部分の参考。
  - nix2container：Nix から OCI イメージを生成、起動の単位なし、Nix、`pullImage` で取り込める、ビルド部分の参考。
  - Testcontainers（ComposeContainer）：テストコードから compose を起動、複数コンテナ、Docker デーモンへの接続、そのまま使う、目的は同じだが Docker 接続が要る。
  - Dagger のサービス：パイプライン内でサービスをバインド、複数コンテナ、Dagger エンジン、そのまま使う、目的は同じだがエンジンが要る。
  - GitHub Actions のサービスコンテナ：ジョブごとにサービスを起動、複数コンテナ、Linux ランナー、そのまま使う、CI だけで使える。
  - Podman の Pod（kube play）：Pod 単位で複数コンテナ、複数コンテナ、Podman、そのまま使う、Docker 前提の環境では使えない。
  - process-compose、services-flake、devenv：ホストでプロセスとして起動、プロセス群、Nix など、使わない、コンテナを使わず隔離がない。
  - udocker：PRoot などでユーザー空間から実行、1 イメージずつ、root 不要、そのまま使う、束ねる機能がない。
- メモは、手法を「1 コンテナに複数サービスを同居させる系」「イメージを合成する系」「複数コンテナを束ねる系」「コンテナを使わない系」の 4 系統に分け、各手法の仕組みと ocicompose との違いを出典つきで書いている。StartOS の方式は、非特権の LXC コンテナ 1 つに各イメージを overlay で重ね、chroot ごとに `/proc`、`/sys`、`/dev`、`/run` を bind mount し、overlay の mount はホスト側の API が行う。ocicompose との違いは、ビルド時にイメージを 1 つに焼き込まず実行時にホストが組み立てる点と、StartOS の中だけで使う機構である点である。
- メモの ocicompose の行の「特権なし（/proc が要るサービスは SYS_ADMIN）」は、docs/design.md の「コンテナに必要な権限」と起動方式の比較表の 1 行目（`--cap-add SYS_ADMIN --security-opt apparmor=unconfined`）と食い違う。docs/design.md と比較表のほうが、現行の実装に合う。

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
2. 方式の比較：「現状」の起動方式の比較表の写し（9 行）をもとに、ocicompose の方式（chroot と mount）と、ほかに考えられる起動方式を表で比べる。列は比較表のとおり（コンテナに必要な特権、テストコマンドの権限、公式イメージ、イメージ 1 つと `docker run` 1 回で動くか、代償と注意点、向いている環境、検証）にし、比較表にない評価を書き足さない。「未検証（推測）」の行は、推測であることを表のまま残す。
3. 既存ツールとの比較：「現状」の類似ツール調査メモの比較表（14 行）と結論、StartOS の事例をもとに、既存のツールの中での ocicompose の位置を書く。表の列はメモのとおり（まとめ方、起動の単位、必要な権限と前提、公式イメージ、ocicompose の用途との近さ）にし、各ツールの出典の URL を添える。メモの ocicompose の行の必要な権限は、docs/design.md の「コンテナに必要な権限」に合わせて `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` と書く（「現状」の最後の項目）。
   - 2 と 3 で重なる 4 つ（Docker-in-Docker、Pod 型と Podman の Pod、1 つの rootfs に重ねる方式と `COPY --from` や includeimage、proot と udocker）は、方式としての評価を 2 にだけ書く。2 の表は、特権とテストコマンドの権限の列を持ち、方式としての評価ができるためである。3 の表では、該当するツールの行を残し、権限と代償の説明は「方式の比較」の該当する行を参照する形にして、同じ評価を 2 か所に書かない。
   - 調査メモの「StartOS の特許」の節と「参考にできる点」の節は載せない。前者は利用者が ocicompose を使うかを決める材料ではなく、後者は ocicompose の今後の検討の案であり、どちらも利用者向けの文書の内容ではないためである。
4. この方式の制約：全サービスがネットワーク名前空間を共有するので同じポートで待ち受けるサービスを置けないこと、`CAP_SYS_ADMIN` が要ること、テストコマンドの権限を落とす機能は隔離を保証しないこと。詳細は docs/run.md と docs/compose.md の該当の節へリンクする。

- 数値（準備完了までの時間など）を載せる場合は、測った条件（イメージ、ホスト、Docker）を添える。条件が分からない数値は載せない。起動方式の比較表の 9 行目（普通の docker compose）の「準備完了まで 10.5〜12.7 秒かかった（ocicompose は初回で約 8.2 秒、焼き込み済みで 1.2〜2.5 秒）」も、試作の自作のイメージで測った値で条件を添えられないので、そのままは載せない。普通の docker compose と ocicompose の準備完了までの時間を比べる場合は、`examples/mysql-redis` で測り直し、測った環境とともに載せる。
- docs/design.md の「初期状態の焼き込み」にある試作の数値（準備完了までの時間が約 8.2 秒から 1.2〜2.5 秒に縮んだ）も、docs/run.md と同じく載せない。試作が使った自作のイメージは再現できず（docs/design.md の「リポジトリの構成」）、測った条件を添えられないためである。

### docs/compose.md

章立てを次のとおりにする。

1. `build` の書式とオプション：`buildUsage` と同じ書式を示し、オプションを表にする（`-f`、`-t`、`--load`、`-o`、`--platform`、`--pull`、`--interpolate`、`--env-file`、`--bake-binds`、`--no-bake-env`、`--strict`）。各オプションは、詳しく書いた節へリンクする。`buildUsage` の `Environment:` の欄にある環境変数 `OCICOMPOSE_INIT_BINARY` は、オプションの表には書かない。開発者が手元でビルドしたイメージ内用バイナリを試すための変数であり（docs/design.md の「ホスト用 CLI」）、利用者が使うものではないためである。代わりに、表の下に次の 2 点を一言で書く。この変数は `-h` の表示と、イメージ内用バイナリを埋め込まずにビルドした ocicompose のエラーで利用者の目に触れるためである。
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
6. 環境変数：`environment` と `env_file` の書き方と優先順位（イメージの `ENV`、`env_file`、`environment` の順に強い）、`env_file` の書式（`format` の省略と `raw`、`required`）。値なしの変数（`environment` のリスト形式で `=` を含まない要素、`environment` のマップ形式で値が null の要素、`env_file` のファイル中で `=` を含まない行の 3 つの書き方）について、起動時のコンテナの環境変数から値を取ること、ビルドのログの行、ラベル `io.ocicompose.runtime-env.<サービス名>`。公式の mysql の `MYSQL_ROOT_PASSWORD` を値なしにして `docker run -e` で渡す例を載せる（0015 が 0022 で扱うとした例）。公式の mysql は `MYSQL_ROOT_PASSWORD` などを初回の初期化でだけ使うので、初期状態を焼き込んだイメージでは起動時に値を変えても効果がないことを書き、docs/run.md の「初期状態の焼き込み」へリンクする。`--no-bake-env` も書く（0027）。
7. 変数展開：`--interpolate` と `--env-file`、書き方の表、変数を探す順序（`env_file` の値の展開の順序を含む）、未定義の変数の警告、`--interpolate` なしで変数の記法を書いた場合の警告、ビルドのログの `interpolated variables:` の行。既定で無効にした理由と、展開した値が統合イメージに平文で残ることを書く。`--interpolate` と値なしの変数が互いに独立していること（`${VAR}` はビルド時の値を焼き込み、値なしは起動時の値を使う）を書く。
8. bind の焼き込み：`--bake-binds` の対象（短い書式でソースが `.`、`/`、`~` で始まるものと、`type: bind`）、焼き込みの規則（ソースがなければエラー、ディレクトリはイメージの中身を隠す、所有者は root、`:ro` は無視、ソケットなどと、名前が `.wh.` で始まるものは複製しない。ターゲットに `.wh.` で始まる名前があればエラー）、ビルドのログに出るソースとターゲットの組。ホストの認証情報（`~/.aws`、`~/.ssh` など）を bind した compose ファイルに `--bake-binds` を付けると、認証情報もイメージに入ることを書く。
9. 統合イメージに残る値：利用者が意図せず値をイメージに残す経路を 1 つの表にまとめる。行は、`environment` と `env_file` に書いた値、`--interpolate` で展開した値、`--bake-binds` で焼き込んだファイル、初期状態の焼き込みで `docker run -e` に渡した値（docs/run.md へリンク）とする。列は、残る場所、ログやラベルでの確かめ方、残さない方法（値なしの変数、`--no-bake-env`）とする。統合イメージをレジストリに push する前に確かめるよう書く。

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
4. 常駐させて使う：テストコマンドを指定せずに `docker run -d` で起動し、ホストのテストから公開ポートで接続する使い方、`docker exec <コンテナ> /oc wait` で準備完了を待つ方法、`docker exec <コンテナ> /oc run -- <コマンド>` でテストコマンドと同じく権限を落としてコマンドを実行する方法。`/oc` が `/.ocicompose/ocicompose` へのシンボリックリンクであること。`exec` はサービスの rootfs の中で root のままケーパビリティを保って実行するデバッグ用の機能であり、テストコマンドに使わないこと。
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
- 「目的と位置づけ」の、比較が試作に付属する方式比較表にあるとする記述を、比較を docs/background.md の「方式の比較」と「既存ツールとの比較」に書いたことを示す文に改める。
- 「ホスト用 CLI」の、`OCICOMPOSE_INIT_BINARY` を「隠しオプション」と呼んでいる文を、「開発者向けの環境変数」と呼ぶ形に改める。`buildUsage` の `Environment:` の欄に表示され、使い方から隠れてはいないためである。`cmd/ocicompose/build.go` の `envInitBinary` のコメントも同じく改める。

### CODEBASE.md

- 「コードの配置」の `docs/` の行を「設計書（`design.md`）と利用者向けの文書（`background.md`、`compose.md`、`runner.md`、`run.md`）」に変える。
- 「利用者向けの文書」の節を加え、次を書く。
  - 各文書の役割（上の表）と、docs/design.md との役割分担（上の「docs/design.md との役割分担」の要点）。
  - 利用者から見える挙動（オプション、警告とエラーのメッセージ、ログの行、終了コード、環境変数、ラベル）を変える変更では、docs/design.md と合わせて、該当する利用者向けの文書と README.md を同じ PR で更新すること。issue の完了条件にも、文書の更新を含めること。この規則は、0026 のように、この issue より後に実装する issue が文書を更新する根拠になる。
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
- `docs/design.md`（「リポジトリの構成」、文書に明記するとした各箇所、「ホスト用 CLI」の `OCICOMPOSE_INIT_BINARY` の呼び名、「目的と位置づけ」）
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

- 実行の環境：Docker が動く環境（Docker Desktop か colima の macOS、または Docker Engine の Linux）で実行する。`ocicompose build -o` は、`docker-daemon:` の参照を含まず、`--pull always` を付ければ（docker CLI が PATH にない環境では、既定の `--pull missing` でも）、Docker のデーモンなしでも動くので、ビルドだけで確かめられる例（警告、エラー、ビルドのログ）はデーモンのない環境で確かめてもよい。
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

## 解決方法

利用者向けの文書を 4 つ加え、docs/design.md、CODEBASE.md、`examples/runner-debian/README.md`、CHANGELOG.md、`cmd/ocicompose/build.go` のコメントを設計方針のとおりに変えた。
0021 のマージのあとに main を取り込み、README.md の文書の節に 4 つの文書へのリンクを加えた。
README.md の制約と停止の説明は要点だけを残し、詳細の案内先を docs/design.md から該当する文書の節に変えた。
起動オプションの表は、最初の起動に要るので README.md にも残した。

設計方針から変えた点は次のとおりである。

- 0032 で加えた SELinux 向けの `--security-opt label=disable` を、docs/run.md の「起動のオプション」の表に加えた。
- docs/run.md の接続とポートの説明を、「サービスへの接続とポート」の節に分けた。
- docs/background.md の起動方式の比較で、代替モードの「このモードでは未確認」を消した。代替モードで起動したテストコマンドの `CapEff` が 0、`NoNewPrivs` が 1 であることを確かめたためである。
- `docker commit --change 'CMD []'` は設計方針の書き方のままで `CMD` が空（`null`）になった。

文書は、ユーザーの依頼により cognitive-rhythm-writing と team-doc-writing のスキルの規範で推敲した。

### 確かめたコマンドと結果

環境は、Ubuntu 24.04.5（x86_64、4 コア）のクラウドのコンテナ、Docker Engine 29.10.2、Docker Compose v5.8.1 である。

| 対象 | 確かめたこと | 結果 |
|---|---|---|
| 未対応の項目を書いた compose ファイルの `build` と `--strict` | 警告の文言、終了コード 0 と 2 | 文書のとおり |
| `retries: "3"`、変数の記法、`--interpolate`、`--env-file`、`--no-bake-env` | 警告、エラー、`interpolated variables:` と起動時の変数の行 | 文書のとおり |
| `--bake-binds`（初期化スクリプト、設定ファイル、名前付きボリューム、ソケット、`.wh.` で始まる名前、存在しないソース） | ログ、警告、エラー。焼き込んだスクリプトと設定を mysql が使うこと | 文書のとおり |
| `--pull` の 3 つの値、アーキテクチャの不一致、docker コマンドがない場合、デーモンに接続できない場合 | 取得元のログとエラー | 文書のとおり |
| イメージ内用バイナリを埋め込んでいない ocicompose の `build` | エラーの文言 | 文書のとおり |
| runner イメージの検査（`/svc`、統合イメージ、`USER`、`x-ocicompose.user`、`ENTRYPOINT`） | エラーと警告の文言、終了コード 1 と 2 | 文書のとおり |
| テストコマンドの終了、シグナル、見つからないコマンド、環境変数の誤り | 終了コード 7、137、127、2 | 文書のとおり |
| オプションなしの起動 | 代替モードのログ。公式の mysql が失敗すること | 文書のとおり |
| 同じポートの `redis:7` を 2 つ。片方を `--port 6380` にした場合 | 片方の待ち受けの失敗と終了。変えた場合は両方が動くこと | 文書のとおり |
| 常駐、`-p`、`-P`、`/oc wait`、`/oc run`、`/oc exec` | 接続、終了コード、ユーザーとケーパビリティ | 文書のとおり |
| SIGTERM を無視するサービスの `docker stop -t 3` と `-t 10` | 終了コード 137 と 0、SIGKILL のログ | 文書のとおり |
| `OCICOMPOSE_USER`（`/etc/passwd` にない uid）、`x-ocicompose.privileged` | ユーザー名、`HOME`、bind mount したファイルの所有者、`CapEff` | 文書のとおり |
| `make check`、`make e2e` | すべてのテスト | 成功（E2E テストは 336 秒）。main の取り込みで Go のコードは変わらないので、取り込んだあとは再実行していない |
| README.md と文書の相対リンク、見出しのアンカー | リンク先があること | すべて存在する |
| 初期状態の焼き込み | seed の行を読めること、`Config.Cmd` が空であること、`Config.Env` に `-e` の値が残ること、テストコマンドなしの起動で seed を流し直さないこと、`MYSQL_ROOT_PASSWORD` を変えると認証に失敗すること、`OCICOMPOSE_USER` を空にする `--change` | 文書のとおり |

準備完了までの時間は、`examples/mysql-redis` の統合イメージを `docker run -d` で起動してから `/oc wait` が終わるまでを、5 回ずつ測った。
焼き込む前は 8.3〜10.4 秒、焼き込んだあとは 2.3 秒だった。

次の環境では確かめていない。

- AppArmor が有効なホスト。確かめた環境には AppArmor がないので、`--security-opt apparmor=unconfined` を付けても動くことだけを確かめた。
- SELinux が有効なホスト。`label=disable` は 0032 での確認による。
- macOS（Docker Desktop の `default-stop-timeout` と、bind mount の所有者の変換を含む）と arm64。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/52
- マージコミット: `68cbc27` (`0022 利用者向けの文書を docs に書く (#52)`)
