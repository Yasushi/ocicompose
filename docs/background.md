# ocicompose の背景とほかの方式との比較

ocicompose は、起動オプションしか指定できない環境で、公式イメージの DB やキャッシュを使う結合テストを `docker run` 1 回で動かすためのツールである。
その代わりに、コンテナに `CAP_SYS_ADMIN` を付けることと、compose の一部の項目だけを使えることを受け入れることになる。
この引き換えが自分の環境に合うかどうかを、ほかの方式や既存のツールとの違いから判断できるように、材料を以下に記す。

## ocicompose が解く問題

DB やキャッシュを使う結合テストは、手元では docker compose で足りることが多い。
サービスを起動し、準備ができるのを待ち、テストを実行し、片付ける。
この手順は、`docker compose` を実行できる場所でしか成り立たない。

ところが、テストを動かす環境の中には、イメージの名前と起動オプションしか指定できないものがある。
IntelliJ の Docker Run Target や、GitHub Actions のジョブコンテナがこれに当たる。
起動できるコンテナは 1 つなので、DB のコンテナを隣に並べる compose ファイルをそのままは使えない。

ocicompose は、compose ファイルに書いた複数のイメージを、ビルド時に 1 つのイメージ（**統合イメージ**）にまとめる。
統合イメージを `docker run` で 1 回起動すると、中の init がすべてのサービスを起動し、準備が完了してからテストコマンドを実行し、サービスを止めて、テストコマンドの終了コードで終わる。
mysql や redis などの公式イメージを、作り直さずに使える。

サービスはコンテナの中で動くので、`docker run` を並べて実行しても、固定のポートとホスト名のまま互いに衝突しない。
ただし、`-p` でホストの同じポートに公開する場合は衝突する。

用途は、ローカル環境と CI での結合テストに限る。
本番環境でサービスを動かす用途は想定していない。

## 起動方式の比較

複数のサービスを 1 つのコンテナで動かすだけなら、ほかにも方法はある。
違いが出るのは、コンテナに要る特権、公式イメージをそのまま使えるか、起動が 1 回で済むか、の 3 点である。

表の「検証」の列は、実際に動かして確かめた方式を「検証済み」、確かめていない方式を「未検証（推測）」としている。
未検証の行の評価は、どれも推測である。

| 方式 | コンテナに必要な特権 | テストコマンドの権限 | 公式イメージ | イメージ 1 つと `docker run` 1 回で動くか | 代償と注意点 | 向いている環境 | 検証 |
|---|---|---|---|---|---|---|---|
| ocicompose（chroot と mount） | `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` | なし。`run` がケーパビリティをすべて手放し、`no_new_privs` を立て、指定のユーザーに切り替えてから実行する。例外は素の `docker exec` で、root のままケーパビリティが残る | ○ | ○ | 起動オプションが要る。AppArmor のないホストなら `SYS_ADMIN` だけで足りる。`SYS_ADMIN` を使うのはサービスの準備（`/proc` の mount）だけで、テストコマンドには渡さない | 起動オプションを書ける環境（IntelliJ の Docker Run Target、GitHub Actions のジョブコンテナ） | 検証済み |
| ocicompose の代替モード（chroot のみ。`/proc` なし） | 不要 | なし（同じ `run` で制限する） | × | ○ | 公式イメージが起動しない。mysql は、gosu が `/proc/self/exe` を、entrypoint が `/dev/fd` を参照して失敗する。redis は、arm64 で COW バグの検査に失敗して終了する | `/proc` を使わない自作イメージだけの構成 | 検証済み |
| ptrace でパスを書き換える（proot など） | 不要（Docker の既定の seccomp は ptrace を許可する） | コンテナの既定のまま。`run` 相当の制限は足せる | ○（見込み） | ○ | システムコールごとに割り込むので遅くなる。I/O の多い DB ほど影響が大きい見込み。互換性の問題も出やすい | 速度を問わない軽いサービス | 未検証（推測） |
| 1 つの rootfs に重ねる | 不要 | コンテナの既定のまま。`run` 相当の制限は足せる | △ | ○ | ベースイメージが違うと、glibc や `/etc` が衝突する。成り立つのはベースイメージがそろうときだけである | ベースを自分で選べるイメージ群 | 未検証（推測） |
| イメージ側を書き換えて `/proc` を使わない | 不要 | コンテナの既定のまま。`run` 相当の制限は足せる | △ | ○ | gosu は、スーパーバイザーがユーザーを切り替えれば回避できる。bash の `/dev/fd` は回避できない。イメージごとの個別の対応になる | 使うイメージが少なく、固定のとき | 未検証（推測） |
| seccomp user notification でシステムコールを代行する | 不要 | コンテナの既定のまま。`run` 相当の制限は足せる | ○（理論上） | ○ | 実装の難度が研究レベルである | 特になし | 未検証（推測） |
| Docker-in-Docker（`docker:dind`） | `--privileged` | 外側のコンテナで実行すると `--privileged` のまま。中の別コンテナで実行すれば分離できる | ○ | △ | ocicompose より強い権限（`--privileged`）が要る | 特になし | 未検証（推測） |
| Pod 型（ネットワーク名前空間を共有する複数のコンテナ） | 不要（起動する側に Docker を操作する権限が要る） | テスト用コンテナの権限を個別に決められる（`--cap-drop ALL` も可）。ただし、ランチャーは Docker を操作する権限を持つ | ○ | × | コンテナが複数になり、起動用のランチャーが要る。固定アドレスは `--network container:` と `--add-host db:127.0.0.1` で保つ。並列に起動しても衝突しない見込み | Docker を操作できる環境。起動オプションなしが絶対条件のとき | 未検証（推測） |
| 参考：普通の docker compose | 不要 | ホストか別コンテナで実行するので、サービスとは分離される | ○ | × | 固定ポートにすると、並列実行で衝突する | 共有の E2E 環境 | 検証済み |

