# run と wait と exec のサブコマンドを実装する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/add-run-wait-exec
- Polished: 2026-11-20
- Refreshed: 2026-11-20

## 前提となる issue

- `0002`（完了 2026-11-17）: `services.json` を読むため。
- `0006`（完了 2026-11-20）: コマンドとユーザーを解決するため。

## 関連 issue

- `0007`（open）: init がテストコマンドを `run --no-wait --` 経由で実行するので、0007 はこの issue を前提とする。`wait` と `run` が待つ `/run/ocicompose/ready` は init が作るが、パスは `spec.ReadyPath` として定義済みであり、この issue の単体テストはファイルを作って確かめられる。
- `0009`（open）: 権限を落とした結果（uid、CapEff、CapBnd、NoNewPrivs、mount の可否、ほかのサービスへのシグナルの可否）を E2E テストで確かめる。
- `0015`（open）: `exec` に、init が書く `/run/ocicompose/env/<サービス名>.json` の環境変数を使わせる。
- `0019`（open）: `run` が読むテストコマンドのユーザーを、`services.json` の `runner.user` から `/run/ocicompose/runner.json` に変える。

## 目的

イメージ内用バイナリに `run`、`wait`、`exec` のサブコマンドを実装する。

- `run`：テストコマンドを、ケーパビリティを落とし、指定のユーザーに切り替えて、runner の rootfs で実行する。init（0007）がテストコマンドの実行に使い、利用者も `docker exec` から使う。
- `wait`：準備完了まで待つ。利用者が `docker exec` から使う。
- `exec`：サービスの rootfs の中で、root のままコマンドを実行する。デバッグ用である。

docs/design.md の「イメージ内用バイナリ」、「終了コード」、「テストコマンドの権限を落とす機能」が対象である。

## 優先度根拠

init（0007）はテストコマンドを `run` 経由で実行するので、`run` がなければテストコマンドを動かせない。
0007 はこの issue を前提とする。

## 現状

### イメージ内用バイナリ

- `cmd/ocicompose-init/main.go` の `run` は `version` だけを受け付け、それ以外のサブコマンドを `unknown command` として終了コード 2（`exitUsage`）で返す。
- `internal/runner` は存在しない。docs/design.md の「リポジトリの構成」は、`internal/runner` を権限を落としてコマンドを実行する処理（Linux 専用）としている。

### 使える定数と関数

- `internal/spec`：`SpecPath`（`/.ocicompose/services.json`）、`ReadyPath`（`/run/ocicompose/ready`）、`spec.Load`。
- `spec.Runner` は `User`（テストコマンドのユーザー。空なら root）と `Privileged`（true ならケーパビリティを落とさない）を持つ。build は `User` を `x-ocicompose.user`、なければ runner イメージの `USER` から決める。
- `spec.Service` は `Name`、`Root`（例：`/svc/db`）、`Env`（`KEY=VALUE` の配列）を持つ。
- `rootfs.LookPath(root, file, pathEnv)`：rootfs の中で `PATH` に従ってコマンドを探す。見つからなければ `rootfs.ErrNotFound` を包んだエラーを返す。`file` が `/` を含めば、存在を確かめずにそのまま返す。
- `rootfs.LookupUser(root, spec)`：rootfs の `/etc/passwd` と `/etc/group` で uid、gid、補助グループ、ホームディレクトリを決める。空の指定は uid 0 として解決する。

### 依存するモジュール

`golang.org/x/sys` は、`go.mod` に間接の依存（`// indirect`）として入っている。

### 試作の挙動と、そのまま移せない点

試作（リポジトリには含めていない）の `run` は、次の順で処理していた。

