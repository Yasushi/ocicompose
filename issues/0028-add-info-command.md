# 不具合の報告に要る情報を集めて表示するサブコマンドを加える

- Priority: Low
- Created: 2026-12-27
- Completed: {YYYY-MM-DD}
- Model: Claude
- Branch: feature/add-info-command
- Polished: 2026-12-28

## 関連 issue

- `0021`（open）: OSS の付帯ファイル。この issue は 0021 の派生である。0021 が作る不具合報告のテンプレート（`.github/ISSUE_TEMPLATE/bug_report.yml`）で必須にする欄のうち、ocicompose が機械的に集められるものを、このサブコマンドで集める。テンプレートとこのサブコマンドの出力のつなぎ方は、この issue の `## 判断待ち` の Q2 で決め、0021 とこの issue のうち後に実装するほうがテンプレートに反映する。
- `0018`（open）: `--pull`。docker CLI が見つからない場合とデーモンに接続できない場合の扱いと、そのときの docker CLI の出力を調べている。このサブコマンドも docker CLI を呼ぶので、docker CLI が見つからない場合の文言（`docker command not found in PATH`）を 0018 にそろえる。
- `0022`（open）: 利用者向けの文書。不具合を報告するときの手順として、このサブコマンドの使い方を書く対象になる。

## 目的

不具合の報告に要る情報のうち、ocicompose が機械的に集められるものを、1 回のコマンドで表示できるようにする。
報告者が情報を手で集める手間を減らし、報告に必要な情報の抜けと誤りを減らすためである（2026-12-27 のユーザーの依頼）。

## 優先度根拠

不具合の報告を受け付けるのは、0021 でリポジトリを公開してからである。
それまでは報告者が手で情報を書けば足り、ほかの機能の前提にもならないので、Low とする。

## 現状

### 不具合報告のテンプレート（0021 の設計方針。まだファイルはない）

`bug_report.yml` の欄のうち、機械的に集められるものは次の 4 つである。

| id | 種類 | 見出し | 必須 |
|---|---|---|---|
| `version` | input | ocicompose のバージョン | する |
| `host` | input | ホスト OS とアーキテクチャ（例：macOS 15 arm64、Ubuntu 24.04 amd64） | する |
| `runtime` | dropdown | コンテナランタイム（Docker Engine、Docker Desktop、colima、その他） | する |
| `docker-version` | textarea | `docker version` の出力（`render: text`） | する |

残りの欄（実行した `ocicompose build` のコマンド、統合イメージの起動のコマンド、compose.yml、起きたこと、期待した動作、ログ）は、報告者が書く。
`runtime` は dropdown なので、コマンドの出力を貼ることはできず、報告者が選ぶ。

### ホスト用 CLI（`cmd/ocicompose`）

- サブコマンドは `build` と `version` である。`version` は、`internal/version` の `version.String()` を 1 行で標準出力に書き、引数があれば終了コード 2 で終わる（`main.go` の `run`）。
- `main.go` の `usage` は、`ocicompose build ...` と `ocicompose version` の 2 行である。
- `build` の `--platform` の既定値は `"linux/" + runtime.GOARCH` である（`build.go`）。ホスト用 CLI のバイナリのアーキテクチャが、統合イメージの既定のアーキテクチャになる。
- docker CLI は、`internal/image/fetch.go` の `docker save` と、`cmd/ocicompose/build.go` の `docker load` で、`exec.CommandContext(ctx, "docker", ...)` として呼んでいる。
- CLI の出力（使い方、ログ、エラー）は英語である（AGENTS.md の「ログメッセージは全て英語にすること」）。
- `golang.org/x/sys` はすでに依存にある（`go.mod`）。
- ホスト用 CLI の配布対象は darwin と linux の amd64、arm64 である（docs/design.md の「配布」）。

### イメージ内用バイナリと統合イメージ

