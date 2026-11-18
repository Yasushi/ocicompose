# 統合イメージを組み立てる build サブコマンドを実装する

- Priority: High
- Created: 2026-11-16
- Completed: 2026-11-18
- Model: Opus 5.5
- Branch: feature/add-build-command
- Polished: 2026-11-17
- Refreshed: 2026-11-18

## 前提となる issue

- `0002`（完了 2026-11-17）: `services.json` を書き出すため。
- `0003`（完了 2026-11-18）: compose ファイルを読むため。
- `0004`（完了 2026-11-18）: イメージの取得と平坦化のため。

## 目的

ホスト用 CLI に `build` サブコマンドを実装し、統合イメージを `--load` か `-o` で出力できるようにする。
docs/design.md の「ホスト用 CLI」と「統合イメージの構造」のうち、試作の範囲が対象である。

## 優先度根拠

これがないと統合イメージを作れず、init（0007）以降を実機で確かめられない。

## 現状

- `cmd/ocicompose/main.go` の `run` は `version` だけを受け付ける。終了コードの定数は `exitOK`（0）と `exitUsage`（2）だけがある。
- `internal/embedded.InitBinary(arch)` は、埋め込んだイメージ内用バイナリを返す。埋め込んでいなければ `embedded.ErrNotEmbedded` を返す。`go test` ではイメージ内用バイナリを埋め込まないので、テストでは常に `ErrNotEmbedded` になる。
- `internal/version.String()` はバージョン文字列を返す。
- `internal/compose.Load` は、compose ファイルの値だけを表す `compose.Project` を返す。イメージの設定との合成と、ヘルスチェックの既定値の適用は 0003 では行っておらず、この issue で行う。
- `internal/image` の `Fetcher.Fetch` がイメージを取得し、`Flatten` がサービスのレイヤーを作る。どちらも一時ファイルを、呼び出し側が渡す作業ディレクトリ（`Fetcher.WorkDir` と `Flatten` の `workDir`）の下にだけ作り、作業ディレクトリの作成と削除は呼び出し側に任せる。`Fetch` は、`docker-daemon:` の参照を `docker save --platform` で、接頭辞なしの参照をレジストリから、それぞれ作業ディレクトリの下の tar に書き出してから読む。
- Docker Engine は、コンテナの設定のヘルスチェックの各項目（`Test`、`Interval`、`Timeout`、`StartPeriod`、`Retries` など）が空か 0 なら、イメージの `HEALTHCHECK` の値を使う（moby の `daemon/commit.go` の `merge`）。

## 設計方針

### オプション

- `-f`、`-t`、`--load`、`-o`、`--platform` を実装する。`--pull`（0018）、`--interpolate` と `--env-file`（0016）、`--bake-binds`（0017）、`--strict`（0011）は、それぞれの issue で加える。
- CLI は標準ライブラリの `flag` で実装する。`flag.ContinueOnError` で解析し、誤りは標準エラー出力に書いて終了コード 2 にする。`-h` と `--help` は使い方を標準出力に書いて終了コード 0 にする。
- 次の場合は、イメージを取得する前に終了コード 2 で終わる。
  - `-t` がない。`-t` の値が `name.NewTag` で解析できない（ダイジェストの参照を含む）。
  - `--load` と `-o` のどちらもない。
  - `--platform` が `linux/<arch>` の形でない。`<arch>` が `internal/embedded.SupportedArchs` にない。`variant` は、`linux/arm64/v8` だけを受け付ける。
  - フラグのあとに位置引数がある。
- `-f` の既定値は `compose.yml`、`--platform` の既定値は `linux/<runtime.GOARCH>` である。
- `run` の使い方の文字列に `build` を加える。

### 全体の流れ