1. `services.json` を読み、`--no-wait` がなければ `ready` のファイルができるまで 200 ミリ秒ごとに確かめて待つ。
2. 実行中のスレッドを OS のスレッドに固定する。ケーパビリティは呼び出したスレッドにだけ効き、そのスレッドから exec するためである。
3. runner の rootfs（`/`）でユーザーを解決する。
4. `privileged` でなければ、bounding set からケーパビリティを 1 つずつ落とし（番号は 0 から `/proc/sys/kernel/cap_last_cap` まで。読めなければ 63 まで）、ambient set を空にし、`no_new_privs` を立てる。
5. 補助グループ、gid、uid の順に切り替える。uid 0 以外のユーザーでは、`HOME` をホームディレクトリに置き換える。
6. `privileged` でなければ、effective、permitted、inheritable を `capset` で空にする。uid 0 のままでもケーパビリティを持たない状態にするためである。
7. `PATH` でコマンドを探し、exec する。

この実装には、次の点で docs/design.md と一致しない挙動がある。

- コマンドが見つからない場合も含め、すべての失敗を終了コード 126 にしている。docs/design.md の「終了コード」は、コマンドが見つからない場合を 127 としている。
- コマンドを渡さない場合と、準備完了を待つ時間を超えた場合も 126 にしている。docs/design.md の「終了コード」は、引数の誤りを 2、準備完了を待つ時間を超えた場合を 1 としている。
- ambient set を空にする `prctl` のエラーを無視している。

## 設計方針

### パッケージの分け方

- 処理の本体を `internal/runner` に置く。`cmd/ocicompose-init` の `run` は、サブコマンドの引数を `internal/runner` に渡し、その戻り値を終了コードとして返す。
- OS に依存しない処理（引数の解析、準備完了を待つ処理、終了コードの決定、環境変数の置き換え、サービスの検索）は、ビルドタグのないファイルに置く。CODEBASE.md の単体テストを macOS でも実行するためである。
- ケーパビリティ、`no_new_privs`、ユーザーの切り替え、chroot、exec は、`_linux.go` のファイルに置く。
- `prctl`、`capset` とその定数と構造体は、`golang.org/x/sys/unix` のもの（`unix.Prctl`、`unix.Capset`、`unix.CapUserHeader`、`unix.CapUserData` など）を使う。定数と構造体の配置を自前で書くと、誤りを単体テストで検出できないためである。`golang.org/x/sys` は、`go.mod` の直接の依存になる。
- `wait` は OS に依存しないので、Linux 以外でも動く。`run` と `exec` は、Linux 以外では `<サブコマンド> is only supported on linux` のエラーを標準エラー出力に出し、終了コード 1 で終わる。0007 の `init` と同じ扱いである。
- エラーメッセージは英語で、`ocicompose <サブコマンド>: ` を先頭に付けて標準エラー出力に書く。

### 引数の解析（`run`、`wait`）

- 標準ライブラリの `flag` で解析する。`-timeout` と `--timeout` のどちらも受け付ける。
- `--timeout` の値は `time.ParseDuration` の形式で、既定は 3 分である。0 以下の値は、引数の誤りとして終了コード 2 にする。
- `run` のコマンドは、フラグの解析で残った引数である。`flag` は `--` か、最初のフラグでない引数で解析を止める。`run -- ls -la` と `run ls -la` はどちらも `ls -la` を実行する。コマンドがなければ、引数の誤りとして終了コード 2 にする。
- `wait` は、フラグの後に引数があれば、引数の誤りとして終了コード 2 にする。

### 準備完了を待つ処理（`run`、`wait`）

- `spec.ReadyPath` があるかどうかを 200 ミリ秒ごとに確かめる。最初の確認は待たずに行う。
- 待つ時間を超えたら、`services not ready after <待つ時間>` を出し、終了コード 1 にする。docs/design.md の「終了コード」の「準備完了を待つ時間を超えた」にあたる。
- ファイルのパスと確認の間隔を引数で受け取る関数にし、単体テストで `t.TempDir()` の下のファイルを使って確かめる。

### `run [--no-wait] [--timeout 3m] -- cmd...`

次の順で処理する。
各手順の失敗の終了コードは、次の「終了コード」の表に従う。