- イメージ内用バイナリは、`init`、`run`、`wait`、`exec`、`version` のサブコマンドを持つ。統合イメージには `/.ocicompose/ocicompose`（`spec.BinPath`）として置かれる。
- 統合イメージには、ラベル `io.ocicompose.version`（`image.LabelVersion`）と `io.ocicompose.services`（`image.LabelServices`）が付く（`internal/image/assemble.go`）。

### docker CLI の出力（2026-12-28 にこの環境で確かめた値）

この環境は Linux（amd64）で、Docker Engine 29.10.2 のデーモンを手で起動して確かめた。
Docker Desktop、colima、OrbStack、Podman の値は確かめていない。

- `docker version` は、デーモンに接続できると Client と Server の節を標準出力に書く。Client の節には `Context:` の行がある。
- `docker version --format '{{json .Server}}'` の `Platform.Name` は `Docker Engine - Community` だった。
- `docker context show` は `default` を出力した。
- `docker info --format '{{json .}}'` の値のうち、利用者を特定しうるか秘密になりうるものは次のとおりだった。
  - `Name` はホスト名（この環境では `vm`）。
  - `ID` はデーモンの UUID。
  - `NoProxy` は社内のホスト名を含むプロキシの除外リスト。`HttpProxy`、`HttpsProxy` も同じ種類の値である。
  - `DockerRootDir`、`Containerd.Address` はパスである。
  - `RegistryConfig`、`IndexServerAddress`、`Labels`、`Swarm` も、ミラーのホスト名やクラスターの情報を含みうる。
- 報告に役立つ値は次のとおりだった。`ServerVersion`（`29.10.2`）、`OperatingSystem`（`Ubuntu 24.04.5 LTS`）、`OSType`（`linux`）、`KernelVersion`（`6.18.44-fc-v5796`）、`Architecture`（`x86_64`）、`Driver`（`overlayfs`）、`DriverStatus` の `driver-type`（`io.containerd.snapshotter.v1`。containerd のイメージストアを使っていることを示す）、`CgroupVersion`（`1`）、`CgroupDriver`（`cgroupfs`）、`SecurityOptions`（`name=seccomp,profile=builtin`）。
- デーモンに接続できない場合（`DOCKER_HOST=unix:///nonexistent/docker.sock`）、`docker version` は Client の節を標準出力に書き、標準エラー出力に `failed to connect to the docker API at unix:///nonexistent/docker.sock; ...` を書いて、終了コード 1 で終わった。標準エラー出力にはソケットのパスが入る。colima のソケットは利用者のホームディレクトリの下にあるので、そのまま出すとユーザー名が入る。
- docker CLI が `PATH` にない場合、Go の `exec.Command` は `exec.ErrNotFound` を返す（0018 の「現状」）。

## 設計方針

### サブコマンド

- ホスト用 CLI にサブコマンドを加える。名前は `## 判断待ち` の Q1 で決める。以下では仮に `ocicompose info` と書く。
- 引数は取らない。引数があれば、`version` と同じく `info: unexpected arguments: [...]` を標準エラー出力に書いて終了コード 2 で終わる。
- 集めた情報を標準出力に書き、終了コード 0 で終わる。集められない項目があっても終了コード 0 にし、その項目には理由を書く。報告の材料を集めるコマンドが、報告したい不具合の状況（docker CLI がない、デーモンが止まっているなど）で失敗しないようにするためである。
- `main.go` の `usage` に `ocicompose info` の行を加える。
- 本体は `cmd/ocicompose/info.go` に置く。OS の情報の取り方はビルドタグで分け、`info_darwin.go`、`info_linux.go`、それ以外の OS 向けの `info_other.go` に置く。`info_other.go` は `runtime.GOOS` だけを返す。配布対象ではない OS でも `go build ./...` と `go vet ./...` が通るようにするためである。

### 出力の形式

報告にそのまま貼れるように、Markdown で書く。
見出しと項目名は、ほかの CLI の出力と同じく英語にする。
次の 4 つの節を、この順に書く。

