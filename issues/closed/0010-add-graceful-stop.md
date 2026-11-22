# 停止処理をテストコマンドへの SIGTERM と依存の逆順と短い猶予に変える

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-11-22
- Model: Opus 5.5
- Branch: feature/add-graceful-stop
- Polished: 2026-11-22
- Refreshed: 2026-11-22

## 前提となる issue

- `0007`（完了 2026-11-20）: 停止処理を持つ init を変えるため。
- `0009`（完了 2026-11-22）: 停止処理を E2E テストで確かめるため。

## 目的

docs/design.md の「停止」に従い、init の停止処理を試作から次の 3 点で変える。

- テストコマンドが動いていれば、サービスより先に SIGTERM を送る。
- サービスを `depends_on` の逆順に止める。
- SIGKILL に切り替えるまでの待ち時間を 8 秒にし、環境変数 `OCICOMPOSE_STOP_TIMEOUT` で変えられるようにする。

`docker stop` の既定の猶予は 10 秒である。
init の待ち時間（現状 20 秒）がこれより長いと、init が SIGKILL を送る前に Docker がコンテナごと強制終了し、init の停止の処理が最後まで動かない。

## 優先度根拠

今の停止処理でも、コンテナは止まる。
この issue は、`docker stop` の猶予の中でテストコマンドとサービスを SIGTERM で止めるための改善である。

## 現状

- 停止の処理は `internal/supervisor/supervisor_linux.go` の `(*supervisor).shutdown` にある。
  - 実行中のヘルスチェックのプロセスグループに SIGKILL を送る。
  - テストコマンドにはシグナルを送らない。テストコマンドの pid は記録していない（`startCommand` は `sv.procs.spawn` が返す pid を捨てている）。
  - 動いているサービス（`st.started && !st.exited`）のプロセスグループに、`services.json` の順に一度に SIGTERM を送り、`<サービス名>: SIGTERM` をログに出す。
  - `stopTimeout`（定数、20 秒）以内にすべてのサービスが終わらなければ、残りのプロセスグループに SIGKILL を送り、`<サービス名>: SIGKILL` をログに出す。
  - 停止の処理に入ったあとに受け取った SIGTERM と SIGINT は無視する。
  - 最後に、サービスの出力の残りを `flushTimeout`（1 秒）まで待って書き出す。
- `shutdown` を呼ぶのは `(*supervisor).loop` で、呼ぶ契機は次の 4 つである。
  - SIGTERM か SIGINT を受け取った。
  - テストコマンドが終わった。
  - サービスのプロセスが終わった。
  - 準備完了の待ち時間を過ぎた。
- テストコマンドは `startCommand` が `run --no-wait --` 経由で、`Setpgid: true` で起動する。`run` は `syscall.Exec` でテストコマンドに置き換わるので、記録すべき pid はテストコマンドの pid と一致する。
- サービスとヘルスチェックも `Setpgid: true` で起動し、そのプロセスグループにシグナルを送っている。
- 停止したときの終了コードは、`internal/supervisor/supervisor.go` の `stopExitCode` が決める。テストコマンドを指定していれば 128 + シグナル番号、指定していなければ 0 である。この issue では変えない。
- 準備完了を待つ時間の環境変数 `OCICOMPOSE_READY_TIMEOUT` は、`Run` が `parseReadyTimeout` で解析する。`time.ParseDuration` の書式で、空文字列なら既定値、解析できない値と 0 以下の値は、終了コード 2（`ExitUsage`）で終わる。
- 単体テストは `internal/supervisor/supervisor_test.go` にあり、停止に関するものは `TestStopExitCode` だけである。

## 設計方針

### 停止の手順

`shutdown` を次の手順に変える。
待ち時間は、手順全体で `OCICOMPOSE_STOP_TIMEOUT` の 1 つだけにする。
期限は、`shutdown` に入った時点から、この待ち時間が経った時刻とする。
手順ごとに待ち時間を設けると、その合計が `docker stop` の猶予を超えるからである。

