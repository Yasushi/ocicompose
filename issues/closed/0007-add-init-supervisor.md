# init でサービスを起動してヘルスチェックで準備完了を判定する

- Priority: High
- Created: 2026-11-16
- Completed: 2026-11-20
- Model: Opus 5.5
- Branch: feature/add-init-supervisor
- Polished: 2026-11-20
- Refreshed: 2026-11-20

## 前提となる issue

- `0002`（完了 2026-11-17）: `services.json` を読むため。
- `0006`（完了 2026-11-20）: chroot 先のコマンドとユーザーを解決するため。
- `0008`（完了 2026-11-20）: init はテストコマンドを `run --no-wait --` 経由で起動するため。`run` がなければ、完了条件のテストコマンドの終了コードを確かめられない。

## 関連 issue

- `0009`（open）: 公式の mysql と redis を使う起動を E2E テストで確かめる。
- `0010`（open）: この issue で移した停止処理を、docs/design.md の「停止」のとおりに変える。テストコマンドに SIGTERM を送った後に、テストコマンドの終了コードと 128 + シグナル番号のどちらを返すかは、0010 で決める。
- `0014`（open）: この issue のヘルスチェックに `retries` を加える。
- `0015`（open）: この issue のサービスとヘルスチェックの環境変数に、起動時のコンテナの環境変数を加える。
- `0019`（open）: この issue の init に、テストコマンドのユーザーの決定と `/run/ocicompose/runner.json` の書き出しを加える。

## 目的

イメージ内用バイナリに `init` サブコマンドを実装する。
init は統合イメージの PID 1 として動き、サービスを起動し、準備完了を判定し、テストコマンドを実行する（docs/design.md の「用語」）。
docs/design.md の「イメージ内用バイナリ」の `init -- [cmd...]` と、「実行時の動作」の「サービスの起動」が対象である。
停止処理は、この issue では次の「設計方針」の「停止」に書いた挙動で実装し、docs/design.md の「停止」に合わせる変更は 0010 で行う。

## 優先度根拠

統合イメージを `docker run` したときに最初に動くのが init である。
init がなければ、統合イメージでサービスもテストコマンドも動かせない。
0009 以降の E2E テストと、0010、0014、0015、0019 の機能追加は、いずれもこの issue の init を前提とする。

## 現状

### イメージ内用バイナリと統合イメージ

- `cmd/ocicompose-init/main.go` の `run` は `run`、`wait`、`exec`、`version` を受け付け、それ以外のサブコマンド（`init` を含む）を `unknown command` として終了コード 2（`exitUsage`）で返す。`run`、`wait`、`exec` の本体は `internal/runner` にあり、`run` は `runner.Run(args[1:], stderr)` の戻り値を終了コードにする。
- `internal/image/assemble.go` は、統合イメージの `Entrypoint` を `[spec.BinPath, "init", "--"]`（`/.ocicompose/ocicompose init --`）、`Cmd` を空、`User` を空（root）にする。`docker run <統合イメージ> ./it.sh` では、init は `init -- ./it.sh` の引数で起動する。
- `internal/supervisor` は存在しない。CODEBASE.md の「コードの配置」は、`internal/supervisor` を実装に合わせて追加するとしている。docs/design.md の「リポジトリの構成」は、`internal/supervisor` を init の本体（Linux 専用）としている。

### services.json の内容

`internal/spec` は、次の定数と型を持つ。

- パスの定数：`SpecPath`（`/.ocicompose/services.json`）、`BinPath`（`/.ocicompose/ocicompose`）、`RunDir`（`/run/ocicompose`）、`ReadyPath`（`/run/ocicompose/ready`）、`ServiceRoot(name)`（`/svc/<name>`）。
- `spec.Load(path)` は、schemaVersion の不一致、未知のキー、未知の依存の条件、負の時間をエラーにする。サービス名の重複や依存先の有無など、複数の値を突き合わせる検査はしない。
- `spec.Service` は `Name`、`Root`、`Argv`、`Env`（`KEY=VALUE` の配列）、`WorkDir`、`User`、`DependsOn`（依存先の名前から `ConditionStarted` か `ConditionHealthy` への対応）、`Health` を持つ。
- `spec.Health` は `Test`（実行する引数）、`Interval`、`Timeout`、`StartPeriod` を持つ。

`cmd/ocicompose` の build は、`services.json` を次のように書く。