````markdown
### ocicompose
- version: v0.1.0
- binary: darwin/arm64

### Host
- os: macOS 15.2
- kernel: Darwin 24.2.0
- rosetta: no

### Container runtime
- detected: Docker Desktop
- docker context: desktop-linux
- DOCKER_HOST: not set
- server platform: Docker Desktop 4.37.1 (178610)
- server version: 29.1.3
- operating system: Docker Desktop
- os type: linux
- kernel: 6.10.14-linuxkit
- architecture: aarch64
- storage driver: overlayfs (driver-type: io.containerd.snapshotter.v1)
- cgroup: 2 (systemd)
- security options: name=seccomp,profile=builtin, name=cgroupns

### docker version
```text
（docker version の標準出力をそのまま）
```
````

上の値は形式を示す例であり、macOS と Docker Desktop で確かめた値ではない。

- 集められなかった項目は、値の代わりに `unavailable (<理由>)` と書く。理由は英語の固定の文言にする（「docker CLI の失敗の扱い」）。
- Q2 の答えにかかわらず、この形式は変えない。テンプレートの 1 つの欄にまとめて貼る場合も、欄ごとに節を分けて貼る場合も、節の見出しで区切れるためである。

### 各項目の取り方

`ocicompose` の節：

- `version` は `version.String()` と同じ値である。
- `binary` は `runtime.GOOS` と `runtime.GOARCH` である。`build` の `--platform` の既定値がこのアーキテクチャから決まるので、ホストのアーキテクチャではなくバイナリのアーキテクチャを書く。

`Host` の節：

- macOS（`info_darwin.go`）：
  - `os` は `macOS ` に続けて、`unix.Sysctl("kern.osproductversion")` の値を書く。
  - `kernel` は `Darwin ` に続けて、`unix.Sysctl("kern.osrelease")` の値を書く。
  - `rosetta` は、`unix.SysctlUint32("sysctl.proc_translated")` が 1 なら `yes`、0 なら `no` と書く。Apple Silicon の Mac で amd64 のバイナリを Rosetta で動かすと、`--platform` の既定値が `linux/amd64` になり、統合イメージがエミュレーションで動くためである。sysctl が見つからない場合（Intel の Mac）は `no` と書く。
  - 外部コマンド（`sw_vers`、`uname`）は使わない。`golang.org/x/sys/unix` だけで取れるためである。
  - これらの sysctl の名前と値は、この環境（Linux）では確かめていない。実装のときに macOS で確かめる。
- Linux（`info_linux.go`）：
  - `os` は、`/etc/os-release` の `PRETTY_NAME` の値を書く。`/etc/os-release` がなければ `/usr/lib/os-release` を読む（os-release(5) の探索順）。どちらもないか `PRETTY_NAME` がなければ、`NAME` と `VERSION_ID` をつないだ値を書き、それもなければ `Linux` と書く。値は os-release(5) の書式に従って、引用符を外し、エスケープを解く。
  - `kernel` は、`unix.Uname` の `Release` を書く。
  - `wsl` は、`kernel` の値が `microsoft` を含めば（大文字と小文字を区別しない）`yes`、含まなければ `no` と書く。WSL のカーネルの版の文字列（WSL2 は `-microsoft-standard-WSL2`、WSL1 は `-Microsoft`）に基づく判定である。WSL では確かめていない。
- それ以外の OS：`os` に `runtime.GOOS` を書き、`kernel` は書かない。

`Container runtime` の節：

