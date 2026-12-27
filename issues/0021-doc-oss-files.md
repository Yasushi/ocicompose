# OSS として公開するための付帯ファイルを用意する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/doc-oss-files
- Polished: 2026-12-20
- Refreshed: 2026-12-27

## 関連 issue

- `0010`（完了 2026-11-22）: 停止の処理と `OCICOMPOSE_STOP_TIMEOUT`。README.md の `docker stop` の猶予の注意は、0010 の動作を前提にする。
- `0011`（完了 2026-11-22）: 未対応の項目の警告と `--strict`。README.md の「制約と注意」は、この動作を前提にする。
- `0015`（完了 2026-12-04）: 値なしの変数を起動時の環境変数から渡す。README.md の「制約と注意」で、値を焼き込まない書き方として案内する。
- `0016`、`0017`、`0018`、`0019`、`0020`、`0027`（いずれも open）: README.md には書かない未実装の機能を実装する。0016 は `--interpolate` と `--env-file`、0017 は `--bake-binds`、0018 は `--pull`、0019 は `OCICOMPOSE_USER`、0020 は runner イメージの検査、0027 は `--no-bake-env` である。完了したときに README.md の記述を変えるかは、それぞれの issue で決める。0016 は README.md の「制約と注意」の変数展開の項目を変えることになる。
- `0022`（open）: 利用者向けの文書（docs/background.md、docs/compose.md、docs/runner.md、docs/run.md）。README.md の「文書」の節にそれらへの案内を加えるのは 0022 である。
- `0001`（pending）: CI。CONTRIBUTING.md の「プルリクエスト」の節は、CI がない現状に合わせて手元の検証を求める。
- `0023`（pending）: GitHub Releases での配布。README.md の mise でのインストールの手順と、正式対応する Docker の版の記載は 0023 で加える。
- `0024`（pending）: packslip。README.md のインストールの節に packslip の方法を加えるのは 0024 である（0024 の完了条件）。

## 目的

docs/design.md の「OSS としての付帯ファイル」の表にあるファイルのうち、まだないものを用意する。
対象は LICENSE、README.md、CONTRIBUTING.md、SECURITY.md、`.github/ISSUE_TEMPLATE` である。
リポジトリを公開したときに、利用者がライセンス、使い方、不具合と脆弱性の報告方法、貢献の方法を、リポジトリの中の文書だけで知れるようにする。

## 優先度根拠

公開の前提だが、実装の進行を妨げない。
README.md に書く機能は main で動くものに限るので、機能が増えるたびに書き足せばよく、ほかの機能の完了を待つ必要はない。

## 現状

リポジトリのルート：

- LICENSE、README.md、CONTRIBUTING.md、SECURITY.md、`.github/` はない。
- CHANGELOG.md はある。`## develop` の下に、`ADD` と `FIX` のエントリがある。
- CODEBASE.md は、開発ツールの導入（`mise trust`、`mise install`）、`make` のターゲット、`make e2e` の前提、コードの配置、変更履歴の分類、ブランチの運用を書いている。
- AGENTS.md（CLAUDE.md はそのシンボリックリンク）は、コメントを日本語、ログメッセージを英語、テストのログメッセージを日本語にすること、モックとスタブを使わないことなどの規約を、エージェント向けに書いている。issues/ の運用は issues-workflow スキルに従うとしているが、スキルの本文はリポジトリにない。
- `git remote` の origin は `https://github.com/Yasushi/ocicompose` である。

docs/design.md：

- 「決定事項」の表で、ライセンスを Apache-2.0、文書の言語を日本語、配布を GitHub Releases のみ（mise でのインストールを想定）と決めている。いずれも由来は「相談」である。
- 「OSS としての付帯ファイル」の表は、README.md の内容を「概要、インストール、最初の例、必要な起動オプション、制約、文書への案内」、SECURITY.md の内容を「安全性を保証しない範囲（「権限と安全性」の節の内容）と、不具合の報告先」としている。
- 「権限と安全性」は、`run` が権限を落とす機能の安全性を保証しないこと、`docker exec` を使える者は特権のままコマンドを実行できること、権限を落とす処理の不具合は脆弱性ではなく通常の不具合として受け付けることを定める。
- 「イメージ内用バイナリ」は、`exec` がデバッグ用の機能であり、テストコマンドに使わせないことを文書に明記するとしている。
- 「停止」は、Docker Desktop の `default-stop-timeout` が 3 秒の場合に `docker stop -t 10` で猶予を明示する方法を書いている。
- 「動作環境」は、正式対応する Docker の版を、リリースごとに README と CHANGELOG に記載するとしている。
- 設計書であり、未実装の機能（`--interpolate`、`--env-file`、`--bake-binds`、`--pull`、`OCICOMPOSE_USER`、runner イメージの検査）も書いている。0027 の `--no-bake-env` は書いていない（0027 が完了するときに「ホスト用 CLI」の書式に加える）。