- `Services` は compose ファイルに書いた順に並ぶ。
- `Argv` は、イメージの `ENTRYPOINT` と `CMD` を compose の `entrypoint` と `command` で上書きしてつないだ結果である。空の場合は build がエラーにする。
- `Health.Test` は、compose の `CMD-SHELL` の形をイメージの `SHELL`（なければ `/bin/sh -c`）で実行する引数に解決済みである。`Interval` と `Timeout` は、compose とイメージのどちらにもなければ 2 秒と 5 秒になる。`StartPeriod` は 0 になりうる。
- `DependsOn` には `service_completed_successfully` の依存を含めない。依存先が存在しない依存と、循環する依存は、`internal/compose` の解析がエラーにする。

### 使える関数

- `rootfs.LookPath(root, file, pathEnv)`：サービスの rootfs の中で `PATH` に従ってコマンドを探す。見つからなければ `rootfs.ErrNotFound` を包んだエラーを返す。
- `rootfs.LookupUser(root, spec)`：サービスの rootfs の `/etc/passwd` と `/etc/group` で、uid、gid、補助グループ、ホームディレクトリを決める。空の指定は uid 0 として解決する。
- `rootfs.Resolve(root, p)`：サービスの rootfs を `/` とみなしてシンボリックリンクを解決する。最後の要素が存在しなければエラーを返す。

## 設計方針

### パッケージの分け方

- init の本体を `internal/supervisor` に置く。`cmd/ocicompose-init` の `run` は、`init` サブコマンドの引数を `internal/supervisor` に渡し、その戻り値を終了コードとして返す。
- OS に依存しない判断（引数の解析、`OCICOMPOSE_READY_TIMEOUT` の解析、依存の検査、起動できるサービスの選択、`/etc/hosts` に書く内容の生成、終了ステータスから終了コードへの変換、サービスの出力への接頭辞の付与）は、ビルドタグのないファイルに置く。CODEBASE.md の単体テストを macOS でも実行するためである。
- プロセスの起動、chroot、mount、mknod、ゾンビプロセスの回収、シグナルの受信は、`_linux.go` のファイルに置く。
- Linux 以外では、`init` は `init is only supported on linux` のエラーを標準エラー出力に出し、終了コード 1 で終わる。
- ログは英語で、`[ocicompose] ` を先頭に付けて標準エラー出力に書く。

### 引数と環境変数

- `init` の引数の先頭が `--` なら、それを 1 つだけ取り除く。残りの引数をテストコマンドとする。`init` はオプションを受け付けない。
- 環境変数 `OCICOMPOSE_READY_TIMEOUT` は、準備完了を待つ時間である。値は `time.ParseDuration` の形式（例：`180s`、`3m`）で、未設定と空文字列は 180 秒とする。解析できない値と 0 以下の値は、引数の誤りとして終了コード 2 にする。試作は解析の失敗を無視して待ち時間を 0 にしており、準備完了を待たずに失敗していた。

### 起動の準備

次の順で行う。
どの手順でも、失敗したら、それまでに起動したサービスを「停止」の手順で止め、終了コード 1 で終わる。
試作はディレクトリの作成とファイルの書き込みの失敗を無視していたが、本番実装では呼び出し元に返す（docs/design.md の「試作から変える点」）。