- `docker context` は `docker context show` の出力（1 行）を書く。
- `DOCKER_HOST` は、環境変数 `DOCKER_HOST` が空でなければ `set`、空なら `not set` と書く。値は書かない。`tcp://` のホスト名を含みうるためである。`DOCKER_HOST` は docker context より優先するので（0018 の「現状」）、設定されていることだけは知らせる。
- `server platform` と `server version` は、`docker version --format '{{json .Server}}'` の `Platform.Name` と `Version` を書く。
- `operating system`、`os type`、`kernel`、`architecture`、`storage driver`、`cgroup`、`security options` は、`docker info --format '{{json .}}'` を読み、次のフィールドだけを取り出して書く。
  - `OperatingSystem`、`OSType`、`KernelVersion`、`Architecture`。
  - `Driver` と、`DriverStatus` のうち名前が `driver-type` の値。`DriverStatus` のほかの値はパスを含みうるので書かない。
  - `CgroupVersion` と `CgroupDriver`。
  - `SecurityOptions`（カンマと空白でつなぐ）。AppArmor、SELinux、rootless、userns の有無が分かり、docs/design.md の「動作環境」の正式対応と非保証の区別に使える。
- `docker info` のほかのフィールドは書かない。取り出すフィールドを列挙し、それ以外を捨てる。docker の版が上がってフィールドが増えても、新しいフィールドが出力に入らないようにするためである。`docker info` の出力をそのまま出すことはしない。
- `detected` は、次の規則を上から順に当てはめて最初に当てはまったものを書く。どれにも当てはまらなければ `unknown` と書く。判別に使った値（docker context、server platform、operating system、security options）は、判別の結果にかかわらず書く。判別の規則が外れても、保守する側が値から判断できるようにするためである。

  | 条件 | `detected` |
  |---|---|
  | `server platform` か `operating system` が `Docker Desktop` を含む | `Docker Desktop` |
  | `docker context` が `colima` か、`colima-` で始まる | `colima` |
  | `operating system` が `OrbStack` | `OrbStack` |
  | `docker context` が `rancher-desktop` | `Rancher Desktop` |
  | `server platform` が `Podman` を含む | `Podman` |
  | `server platform` が `Docker Engine` で始まり、`security options` が `name=rootless` を含む | `Docker Engine (rootless)` |
  | `server platform` が `Docker Engine` で始まる | `Docker Engine` |

  この環境で確かめたのは、最後の行（Docker Engine）だけである。ほかの行の値は、実装のときにそれぞれのランタイムで確かめる。確かめられなかったランタイムの行は規則に入れず、`unknown` と判別の値で報告してもらう。

`docker version` の節：

- `docker version` の標準出力をそのまま書く。テンプレートの `docker-version` の欄が求めるものと同じであり、Client の節の `Context:` 以外に利用者を特定しうる値を含まないためである。

### docker CLI の失敗の扱い

- docker CLI の呼び出しは、それぞれ 10 秒で打ち切る（`exec.CommandContext` と `context.WithTimeout`）。起動中の Docker Desktop のようにデーモンが応答しない場合に、このコマンドが止まったままにならないようにするためである。
- docker CLI の標準エラー出力は、出力に含めない。デーモンに接続できない場合のメッセージに、ソケットのパス（colima ではホームディレクトリの下）が入るためである。理由は次の固定の文言にする。
  - docker CLI が見つからない（`exec.ErrNotFound`）：`docker command not found in PATH`。0018 のビルドのログの文言と同じである。
  - 打ち切った：`docker command timed out after 10s`。
  - 終了コードが 0 以外：`docker command exited with status <終了コード>; its error output is omitted because it may contain paths or host names`。
- docker CLI が見つからない場合は、`Container runtime` の節の docker CLI から取る項目と、`docker version` の節を、すべて `unavailable (docker command not found in PATH)` にする。docker CLI を 2 回目以降は呼ばない。
- `docker version` が終了コード 0 以外で終わった場合も、標準出力（Client の節）があれば `docker version` の節に書き、その下に理由を書く。デーモンに接続できなくても、クライアントの版と docker context は報告に役立つためである。
- `docker version` がデーモンに接続できなかった場合も、`docker info` と `docker version --format` は呼ぶ。失敗の理由を項目ごとに書く。呼び出しを省くための判定（標準エラー出力の文言の判別）を持たないためである。