ホスト用 CLI（`cmd/ocicompose/`）：

- 使い方（`main.go` の `usage`）は `ocicompose build [-f compose.yml] -t <tag> (--load | -o <file.tar>) [--platform linux/<arch>] [--strict]` と `ocicompose version` である。
- `build -h` は `buildUsage` を標準出力に書いて終了コード 0 で終わる。
- `internal/image` の `Fetcher.Fetch` は、接頭辞なしの参照を常にレジストリから取得する。ローカルの Docker から先に探す動作（0018）はまだない。
- `--load` は `docker load` を、`docker-daemon:` の参照は `docker save` を呼ぶ。レジストリからの取得は docker CLI を使わない。
- compose の値は変数展開せず、書いたとおりに `services.json` の `Env` に入れる（0016 まで）。`environment` と `env_file` の値は、統合イメージの `/.ocicompose/services.json` に平文で残る。値なしで書いた変数は、起動時のコンテナの環境変数から取る（0015）。

イメージ内用バイナリ：

- init は、mount に失敗すると代替モードで続け、errno が EPERM なら `add --cap-add SYS_ADMIN to docker run`、EACCES なら `add --security-opt apparmor=unconfined to docker run` をログで案内する（`internal/supervisor` の `mountHint`）。
- init は、コンテナの `/etc/hosts` に全サービス名を `127.0.0.1` として書く。全サービスはコンテナのネットワーク名前空間を共有する。
- `exec` は、サービスの rootfs の中で root のままケーパビリティを保ってコマンドを実行する。

例：

- `examples/mysql-redis/` に、公式の `mysql:8.4` と `redis:7` を使う `compose.yml`、テストコマンドの `it.sh`（成功すると `IT OK` を出す。ファイルモードは 100755）、ビルドと実行の 3 つのコマンドを書いた README.md がある。
- `compose.yml` の `x-ocicompose.base` は `docker-daemon:ocicompose-e2e/runner-debian:latest` である。このタグは E2E テスト（`e2e/e2e_test.go` の `runnerImage`）と共有している。
- `examples/runner-debian/` に、runner イメージの Dockerfile と、Java と Node.js に使う場合の拡張方法を書いた README.md がある。
- E2E テストの `TestMySQLRedis` は、`examples/mysql-redis` を `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` で起動して `it.sh` を実行する。

テスト：

- `make check` の単体テストは、イメージ内用バイナリの Linux 固有の処理を動かさない。`internal/supervisor/supervisor_linux.go`（プロセスの起動、chroot、mount、mknod、ゾンビプロセスの回収、シグナルの受信）と `internal/runner/runner_linux.go`（ケーパビリティ、ユーザーの切り替え、chroot、exec）の関数を、`internal/supervisor` と `internal/runner` のテストは呼ばない。`cmd/ocicompose-init` の `TestRun` は、サブコマンドの振り分け、引数の誤り、統合イメージの外での `init` の失敗を確かめる。この `init` は、`services.json` がないので、`supervisor_linux.go` の `run` の最初の `spec.Load` で終わる。
- `internal/spec` は、`services.json` の型と、統合イメージの中のパス（`Dir`、`SvcDir`、`RunDir`）を定める。パッケージのコメントによれば、`services.json` は書く側（ホスト用 CLI）と読む側（イメージ内用バイナリ）が別のバイナリなので、このパッケージを共有する。
- ホスト用 CLI の側は、`cmd/ocicompose` の `TestBuildFull` などが、Docker とネットワークを使わずに、`docker-archive:` の入力から統合イメージの書き出しまでを行い、レイヤー、イメージの設定、`services.json` を確かめる。
- `internal/rootfs` はイメージ内用バイナリ（`internal/supervisor` と `internal/runner`）が使うが、CODEBASE.md の「コードの配置」のとおり、rootfs の中のファイルだけを読み、Linux 固有の型を使わない。
- E2E テスト（`e2e/`）は、`examples/runner-debian` から runner イメージを作り、`bin/ocicompose build --load` で作った統合イメージを起動する。`TestMySQLRedis`（`examples/mysql-redis` での起動、テストコマンドの終了コード、公式イメージの停止、権限を落とした結果）、`TestFallback`（代替モード）、`TestStop`（停止の処理）、`TestUnhealthy`（unhealthy による終了）、`TestRuntimeEnv`（起動時の環境変数、`exec`）がある。