1. 引数を解析する。
2. `compose.Load` で compose ファイルを読む。
3. 作業ディレクトリを `os.MkdirTemp` で作り、`defer` で `os.RemoveAll` する。
4. runner イメージ（`x-ocicompose.base`、省略なら `empty.Image`）と、各サービスのイメージをサービス名の昇順に取得する。`Fetcher` の `BaseDir` は compose ファイルのあるディレクトリにする。
5. 各サービスのイメージを `Flatten` で `svc/<サービス名>` の下に平坦化する。
6. 起動設定（`spec.Spec`）を組み立て、`spec.Marshal` で `services.json` にする。
7. 統合イメージを組み立て、`-o` と `--load` に従って書き出す。
8. 作業ディレクトリを消す。

- SIGINT と SIGTERM は `signal.NotifyContext` で受け、取得と `docker` コマンドの実行に渡す `context.Context` をキャンセルする。キャンセルで処理が戻ったら、作業ディレクトリを消して終了コード 1 で終わる。
- 作業ディレクトリは、統合イメージを書き出し終えるまで消さない。平坦化したレイヤーと、`docker-daemon:` と接頭辞なしの参照から取得したイメージは、読み出すたびに作業ディレクトリの下のファイルを開くためである。

### サービスの起動設定の合成

イメージの設定と `compose.Service` から、`spec.Service` を次のとおりに作る。

- `Name` はサービス名、`Root` は `/svc/<サービス名>` にする。
- `Argv` は次のとおりに決める。
  - イメージの `ENTRYPOINT` と `CMD` から始める。
  - compose の `entrypoint` を指定したら（空の指定を含む）、`ENTRYPOINT` をその値にし、`CMD` を捨てる。Docker と同じ扱いである。
  - compose の `command` を指定したら（空の指定を含む）、`CMD` をその値にする。
  - `ENTRYPOINT` と `CMD` をつないだものを `Argv` にする。空になったら、そのサービス名を含むエラーにして終了コード 2 で終わる。
- `Env` はイメージの `ENV` から始め、compose の `environment` を書いた順に重ねる。同じ名前の変数はイメージの `ENV` の位置で値を置き換え、新しい名前の変数は末尾に加える。
- `environment` の値なしの変数（`compose.EnvVar` の `Value` が nil）は `Env` に加えない。起動時に値を補う処理は 0015 で加える。docs/design.md の「起動時の環境変数」の、起動時に定義されていない値なしの変数はサービスに渡さない、という扱いと同じ結果になる。
- `WorkDir` と `User` は、compose の値が空でなければそれを、空ならイメージの `WORKDIR` と `USER` を使う。
- `DependsOn` は compose の値をそのまま使う。
- `Health` は次のとおりに決める。
  - compose の `healthcheck` を省略し、イメージにも `HEALTHCHECK` がなければ、ヘルスチェックをしない（`Health` を nil にする）。
  - `Test` は compose の値、なければイメージの `HEALTHCHECK` の値を使う。結果が空か、先頭が `NONE` なら、ヘルスチェックをしない。
  - 先頭が `CMD` なら残りの要素を、`CMD-SHELL` なら `<シェル>` に `<残りの要素を空白でつないだ文字列>` を続けたものを `Test` にする。`<シェル>` は、サービスのイメージの `SHELL`（設定の `Shell`）が空でなければそれを、空なら `["/bin/sh", "-c"]` を使う。Docker Engine も `CMD-SHELL` のヘルスチェックをコンテナの `SHELL` で実行する（moby の `daemon/health.go` の `getShell`）。`SHELL` で `pipefail` などを指定したイメージや、`/bin/sh` を持たないイメージで、ヘルスチェックの結果を Docker と揃えるためである。先頭がそれ以外ならエラーにして終了コード 1 で終わる（compose の値は 0003 で検査済みなので、イメージの `HEALTHCHECK` が不正な場合だけに起きる）。
  - `Interval`、`Timeout`、`StartPeriod` は、それぞれ compose の値、イメージの `HEALTHCHECK` の値、既定値の順に、0 でない最初のものを使う。既定値は `Interval` が 2 秒、`Timeout` が 5 秒、`StartPeriod` が 0 である。
  - 試作はイメージの `HEALTHCHECK` から `Interval` だけを引き継ぎ、`Timeout` と `StartPeriod` は引き継いでいなかった。Docker Engine の合成（「現状」を参照）に揃え、3 つとも引き継ぐ。既定値は試作の値を残す。Docker の既定値（30 秒）より短くし、準備完了までの時間を縮めるためである。