### 秘密の値と利用者を特定しうる値

- 出力に書くのは、「各項目の取り方」で列挙した値だけである。ホスト名、ユーザー名、ホームディレクトリ、環境変数の値（`DOCKER_HOST` を含む）、プロキシの設定、レジストリの設定、docker CLI の標準エラー出力は書かない。
- 出力の全体で、ホームディレクトリのパス（`os.UserHomeDir` の値）を `~` に置き換える。列挙した値にパスは入らない見込みだが、docker の版によって値の形が変わった場合に備えるためである。ホームディレクトリが取れない場合と `/` の場合は置き換えない。

### 文書

- docs/design.md の「コマンド」の「ホスト用 CLI」の使い方に `ocicompose info` の行を加え、何を出力し、何を出力しないかを短く書く。
- CODEBASE.md の「コードの配置」の `cmd/ocicompose/` の行に、`info` サブコマンドを加える。
- 0022 の利用者向けの文書には、0022 の実装のときに不具合の報告の手順として書く。この issue では書かない。

## スコープ外

- 統合イメージの中のイメージ内用バイナリに、同じ種類のサブコマンドを加えること。テンプレートが必須にする欄はどれもホストで集められる。コンテナの中の情報（カーネルの版、AppArmor と SELinux の有無）の主なものは、`docker info` の `KernelVersion` と `SecurityOptions` で分かる。起動時の不具合ではコンテナに `docker exec` できないこともあるので、イメージ内用バイナリのサブコマンドでは集められない場合がある。必要になったら別の issue で扱う。
- 統合イメージのラベル（`io.ocicompose.version` など）を読むこと。どの統合イメージの不具合かは報告者が書くことであり、引数でイメージを受け取ると、イメージがない場合の扱いなど、このサブコマンドの役割が広がるためである。
- 出力を JSON などの機械向けの形式で出すオプション。報告に貼ることだけが用途であるためである。

## テスト方針

モックやスタブを使わない規約に従う。
docker CLI を呼ぶ部分は、0018 と同じく、単体テストでは docker CLI が見つからない場合（`PATH` を空のディレクトリにする）だけを確かめ、デーモンを使う場合は E2E テストで確かめる。

### 単体テスト（`cmd/ocicompose/info_test.go`）

- os-release の解析：引用符（`"`、`'`）、エスケープ、コメント行、`PRETTY_NAME` がない場合（`NAME` と `VERSION_ID` を使う）、どちらもない場合（`Linux`）を、文字列の入力で確かめる。
- WSL の判定：WSL2 と WSL1 のカーネルの版の文字列で `yes`、通常のカーネルの版で `no` になることを確かめる。
- ランタイムの判別：判別の規則の表の各行と、どれにも当てはまらない場合（`unknown`）を、入力の値の組で確かめる。
- `docker info` の取り出し：`Name`、`ID`、`HttpProxy`、`HttpsProxy`、`NoProxy`、`DockerRootDir`、`RegistryConfig`、`Labels`、`DriverStatus` の `driver-type` 以外の値に、目印の文字列を入れた JSON を入力にする。出力にどの目印も含まれず、取り出すフィールドの値が含まれることを確かめる。
- ホームディレクトリの置き換え：`HOME` を一時ディレクトリにして、そのパスを含む値が `~` に置き換わること、`HOME` が `/` のときに置き換えないことを確かめる。
- `PATH` を空のディレクトリにして `run([]string{"info"}, ...)` を呼ぶ：終了コード 0 で、`ocicompose` と `Host` の節があり、docker CLI から取る項目がすべて `unavailable (docker command not found in PATH)` であること。
- 引数を付けて呼ぶ：終了コード 2 で、標準エラー出力に `info: unexpected arguments` があること。
- Linux で実行した場合は、`os` が実行した環境の `/etc/os-release` の `PRETTY_NAME` と一致することを確かめる。macOS で実行した場合は、`os` が `macOS ` で始まることを確かめる。