Apache License 2.0 の原文（2026-12-20 に `https://www.apache.org/licenses/LICENSE-2.0.txt` から取得して確かめた）：

- 202 行で、SHA-256 は `cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30` である。
- 末尾の APPENDIX は、各ファイルに付ける注記の雛形であり、`Copyright [yyyy] [name of copyright owner]` のプレースホルダーを含む。

## 設計方針

### 全ファイルに共通する言語、文体、リンク、重複の方針

- 文書は日本語で書く。docs/design.md の「決定事項」で、文書の言語を日本語と決めているためである。英語の概要などは加えない。
- 文体は、このリポジトリのほかの文書（CODEBASE.md、examples の README.md）と同じく、である調にし、全角と半角の間に半角スペースを入れ、絵文字を使わない。
- 文書の中のリンクは、リポジトリの中のファイルへの相対パスで書く。GitHub の URL を書くのは、SECURITY.md の報告先など、リポジトリの外を指す場合だけにする。
- README.md と CONTRIBUTING.md は、ほかの文書と内容を重複させず、詳しい説明はリンクで案内する。重複させると、片方だけを直して食い違うためである。例外は README.md の「使い方」のコマンドであり、理由は「README.md」の節の 5 で述べる。

### LICENSE

- `https://www.apache.org/licenses/LICENSE-2.0.txt` の原文を、1 バイトも変えずに置く。SHA-256 が「現状」の値と一致することを確かめる。
- 末尾の APPENDIX の `Copyright [yyyy] [name of copyright owner]` は書き換えない。APPENDIX は各ファイルに付ける注記の雛形であり、LICENSE ファイル自体に著作権者を書く必要はないためである。原文のままにすると、GitHub のライセンスの判定も Apache-2.0 になる。
- NOTICE ファイルは置かない。各ソースファイルにライセンスの注記も付けない。Apache License 2.0 はどちらも求めておらず、同梱する第三者のコードもないためである。
- 著作権者の表記は、LICENSE にも README.md にも書かない。著作権は表記の有無によらず生じ、Apache License 2.0 の適用にも必要ないためである。

### README.md

main で動く機能だけを書く。
次の未実装の機能は、予定としても書かない。

- `--interpolate` と `--env-file`（0016）
- `--bake-binds`（0017）
- `--pull`（0018）
- `OCICOMPOSE_USER`（0019）
- runner イメージの検査（0020）
- `--no-bake-env`（0027）

README.md は利用者がまず読む文書であり、動かないオプションを書くと、利用者がそのオプションを試して失敗するためである。
予定を知りたい読者には、docs/design.md を案内する。

節の順序と内容は次のとおりにする。