1. `spec.Load(spec.SpecPath)` で `services.json` を読む。読めなければ終了コード 1 にする。`services.json` は build が書くものであり、利用者の compose ファイルや引数の誤りではないためである。
2. 依存を検査する。依存先がないサービスの名前と、循環する依存があれば、終了コード 1 にする。`spec.Load` はこれらを検査せず、検査しないまま起動すると、待ちが終わらずに準備完了の待ち時間を使い切るためである。
3. `spec.RunDir` を 0755 で作り、`spec.ReadyPath` があれば消す。初期状態を `docker commit` で焼き込んだイメージ（docs/design.md の「初期状態の焼き込み」）には、前回の実行で作った `ready` が残っているためである。
4. コンテナの `/etc/hosts` の末尾に、`127.0.0.1<TAB><全サービス名を空白でつないだもの>` の 1 行を追記する。同じ行がすでにあれば追記しない。Docker はコンテナの `/etc/hosts` を bind mount で置くので、ファイルを置き換えずに追記する。
5. サービスごとに、rootfs を次のように用意する。rootfs の中のパスは、親のディレクトリを `rootfs.Resolve` で解決してから扱う。サービスのイメージにある絶対パスのシンボリックリンク（例：`/svc/db/proc` が `/proc` を指す）をホストの側でたどると、コンテナの `/proc` などに mount や書き込みをしてしまうためである。
   - `proc`、`dev`、`sys`、`tmp`、`etc`、`run` のディレクトリを 0755 で作り、`tmp` を 1777 にする。
   - `etc/hosts` を消してから、次の 2 行で作る（0644）。消すのは、イメージの中で存在しない先を指すシンボリックリンクになっていることがあるためである。
     - `127.0.0.1<TAB>localhost <全サービス名を空白でつないだもの>`
     - `::1<TAB>localhost ip6-localhost ip6-loopback`
   - コンテナの `/etc/resolv.conf` が読めれば、`etc/resolv.conf` を消してから、同じ内容で作る（0644）。
   - `proc` に proc ファイルシステムを `MS_NOSUID|MS_NODEV|MS_NOEXEC` で mount し、`dev` にコンテナの `/dev` を、`sys` にコンテナの `/sys` を、それぞれ `MS_BIND|MS_REC` で bind mount する。
   - mount のどれかが失敗したら、そのサービスで mount したものを `MNT_DETACH` で外し、代替モードに切り替える。代替モードでは、`dev` に `null`（1, 3）、`zero`（1, 5）、`full`（1, 7）、`random`（1, 8）、`urandom`（1, 9）、`tty`（5, 0）を 0666 の文字デバイスとして mknod で作り、`dev/shm` と `dev/pts` を 1777 で作り、`dev/fd` を `/proc/self/fd` へのシンボリックリンクにする。`/proc` と `/sys` はないまま続ける。
   - 代替モードに切り替えたときは、失敗した mount と errno をログに出す。errno が `EPERM` なら `--cap-add SYS_ADMIN` を、`EACCES` なら `--security-opt apparmor=unconfined` を付けるよう案内する。mknod の失敗は、デバイス名と errno をログに出して続ける。
   - サービスごとに、mount と代替モードのどちらで用意したかをログに出す。

### サービスの起動

- 起動の判断は、1 つのイベントループで行う。イベントは、サービスの起動、ヘルスチェックの成功、プロセスの終了、準備完了の待ち時間の超過、シグナルの受信である。
- イベントのたびに、まだ起動していないサービスのうち、すべての依存の条件が満たされたものを `services.json` の順に起動する。条件は、`ConditionStarted` なら依存先を起動したこと、`ConditionHealthy` なら依存先が healthy になったことである。この選択は、起動済みと healthy のサービスの集合を受け取って起動するサービスの名前を返す関数にし、単体テストで確かめる。
- サービスのプロセスは次のように起動する。
  - コマンドは `rootfs.LookPath(Root, Argv[0], Env の PATH)` で探す。
  - ユーザーは `rootfs.LookupUser(Root, User)` で決め、uid、gid、補助グループを設定する。`Env` に `HOME` がなく、解決したホームディレクトリが空でなければ、`HOME=<ホームディレクトリ>` を加える。
  - `Root` に chroot し、`WorkDir`（空なら `/`）に移り、`Env` だけを環境変数として渡す。init の環境変数は渡さない。
  - 新しいプロセスグループにする。停止とヘルスチェックのタイムアウトで、子孫のプロセスまでまとめてシグナルを送るためである。
  - 標準入力は `/dev/null` にする。標準出力と標準エラー出力は 1 つのパイプにまとめ、init が各行の先頭に `<サービス名を 8 文字に左詰めしたもの>| ` を付けて init の標準出力に書く。
  - 行の読み取りは、長い行でも止めない。決まった長さを超える行は分けて書く。試作は 1 MiB を超える行で読み取りを止めており、パイプが詰まってサービスの書き込みが止まっていた。
- コマンドの探索、ユーザーの解決、プロセスの起動に失敗したら、`<サービス名>: start: <エラー>` をログに出し、終了コード 1 にする。
- サービスを起動したら、`<サービス名>: started pid <pid>: <Argv を空白でつないだもの>` をログに出す。

### ヘルスチェックと準備完了