1. 実行中のヘルスチェックのプロセスグループに SIGKILL を送る（今と同じ）。
2. テストコマンドが動いていれば、そのプロセスグループに SIGTERM を送り、`command: SIGTERM` をログに出す。テストコマンドが終わるまで、次の手順に進まない。
3. 動いているサービスのうち、そのサービスに依存する動いているサービスがないものに SIGTERM を送る。サービスが終わるたびに選び直し、新たに条件を満たしたサービスに SIGTERM を送る。これを、動いているサービスがなくなるまで繰り返す。
4. 期限までに手順 2 と 3 が終わらなければ、動いているテストコマンドとサービスのすべてのプロセスグループに SIGKILL を送る。SIGTERM をまだ送っていないサービスにも送る。ログには `command: SIGKILL` と `<サービス名>: SIGKILL` を出す。
5. サービスの出力の残りを書き出す（今と同じ）。

手順に関わる規則は次のとおりである。

- 停止の処理の中でサービスのプロセスを回収したら、`<サービス名>: stopped (<終了コード>)` をログに出す。終了コードは `statusExitCode` で決める。E2E テストで、停止の順序をログから確かめるためである。
- テストコマンドを回収したら、`command: stopped (<終了コード>)` をログに出す。
- テストコマンドが SIGTERM を無視すると、手順 2 で期限まで待つので、サービスは SIGTERM を受け取らずに SIGKILL で止まる。サービスより先にテストコマンドを止める方針（docs/design.md の「停止」）を優先し、この動作を受け入れる。
- 停止の処理に入ったあとに受け取った SIGTERM と SIGINT は、今と同じく無視する。
- テストコマンドが終わったことで停止の処理に入った場合は、テストコマンドがすでに終わっているので、手順 2 を飛ばす。
- 終了コードは変えない。停止の処理の中で終わったテストコマンドの終了コードは使わない。

### 停止の順序の決定

- サービスを選ぶ関数を、ビルドタグのない `internal/supervisor/supervisor.go` に置く。macOS でも単体テストを実行できるようにするためである。
- 関数は `stoppable(services []spec.Service, running map[string]bool) []string` とする。`running` に含まれるサービスのうち、`running` に含まれるほかのどのサービスの `DependsOn` にも現れないものの名前を、`services` の順に返す。
- `DependsOn` の条件（`service_started`、`service_healthy`）は、停止の順序に影響しない。
- 依存の循環は `checkDeps` が起動の前に拒否するので、`stoppable` は循環を扱わない。

### `OCICOMPOSE_STOP_TIMEOUT`

- `supervisor.go` に、定数 `StopTimeoutEnv = "OCICOMPOSE_STOP_TIMEOUT"` と `DefaultStopTimeout = 8 * time.Second` を置く。`supervisor_linux.go` の `stopTimeout` は消す。
- 解析は `parseStopTimeout(v string) (time.Duration, error)` で行い、`parseReadyTimeout` と同じ規則にする。
  - `time.ParseDuration` の書式（例：`8s`、`500ms`）である。
  - 空文字列なら `DefaultStopTimeout` を使う。
  - 解析できない値と 0 以下の値は、`errUsage` を包んだエラーにする。
- `Run` で `OCICOMPOSE_READY_TIMEOUT` と並べて解析し、エラーなら終了コード 2（`ExitUsage`）で終わる。サービスを起動する前に誤りを知らせるためである。解析した値は `run` に渡し、`supervisor` に持たせる。
- `ExitUsage` のコメントに、`OCICOMPOSE_STOP_TIMEOUT` の誤りも加える。

### docs/design.md の更新内容

- 「停止」の 3 点は、試作との違いとして書かれている。これを本番実装の動作の記述に書き換え、上の手順と次の 4 点を書く。
  - 待ち時間が手順全体で 1 つであること。
  - `OCICOMPOSE_STOP_TIMEOUT` の書式と既定値。
  - テストコマンドが SIGTERM を無視した場合の動作。
  - `docker stop -t` で猶予を延ばす場合は、`OCICOMPOSE_STOP_TIMEOUT` も、その猶予より短い範囲で延ばす必要があること。
- 「終了コード」の表の「compose ファイルや引数の誤り」の行に、`OCICOMPOSE_READY_TIMEOUT` と `OCICOMPOSE_STOP_TIMEOUT` の誤りを含める。