1. `# ocicompose` と概要：compose.yml に書いた複数の OCI イメージを 1 つのイメージにまとめ、`docker run` 1 回でミドルウェア群とテストコマンドを起動するツールであること。用途はローカル環境と CI での結合テストに限り、本番環境でサービスを動かす用途は想定しないこと。docs/design.md の「目的と位置づけ」の要約にとどめる。
2. `## 現状`：最初のリリース前であり、配布物はまだないこと。CLI のオプションと統合イメージの構造は、リリースまでに変わりうること。実装済みの変更は CHANGELOG.md の `## develop` にあること。
3. `## 動作環境`：docs/design.md の「動作環境」の表（ホスト OS、コンテナランタイム、セキュリティモジュール）を写す。`build` が docker CLI を使うのは `--load` と `docker-daemon:` の参照だけであること。macOS では Linux コンテナを動かす環境（Docker Desktop か colima）が別に要ること。正式対応する Docker の版はリリースのときに記載すること。具体的な版は書かない（0023 で加える）。
4. `## インストール`：ソースからビルドする手順だけを書く。`git clone`、`mise trust`、`mise install`、`mise exec -- make build` で `bin/ocicompose` ができること。`bin/ocicompose` を PATH の通ったディレクトリに置くこと。`go install` ではビルドできないこと（イメージ内用バイナリを先にビルドして埋め込むため）。開発ツールの版と `make` のターゲットの説明は CODEBASE.md にリンクし、写さない。
   - mise の github バックエンドでのインストール（`mise use github:Yasushi/ocicompose`）は書かない。0023 が pending で、GitHub Releases の成果物がまだなく、書いても動かないためである。0023 の完了時に、この節へ mise の手順を加える。
5. `## 使い方`：`examples/mysql-redis` を最初の例にし、`examples/mysql-redis/README.md` の 3 つのコマンド（runner イメージのビルド、`ocicompose build ... --load`、`docker run ...`）を載せる。`it.sh` が `IT OK` を出して終了コード 0 で終わることと、`docker run` の終了コードがテストコマンドの終了コードになることを書く。詳しい説明と自分の runner イメージへの差し替えは `examples/mysql-redis/README.md` と `examples/runner-debian/README.md` にあることも書く。`build` のオプションは列挙せず、`ocicompose build -h` を案内する。
   - 最初の例を `examples/mysql-redis` にする理由は、公式イメージを使う例がこれだけであり、E2E テストの `TestMySQLRedis` が同じファイルで動作を確かめているためである。
   - コマンドだけは README.md にも写す。README.md を開いた利用者が、リンクをたどらずに何をするツールかを把握できるようにするためである。写したコマンドは `examples/mysql-redis/README.md` と一字一句同じにし、片方を変えるときは両方を変える。
   - runner イメージのタグ `ocicompose-e2e/runner-debian:latest` は、README.md のために変えない。E2E テストと `compose.yml` が共有しているためである。
6. `## 必要な起動オプション`：公式イメージを動かすには `--cap-add SYS_ADMIN` が要ること（各サービスの rootfs に `/proc` を mount するため）。AppArmor が有効なホストでは `--security-opt apparmor=unconfined` も要ること。付け忘れると、init がログで付けるべきオプションを案内すること。`/proc` を使わないイメージだけなら、付けなくても代替モードで動くこと。docs/design.md の「コンテナに必要な権限」に基づく。
7. `## 制約と注意`：次の箇条書き。
   - 全サービスがコンテナのネットワーク名前空間を共有するので、同じポートで待ち受けるサービスを 2 つ置けない。サービス名は `127.0.0.1` に解決される。
   - compose の項目のうち対応するのは一部である。対応しない項目は警告して無視し、`--strict` を付けるとエラーにする。対応範囲は docs/design.md の「compose の対応範囲」を案内する（0022 で docs/compose.md ができたら、0022 が案内先を変える）。
   - compose の変数展開（`${VAR}` など）は行わず、書いたとおりの文字列を焼き込む。0016 の完了時に、この項目を書き換える。
   - `environment` と `env_file` の値は、統合イメージの中に平文で残る。パスワードなどを焼き込みたくない場合は、`environment` に値なしで書き（例：`- MYSQL_ROOT_PASSWORD`）、`docker run -e` で渡す。統合イメージをレジストリに push する場合は、値が平文で残ることに注意する。
   - 権限を落とす機能は安全性を保証しない。詳細は SECURITY.md を案内する。