Docker を操作できる環境なら、コンテナに特権を付けずに済む docker compose を使える。
ocicompose は、起動を `docker run` 1 回に収める代わりに、`CAP_SYS_ADMIN` を求める方式である。

## 既存ツールとの比較

では、同じことをする既製のツールはなかったのだろうか。
2026-12-20 の調査では、既存の公式イメージをそのまま使い、`docker run` 1 回で複数のサービスとテストを起動する汎用のツールは見つからなかった。

方式が最も近いのは、[StartOS](https://fosdem.org/schedule/event/fosdem-2024-3063-using-chroots-in-a-single-linux-container-as-an-alternative-to-docker-compose) が内部で使う仕組みである。
FOSDEM 2024 で docker compose の代わりとして発表されたもので、非特権の LXC コンテナ 1 つに各イメージを overlay で重ね、イメージごとに chroot してプロセスを起動する。
各 chroot には、`/proc`、`/sys`、`/dev`、`/run` を bind mount する。
ocicompose とは次の 2 点が違う。

- ビルド時にイメージを 1 つに焼き込まず、実行時にホストが組み立てる。overlay の mount は、ホスト側の API が行う。
- StartOS の中だけで使う機構であり、compose ファイルを読むツールとしては提供されていない。

ほかの手法は、公式イメージを使えないか、起動の仕組みを持たないか、コンテナの外に Docker やエンジンを必要とする。
表の「の行のとおり」は、「[起動方式の比較](#起動方式の比較)」の表の行を指す。

| 手法 | まとめ方 | 起動の単位 | 必要な権限と前提 | 公式イメージ | ocicompose の用途との近さ |
|---|---|---|---|---|---|
| ocicompose | 各イメージを `/svc/<名前>/` に置き、init が chroot で起動する | `docker run` 1 回 | `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` | そのまま使う | 基準 |
| [StartOS の chroot 方式](https://fosdem.org/schedule/event/fosdem-2024-3063-using-chroots-in-a-single-linux-container-as-an-alternative-to-docker-compose) | 1 コンテナの中でイメージごとに chroot する | LXC コンテナ 1 つ | 非特権の LXC。overlay の mount はホスト側 | そのまま使う | 方式はほぼ同じ。製品内部の機構である |
| [supervisord](https://docs.docker.com/engine/containers/multi-service_container/)、[s6-overlay](https://github.com/just-containers/s6-overlay) | 1 つの Dockerfile に全サービスを入れ、常駐を管理する | `docker run` 1 回 | 特権なし | 使えない（入れ直す） | 起動の形は同じ。イメージは手書きになる |
| [devenv の processes コンテナ](https://devenv.sh/containers/) | Nix で全プロセスを 1 イメージにする | `docker run` 1 回 | Nix。macOS では Linux ビルダーも要る | 使わない（Nix のパッケージ） | 起動の形は同じ。Nix が前提になる |
| [Docker-in-Docker](https://github.com/microsoft/vscode-dev-containers/blob/main/script-library/docs/docker-in-docker.md)、[Sysbox](https://github.com/nestybox/sysbox) | コンテナの中で dockerd を動かす | `docker run` 1 回 | Docker-in-Docker は「Docker-in-Docker」の行のとおり。Sysbox はホストに導入する | そのまま使う | compose ファイルをそのまま使えるが重い |
| [`COPY --from`](https://www.github.com/moby/buildkit/discussions/4855)、[includeimage](https://hub.docker.com/r/bergkvist/includeimage) | 別のイメージの rootfs を `/` に重ねる | なし | BuildKit | 「1 つの rootfs に重ねる」の行のとおり | 起動の仕組みがない |
| [docker-merge](https://github.com/lcd1232/docker-merge)、[go-docker-melt](https://github.com/brauner/go-docker-melt)、[dazzle](https://github.com/gitpod-io/dazzle) | レイヤーやファイルを合成する | なし | なし | 合成だけ | ビルドの部分だけが近い |
| [nix2container](https://github.com/nlewo/nix2container) | Nix から OCI イメージを作る | なし | Nix | `pullImage` で取り込める | ビルドの部分だけが近い |
| [Testcontainers の ComposeContainer](https://java.testcontainers.org/modules/docker_compose) | テストコードから compose ファイルを起動する | 複数のコンテナ | Docker デーモンへの接続 | そのまま使う | 目的は同じ。Docker への接続が要る |
| [Dagger のサービス](https://docs.dagger.io/features/services) | パイプラインの中でサービスをつなぐ | 複数のコンテナ | Dagger エンジン | そのまま使う | 目的は同じ。エンジンが要る |
| [GitHub Actions のサービスコンテナ](https://docs.github.com/en/actions/tutorials/use-containerized-services/use-docker-service-containers) | ジョブごとにサービスを起動する | 複数のコンテナ | Linux ランナー | そのまま使う | CI だけで使える |
| [Podman の Pod（kube play）](https://manpages.ubuntu.com/manpages/resolute/man1/docker-kube-play.1.html) | Pod の単位で複数のコンテナを作る | 複数のコンテナ | Podman。ほかは「Pod 型」の行のとおり | そのまま使う | Docker を前提にした環境では使えない |
| [process-compose](https://github.com/f1bonacc1/process-compose/)、[services-flake](https://github.com/juspay/services-flake)、[devenv](https://devenv.sh/processes/) | ホストのプロセスとして起動する | プロセスの集まり | Nix など | 使わない | コンテナを使わないので、隔離がない |
| [udocker](https://indigo-dc.github.io/udocker/user_manual.html) | PRoot などでユーザー空間から実行する | 1 イメージずつ | root 不要。ほかは「ptrace でパスを書き換える」の行のとおり | そのまま使う | 複数のイメージを束ねる機能がない |

Docker デーモンに接続できるテストコードなら Testcontainers が、イメージを自作してよいなら supervisord や s6-overlay が候補になる。
compose ファイルと公式イメージを入力にして、普通のイメージを 1 つ出力する、という組み合わせが ocicompose の違いである。

## この方式の制約

- **`CAP_SYS_ADMIN` が要る**：公式イメージを動かすには、`docker run` に `--cap-add SYS_ADMIN` を付ける。AppArmor や SELinux が有効なホストでは、`--security-opt` も要る。詳細は [run.md の「起動のオプション」](run.md#起動のオプション)にある。
- **同じポートで待ち受けるサービスを 2 つ置けない**：全サービスがコンテナのネットワーク名前空間を共有するためである。詳細は [run.md の「サービスへの接続とポート」](run.md#サービスへの接続とポート)にある。
- **テストコマンドの隔離は保証しない**：テストコマンドの権限を落とす機能は、サービスへの意図しない干渉を防ぐ補助機能である。悪意のあるコードを閉じ込める用途には使えない。詳細は [run.md の「テストコマンドの権限」](run.md#テストコマンドの権限)にある。
- **compose の項目のうち、対応するのは一部である**：対応しない項目は警告して無視する。一覧は [compose.md の「対応する項目」](compose.md#対応する項目)と[「対応しない項目と代わりの方法」](compose.md#対応しない項目と代わりの方法)にある。
- **値がイメージに残る**：compose ファイルに書いた環境変数の値は、既定では統合イメージに平文で入る。詳細は [compose.md の「統合イメージに残る値」](compose.md#統合イメージに残る値)にある。