テストコマンドの実行方法（`spec.Runner`）は、`User` を `x-ocicompose.user`、空なら runner イメージの `USER` にし、`Privileged` を `x-ocicompose.privileged` にする。`OCICOMPOSE_USER` による上書きは 0019 で加える。

### 統合イメージの組み立て

- レイヤーは、下から runner イメージのレイヤー、サービスのレイヤー（サービス名の昇順）、制御用のレイヤーの順に重ねる。
- 制御用のレイヤーには、ディレクトリ `.ocicompose/`（0755）、イメージ内用バイナリ `.ocicompose/ocicompose`（0755）、`.ocicompose/services.json`（0644）を置く。所有者は 0:0、更新時刻は Unix 時刻 0 にする。パスは `internal/spec` の `Dir`、`BinPath`、`SpecPath` から作る。
- イメージ内用バイナリは、環境変数 `OCICOMPOSE_INIT_BINARY` が空でなければそのファイルを、空なら `embedded.InitBinary(<対象の arch>)` を使う。
  - `ErrNotEmbedded` のときは、`make build` でビルドするか `OCICOMPOSE_INIT_BINARY` を設定するよう案内するエラーにして、終了コード 1 で終わる。
  - `OCICOMPOSE_INIT_BINARY` のファイルは `debug/elf` で開き、ELF でない場合と、マシンの種類が対象の arch（amd64 は `EM_X86_64`、arm64 は `EM_AARCH64`）と一致しない場合はエラーにする。別のアーキテクチャのバイナリを入れると、統合イメージの起動時に `exec format error` で失敗し、原因を追いにくいためである。
- イメージの設定は、runner イメージの設定を複製して次のとおりに変える。
  - `Entrypoint` を `["/.ocicompose/ocicompose", "init", "--"]`、`Cmd` を空、`User` を空にする。
  - `ExposedPorts` を、runner イメージと全サービスのイメージの和にする。
  - `Healthcheck` を空にする。runner イメージの `HEALTHCHECK` を残すと、Docker が統合イメージのコンテナで runner のヘルスチェックを実行するためである。
  - `StopSignal` を空にする。init は SIGTERM と SIGINT で停止の処理に入るので、runner イメージの `STOPSIGNAL` を残すと `docker stop` で init が止まらないためである。
  - `Env`、`WorkingDir`、それ以外の項目は runner イメージのものを残す。
  - ラベル `io.ocicompose.services` にサービス名の昇順をカンマでつないだ文字列を、`io.ocicompose.version` に `version.String()` を付ける。runner イメージのラベルは残し、同じ名前のラベルは上書きする。
  - 設定ファイルの `os`、`architecture`、`variant` を対象のプラットフォームにする。
- 同じ ocicompose のバイナリ、同じ入力のイメージ、同じ compose ファイルからは、同じダイジェストの統合イメージを作る。

### 書き出し

- `-o` は、書き出し先と同じディレクトリに一時ファイルを作って `tarball.Write` で書き、書き終えてから書き出し先へ `os.Rename` する。失敗したら一時ファイルを消す。書き出し先に途中までの tar を残さないためである。
- `--load` は `docker load` を起動し、標準入力に `tarball.Write` の出力を流す。`docker load` の標準出力と標準エラー出力は、ocicompose の標準エラー出力に流す。`docker` が見つからない場合と、`docker load` が 0 以外で終了した場合は終了コード 1 にする。
- `-o` と `--load` を両方指定した場合は、`-o` の書き出しのあとに `--load` を行う。

### ログと終了コード