8. `## コンテナの停止`：Docker Desktop はデーモンの `default-stop-timeout` を 3 秒に設定することがあること。この場合、`-t` を付けない `docker stop` は、init の待ち時間（既定 8 秒、`OCICOMPOSE_STOP_TIMEOUT` で変えられる）に届く前にコンテナを強制終了すること。このとき、テストコマンドとサービスが SIGTERM で終わらないことがあり、終了コードは 137 になること。init の停止の処理を最後まで動かすには、`docker stop -t 10` のように猶予を明示すること。`-t` で猶予を延ばすときは、`OCICOMPOSE_STOP_TIMEOUT` を `-t` の値より短い範囲で延ばすこと。docs/design.md の「停止」と同じ内容である。
9. `## 文書`：docs/design.md（設計書。未実装の機能を含むので、実装済みかは CHANGELOG.md で確かめるよう添える）、examples の 2 つの README.md、CONTRIBUTING.md、SECURITY.md、CHANGELOG.md へのリンク。docs/background.md、docs/compose.md、docs/runner.md、docs/run.md へのリンクは 0022 で加える。
10. `## ライセンス`：Apache License 2.0 であることと LICENSE へのリンク。

### CONTRIBUTING.md

CODEBASE.md、AGENTS.md、issues/ との役割分担は次のとおりにする。

| 文書 | 読み手 | 内容 |
|---|---|---|
| CONTRIBUTING.md | 外部の貢献者 | 貢献の流れ（issue、プルリクエスト）、プルリクエストに求める検証と記載、コードの規約の要点、ライセンス |
| CODEBASE.md | 開発者全員 | 開発ツールの導入、`make` のターゲット、E2E テストの前提、コードの配置、変更履歴の書式、ブランチ |
| AGENTS.md | コーディングエージェント | エージェント向けの規約。CONTRIBUTING.md からは参照しない |
| issues/ | 保守者 | 課題の管理。外部の貢献者はファイルを作らない |

節の順序と内容は次のとおりにする。

1. `## はじめに`：不具合と機能要望は GitHub の issue（テンプレートを使う）で受け付けること。脆弱性は SECURITY.md の方法で報告し、公開の issue に書かないこと。挙動を変える変更や大きな変更は、プルリクエストの前に issue で相談すること。誤字の修正などの小さな変更は、直接プルリクエストにしてよいこと。
2. `## 開発環境`：CODEBASE.md の「開発ツールの導入」と「ビルドとテストのタスク」へのリンクだけを書く。コマンドは写さない。
3. `## コードの規約`：コメントは日本語で、十分に書くこと。ログメッセージは英語、テストのログメッセージは日本語にすること。テストはコメントを重視すること。モックとスタブを使わないこと。終了コードとディレクトリの構成は CODEBASE.md に従うこと。これらは AGENTS.md の箇条書きのうち、人の貢献者にも当てはまるものである。AGENTS.md にはリンクしない。エージェント向けのブランチの指示などを含み、外部の貢献者には当てはまらないためである。
4. `## テスト`：単体テストと静的解析は `make check` で行い、すべてのプルリクエストで通すこと。`cmd/ocicompose-init`、`internal/supervisor`、`internal/runner`、`internal/spec`、`examples/`、`e2e/` を変える場合は、Docker の動く手元で `make e2e` も通すこと。E2E テストの前提は CODEBASE.md の「E2E テストの実行」へリンクする。
   - `make e2e` を求めるのは、変えた結果を `make check` では確かめられないディレクトリである（「現状」のテスト）。
   - `cmd/ocicompose-init`、`internal/supervisor`、`internal/runner` はイメージ内用バイナリである。Linux 固有の処理（プロセスの起動、chroot、mount、ケーパビリティ、ユーザーの切り替えなど）は単体テストでは動かず、E2E テストだけが統合イメージの中で動かす。
   - `internal/spec` は、ホスト用 CLI が書いた `services.json` をイメージ内用バイナリが統合イメージの中で読むための型とパスを定める。両者の受け渡しを統合イメージの中で確かめるのは、E2E テストだけである。
   - `examples/` は E2E テストの入力である。runner イメージを `examples/runner-debian` から作り、`TestMySQLRedis` が `examples/mysql-redis` を使う。`e2e/` は E2E テストそのものである。
   - ホスト用 CLI の側（`cmd/ocicompose`、`internal/compose`、`internal/image` など）は、`TestBuildFull` などが Docker なしで統合イメージの書き出しまでを確かめるので、`make check` だけでよい。`internal/rootfs` は、イメージ内用バイナリが使うが、Linux 固有の処理を持たず rootfs の中のファイルだけを読むので、単体テストで確かめられる。