### E2E テスト（`e2e/info_test.go`）

`bin/ocicompose info` を実行し、次を確かめる。

- 終了コード 0 で、`server version` が `docker version --format '{{.Server.Version}}'` の値と一致すること。
- 出力に、`docker info --format '{{.Name}}'` の値（ホスト名）、`docker info --format '{{.ID}}'` の値、`os.Hostname` の値、ホームディレクトリのパスが含まれないこと。ホスト名が 3 文字以下の場合は、ほかの語の一部と区別できないので、ホスト名の確認だけを省き、その旨をテストのログに書く。
- `DOCKER_HOST=unix:///nonexistent/docker.sock` を加えて実行すると、終了コード 0 で、`docker version` の節に Client の節があり、出力に `/nonexistent/docker.sock` が含まれないこと。

## 完了条件

- 設計方針のとおりに実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `## 判断待ち` の Q1 と Q2 の答えが設計方針に反映されている。0021 より後に実装する場合は、Q2 の答えのとおりに `bug_report.yml` を変えている。
- 出力に秘密の値と利用者を特定しうる値が含まれないことを、`## 解決方法` に確かめた方法とともに書いている。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）と、ランタイムの判別の規則を確かめたランタイムを、`## 解決方法` に書いている。macOS の `Host` の節を確かめていない場合は、そのことを書いている。
- docs/design.md と CODEBASE.md が、設計方針の「文書」のとおりに変わっている。
- CHANGELOG.md の `## develop` の `ADD` に、次の趣旨のエントリがある：不具合の報告に要る情報（ocicompose のバージョン、ホスト OS、コンテナランタイム、`docker version` の出力）を表示する `info` サブコマンドを加えた。ホスト名、パス、プロキシの設定などは出力しない。Docker が使えない場合も、集められた情報を表示して終了コード 0 で終わる。

## 判断待ち

- Q1: サブコマンドの名前。
  - A（推奨）：`ocicompose info`。ファイル名と `Branch:` がすでにこの名前である。`docker info` と同じく環境の情報を表示するコマンドとして読める。
  - B：`ocicompose bug-report`。不具合の報告のためのコマンドであることが名前で分かる（`git bugreport` と同じ考え方）。ファイル名と `Branch:`（`feature/add-bug-report-command`）を変える。
  - 影響：設計方針（サブコマンド、文書）、テスト方針、完了条件の CHANGELOG のエントリ、ファイル名、`Branch:`。
  - 回答：
- Q2: 0021 の不具合報告のテンプレートと、このサブコマンドの出力のつなぎ方。
  - A（推奨）：テンプレートの `version`、`host`、`runtime`、`docker-version` の 4 つの欄を、1 つの必須の textarea（`id: environment`、見出し「環境」、`render` なし）にまとめる。説明に「`ocicompose info` の出力をそのまま貼る。実行できない場合は、ocicompose のバージョン、ホスト OS とアーキテクチャ、コンテナランタイム、`docker version` の出力を書く」と書く。報告者は 1 回貼れば済み、`docker info` から取った値（cgroup、セキュリティオプションなど）も報告に入る。dropdown がなくなるので、コンテナランタイムを選んでもらうことはできない。
  - B：テンプレートの 4 つの欄はそのまま残し、各欄の説明で、`ocicompose info` の出力の対応する節を貼るよう案内する。`runtime` は dropdown のままで、報告者が選ぶ。欄ごとに整理された報告になるが、報告者は 3 回貼って 1 回選ぶことになり、`docker info` から取った値を貼る欄がない。
  - 影響：0021 の設計方針（`.github/ISSUE_TEMPLATE` の `bug_report.yml` の欄）、この issue の完了条件。出力の形式は変わらない。
  - 回答：

## 解決方法