- 進行状況（取得するイメージの参照、書き出し先、読み込んだタグ）を、英語で標準エラー出力に書く。
- 終了コードは docs/design.md の「終了コード」に従う。引数の誤りと `compose.Load` のエラー、`Argv` が空になるサービスは 2、それ以外の失敗（取得、平坦化、書き出し、`docker` コマンド、シグナルによる中断）は 1 にする。

## テスト方針

- `cmd/ocicompose` の `run` を呼ぶ結合テストで確かめる。Docker とネットワークは使わない。モックやスタブは使わない。
- 入力のイメージは 0004 と同じく、テストの中でレイヤーを組み立て、`tarball.WriteToFile` で `t.TempDir()` の下に書き出す。compose ファイルもテストの中で書き、`image` に `docker-archive:<相対パス>` を書く。バイナリの tar を `testdata/` に置かない。
- イメージ内用バイナリは、ELF のヘッダーを持つ小さなファイルをテストの中で作り、`OCICOMPOSE_INIT_BINARY` で渡す。
- 正常系で確かめること（`-o` で書き出した tar を `tarball.ImageFromPath` で読んで調べる）:
  - レイヤーの数と順序、各サービスのレイヤーの項目が `svc/<サービス名>/` の下にあること、制御用のレイヤーの項目、パーミッション、所有者。
  - イメージの設定（`Entrypoint`、`Cmd`、`User`、`Env`、`WorkingDir`、`ExposedPorts`、`Healthcheck`、`StopSignal`、`os`、`architecture`）とラベル。
  - `services.json` の内容。`Argv` の合成（`entrypoint` の指定で `CMD` を捨てること、空の指定）、`Env` の合成（置き換えの位置、値なしの変数を加えないこと）、`WorkDir` と `User` の引き継ぎ、`Health` の合成（イメージからの引き継ぎ、`NONE`、`CMD-SHELL`、`CMD-SHELL` をイメージの `SHELL` で実行することと `SHELL` がない場合の `/bin/sh -c`、既定値）、`Runner`。
  - `x-ocicompose.base` を省略した場合に、runner のレイヤーがなく、設定の `os` と `architecture` が対象のプラットフォームになること。
  - 同じ入力から 2 回ビルドして、統合イメージのダイジェストが一致すること。
  - `TMPDIR` を空のディレクトリにしてビルドし、終了後にそのディレクトリが空であること（作業ディレクトリが消えていること）。
- 異常系で確かめること（終了コードと、標準エラー出力のメッセージ）:
  - 終了コード 2：`-t` がない、`-t` が不正、`--load` と `-o` のどちらもない、`--platform` が不正、未対応の arch、位置引数、未知のフラグ、compose ファイルの誤り、`Argv` が空になるサービス。
  - 終了コード 1：存在しない `docker-archive:` のファイル、アーキテクチャの不一致、`OCICOMPOSE_INIT_BINARY` が ELF でない、`OCICOMPOSE_INIT_BINARY` のマシンの種類が対象の arch と一致しない、`OCICOMPOSE_INIT_BINARY` がなく埋め込みもない。
  - 失敗したときに、`-o` の書き出し先にファイルが残らず、作業ディレクトリも残らないこと。
- `--load` と `docker-daemon:` の経路は、E2E テスト（0009）で確かめる。

## 完了条件

- `ocicompose build -f <file> -t <tag> -o <tar>` で統合イメージを出力できる。`--load` は実装し、実際に Docker へ読み込めることの確認は 0009 の E2E テストで行う。
- 作業ディレクトリをビルドの終了時（失敗とシグナルによる中断を含む）に消す。
- 上記の結合テストがあり、`make check` が通る。macOS と Linux のどちらか一方（作業した環境）で通ればよい。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- `CHANGELOG.md` の `## develop` に `ADD` として `build` サブコマンドを記載している。
- `CODEBASE.md` の「コードの配置」の表で、`cmd/ocicompose/` の説明を `build` を実装した状態に合わせている。

## スコープ外

