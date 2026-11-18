# 統合イメージを組み立てる build サブコマンドを実装する

- Priority: High
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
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

