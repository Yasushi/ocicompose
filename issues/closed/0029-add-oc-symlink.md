# 統合イメージに /oc から /.ocicompose/ocicompose へのシンボリックリンクを置く

- Priority: Medium
- Created: 2026-12-27
- Completed: 2026-12-29
- Model: Claude
- Branch: feature/add-oc-symlink
- Polished: 2026-12-28

## 関連 issue

- `0020`（open）: runner イメージの要件の検査。`/svc` と `/.ocicompose` を、ocicompose が使うパスとしてビルド時に検査する。runner イメージがすでに `/oc` を持つ場合はビルド時にエラーにし、0020 の検査に `/oc` を加える（2026-12-28 のユーザーの判断）。0020 の「設計方針」に、`/oc` の検査を書いている。
- `0019`（open）: `OCICOMPOSE_USER`。`docker exec <コンテナ> /.ocicompose/ocicompose run -- <cmd>` の扱いを定めている。この issue が短くするのは、そのコマンドのパスである。0019 の振る舞いは変わらない。
- `0022`（open）: 利用者向けの文書。docs/run.md に、`docker exec` で `run`、`wait`、`exec` を呼ぶ手順を書く。この issue が先に完了すれば、0022 は例を `/oc` で書く。0022 が先に完了すれば、この issue が docs/run.md の例を `/oc` に直す。
- `0021`（open）: OSS の付帯ファイル。SECURITY.md が `/.ocicompose/ocicompose exec` に触れる。この issue と 0021 のうち後に完了するほうが、SECURITY.md の記述を `/oc exec` に直す。

## 目的

統合イメージの中のイメージ内用バイナリを、短いパスで呼べるようにする。
`docker exec <コンテナ> /.ocicompose/ocicompose run -- <cmd>` は長いので、`/oc` から `/.ocicompose/ocicompose` へのシンボリックリンクを統合イメージに置き、`docker exec <コンテナ> /oc run -- <cmd>` と書けるようにする（2026-12-27 のユーザーの依頼）。

## 優先度根拠

`docker exec` でテストコマンドを実行するたびに、利用者が長いパスを書いている。
変更は統合イメージの制御用のレイヤーに項目を 1 つ足すだけで小さい。
利用者向けの文書（0022）より先に入れれば、文書のコマンドを短く書ける。
そのため Medium とする。

## 現状

### 統合イメージの制御用のレイヤー

- イメージ内用バイナリは、統合イメージに `/.ocicompose/ocicompose`（`internal/spec/spec.go` の `spec.BinPath`）として置かれる。
- 制御用のレイヤーは、`internal/image/assemble.go` の `controlLayer` が作る。中身は `.ocicompose/` のディレクトリ（0755）、`spec.BinPath`（0755）、`spec.SpecPath`（0644）の 3 項目で、この順に置く。所有者は 0:0、更新時刻は Unix 時刻 0 である。シンボリックリンクはない。
- `Assemble` は、制御用のレイヤーを最上位に重ねる（runner イメージのレイヤー、サービスのレイヤー、制御用のレイヤーの順）。
- 統合イメージの `ENTRYPOINT` は `["/.ocicompose/ocicompose", "init", "--"]` である（`Assemble` と docs/design.md の「統合イメージの構造」）。

### イメージ内用バイナリの起動のされ方

- `cmd/ocicompose-init/main.go` の `main` は `run(os.Args[1:], ...)` を呼び、`run` はサブコマンドを `args[0]` で振り分ける。プログラム名（`os.Args[0]`）は使わない。
- init がテストコマンドを `run` 経由で起動するときは、`internal/supervisor/supervisor_linux.go` が `syscall.ForkExec(spec.BinPath, ...)` で `spec.BinPath` を直接起動する。`os.Executable` や `/proc/self/exe` は使わない。
- したがって、`/oc` から起動しても、`/.ocicompose/ocicompose` から起動した場合と同じように動く。コードを読んで確かめた（2026-12-28）。実際の起動では確かめていない。

### runner イメージが同じパスを持つ場合