- `Health` が nil のサービスは、起動した時点で healthy とする。
- `Health` があるサービスは、`Health.Test` を、サービスと同じ rootfs、ユーザー、作業ディレクトリ、環境変数で、新しいプロセスグループとして実行する。標準入力、標準出力、標準エラー出力は `/dev/null` にする。
- 終了コード 0 で終われば healthy とし、`<サービス名>: healthy (attempt <回数>)` をログに出して、それ以降は実行しない。
- `Health.Timeout` を過ぎても終わらなければ、プロセスグループに SIGKILL を送り、失敗として扱う。
- 実行の時刻は Docker と同じにする。サービスの起動から `Interval` 後に 1 回目を実行し、以降は前回の終了から `Interval` 後に実行する。`StartPeriod` の間も実行し、成功すれば healthy とする。
  - 試作は、起動から `StartPeriod` だけ待ってから 1 回目を実行していた。この方式では、サービスが早く準備できても `StartPeriod` まで準備完了にならない。
  - この issue では失敗の回数を数えないので、`StartPeriod` は実行の時刻に影響しない。`StartPeriod` の間の失敗を数えない規則は、0014 で `retries` とともに加える。
- ヘルスチェックのコマンドの起動に失敗したら、1 回目だけ理由をログに出し、失敗として扱って続ける。
- すべてのサービスが healthy になったら、`spec.ReadyPath` に RFC 3339 形式の時刻と改行を書いて（0644）作り、`READY (<全サービス名を , でつないだもの>)` をログに出す。
- 準備完了の待ち時間は、最初のサービスを起動する前から数える。待ち時間を過ぎても準備完了にならなければ、healthy でないサービスごとに `<サービス名>: not healthy after <待ち時間>` をログに出し、終了コード 1 にする。

### テストコマンド

- テストコマンドがあれば、準備完了の後に、`[spec.BinPath, "run", "--no-wait", "--", <テストコマンド>...]` を起動する。権限を落とす処理は `run`（0008）が行う。
- chroot はせず（runner の rootfs である `/` で動かす）、init の作業ディレクトリ（Docker が runner イメージの `WORKDIR` に設定する）と、init の環境変数をそのまま渡す。
- 標準入力、標準出力、標準エラー出力は、init のものをそのまま渡す。試作はテストコマンドの標準エラー出力を init の標準出力に向けており、テストコマンドの標準出力と標準エラー出力を分けられなかった。
- 新しいプロセスグループにし、init の標準入力が端末なら、そのプロセスグループを端末の前面にする。`docker run -it` で対話的なシェルを動かしたときに、背面のプロセスグループからの読み取りで SIGTTIN を受けて止まるのを避けるためである。
- `run` の起動に失敗したら、終了コード 1 にする。
- テストコマンドが終わったら、`command exited with <終了コード>` をログに出し、停止の処理に入る。
- テストコマンドがなければ、準備完了の後も動き続ける。`x-ocicompose.base` を省略し、ホストから公開ポートで接続する使い方（docs/design.md の「runner イメージ」の「役割」）のためである。

### ゾンビプロセスの回収

- init は SIGCHLD を受けるたびに、`wait4(-1, WNOHANG)` を返す値がなくなるまで繰り返す。
- 回収した pid が、init が起動したプロセス（サービス、ヘルスチェック、テストコマンド）であれば、その終了ステータスを起動した側に渡す。それ以外は、init に付け替えられた孤児のプロセスとして捨てる。
- プロセスの起動と pid の登録は、回収と同じロックの中で行う。起動の直後にプロセスが終わっても、終了ステータスを取り逃がさないためである。登録より先に回収されることがないので、試作のように登録のない pid の終了ステータスを保持し続けることはしない。
- `os/exec` の `Cmd.Wait` は使わない。`wait4(-1)` の回収と同じ pid を奪い合うためである。

### 停止

この節の挙動は 0010 で変える。

- 次のどれかで停止の処理に入る。
  - SIGTERM か SIGINT を受け取った。
  - テストコマンドが終わった。
  - サービスのプロセスが終わった。準備完了の前か後か、終了コードが 0 かどうかを問わない。`<サービス名>: exited unexpectedly (<終了コード>)` をログに出し、終了コード 1 にする。
  - 起動の失敗か、準備完了の待ち時間の超過。