1. `spec.Load(spec.SpecPath)` で `services.json` を読む。
2. `--no-wait` がなければ、準備完了を待つ。
3. 実行中のゴルーチンを OS のスレッドに固定する（`runtime.LockOSThread`）。`capset` は呼び出したスレッドにだけ効き、そのスレッドから exec するためである。
4. `rootfs.LookupUser("/", Runner.User)` でユーザーを解決する。
5. `Runner.Privileged` が false なら、次を行う。
   - bounding set から、0 から `/proc/sys/kernel/cap_last_cap` の値までの各ケーパビリティを `PR_CAPBSET_DROP` で落とす。`cap_last_cap` が読めなければ 63 までとし、カーネルが知らない番号の `EINVAL` は無視する。
   - ambient set を `PR_CAP_AMBIENT_CLEAR_ALL` で空にする。`EINVAL`（ambient set を持たないカーネル）は無視し、それ以外のエラーは失敗とする。
   - `PR_SET_NO_NEW_PRIVS` を立てる。setuid のプログラム（`sudo` など）でケーパビリティを取り戻せないようにするためである。
6. 補助グループ、gid、uid の順に切り替える。uid が 0 でも、補助グループと gid は解決した値に切り替える。
7. `Runner.Privileged` が false なら、`capset` で effective、permitted、inheritable を空にする。uid 0 のユーザーでも、ケーパビリティを持たない状態にするためである。
8. 環境変数は、`run` の環境変数を引き継ぐ。uid が 0 でなく、解決したホームディレクトリが空でなければ、`HOME` をそのディレクトリに置き換える（なければ加える）。runner イメージの `HOME`（多くは `/root`）は、一般ユーザーには書き込めないことが多いためである。
9. `rootfs.LookPath("/", cmd[0], 環境変数の PATH)` でコマンドを探し、`syscall.Exec` で置き換える。作業ディレクトリは、`run` の作業ディレクトリのままにする。

権限を落とす処理は、安全性を保証しない（docs/design.md の「権限と安全性」）。
`docker exec` で起動したプロセスは、`run` を通さずに特権のまま動けるためである。
パッケージコメントにこの点を書く。

### `wait [--timeout 3m]`

- 準備完了を待ち、準備完了なら終了コード 0、待つ時間を超えたら終了コード 1 で終わる。
- `services.json` は読まない。

### `exec <service> cmd...`

- 引数が 2 つ未満なら、引数の誤りとして終了コード 2 にする。
- `spec.Load(spec.SpecPath)` で `services.json` を読み、`Name` が `<service>` のサービスを探す。読めなければ終了コード 126 にする。サービスがなければ、`unknown service <service>` を出し、引数の誤りとして終了コード 2 にする。
- `rootfs.LookPath(Root, cmd[0], Env の PATH)` でコマンドを探し、`Root` に chroot し、`/` に移り、`Env` だけを環境変数として `syscall.Exec` する。作業ディレクトリを `/` にするのは、docs/design.md の「イメージ内用バイナリ」が `exec` の動作を試作と同じとしているためである。
- ユーザーは切り替えず、ケーパビリティも落とさない。`exec` を起動したプロセスの権限（`docker exec` の root）のまま動く。
- デバッグ用であり、テストコマンドに使わせないことを、パッケージコメントと使い方の表示に書く。

### 終了コード

docs/design.md の「終了コード」の表に従う。
`exec` は表に挙げられていないので、`run` と同じ規則にし、docs/design.md の表の 126 と 127 の行を「`run` と `exec`」に変える。

| 状況 | 終了コード |
|---|---|
| コマンドを exec した | そのコマンドの終了コード（`run` と `exec` はプロセスを置き換えるので、終了コードを決めない） |
| 準備完了を待つ時間を超えた（`run`、`wait`） | 1 |
| Linux 以外で `run` か `exec` を実行した | 1 |
| 引数の誤り、`exec` に渡したサービスがない | 2 |
| `services.json` の読み込み、ユーザーの解決、権限を落とす処理、ユーザーの切り替え、コマンドの探索に失敗した | 126 |
| コマンドが見つからない（`rootfs.ErrNotFound`）、または exec が `ENOENT` を返した | 127 |
| exec が `ENOENT` 以外のエラー（`EACCES`、`ENOEXEC` など）を返した | 126 |