- OCI のレイヤーの適用では、上のレイヤーにあるディレクトリ以外の項目は、下のレイヤーの同じパスの項目を置き換える。下のレイヤーの項目がディレクトリなら、その中身ごと見えなくなる。
- そのため、runner イメージが `/oc`（ファイル、ディレクトリ、シンボリックリンクのどれでも）を持っていても、制御用のレイヤーの `/oc` がそれを置き換える。runner イメージの `/oc` は統合イメージの中で使えなくなり、ビルドは何も知らせない。
- 0020 は、`/svc` と `/.ocicompose` を空のディレクトリ以外の形で持つ runner イメージを、ビルド時にエラーにする設計である。0029 の完了後は `/oc` も同じく調べる（0020 の「設計方針」の「`/svc`、`/.ocicompose`、`/oc` の検査」）。

### テスト

- 制御用のレイヤーの項目は、`cmd/ocicompose/build_test.go` の `checkControlLayer` が確かめる。期待値の表に 3 項目（名前、種類、パーミッション）を持ち、所有者 0:0 と更新時刻 Unix 時刻 0 を全項目で確かめる。項目数が違うときのメッセージは「期待値は 3 項目」と書いている。`internal/image` に制御用のレイヤーのテストはない。
- `TestBuildReproducible` は、同じ入力から同じダイジェストの統合イメージができることを確かめる。
- E2E テストは、`docker exec <コンテナ> /.ocicompose/ocicompose wait` と `exec` を 4 か所で呼んでいる（`e2e/e2e_test.go` の 2 か所、`e2e/stop_test.go`、`e2e/runtime_env_test.go`）。`run` と `version` を `docker exec` で呼ぶテストはない。

### 文書

`/.ocicompose/ocicompose` を書いている文書は次のとおりである。

- docs/design.md の「全体構成」（本文と図）と、「統合イメージの構造」の 2 か所。
- CODEBASE.md の「コードの配置」の `cmd/ocicompose-init/` の行。

docs/design.md の「イメージ内用バイナリ」の使い方は、コマンド名を `ocicompose` と書いており、パスを書いていない。
利用者向けの文書（README.md、docs/run.md、SECURITY.md）はまだない。0021 と 0022 が作る。

## 設計方針

### シンボリックリンク

- `internal/spec` に、`/oc` のパスの定数 `LinkPath = "/oc"` を加える。コメントには、`BinPath` へのシンボリックリンクであることを書く。
- `controlLayer` は、`.ocicompose/`、`spec.BinPath`、`spec.SpecPath` のあとに、4 つ目の項目として `oc` のシンボリックリンクを置く。
  - tar の `Typeflag` は `tar.TypeSymlink`、`Linkname` は `/.ocicompose/ocicompose`（`spec.BinPath`）である。
  - パーミッションは 0777、所有者は 0:0、更新時刻は Unix 時刻 0 にする。ほかの項目と同じく、同じ入力から同じ tar ができるようにするためである。
- リンク先は絶対パスにする。
  - `ENTRYPOINT`、`spec.BinPath`、文書と同じ書き方になり、`ls -l /oc` の表示がそのまま文書の説明と一致するためである。
  - 相対パスが有利になるのは、統合イメージのファイルシステムをコンテナの外に展開してたどる場合だけである。ocicompose にその使い方はない。
- `ENTRYPOINT` と `spec.BinPath` は変えない。既存の統合イメージ、文書、E2E テスト、0019 の設計のコマンドが、そのまま使えるようにするためである。init がテストコマンドを起動するパス（`syscall.ForkExec(spec.BinPath, ...)`）も変えない。
- `Assemble` と `controlLayer` のコメントにある制御用のレイヤーの項目の説明に、`/oc` を加える。

### runner イメージがすでに `/oc` を持つ場合

ビルド時にエラーにする（2026-12-28 のユーザーの判断）。
runner イメージの `/oc` が黙って見えなくなり、テストコマンドがそれに頼っていた場合に原因の分かりにくい失敗になるのを、ビルドで止めるためである。
空のディレクトリの `/oc` は、置き換わっても失うものがないので許す。`/svc` と `/.ocicompose` と同じ扱いである。

検査は 0020 の検査の仕組み（runner イメージの最終的なファイルシステムを読む処理）の上に作る。検査の内容は 0020 の「設計方針」の「`/svc`、`/.ocicompose`、`/oc` の検査」に書いている。
そのため、作業を次のように分ける。