- 動いているサービスのプロセスグループに SIGTERM を送り、`<サービス名>: SIGTERM` をログに出す。20 秒以内にすべて終わらなければ、残りに SIGKILL を送り、`<サービス名>: SIGKILL` をログに出す。テストコマンドにはシグナルを送らない。
- その後、終了コードを返して init を終える。PID 1 が終わると、カーネルが名前空間に残るプロセスをすべて終了させる。

### 終了コード

docs/design.md の「終了コード」の表に従う。

| 状況 | 終了コード |
|---|---|
| テストコマンドが終わった | `run` の終了コード。シグナルで終わった場合は 128 + シグナル番号 |
| `services.json` の読み込み、依存の検査、起動の準備、サービスの起動、`run` の起動に失敗した | 1 |
| サービスのプロセスが終わった | 1 |
| 準備完了の待ち時間を過ぎた | 1 |
| `OCICOMPOSE_READY_TIMEOUT` が解析できないか 0 以下である | 2 |
| テストコマンドを指定し、それが終わる前に SIGTERM か SIGINT で停止した | 128 + 受け取ったシグナルの番号 |
| テストコマンドを指定せず、SIGTERM か SIGINT で停止した | 0 |

シグナルで停止した場合の 2 行は、docs/design.md の表にない。
試作は常に 0 を返しており、CI のジョブの中断などで `docker stop` されると、テストが終わっていないのに `docker run` が 0 で終わっていた。
テストコマンドを指定しない使い方では、`docker stop` は通常の終わり方なので 0 にする。
この 2 行を docs/design.md の「終了コード」の表に加える。

## テスト方針

単体テストで、OS に依存しない判断を確かめる。
macOS と Linux のどちらでも実行できる。
モックとスタブは使わない。

- 引数の解析：先頭の `--` を 1 つだけ取り除く。`--` がない場合、`--` だけの場合、`-- -- x` の場合を確かめる。
- `OCICOMPOSE_READY_TIMEOUT` の解析：未設定と空文字列で 180 秒、`3m` で 3 分、解析できない値と `0s` と負の値でエラーになる。
- 依存の検査：依存先がないサービスと、循環する依存（自己参照と 3 つのサービスの循環）をエラーにする。
- 起動できるサービスの選択：依存のないサービス、`service_started` の依存、`service_healthy` の依存、複数の依存、起動済みのサービスを再び選ばないことを確かめる。起動済みの集合と healthy の集合を順に変えて、`services.json` の順に選ぶことを確かめる。
- `/etc/hosts` に書く内容：コンテナの `/etc/hosts` に追記する行と、サービスの rootfs の `/etc/hosts` の内容。コンテナの `/etc/hosts` に同じ行がすでにある場合に追記しないことを確かめる。
- 終了ステータスから終了コードへの変換：通常の終了とシグナルによる終了。
- シグナルで停止した場合の終了コード：テストコマンドを指定した場合（準備完了の前と、テストコマンドの実行中）と、指定しない場合。
- サービスの出力への接頭辞：複数行、最後の行に改行がない場合、決まった長さを超える行の分割。

プロセスの起動、chroot、mount、代替モード、ゾンビプロセスの回収は、root 権限と Linux のコンテナが必要なので、単体テストでは確かめない。
完了条件の手作業での確認と、0009 の E2E テストで確かめる。

## 完了条件

- `internal/supervisor` と `cmd/ocicompose-init` の `init` サブコマンドが、設計方針のとおりに動く。
- テスト方針の単体テストがあり、`make check` が通る。
- 手元の Docker で次の確認を行い、使った compose ファイル、コマンド、結果を `## 解決方法` に書いている。runner には `sh` を持つイメージ（busybox など）を使う。
  - `healthcheck` に `redis-cli ping` を書いた公式の redis と、それに `service_healthy` で依存するサービスを起動し、ログで起動の順序と準備完了が分かる。
  - テストコマンド `sh -c 'exit 3'` で、コンテナが終了コード 3 で終わる。
  - テストコマンドなしで起動したコンテナで、`docker exec` で `/run/ocicompose/ready` があることを確かめられる。
  - 必ず失敗するヘルスチェックと `-e OCICOMPOSE_READY_TIMEOUT=5s` で、コンテナが終了コード 1 で終わる。
  - `--cap-add SYS_ADMIN` なしで起動すると、代替モードに切り替えた旨と案内がログに出る。
  - テストコマンド `sleep 60` の実行中に `docker stop` すると、コンテナが終了コード 143（128 + SIGTERM の 15）で終わる。テストコマンドなしで起動したコンテナを `docker stop` すると、終了コード 0 で終わる。