exec の `ENOENT` を 127 にするのは、`/` を含むコマンド名を `rootfs.LookPath` が存在を確かめずに返すためである。
`run ./missing.sh` は、探索ではなく exec の時点で見つからないことが分かる。
エラーから終了コードを決める処理は、ビルドタグのない関数にし、単体テストで確かめる。

## テスト方針

単体テストで、OS に依存しない処理を確かめる。
macOS と Linux のどちらでも実行できる。
モックとスタブは使わない。

- `run` の引数の解析：`--no-wait`、`--timeout 1m`、`-timeout 1m`、`--` の有無、コマンドなし、解析できない `--timeout`、`0s` と負の `--timeout`。
- `wait` の引数の解析：余分な引数と、`--timeout` の誤り。
- `exec` の引数の検査：引数が 2 つ未満の場合。
- 準備完了を待つ処理：ファイルが最初からある場合、待っている間にできる場合、待つ時間を超える場合。`t.TempDir()` の下のファイルと短い間隔で確かめる。
- 終了コードの決定：`rootfs.ErrNotFound` を包んだエラー、`ENOENT`、`EACCES`、`ENOEXEC`、そのほかのエラー。
- `HOME` の置き換え：uid 0、uid 0 以外でホームディレクトリがある場合とない場合、環境変数に `HOME` がある場合とない場合。
- サービスの検索：名前が一致するサービスと、存在しないサービス。
- `cmd/ocicompose-init` の `TestRun`：`run`、`wait`、`exec` の引数の誤りが終了コード 2 になる。

ケーパビリティ、`no_new_privs`、ユーザーの切り替え、chroot は、root 権限と Linux のコンテナが必要なので、単体テストでは確かめない。
完了条件の手作業での確認と、0009 の E2E テストで確かめる。

## 完了条件

- `internal/runner` と、`cmd/ocicompose-init` の `run`、`wait`、`exec` サブコマンドが、設計方針のとおりに動く。
- テスト方針の単体テストがあり、`make check` が通る。
- 手元の Docker で、build した統合イメージを `--entrypoint /.ocicompose/ocicompose` で起動し、次を確かめている。init（0007）なしで確かめられる。使った compose ファイル、コマンド、結果を `## 解決方法` に書いている。
  - `run --no-wait -- sh -c 'id; grep -E "^(CapEff|CapBnd|NoNewPrivs)" /proc/self/status'` で、`x-ocicompose.user` に指定したユーザーで動き、CapEff と CapBnd が 0、NoNewPrivs が 1 になる。
  - `x-ocicompose.user` を指定しない場合に、uid 0 で CapEff と CapBnd が 0 になる。
  - `x-ocicompose.privileged: true` の場合に、ケーパビリティが残る。
  - `run --no-wait -- no-such-command` が終了コード 127、`run --timeout 1s -- true` が終了コード 1 で終わる。
  - `wait --timeout 1s` が終了コード 1 で終わる。
  - `exec <サービス名> ls /` で、サービスの rootfs の中身が表示される。
- `make check` と手作業での確認を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- docs/design.md の「終了コード」の表の 126 と 127 の行を「`run` と `exec`」に変えている。
- CODEBASE.md の「コードの配置」の表で、`cmd/ocicompose-init/` の説明に `run`、`wait`、`exec` を加え、`internal/runner/` の行を加えている。
- `cmd/ocicompose-init/main.go` のパッケージコメントと使い方の表示に `run`、`wait`、`exec` を加えている。
- CHANGELOG.md の `## develop` の ADD に、イメージ内用バイナリの `run`、`wait`、`exec` サブコマンドを実装した旨のエントリがある。

## 解決方法