5. `## 変更履歴`：利用者から見える変更は、CHANGELOG.md の `## develop` に、`ADD`、`UPDATE`、`CHANGE`、`FIX` のどれかで書くこと。分類の定義は CODEBASE.md の「変更履歴」へリンクする。
6. `## プルリクエスト`：`main` に向けて作ること。1 つのプルリクエストには 1 つの変更だけを入れること。説明には、変更の理由と、`make check` と（必要なら）`make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を書くこと。現時点では CI がないので、検証は手元の結果で判断すること（0001 で CI を加えたら、0001 がこの記述を変える）。マージは squash merge で行うこと。マージ後のコミットメッセージは保守者が付けるので、個々のコミットメッセージの形式は問わないこと。
7. `## issues ディレクトリ`：issues/ は保守者の課題管理であり、1 課題 1 ファイルで、状態をディレクトリ（`issues/`、`closed/`、`pending/`）で表すこと。外部の貢献者がここにファイルを作る必要はないこと。GitHub の issue から保守者が転記し、報告者を `Reporter:` に記録すること。issues-workflow スキルはリポジトリにないので、名前を出さずに要点だけを書く。
8. `## ライセンス`：貢献したものは、Apache License 2.0 の第 5 条により同じライセンスで提供されること。CLA と DCO の署名は求めない。第 5 条で受け入れの条件が定まっており、署名の確認の手間を貢献者に課す理由がないためである。

issue とプルリクエストを書く言語は指定しない。
docs/design.md で決めたのはリポジトリの文書の言語であり、報告者の書く言語を制限する根拠にはならないためである。
テンプレートの見出しと説明は日本語にする。

### SECURITY.md

節の順序と内容は次のとおりにする。

1. `## 安全性を保証しない範囲`：docs/design.md の「権限と安全性」に基づき、次を書く。
   - `run` がテストコマンドの権限を落とす機能は、テストコマンドがサービスに意図せず干渉するのを防ぐ補助機能であり、悪意のあるコードを閉じ込める用途には使えない。
   - 統合イメージのコンテナは `CAP_SYS_ADMIN` を持ち、AppArmor の制限を外して動かす。`docker exec` を使える者は、`run` を通さずに特権のままコマンドを実行できる。
   - イメージ内用バイナリの `exec`（`/.ocicompose/ocicompose exec`）は、root のままケーパビリティを保って動くデバッグ用の機能であり、テストコマンドに使わない。docs/design.md の「イメージ内用バイナリ」の求めに応じて、ここに明記する。
   - 信頼できないイメージや、信頼できないコードを含むテストを、統合イメージで動かさない。
   - `environment` と `env_file` の値は統合イメージに平文で残る。
2. `## 通常の不具合として扱うもの`：権限を落とす処理が仕様どおりに働かない不具合は、脆弱性ではなく通常の不具合として、公開の issue で受け付けること。
3. `## 脆弱性として扱うもの`：「安全性を保証しない範囲」の外で、ocicompose の利用者に想定外の影響を与えるものを対象にする。例として、ホストで動く `build` が、イメージや compose ファイルの内容によって作業ディレクトリの外に書き込む、または compose ファイルが指していないホストのファイルを読み込む、という問題を挙げる。
4. `## 報告の方法`：Q1 の回答に従う。
5. `## 対象の版`：最新のリリースだけを対象にし、古いリリースへの修正の適用はしないこと。リリース前は `main` を対象にすること。リリース用のブランチを持たない（CODEBASE.md の「ブランチと issue」）ためである。

応答や修正の期限は書かない。
保守者が個人であり、守れる期限を約束できないためである。

### `.github/ISSUE_TEMPLATE`

- GitHub の issue forms（YAML）で書く。Markdown のテンプレートと違い、必須の欄を指定でき、compose.yml やログの欄を `render` でコードブロックとして表示できるためである。docs/design.md が求める欄（ホスト OS、Docker のバージョン、起動オプション、compose.yml）を、報告者に確実に書かせる。
- ファイルは次の 3 つにする。
  - `bug_report.yml`：`name: 不具合の報告`、`labels: ["bug"]`。
  - `feature_request.yml`：`name: 機能の要望`、`labels: ["enhancement"]`。
  - `config.yml`：`blank_issues_enabled: true`。テンプレートが 2 つだけで、質問などをテンプレートに当てはめられないためである。`contact_links` は Q1 の回答に従い、非公開の報告先がある場合は、脆弱性の報告先へのリンクを置く。