- `make check` と手作業での確認を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- CODEBASE.md の「コードの配置」の表で、`cmd/ocicompose-init/` の説明に `init` を加え、`internal/supervisor/` の行を加えている。
- `cmd/ocicompose-init/main.go` のパッケージコメントと使い方の表示に `init` を加えている。
- docs/design.md の「終了コード」の表に、シグナルで停止した場合の 2 行を加えている。
- CHANGELOG.md の `## develop` の ADD に、イメージ内用バイナリの `init` サブコマンドを実装した旨のエントリがある。

## 解決方法

`internal/supervisor` に `init` の本体を実装し、`cmd/ocicompose-init` の `init` サブコマンドから呼ぶようにした。
単体テスト、`make check`、手元の Docker での手作業の確認は、すべて完了条件どおりの結果になった。
`docker run -it` でテストコマンドのプロセスグループを端末の前面にする処理は、確かめていない。

### 変更内容

- `internal/supervisor/supervisor.go`（ビルドタグなし）：入口の `Run`、引数の解析（`parseArgs`）、`OCICOMPOSE_READY_TIMEOUT` の解析（`parseReadyTimeout`）、依存の検査（`checkDeps`）、起動できるサービスの選択（`startable`）、`/etc/hosts` に書く内容の生成（`containerHostsLine`、`hostsAppendix`、`serviceHosts`）、終了コードの決定（`statusExitCode`、`stopExitCode`）、出力への接頭辞の付与（`outputPrefix`、`copyLines`）、`HOME` の追加（`withHome`）、mount の失敗に対する案内（`mountHint`）、rootfs の中のディレクトリとファイルの用意（`ensureDir`、`replaceFile`）を置いた。
- `internal/supervisor/supervisor_linux.go`：起動の準備（`prepare`、`prepareRootfs`、`fallbackDev`）、イベントループ（`loop`）、プロセスの起動（`syscall.ForkExec`）、ゾンビプロセスの回収（`procTable`）、ヘルスチェック、停止（`shutdown`）を置いた。
- `internal/supervisor/supervisor_other.go`（`!linux`）：`init is only supported on linux` を出して終了コード 1 で終わる。
- `cmd/ocicompose-init/main.go`：`init` を振り分け、パッケージコメントと使い方の表示に加えた。
- docs/design.md の「終了コード」の表に、シグナルで停止した場合の 2 行を加えた。CODEBASE.md の「コードの配置」の表と CHANGELOG.md の `## develop` の ADD を更新した。

### 設計方針に書かれていない点の扱い

- `checkDeps` は、依存先がない依存と循環する依存に加えて、サービス名の重複もエラーにする。init はサービスの状態を名前で引くので、重複すると状態が一意に決まらないためである。
- `ensureDir` は、親のディレクトリに加えて、最後の要素のシンボリックリンクも rootfs の中で解決する。解決できない（存在しない先を指すか循環する）リンクは消してディレクトリを作る。親だけを解決すると、`/svc/<名前>/proc` 自体が `/proc` を指すリンクのときに、`mount` がホストの側でリンクをたどり、コンテナの `/proc` に mount するためである。
- `copyLines` は、改行を除いて 64 KiB ちょうどの行を分けた後に、残りの改行だけの空の行を書かない。
- 停止の処理の最後に、サービスの出力の残りを書き終えるまで最大 1 秒（`flushTimeout`）待つ。サービスが起動した子孫のプロセスがパイプを開いたまま残ると読み取りが EOF にならないので、上限を設けた。
- 停止の処理に入るときに、実行中のヘルスチェックのプロセスグループに SIGKILL を送る。

### 単体テスト

`make check`（`go vet`、`golangci-lint run`、`go test -race ./...`）が通る。
Linux 向けのファイルは macOS ではビルドされないので、`GOOS=linux golangci-lint run ./...` も実行し、指摘がないことを確かめた。
`GOOS=linux GOARCH=arm64 go test -c` で作ったテストのバイナリを `debian:13` のコンテナで実行し、`internal/supervisor` の単体テストが Linux でも通ることを確かめた。

### 手作業での確認

実行した環境は次のとおりである。

- ホスト：macOS 26.6.2、arm64
- Docker：Docker Desktop 4.100.0（Engine 29.9.3、linux/arm64、カーネル 7.0.14-linuxkit）