- `--pull`（0018）、`--interpolate` と `--env-file`（0016）、`--bake-binds`（0017）、`--strict` と未対応の項目の警告（0011）。
- 値なしの変数の `services.json` への記録とビルドのログへの出力（0015）。
- `OCICOMPOSE_USER` と `/run/ocicompose/runner.json`（0019）、runner イメージの要件の検査（0020）。
- 利用者向けの文書（0022）。

## 解決方法

ホスト用 CLI に `build` サブコマンドを実装した。
compose ファイルのイメージを取得して平坦化し、統合イメージを組み立てて、`-o` で tar に書き出すか `--load` で Docker に読み込む。
実装中に、`CMD-SHELL` のヘルスチェックを実行するシェルの設計方針を変えた（後述）。
完了条件はすべて満たした。
ただし、`--load` で実際に Docker へ読み込めることは、完了条件のとおり 0009 で確かめる。

### 変更したファイル

- `cmd/ocicompose/main.go`：`build` の振り分け、終了コード `exitFailure`（1）、使い方の文字列
- `cmd/ocicompose/build.go`：引数の解析（`parseBuildArgs`、`parsePlatform`）、全体の流れ（`build`）、イメージ内用バイナリの読み込み（`loadInitBinary`）、`-o` の書き出し（`writeOutput`）、`--load`（`dockerLoad`）
- `cmd/ocicompose/service.go`：サービスの起動設定の合成（`serviceSpec`、`serviceArgv`、`serviceEnv`、`serviceHealth`）
- `internal/image/assemble.go`：統合イメージの組み立て（`Assemble`）と制御用のレイヤー
- `internal/embedded/embedded.go`：アーキテクチャから ELF のマシンの種類への対応（`ELFMachine`）
- `internal/spec/spec.go`：`SvcDir` と `ServiceRoot`
- `internal/compose/compose.go`：ヘルスチェックの `Test` の先頭の値を `HealthTestNone`、`HealthTestCmd`、`HealthTestCmdShell` として公開した
- `cmd/ocicompose/build_test.go`、`internal/embedded/embedded_test.go`：テスト
- `CHANGELOG.md`：`## develop` の ADD にエントリを追加した
- `CODEBASE.md`：「コードの配置」の表の `cmd/ocicompose/` と `internal/image/` の説明、アーキテクチャを書いている箇所、終了コードの記述
- `docs/design.md`：統合イメージの設定で `HEALTHCHECK` と `STOPSIGNAL` を空にすること、ヘルスチェックの時間の引き継ぎと既定値、`CMD-SHELL` を実行するシェル

### 組み立てを置いたパッケージ

統合イメージの組み立ては `internal/image` に置いた。
docs/design.md の「リポジトリの構成」が、`internal/image` を「イメージの取得、平坦化、統合イメージの組み立て」のパッケージとしているためである。
引数の解析、サービスの起動設定の合成、書き出しは `cmd/ocicompose` に置いた。
起動設定の合成は compose の値とイメージの設定の両方に依存するので、`internal/compose` にも `internal/image` にも置かなかった。

### 設計方針から変えた点

`CMD-SHELL` のヘルスチェックを、サービスのイメージの `SHELL` で実行するようにした。`SHELL` がなければ `/bin/sh -c` で実行する。
当初の設計方針は、常に `/bin/sh -c` で実行するものだった。
Docker Engine は `CMD-SHELL` をコンテナの `SHELL` で実行する（moby の `daemon/health.go` の `getShell`）。
当初の方針のままでは、`SHELL` で `pipefail` を指定したイメージや `/bin/sh` を持たないイメージで、ヘルスチェックの結果が Docker と異なる。
コードレビューの指摘を受け、ユーザーの判断で変えた。
設計方針とテスト方針の記述は、変えたあとの内容に直してある。

### 設計方針にない扱い