- ラベルの `bug` と `enhancement` は、GitHub がリポジトリの作成時に用意する既定のラベルである。新しいラベルは作らない。
- 2 つのフォームの冒頭の `markdown` の要素で、脆弱性は SECURITY.md の方法で報告するよう案内する。
- `bug_report.yml` の欄は次のとおりにする（`id` は英小文字の kebab-case）。

| id | 種類 | 見出し | 必須 | 補足 |
|---|---|---|---|---|
| `version` | input | ocicompose のバージョン | する | `ocicompose version` の出力 |
| `host` | input | ホスト OS とアーキテクチャ | する | 例：macOS 15 arm64、Ubuntu 24.04 amd64 |
| `runtime` | dropdown | コンテナランタイム | する | Docker Engine、Docker Desktop、colima、その他 |
| `docker-version` | textarea | `docker version` の出力 | する | `render: text` |
| `build-command` | textarea | 実行した `ocicompose build` のコマンド | する | `render: sh` |
| `run-command` | textarea | 統合イメージの起動のコマンド | しない | `docker run` の起動オプションを含める。`render: sh`。ビルドで起きた不具合では不要なので任意にする |
| `compose` | textarea | compose.yml | する | `render: yaml`。パスワードなどの値を伏せるよう説明に書く |
| `what-happened` | textarea | 起きたこと | する | 終了コードを含める |
| `expected` | textarea | 期待した動作 | する | |
| `logs` | textarea | ログ | しない | `render: text`。build と init の出力 |

- `feature_request.yml` の欄は次のとおりにする。

| id | 種類 | 見出し | 必須 | 補足 |
|---|---|---|---|---|
| `problem` | textarea | 解決したい課題 | する | |
| `proposal` | textarea | 提案 | する | |
| `compose` | textarea | docker compose での書き方と挙動 | しない | compose の項目に関わる要望のとき。docker compose との互換を判断する材料にする |
| `alternatives` | textarea | 検討した代わりの方法 | しない | |

### CHANGELOG.md、CODEBASE.md、docs/design.md

- CHANGELOG.md の `## develop` の `ADD` に 1 項目を加える（文言は完了条件）。ライセンスの付与は利用者に関わる変更であり、最初のリリースの変更点に含めるためである。
- CODEBASE.md の「コードの配置」の表に、`.github/ISSUE_TEMPLATE/` の行（issue forms の不具合報告と機能要望）を加える。表がディレクトリの一覧であるためである。ルートの文書（LICENSE など）は表に加えない。
- docs/design.md は変えない。付帯ファイルを「OSS としての付帯ファイル」の表の内容と一致させて作るためである。README.md のインストールの節に mise の手順がないことは 0023 の完了までの一時的な状態であり、設計は変わらない。

## 変更対象

- `LICENSE`（新規）
- `README.md`（新規）
- `CONTRIBUTING.md`（新規）
- `SECURITY.md`（新規）
- `.github/ISSUE_TEMPLATE/bug_report.yml`、`feature_request.yml`、`config.yml`（新規）
- `CHANGELOG.md`
- `CODEBASE.md`

## スコープ外

- CODE_OF_CONDUCT.md と、プルリクエストのテンプレート。docs/design.md の「OSS としての付帯ファイル」の表にないためである。必要になれば別の issue で起票する。
- Dependabot の設定（`.github/dependabot.yml`）。CI と同じく 0001 で扱う。
- 非公開の脆弱性報告を GitHub の設定で有効にする作業。リポジトリの設定であり、ファイルの変更ではないためである。Q1 で A を選んだ場合は、公開時に要る作業として `## 解決方法` に書き残す。
- docs/background.md、docs/compose.md、docs/runner.md、docs/run.md。0022 で扱う。

## テスト方針

文書の issue なので、Go のテストは加えない。
次の確認を手で行い、結果を `## 解決方法` に書く。