- この issue が 0020 より先に完了する場合、この issue は検査を加えない。制御用のレイヤーの `/oc` が runner イメージの `/oc` を置き換える。0020 が `/oc` を検査に加える。
- 0020 が先に完了する場合、この issue が 0020 の設計方針のとおりに `/oc` を検査に加え、0020 のテスト方針にある `/oc` のテストを加える。

### 文書

- docs/design.md：
  - 「統合イメージの構造」の制御用のレイヤーの説明に、`/oc` から `/.ocicompose/ocicompose` へのシンボリックリンクを加える。
  - 「イメージ内用バイナリ」に、統合イメージの中では `/oc` でも呼べることと、`docker exec <コンテナ> /oc run -- <cmd>` の例を加える。
  - 「全体構成」の `/.ocicompose/ocicompose` は、バイナリの実体のパスとしてそのまま残す。
  - 0020 が先に完了していれば、「runner イメージ」の「要件」の表の `/svc` と `/.ocicompose` の行に `/oc` を加える。0020 が後なら、0020 が加える。
- CODEBASE.md の「コードの配置」の `cmd/ocicompose-init/` の行に、`/oc` のシンボリックリンクからも呼べることを加える。
- 利用者向けの文書（README.md、docs/run.md、SECURITY.md）の例は `/oc` で書く。この issue より先に書かれた文書があれば、この issue で `/oc` に直す。実体のパス `/.ocicompose/ocicompose` は、docs/run.md に一度だけ書く。

## テスト方針

### 単体テスト

`cmd/ocicompose/build_test.go` の `checkControlLayer` を、次のとおりに変える。

- 期待値の表に、4 つ目の項目として `oc`（種類 `tar.TypeSymlink`、パーミッション 0777）を加える。
- 期待値の表にリンク先の列を加え、`oc` のリンク先が `/.ocicompose/ocicompose` であることを確かめる。
- 項目数が違うときのメッセージの「3 項目」を、期待値の表の長さから書くようにする。
- 所有者 0:0 と更新時刻 Unix 時刻 0 の確認は、既存のとおり全項目に効く。

`checkControlLayer` を呼んでいる既存のテスト（`TestBuildFull` など）と `TestBuildReproducible` が、そのまま `/oc` を含む制御用のレイヤーを確かめる。

### E2E テスト

- 既存の 4 か所の `/.ocicompose/ocicompose` の呼び出しは変えない。実体のパスで呼べることを確かめ続けるためである。
- `e2e/e2e_test.go` に、`/oc` で呼べることを確かめるテストを 1 つ加える。1 つのコンテナを `-d` で起動し、次を確かめる。
  - `docker exec <コンテナ> readlink /oc` の出力が `/.ocicompose/ocicompose` である。runner イメージ（`examples/runner-debian`）の `readlink` を使う。
  - `docker exec <コンテナ> /oc wait --timeout 1m` が終了コード 0 で終わる。
  - `docker exec <コンテナ> /oc run -- true` が終了コード 0 で終わる。
  - `docker exec <コンテナ> /oc exec <サービス> true` が終了コード 0 で終わる。
  - `docker exec <コンテナ> /oc version` の出力が、`docker exec <コンテナ> /.ocicompose/ocicompose version` の出力と一致する。

## 完了条件

- 設計方針のとおりに実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。
- docs/design.md と CODEBASE.md が、設計方針の「文書」のとおりに変わっている。
- 0020 が先に完了していた場合は、runner イメージの `/oc` がビルド時にエラーになり、そのテストがある。
- CHANGELOG.md の `## develop` の `ADD` に、次の趣旨のエントリがある：統合イメージに `/oc` から `/.ocicompose/ocicompose` へのシンボリックリンクを置き、`docker exec <コンテナ> /oc run -- <cmd>` のように短く呼べるようにした。`/.ocicompose/ocicompose` もこれまでどおり使える。

## 解決方法

設計方針のとおりに実装した。
`make check` はクラウドのコンテナで、`make e2e` は macOS で成功した。

変更は次のとおりである。