## テスト方針

### 単体テスト（`internal/supervisor/supervisor_test.go`）

- `TestStoppable`：次の場合に、返る名前とその順序を確かめる。
  - 依存なし
  - 一直線の依存（a が b に、b が c に依存）
  - 菱形の依存
  - 依存する側がすでに止まっている（`running` に含まれない）
  - `running` が空
- `TestParseStopTimeout`：空文字列（既定値）、`8s`、`500ms`、`0s`、`-1s`、`abc` を確かめる。

### E2E テスト（`e2e/`）

- `e2e/testdata/stop/compose.yml` を置く。
  - `base`：`busybox` で `sleep 3600`。
  - `app`：`busybox` で `sleep 3600`。`depends_on` で `base` に `service_started` で依存する。
  - `x-ocicompose.base` は `docker-daemon:ocicompose-e2e/runner-debian:latest`。
- `e2e/testdata/stop-kill/compose.yml` を置く。
  - `stubborn`：`busybox` で `sh -c "trap '' TERM; while :; do sleep 1; done"`。SIGTERM を無視する。
  - `x-ocicompose.base` は同じ。
- 確かめる項目は次の表のとおりである。どの項目も、`docker run -d` で起動し、`/.ocicompose/ocicompose wait` で準備完了を待ってから、`docker stop`（既定の猶予 10 秒）で止める。終了コードは `docker inspect` の `State.ExitCode` で、ログは `docker logs` で読む。

| 項目 | 統合イメージとテストコマンド | 確かめる内容 |
|---|---|---|
| テストコマンドとサービスが SIGTERM で終わる | `stop`。テストコマンドは `sh -c 'trap "echo GOT TERM; exit 0" TERM; while :; do sleep 1; done'` | 終了コードが 143。標準出力に `GOT TERM`。init のログに `SIGKILL` がない。`docker stop` が 10 秒未満で終わる |
| 依存の逆順 | 上と同じコンテナ | init のログで、`command: stopped` が `app: SIGTERM` より前にあり、`app: stopped` が `base: SIGTERM` より前にある |
| 既定の待ち時間 | `stop-kill`。テストコマンドなし | 終了コードが 0（Docker の SIGKILL なら 137）。init のログに `stubborn: SIGKILL`。`docker stop` が 8 秒以上 10 秒未満で終わる |
| `OCICOMPOSE_STOP_TIMEOUT` | `stop-kill`。テストコマンドなし。`docker run -e OCICOMPOSE_STOP_TIMEOUT=2s` | 終了コードが 0。init のログに `stubborn: SIGKILL`。`docker stop` が 8 秒未満で終わる |
| 公式イメージの停止 | `examples/mysql-redis`。テストコマンドは上の `trap` のスクリプト | 終了コードが 143。init のログに `SIGKILL` がない |

- 各項目が壊れたときに失敗することを、一度だけ手元で確かめる。テストの側の期待値を変えて失敗を確かめ、変更は戻す（コミットしない）。

## 完了条件

- 設計方針の停止の手順、`stoppable`、`OCICOMPOSE_STOP_TIMEOUT` が実装されている。
- 単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- docs/design.md の「停止」と「終了コード」を、設計方針の「docs/design.md の更新内容」のとおりに更新している。
- CHANGELOG.md の `## develop` の ADD に、次のエントリがある。
  - 停止の手順（テストコマンドへの SIGTERM、依存の逆順、既定 8 秒の待ち時間）
  - `OCICOMPOSE_STOP_TIMEOUT`

## 解決方法

### 変更したもの

- `internal/supervisor/supervisor.go`
  - `StopTimeoutEnv`、`DefaultStopTimeout`（8 秒）、`parseStopTimeout` を加えた。`parseReadyTimeout` と規則を共有するため、解析の本体を `parseTimeout(name, v, def)` にまとめた。
  - `stoppable` を加えた。
  - `Run` で `OCICOMPOSE_STOP_TIMEOUT` を解析し、誤りなら終了コード 2 で終わる。`ExitUsage` のコメントに `OCICOMPOSE_STOP_TIMEOUT` を加えた。