- LICENSE：`sha256sum LICENSE` が「現状」の値と一致する。
- README.md のインストールの手順：書いたとおりのコマンドを、リポジトリを新しく clone したディレクトリで実行し、`bin/ocicompose version` がバージョン文字列を表示することを確かめる。Docker は要らない。
- README.md の「使い方」の 3 つのコマンド：`ocicompose` を PATH に置いた状態で、書いたとおりのコマンドをリポジトリのルートで実行し、`IT OK` が出て `docker run` が終了コード 0 で終わることを確かめる。
  - Docker デーモンが動いている環境が要る。この issue を実装する環境で Docker デーモンが動かない場合は、ユーザーの手元（Docker Desktop か colima）で実行してもらい、その結果を書く。確かめていないまま close しない。
  - 実行した環境として、ホストの OS とアーキテクチャ、コンテナランタイムの種類、`docker version` の Server の版を書く。
- 文書の中の相対リンク：README.md、CONTRIBUTING.md、SECURITY.md の相対リンクの先が、リポジトリの中にあることを確かめる。手段は問わない（例：リンクを grep で抜き出して `test -e` で調べる）。
- `.github/ISSUE_TEMPLATE` の 3 つのファイル：YAML として読めることを確かめる。手段は問わない。マージ後に、GitHub の新しい issue の画面で 2 つのテンプレートが表示され、エラーが出ないことを確かめる。issue forms は既定のブランチに置いたものだけが使われるので、マージ前には確かめられないためである。

## 完了条件

- LICENSE、README.md、CONTRIBUTING.md、SECURITY.md、`.github/ISSUE_TEMPLATE/` の 3 つのファイルが、設計方針のとおりにある。
- LICENSE の SHA-256 が `cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30` である。
- README.md に、設計方針の「README.md」の節に挙げた未実装の機能（`--interpolate`、`--env-file`、`--bake-binds`、`--pull`、`OCICOMPOSE_USER`、runner イメージの検査、`--no-bake-env`）が書かれていない。
- README.md の「使い方」のコマンドが、`examples/mysql-redis/README.md` のコマンドと一字一句同じである。
- README.md に、Docker Desktop の `default-stop-timeout` が 3 秒の場合の `docker stop` の挙動と、`docker stop -t 10` で猶予を明示する方法を書いている。
- SECURITY.md の報告の方法と `config.yml` の `contact_links` が、Q1 の回答に従っている。
- テスト方針の確認の結果（README.md のコマンドを実行した環境を含む）を `## 解決方法` に書いている。issue forms の表示の確認は、マージ後に追記する。
- CODEBASE.md の「コードの配置」に `.github/ISSUE_TEMPLATE/` の行がある。
- CHANGELOG.md の `## develop` に、`ADD` として「Apache License 2.0 の LICENSE と、README.md、CONTRIBUTING.md、SECURITY.md、issue のテンプレート（不具合の報告と機能の要望）を追加した」を記載している。

## 判断待ち

- Q1: SECURITY.md に書く脆弱性の報告先をどれにするか。
  - A: GitHub の非公開の脆弱性報告（Private vulnerability reporting）。SECURITY.md には `https://github.com/Yasushi/ocicompose/security/advisories/new` を書き、`config.yml` の `contact_links` にも同じリンクを置く。メールアドレスを公開せずに済み、報告から修正の公開（GitHub Security Advisory）までを GitHub の中で扱える。リポジトリの Settings で有効にする作業が要る。公開リポジトリで有効にできる機能と理解しているが、この環境から GitHub の文書を開けず確かめていない。private の間に有効にできない場合は、公開と同時に有効にする。
  - B: メール。SECURITY.md に報告用のアドレスを書く。GitHub のアカウントがない報告者も使えるが、アドレスを公開することになる。
  - C: 非公開の窓口を設けず、公開の issue で受け付ける。権限を落とす機能の安全性を保証しない方針とは整合するが、「脆弱性として扱うもの」に挙げた `build` の問題も、修正の前に公開されることになる。
  - 推奨は A である。アドレスを公開せず、報告者と保守者の両方が GitHub の中で完結できるためである。
  - 影響: 設計方針（SECURITY.md の「報告の方法」、`config.yml` の `contact_links`）、スコープ外（有効にする作業の書き残し）、完了条件。
  - 回答:

## 解決方法