確認に使った compose ファイルは次の 3 つである。

```yaml
# compose.yml
x-ocicompose:
  base: docker.io/library/busybox:1.37
services:
  cache:
    image: docker.io/library/redis:8
    healthcheck:
      test: redis-cli ping
      interval: 1s
      timeout: 3s
  app:
    image: docker.io/library/busybox:1.37
    command: sh -c 'echo app started after cache; exec sleep 3600'
    depends_on:
      cache:
        condition: service_healthy
```

```yaml
# fail.yml
x-ocicompose:
  base: docker.io/library/busybox:1.37
services:
  broken:
    image: docker.io/library/busybox:1.37
    command: sleep 3600
    healthcheck:
      test: exit 1
      interval: 1s
```

```yaml
# plain.yml
x-ocicompose:
  base: docker.io/library/busybox:1.37
services:
  app:
    image: docker.io/library/busybox:1.37
    command: sleep 3600
```

`make build` の後、`./bin/ocicompose build -f <ファイル> -t ocicompose-0007:<main|fail|plain> --load` で統合イメージを作った。
表の `<権限>` は `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` を表す。

| 確認する項目 | コマンド | 結果 | 終了コード |
|---|---|---|---|
| 起動の順序と準備完了、テストコマンドの終了コード | `docker run --rm <権限> ocicompose-0007:main sh -c 'exit 3'` | ログが `cache: started` → `cache: healthy (attempt 1)` → `app: started` → `READY (app,cache)` → `command exited with 3` → `app: SIGTERM`、`cache: SIGTERM` の順に出た。サービスの出力は `cache   \| ` と `app     \| ` の接頭辞付きで出た | 3 |
| テストコマンドなしでの準備完了のファイル | `docker run -d <権限> ocicompose-0007:main` の後、`docker exec` で `/.ocicompose/ocicompose wait --timeout 30s` と `cat /run/ocicompose/ready` | `wait` は終了コード 0、`ready` の内容は `2026-11-20T13:56:38Z`。コンテナの `/etc/hosts` の末尾に `127.0.0.1<TAB>app cache` が追記された | なし |
| テストコマンドなしでの `docker stop` | 上のコンテナを `docker stop` | `received SIGTERM, stopping` の後に各サービスに SIGTERM を送った | 0 |
| テストコマンドの実行中の `docker stop` | `docker run -d <権限> ocicompose-0007:main sleep 60` で準備完了を待ってから `docker stop` | `received SIGTERM, stopping` の後に各サービスに SIGTERM を送った | 143 |
| 準備完了の待ち時間の超過 | `docker run --rm <権限> -e OCICOMPOSE_READY_TIMEOUT=5s ocicompose-0007:fail true` | `broken: not healthy after 5s` | 1 |
| 代替モード | `docker run --rm ocicompose-0007:plain sh -c 'ls -l /svc/app/dev; exit 0'` | `app: mount proc on /svc/app/proc: operation not permitted; falling back to device nodes without /proc and /sys (add --cap-add SYS_ADMIN to docker run)` と `app: rootfs prepared in fallback mode` が出た。`/svc/app/dev` に `null`、`zero`、`full`、`random`、`urandom`、`tty`（0666 の文字デバイス）、`shm` と `pts`（1777）、`/proc/self/fd` を指す `fd` があった | 0 |

`--cap-add SYS_ADMIN` なしで `ocicompose-0007:main` を起動すると、代替モードの案内は出たが、redis 8 が `Failed to test the kernel for a bug that could lead to data corruption during background save` を出して終了コード 1 で終わり、init は `cache: exited unexpectedly (1)` で終了コード 1 になった。
redis が `/proc` を読めずにカーネルの検査に失敗したためと推定される。代替モードは `/proc` なしで続ける設計なので、`/proc` を必要とするサービスは代替モードでは動かない。
代替モードのデバイスは、redis を含まない `plain.yml` で確かめた。

`EACCES` に対する `--security-opt apparmor=unconfined` の案内は確かめていない。この環境では mount の失敗が `EPERM` になり、`EACCES` を起こせなかったためである。
案内の文言の決定は `TestMountHint` で確かめた。

### PR とマージコミット

- PR：https://github.com/Yasushi/ocicompose/pull/10
- マージコミット：`f915baa`（`main` への squash merge）