- `internal/spec/spec.go`：定数 `LinkPath`（`/oc`）を加えた。
- `internal/image/assemble.go`：`controlLayer` が、4 つ目の項目として `spec.LinkPath` から `spec.BinPath` へのシンボリックリンク（0777、所有者 0:0、更新時刻 Unix 時刻 0）を置く。`Assemble` と `controlLayer` のコメントに `/oc` を加えた。
- `cmd/ocicompose/build_test.go`：`checkControlLayer` の期待値の表に `oc` の項目とリンク先の列を加えた。項目数が違うときのメッセージは、表の長さから書く。
- `e2e/e2e_test.go`：`TestShortPath` を加えた。`readlink /oc` の出力と、`/oc` で呼んだ `wait`、`run`、`exec`、`version` を確かめる。compose ファイルは `e2e/testdata/fallback/compose.yml` を使う。
- 文書：docs/design.md の「イメージ内用バイナリ」と「統合イメージの構造」、CODEBASE.md の「コードの配置」、CHANGELOG.md の `## develop` の `ADD` を更新した。

### 関連 issue

- 0020（open）：まだ完了していないので、設計方針の分担のとおり、runner イメージの `/oc` の検査は加えていない。runner イメージが `/oc` を持つ場合は、制御用のレイヤーのシンボリックリンクがそれを置き換え、ビルドは何も知らせない。検査と、docs/design.md の「要件」の表への `/oc` の追加は 0020 が行う。
- 0021 と 0022（open）：README.md、docs/run.md、SECURITY.md はまだないので、直す例はなかった。

### 検証

- `make check`：成功した（golangci-lint は 0 件）。
- `make e2e`：ユーザーが手元の macOS で PR のブランチを実行し、成功した（2026-12-29 のユーザーの報告）。
- クラウドのコンテナでは `make e2e` を実行できなかった。環境のネットワーク設定が `deb.debian.org` への接続を拒否し、`examples/runner-debian` の `apt-get install` が失敗したためである。`make e2e` を macOS で実行する前に、`examples/runner-debian/Dockerfile` から `apt-get` の行を除いたリポジトリの写しで、`make build` のホスト用 CLI を使って E2E テストを実行した。この runner イメージには mysql と redis のクライアントがない。
  - 成功した：`TestShortPath`、`TestFallback`、`TestRuntimeEnv`、`TestStop`、`TestUnhealthy` と、`TestMySQLRedis` の「起動と結合テスト」以外のサブテスト。
  - 失敗した：`TestMySQLRedis` の「起動と結合テスト」。`it.sh` が `mysql: not found` で終わった。
- `main`（0017 の完了後、`fd035f7`）を取り込んだあと：`make check` は成功した。`make e2e` は再実行していない。代わりに、runner イメージを `mariadb:11.8` に `redis:7` の `redis-cli` を加えたものに置き換えて E2E テストを実行し、`TestBakeBinds` と `TestMySQLRedis` を含むすべてのテストが成功した。その後、`main`（`e30da1b`）の上に rebase し、`make check` は成功した。`fd035f7` から `e30da1b` までの `main` の変更は文書だけなので、E2E テストは再実行していない。`fd035f7` の取り込みで衝突したのは CHANGELOG.md、CODEBASE.md と、`Assemble` のコメントだけである。
- マージ後の `main`（`7eff018`）：ユーザーが手元の macOS で単体テスト（test）と E2E テスト（e2e）を実行し、どちらも成功した（2026-12-29 のユーザーの報告）。

macOS でテストを実行した環境は次のとおりである。

- ホスト：macOS 27.3.1、arm64
- Docker：Docker Desktop 4.103.0、client と server ともに 29.10.2（server は linux/arm64）

`make check` と、置き換えた runner イメージで E2E テストを実行した環境は次のとおりである。

- ホスト：Ubuntu 24.04.5 LTS（クラウドのコンテナ、Linux 6.18）、x86_64
- Docker：Docker Engine 29.10.2（linux/amd64）
- Go：go1.27.5 linux/amd64

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/26
- マージコミット: `7eff018` (`0029 統合イメージに /oc から /.ocicompose/ocicompose へのシンボリックリンクを置く (#26)`)