- イメージの `HEALTHCHECK` の時間が負の場合は、0 と同じく未指定として扱う。負の時間は `spec.Marshal` がエラーにするためである。
- `CMD` と `CMD-SHELL` のあとに要素がないイメージの `HEALTHCHECK` は、終了コード 1 のエラーにする。
- `-o` の一時ファイルは、`os.CreateTemp` ではなく、パーミッション 0666 を指定して作る。`os.CreateTemp` は 0600 で作るので、rename したあとの書き出し先が umask に従わないためである。rename の前に `Sync` する。
- 最初のシグナルで中断したら、シグナルの受信をやめる。`Flatten` は `context.Context` を受け取らず、サービスの切れ目でしか中断しない。受信を続けると、その間の 2 回目以降のシグナルが無視され、プロセスを止められなくなる。
- イメージ内用バイナリの読み込みと検査は、イメージを取得する前に行う。その誤りは入力のイメージと無関係に判定できるためである。

### コードレビューを受けて変えた点

実装のあと、`/code-review high` でレビューした。
指摘は 11 件あり、8 件に対応した。1 件は設計方針を変えて対応し、2 件は見送った。

対応した指摘：

- 2 回目以降のシグナルが無視されていた。最初のシグナルのあとに受信をやめるようにした。
- `-o` の一時ファイルを、`Sync` せずに rename していた。
- アーキテクチャから ELF のマシンの種類への対応が `embedded.SupportedArchs` と別に書かれていた。`internal/embedded` に移し、要素の一致をテストで確かめるようにした。
- イメージ内用バイナリの誤りを、すべての取得と平坦化のあとに判定していた。
- ヘルスチェックの `Test` の先頭の値を、`internal/compose` と二重に定義していた。
- `/svc` を文字列リテラルで書いていた。
- docs/design.md に、`HEALTHCHECK` と `STOPSIGNAL` を空にすることと、時間の引き継ぎが書かれていなかった。
- 書き出しの途中で失敗したときに一時ファイルを消す経路を、テストが通っていなかった。

設計方針を変えて対応した指摘：

- `CMD-SHELL` のヘルスチェックを、イメージの `SHELL` に関係なく `/bin/sh -c` で実行していた（前述）。

見送った指摘：

- `-o` と `--load` を両方指定すると、統合イメージを `tarball.Write` で 2 回直列化する。
- 複数のサービスや runner が同じ参照のイメージを使う場合も、使う回数だけ取得する。

どちらも効率だけの問題である。実際のイメージで問題になることを確かめてから扱う。

### 検証の結果と未確認の経路

- `make check` が通った。実行環境は macOS（Darwin arm64）、Go 1.27.4 である。
- テスト方針に挙げた項目は、`cmd/ocicompose` の結合テストで確かめた。テスト方針にない項目のうち、次の項目にもテストがある。
  - `CMD-SHELL` を、イメージの `SHELL` で実行することと、`SHELL` がなければ `/bin/sh -c` で実行すること
  - `--platform linux/arm64/v8` で、設定ファイルの `variant` が `v8` になること
  - `-o` で書き出したファイルのパーミッションが umask に従うこと
  - rename に失敗したときに一時ファイルが残らないこと
  - イメージ内用バイナリの誤りでは、イメージを取得しないこと
  - イメージの `HEALTHCHECK` が不正な場合に終了コード 1 になること
  - `-h` と `--help` で、使い方を標準出力に書いて終了コード 0 になること
- `OCICOMPOSE_INIT_BINARY` がなく埋め込みもない場合のテストは、イメージ内用バイナリを埋め込んでいない状態で通した。`make build` で埋め込んだ状態では、このテストが skip されることも確かめた。
- 次の経路は未確認である。
  - 2 回目のシグナルでプロセスが止まること。テストがない。
  - `--load` と `docker-daemon:` の経路。E2E テスト（0009）で確かめる。
  - `make build` で作った配布用のバイナリで `build` を実行すること。実行していない。

### PR とマージコミット

- ブランチ：`feature/add-build-command`
- PR：https://github.com/Yasushi/ocicompose/pull/7
- マージコミット：`8352bd6`（`0005 統合イメージを組み立てる build サブコマンドを実装する (#7)`）