- `internal/supervisor/supervisor_linux.go`
  - `stopTimeout` の定数を消し、`supervisor` に `stopTimeout`、`cmdPID`、`cmdRunning` を持たせた。`startCommand` はテストコマンドの pid を記録する。
  - `shutdown` を設計方針の手順に書き換えた。期限を過ぎたときの SIGKILL は `killRemaining` に、停止の処理の中での回収とログは `reapStopped` に分けた。
  - ログに `command: SIGTERM`、`command: stopped (<終了コード>)`、`<サービス名>: stopped (<終了コード>)`、`stop timeout <待ち時間> exceeded`、`command: SIGKILL` を加えた。
- `internal/supervisor/supervisor_other.go`：`run` の引数に `stopTimeout` を加えた。
- 単体テスト：`TestStoppable`（7 ケース）、`TestParseStopTimeout`、`TestRunStopTimeoutError` を加えた。
- E2E テスト：`e2e/stop_test.go` の `TestStop`（3 項目）と、`e2e/e2e_test.go` の `TestMySQLRedis` の「公式イメージの停止」を加えた。compose ファイルは `e2e/testdata/stop/` と `e2e/testdata/stop-kill/` に置いた。
- docs/design.md の「停止」と「終了コード」、CODEBASE.md の E2E テストの節と「コードの配置」、CHANGELOG.md の ADD を更新した。

### Docker Desktop の `docker stop` の猶予

テスト方針は `docker stop` を既定の猶予（10 秒）で実行するとしていたが、この環境では `-t` を付けない `docker stop` が約 3 秒でコンテナを強制終了した。
init を通さない busybox のコンテナ（`sh -c "trap '' TERM; while :; do sleep 1; done"`）でも、3.1 秒、終了コード 137 だった。
ユーザーの調査で、Docker Desktop がデーモンの `default-stop-timeout` を 3 秒に設定していることが分かった。

ユーザーの判断で、既定の待ち時間 8 秒は変えず、E2E テストの `docker stop` に `-t 10` を明示した（`e2e/stop_test.go` の `dockerStopGrace`）。
`-t 10` を付けると、SIGTERM を無視するサービスは init の SIGKILL で止まり、`docker stop` は 8.1 秒、終了コード 0 で終わった。
この挙動は docs/design.md の「停止」と CODEBASE.md に書いた。
README.md への記載は 0021 で行う。

### 検証

- `make check`：通った。`golangci-lint` は、`GOOS=linux` でも 0 issues だった。
- `make e2e`：すべての項目が通った。
  - 環境：macOS 27.2.1（Apple Silicon、arm64）、Docker Desktop（Docker Engine 29.9.3、aarch64）。
  - 所要時間：`go test` が 106.9 秒、`make e2e` 全体が 107.5 秒。
  - 「既定の待ち時間」は 8.27 秒、「`OCICOMPOSE_STOP_TIMEOUT`」（`2s`）は 2.29 秒だった。
- 壊れたときに失敗するかの確認（変更は戻した）
  - 実装の側：`stoppable` が動いているサービスをすべて返すように変えると、「SIGTERM での停止と依存の逆順」が `"app: stopped" が "base: SIGTERM" より前にない` で失敗した。
  - テストの側：次の期待値を変え、該当するすべての項目が失敗することを確かめた。
    - 終了コード 143
    - `GOT TERM`
    - SIGKILL がないこと
    - 依存の逆順の 2 か所
    - `stubborn: SIGKILL` の 2 か所
    - 既定の待ち時間の範囲
    - `OCICOMPOSE_STOP_TIMEOUT` の所要時間
    - 公式イメージの `stopped` のログ

### 確かめていない事項

- amd64 のホストと、Docker Engine を直接使う Linux のホストでの実行。0001 で CI に組み込むときに確かめる。

### PR とマージコミット

- PR：https://github.com/Yasushi/ocicompose/pull/12
- マージコミット：未マージ。squash merge 後のコミットは `0010 停止処理をテストコマンドへの SIGTERM と依存の逆順と短い猶予に変える (#12)` になる。
