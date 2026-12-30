# OSS として公開するための付帯ファイルを用意する

- Priority: Medium
- Created: 2026-11-16
- Completed: {YYYY-MM-DD}
- Model: Opus 5.5
- Branch: feature/doc-oss-files
- Polished: 2026-12-30
- Refreshed: 2026-12-30

## 関連 issue

- `0010`（完了 2026-11-22）: 停止の処理と `OCICOMPOSE_STOP_TIMEOUT`。README.md の `docker stop` の猶予の注意は、0010 の動作を前提にする。
- `0011`（完了 2026-11-22）: 未対応の項目の警告と `--strict`。README.md の「制約と注意」は、この動作を前提にする。
- `0015`（完了 2026-12-04）: 値なしの変数を起動時の環境変数から渡す。README.md の「制約と注意」で、値を焼き込まない書き方として案内する。
- `0016`（完了 2026-12-28）: `--interpolate` と `--env-file`。この issue より先に完了したので、README.md は最初から 0016 の動作を前提に書く（「README.md」の節の 7）。0016 は、この issue が先に完了した場合に README.md の変数展開の項目を書き換えるとしていたが、その手順は要らなくなった。
- `0017`（完了 2026-12-29）: `--bake-binds`。README.md の「制約と注意」と SECURITY.md で、焼き込んだファイルが統合イメージに残ることを書く。
- `0018`（完了 2026-12-29）、`0019`（完了 2026-12-29）、`0020`（完了 2026-12-30）、`0027`（完了 2026-12-30）: `--pull`、`OCICOMPOSE_USER`、runner イメージの検査、`--no-bake-env`。この issue より先に完了したので、README.md はこれらの動作を前提に書く。
- `0029`（完了 2026-12-29）: `/oc` のシンボリックリンク。SECURITY.md の `exec` は `/oc exec` で書く。
- `0032`（完了 2026-12-30）: mount を拒否されたときの SELinux 向けの案内。README.md の「必要な起動オプション」に `--security-opt label=disable` を加える。
- `0028`（完了 2026-12-30）: `ocicompose info`。不具合の報告に要る情報を集めて表示する。この issue より先に完了したので、`bug_report.yml` は、出力を貼る 1 つの欄（`environment`）で作る（2026-12-28 のユーザーの判断）。
- `0022`（open）: 利用者向けの文書（docs/background.md、docs/compose.md、docs/runner.md、docs/run.md）。README.md の「文書」の節にそれらへの案内を加えるのは 0022 である。
- `0023`（pending）: GitHub Releases での配布。README.md の mise でのインストールの手順と、正式対応する Docker の版の記載は 0023 で加える。
- `0024`（pending）: packslip。README.md のインストールの節に packslip の方法を加えるのは 0024 である（0024 の完了条件）。

## 目的

docs/design.md の「OSS としての付帯ファイル」の表にあるファイルのうち、まだないものを用意する。
対象は LICENSE、README.md、CONTRIBUTING.md、SECURITY.md、`.github/ISSUE_TEMPLATE` である。
リポジトリを公開したときに、利用者がライセンス、使い方、不具合と脆弱性の報告方法を、リポジトリの中の文書だけで知れるようにする。あわせて、コードの提供（外部からのプルリクエスト）を受け付けないことを CONTRIBUTING.md に明記する（2026-12-27 のユーザーの判断）。

## 優先度根拠

公開の前提だが、実装の進行を妨げない。
README.md に書く機能は main で動くものに限るので、機能が増えるたびに書き足せばよく、ほかの機能の完了を待つ必要はない。

## 現状

リポジトリのルート：

- LICENSE、README.md、CONTRIBUTING.md、SECURITY.md、`.github/` はない。
- CHANGELOG.md はある。`## develop` の下に、`ADD` と `FIX` のエントリがある。
- CODEBASE.md は、開発ツールの導入（`mise trust`、`mise install`）、`make` のターゲット、`make e2e` の前提、コードの配置、変更履歴の分類、ブランチの運用を書いている。
- AGENTS.md（CLAUDE.md はそのシンボリックリンク）は、コメントを日本語、ログメッセージを英語、テストのログメッセージを日本語にすること、モックとスタブを使わないことなどの規約を、エージェント向けに書いている。issues/ の運用は issues-workflow-pr スキルに従うとしているが、スキルの本文はリポジトリにない。
- `git remote` の origin は `https://github.com/Yasushi/ocicompose` である。

docs/design.md：

- 「決定事項」の表で、ライセンスを Apache-2.0、文書の言語を日本語、配布を GitHub Releases のみ（mise でのインストールを想定）と決めている。いずれも由来は「相談」である。
- 「OSS としての付帯ファイル」の表は、README.md の内容を「概要、インストール、最初の例、必要な起動オプション、制約、文書への案内」、SECURITY.md の内容を「安全性を保証しない範囲（「権限と安全性」の節の内容）と、不具合の報告先」としている。
- 「権限と安全性」は、`run` が権限を落とす機能の安全性を保証しないこと、`docker exec` を使える者は特権のままコマンドを実行できること、権限を落とす処理の不具合は脆弱性ではなく通常の不具合として受け付けることを定める。
- 「イメージ内用バイナリ」は、`exec` がデバッグ用の機能であり、テストコマンドに使わせないことを文書に明記するとしている。
- 「停止」は、Docker Desktop の `default-stop-timeout` が 3 秒の場合に `docker stop -t 10` で猶予を明示する方法を書いている。
- 「動作環境」は、正式対応する Docker の版を、リリースごとに README と CHANGELOG に記載するとしている。
- 設計書であり、GitHub Releases での配布や CI など、未実装のものも書いている。`build` のオプションと `info` は、すべて実装済みである。

ホスト用 CLI（`cmd/ocicompose/`）：

- 使い方（`main.go` の `usage`）は、`build` の書式（`build.go` の `buildSynopsis`）、`ocicompose info`、`ocicompose version` である。`build` のオプションは `-f`、`-t`、`--load`、`-o`、`--platform`、`--pull`、`--interpolate`、`--env-file`、`--bake-binds`、`--no-bake-env`、`--strict` である。
- `build -h` は `buildUsage` を標準出力に書いて終了コード 0 で終わる。
- 接頭辞なしの参照は、既定（`--pull missing`）ではローカルの Docker から先に探し、なければレジストリから取得する。docker CLI がなければレジストリから取得する（0018）。
- `--load` は `docker load` を、ローカルの Docker の参照は `docker image inspect` と `docker save` を呼ぶ。レジストリからの取得は docker CLI を使わない。
- compose の値は、`--interpolate` を付けなければ変数展開せず、書いたとおりに `services.json` の `Env` に入れ、変数の記法を警告する。`--interpolate` を付ければ展開した値を入れる（0016）。`environment` と `env_file` の値は、統合イメージの `/.ocicompose/services.json` に平文で残る。値なしで書いた変数は、起動時のコンテナの環境変数から取る（0015）。`--no-bake-env` を付ければ、すべての変数をこの扱いにする（0027）。

イメージ内用バイナリ：

- init は、mount に失敗すると代替モードで続け、errno が EPERM なら `add --cap-add SYS_ADMIN to docker run`、EACCES なら `add --security-opt apparmor=unconfined (AppArmor) or --security-opt label=disable (SELinux) to docker run` をログで案内する（`internal/supervisor` の `mountHint`）。
- init は、コンテナの `/etc/hosts` に全サービス名を `127.0.0.1` として書く。全サービスはコンテナのネットワーク名前空間を共有する。
- `exec` は、サービスの rootfs の中で root のままケーパビリティを保ってコマンドを実行する。

例：

- `examples/mysql-redis/` に、公式の `mysql:8.4` と `redis:7` を使う `compose.yml`、テストコマンドの `it.sh`（成功すると `IT OK` を出す。ファイルモードは 100755）、ビルドと実行の 3 つのコマンドを書いた README.md がある。
- `compose.yml` の `x-ocicompose.base` は `docker-daemon:ocicompose-e2e/runner-debian:latest` である。このタグは E2E テスト（`e2e/e2e_test.go` の `runnerImage`）と共有している。
- `examples/runner-debian/` に、runner イメージの Dockerfile と、Java と Node.js に使う場合の拡張方法を書いた README.md がある。
- E2E テストの `TestMySQLRedis` は、`examples/mysql-redis` を `--cap-add SYS_ADMIN --security-opt apparmor=unconfined` で起動して `it.sh` を実行する。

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
未実装のもの（GitHub Releases での配布など）は、予定としても書かない。
実装済みの機能も、利用者が最初に知る必要があるものに絞る。
`--bake-binds`、`--no-bake-env`、`OCICOMPOSE_USER` は「制約と注意」で、イメージの取得元は「動作環境」で要点だけを書く。
runner イメージの検査は、違反があればビルドがエラーで知らせるので書かない。
詳細は 0022 の文書で説明する。

README.md は利用者がまず読む文書であり、動かないオプションを書くと、利用者がそのオプションを試して失敗するためである。
予定を知りたい読者には、docs/design.md を案内する。

節の順序と内容は次のとおりにする。

1. `# ocicompose` と概要：compose.yml に書いた複数の OCI イメージを 1 つのイメージにまとめ、`docker run` 1 回でミドルウェア群とテストコマンドを起動するツールであること。用途はローカル環境と CI での結合テストに限り、本番環境でサービスを動かす用途は想定しないこと。起動できるコンテナが 1 つだけの環境（IntelliJ の Docker Run Target、GitHub Actions のジョブコンテナなど）で結合テストを完結させるという、この方式を選んだ理由も書く。docs/design.md の「目的と位置づけ」の要約にとどめる。
2. `## 現状`：最初のリリース前であり、配布物はまだないこと。CLI のオプションと統合イメージの構造は、リリースまでに変わりうること。実装済みの変更は CHANGELOG.md の `## develop` にあること。
3. `## 動作環境`：docs/design.md の「動作環境」の表（ホスト OS、コンテナランタイム、セキュリティモジュール）を写す。`build` がローカルの Docker のイメージを先に探すこと、docker CLI を使う場面、docker CLI がない環境でもレジストリからの取得と `-o` でビルドできること。macOS では Linux コンテナを動かす環境（Docker Desktop か colima）が別に要ること。正式対応する Docker の版はリリースのときに記載すること。具体的な版は書かない（0023 で加える）。
4. `## インストール`：ソースからビルドする手順だけを書く。`git clone`、`mise trust`、`mise install`、`mise exec -- make build` で `bin/ocicompose` ができること。`bin/ocicompose` を PATH の通ったディレクトリに置くこと。`go install` ではビルドできないこと（イメージ内用バイナリを先にビルドして埋め込むため）。開発ツールの版と `make` のターゲットの説明は CODEBASE.md にリンクし、写さない。
   - mise の github バックエンドでのインストール（`mise use github:Yasushi/ocicompose`）は書かない。0023 が pending で、GitHub Releases の成果物がまだなく、書いても動かないためである。0023 の完了時に、この節へ mise の手順を加える。
5. `## 使い方`：`examples/mysql-redis` を最初の例にし、`examples/mysql-redis/README.md` の 3 つのコマンド（runner イメージのビルド、`ocicompose build ... --load`、`docker run ...`）を載せる。`it.sh` が `IT OK` を出して終了コード 0 で終わることと、`docker run` の終了コードがテストコマンドの終了コードになることを書く。詳しい説明と自分の runner イメージへの差し替えは `examples/mysql-redis/README.md` と `examples/runner-debian/README.md` にあることも書く。`build` のオプションは列挙せず、`ocicompose build -h` を案内する。
   - 最初の例を `examples/mysql-redis` にする理由は、公式イメージを使う例がこれだけであり、E2E テストの `TestMySQLRedis` が同じファイルで動作を確かめているためである。
   - コマンドだけは README.md にも写す。README.md を開いた利用者が、リンクをたどらずに何をするツールかを把握できるようにするためである。写したコマンドは `examples/mysql-redis/README.md` と一字一句同じにし、片方を変えるときは両方を変える。
   - runner イメージのタグ `ocicompose-e2e/runner-debian:latest` は、README.md のために変えない。E2E テストと `compose.yml` が共有しているためである。
6. `## 必要な起動オプション`：公式イメージを動かすには `--cap-add SYS_ADMIN` が要ること（各サービスの rootfs に `/proc` を mount するため）。AppArmor が有効なホストでは `--security-opt apparmor=unconfined` も要ること。SELinux が有効なホストでは `--security-opt label=disable` が要ること。付け忘れると、init がログで付けるべきオプションを案内すること。`/proc` を使わないイメージだけなら、付けなくても代替モードで動くこと。docs/design.md の「コンテナに必要な権限」に基づく。
7. `## 制約と注意`：次の箇条書き。
   - 全サービスがコンテナのネットワーク名前空間を共有するので、同じポートで待ち受けるサービスを 2 つ置けない。サービス名は `127.0.0.1` に解決される。
   - compose の項目のうち対応するのは一部である。対応しない項目は警告して無視し、`--strict` を付けるとエラーにする。`volumes` は、`--bake-binds` を付けたときに bind だけを焼き込む。対応範囲は docs/design.md の「compose の対応範囲」を案内する（0022 で docs/compose.md ができたら、0022 が案内先を変える）。
   - compose の変数展開（`${VAR}` など）は、`build` に `--interpolate` を付けたときだけ行う。付けなければ、書いたとおりの文字列を焼き込み、変数の記法を書いた箇所を警告する。既定で展開しないのは、ビルドしたシェルの環境変数が意図せず統合イメージに残るのを防ぐためであり、この理由も一文で書く。書き方と変数を探す順序は列挙せず、docs/design.md の「変数展開」を案内する（0022 で docs/compose.md ができたら、0022 が案内先を変える）。
   - `environment` と `env_file` の値は、`--interpolate` で展開した値を含めて、統合イメージの中に平文で残る。パスワードなどを焼き込みたくない場合は、`environment` に値なしで書き（例：`- MYSQL_ROOT_PASSWORD`）、`docker run -e` で渡す。`--no-bake-env` を付ければ、すべての変数をこの扱いにできる。統合イメージをレジストリに push する場合は、値が平文で残ることに注意する。
   - `--bake-binds` で焼き込んだファイルも統合イメージに残る。認証情報を bind している compose.yml には付けない。
   - Linux のホストで bind mount した作業ディレクトリの所有者は、`OCICOMPOSE_USER` で揃えられる。詳細は `examples/runner-debian/README.md` を案内する。
   - 権限を落とす機能は安全性を保証しない。詳細は SECURITY.md を案内する。
8. `## コンテナの停止`：Docker Desktop はデーモンの `default-stop-timeout` を 3 秒に設定することがあること。この場合、`-t` を付けない `docker stop` は、init の待ち時間（既定 8 秒、`OCICOMPOSE_STOP_TIMEOUT` で変えられる）に届く前にコンテナを強制終了すること。このとき、テストコマンドとサービスが SIGTERM で終わらないことがあり、終了コードは 137 になること。init の停止の処理を最後まで動かすには、`docker stop -t 10` のように猶予を明示すること。`-t` で猶予を延ばすときは、`OCICOMPOSE_STOP_TIMEOUT` を `-t` の値より短い範囲で延ばすこと。docs/design.md の「停止」と同じ内容である。
9. `## 文書`：docs/design.md（設計書。未実装のものを含むので、実装済みかは CHANGELOG.md で確かめるよう添える）、examples の 2 つの README.md、CONTRIBUTING.md、SECURITY.md、CHANGELOG.md へのリンク。docs/background.md、docs/compose.md、docs/runner.md、docs/run.md へのリンクは 0022 で加える。
10. `## ライセンス`：Apache License 2.0 であることと LICENSE へのリンク。

### CONTRIBUTING.md

外部からのコードの提供は受け付けない。外部からのプルリクエストは禁止であり、作られた場合はマージせずに閉じる（2026-12-27 のユーザーの判断）。
CONTRIBUTING.md は、このことと、受け付けるもの（issue）の出し方を書く文書にする。

CODEBASE.md、AGENTS.md、issues/ との役割分担は次のとおりにする。

| 文書 | 読み手 | 内容 |
|---|---|---|
| CONTRIBUTING.md | 外部の利用者 | 受け付けるもの（GitHub の issue による不具合の報告と機能の要望）と受け付けないもの（コードの提供、外部からのプルリクエスト）、脆弱性の報告先、ライセンス |
| CODEBASE.md | 保守者とコーディングエージェント | 開発ツールの導入、`make` のターゲット、E2E テストの前提、コードの配置、変更履歴の書式、ブランチ |
| AGENTS.md | コーディングエージェント | エージェント向けの規約。CONTRIBUTING.md からは参照しない |
| issues/ | 保守者 | 課題の管理。外部の利用者はファイルを作らない |

節の順序と内容は次のとおりにする。

1. `## 受け付けるもの`：不具合の報告と機能の要望を、GitHub の issue（テンプレートを使う）で受け付けること。脆弱性は SECURITY.md の方法で報告し、公開の issue に書かないこと。
2. `## 受け付けないもの`：コードの提供は受け付けないこと。外部からのプルリクエストは受け付けず、作られた場合はマージせずに閉じること。issue にも修正のコードや差分を貼らず、再現の手順と、期待する動作と実際の動作を書くこと。issue で報告された不具合と要望は、保守者が実装する。
3. `## issue の書き方`：テンプレートの欄を埋めること（`ocicompose info` の出力、`ocicompose build` のコマンド、`docker run` の起動オプション、compose.yml）。compose.yml とログに含まれるパスワードなどの値は伏せること。
4. `## ライセンス`：ocicompose は Apache License 2.0 で提供されること。LICENSE へのリンクを置く。

issue を書く言語は指定しない。
docs/design.md で決めたのはリポジトリの文書の言語であり、報告者の書く言語を制限する根拠にはならないためである。
テンプレートの見出しと説明は日本語にする。

### SECURITY.md

節の順序と内容は次のとおりにする。

1. `## 安全性を保証しない範囲`：docs/design.md の「権限と安全性」に基づき、次を書く。
   - `run` がテストコマンドの権限を落とす機能は、テストコマンドがサービスに意図せず干渉するのを防ぐ補助機能であり、悪意のあるコードを閉じ込める用途には使えない。
   - 統合イメージのコンテナは `CAP_SYS_ADMIN` を持ち、AppArmor か SELinux が有効なホストではその制限も外して動かす。`docker exec` を使える者は、`run` を通さずに特権のままコマンドを実行できる。
   - イメージ内用バイナリの `exec`（`/oc exec`）は、root のままケーパビリティを保って動くデバッグ用の機能であり、テストコマンドに使わない。docs/design.md の「イメージ内用バイナリ」の求めに応じて、ここに明記する。
   - 信頼できないイメージや、信頼できないコードを含むテストを、統合イメージで動かさない。
   - `environment` と `env_file` の値は、`--no-bake-env` を付けなければ統合イメージに平文で残る。`--bake-binds` で焼き込んだファイルも残る。
2. `## 通常の不具合として扱うもの`：権限を落とす処理が仕様どおりに働かない不具合は、脆弱性ではなく通常の不具合として、公開の issue で受け付けること。
3. `## 脆弱性として扱うもの`：「安全性を保証しない範囲」の外で、ocicompose の利用者に想定外の影響を与えるものを対象にする。例として、ホストで動く `build` が、イメージや compose ファイルの内容によって作業ディレクトリの外に書き込む、または compose ファイルが指していないホストのファイルを読み込む、という問題を挙げる。
4. `## 報告の方法`：GitHub の非公開の脆弱性報告（Private vulnerability reporting）で受け付けること。報告の入口として `https://github.com/Yasushi/ocicompose/security/advisories/new` を書く。公開の issue に書かないこと。メールの報告先は設けない（2026-12-27 のユーザーの判断。メールアドレスを公開せず、報告から修正の公開までを GitHub の中で扱えるためである）。
5. `## 対象の版`：最新のリリースだけを対象にし、古いリリースへの修正の適用はしないこと。リリース前は `main` を対象にすること。リリース用のブランチを持たない（CODEBASE.md の「ブランチと issue」）ためである。

応答や修正の期限は書かない。
保守者が個人であり、守れる期限を約束できないためである。

### `.github/ISSUE_TEMPLATE`

- GitHub の issue forms（YAML）で書く。Markdown のテンプレートと違い、必須の欄を指定でき、compose.yml やログの欄を `render` でコードブロックとして表示できるためである。docs/design.md が求める欄（ホスト OS、Docker のバージョン、起動オプション、compose.yml）を、報告者に確実に書かせる。
- ファイルは次の 3 つにする。
  - `bug_report.yml`：`name: 不具合の報告`、`labels: ["bug"]`。
  - `feature_request.yml`：`name: 機能の要望`、`labels: ["enhancement"]`。
  - `config.yml`：`blank_issues_enabled: true`。テンプレートが 2 つだけで、質問などをテンプレートに当てはめられないためである。`contact_links` に、脆弱性の報告先として `https://github.com/Yasushi/ocicompose/security/advisories/new` へのリンクを置く。
- ラベルの `bug` と `enhancement` は、GitHub がリポジトリの作成時に用意する既定のラベルである。新しいラベルは作らない。
- 2 つのフォームの冒頭の `markdown` の要素で、脆弱性は SECURITY.md の方法で報告するよう案内する。
- `bug_report.yml` の欄は次のとおりにする（`id` は英小文字の kebab-case）。

| id | 種類 | 見出し | 必須 | 補足 |
|---|---|---|---|---|
| `environment` | textarea | 環境 | する | `ocicompose info` の出力。Markdown なので `render` は付けない。実行できない場合に書く項目も説明に書く |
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
- docs/design.md の「OSS としての付帯ファイル」の表の CONTRIBUTING.md の行（開発環境の用意、ビルド、テストの実行方法、コミットとプルリクエストの方針）を、「受け付けるもの（issue）と受け付けないもの（コードの提供、外部からのプルリクエスト）、issue の書き方」に改める。外部からのコードの提供を受け付けないと決めたためである。ほかの行は変えず、付帯ファイルを表の内容と一致させて作る。README.md のインストールの節に mise の手順がないことは 0023 の完了までの一時的な状態であり、設計は変わらない。

## 変更対象

- `LICENSE`（新規）
- `README.md`（新規）
- `CONTRIBUTING.md`（新規）
- `SECURITY.md`（新規）
- `.github/ISSUE_TEMPLATE/bug_report.yml`、`feature_request.yml`、`config.yml`（新規）
- `CHANGELOG.md`
- `CODEBASE.md`
- `docs/design.md`（「OSS としての付帯ファイル」の表の CONTRIBUTING.md の行）

## スコープ外

- CODE_OF_CONDUCT.md と、プルリクエストのテンプレート。docs/design.md の「OSS としての付帯ファイル」の表にないためである。外部からのプルリクエストを受け付けないので、プルリクエストのテンプレートは作らない。
- 外部からのプルリクエストを GitHub の設定で制限する作業。リポジトリの設定であり、ファイルの変更ではないためである。GitHub で制限できるかは確かめていない。
- Dependabot の設定（`.github/dependabot.yml`）。CI と同じく 0001 で扱う。
- 非公開の脆弱性報告を GitHub の設定で有効にする作業。リポジトリの設定であり、ファイルの変更ではないためである。公開時に要る作業として `## 解決方法` に書き残す。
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
- README.md に、未実装の機能（mise の github バックエンドでのインストールなど）が書かれていない。
- README.md の「必要な起動オプション」に、SELinux が有効なホスト向けの `--security-opt label=disable` がある。
- `bug_report.yml` に、`ocicompose info` の出力を貼る `environment` の欄がある。
- README.md の「制約と注意」が、変数展開を `--interpolate` を付けたときだけ行うことと、展開した値も統合イメージに平文で残ることを書いている。
- README.md の「使い方」のコマンドが、`examples/mysql-redis/README.md` のコマンドと一字一句同じである。
- README.md に、Docker Desktop の `default-stop-timeout` が 3 秒の場合の `docker stop` の挙動と、`docker stop -t 10` で猶予を明示する方法を書いている。
- SECURITY.md の報告の方法と `config.yml` の `contact_links` が、GitHub の非公開の脆弱性報告を案内している。
- CONTRIBUTING.md に、コードの提供を受け付けないことと、外部からのプルリクエストを受け付けずマージせずに閉じることが書かれている。
- テスト方針の確認の結果（README.md のコマンドを実行した環境を含む）を `## 解決方法` に書いている。issue forms の表示の確認は、マージ後に追記する。
- CODEBASE.md の「コードの配置」に `.github/ISSUE_TEMPLATE/` の行がある。
- CHANGELOG.md の `## develop` に、`ADD` として「Apache License 2.0 の LICENSE と、README.md、CONTRIBUTING.md、SECURITY.md、issue のテンプレート（不具合の報告と機能の要望）を追加した」を記載している。

## 解決方法

設計方針のとおりに、`LICENSE`、`README.md`、`CONTRIBUTING.md`、`SECURITY.md`、`.github/ISSUE_TEMPLATE/` の 3 つのファイルを加え、`CHANGELOG.md`、`CODEBASE.md`、`docs/design.md` を変えた。
0028 は未完了なので、`bug_report.yml` は `version`、`host`、`runtime`、`docker-version` の 4 つの欄で作った。

### 設計方針で決めていなかった細部

- 2 つのフォームの冒頭の SECURITY.md へのリンクは、GitHub の URL（`main` のファイル）で書いた。フォームは issue の作成画面に表示され、リポジトリの中の相対パスを起点にできないためである。
- `bug_report.yml` の `what-happened` の説明で、終了コードに加えて再現の手順も求めた。CONTRIBUTING.md が再現の手順を書くよう求めているためである。

### 検証

確かめた項目と結果は次のとおりである。

- LICENSE：SHA-256 が `cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30` と一致した。
- 相対リンク：README.md、CONTRIBUTING.md、SECURITY.md のリンク先がすべてリポジトリの中にある。
- issue のテンプレート：3 つのファイルを YAML として読めた。`bug` と `enhancement` のラベルはリポジトリにある。
- README.md の「使い方」の 3 つのコマンドは、`examples/mysql-redis/README.md` のコマンドと一致した。未実装の機能の記述はない。
- インストールの手順：新しく clone したディレクトリで `make build` が成功し、`bin/ocicompose version` がコミットの短縮ハッシュを表示した。Go は環境に導入済みの go1.27.5 を使った。
- 「使い方」の手順 2 と 3：書いたとおりのコマンドで `IT OK` が出て、`docker run` は終了コード 0 で終わった。runner イメージには、手順 1 のものではなく、公式の `mariadb:11.8` に `redis:7` の `redis-cli` を加えた代替のイメージを使った。
- `--cap-add SYS_ADMIN` を付けずに起動すると、init が `add --cap-add SYS_ADMIN to docker run` を案内した。

実行した環境は次のとおりである。

- ホスト：Linux 6.18（クラウドの VM）、amd64。AppArmor は無効である。
- コンテナランタイム：Docker Engine。`docker version` の Server の版は 29.10.2 である。

次の 2 つは、実行した環境のネットワーク制限で確かめられなかった。
手元の環境で確かめるまで、この issue を close しない。

- `mise install` と `mise exec -- make build`。`dl.google.com` と `mise-versions.jdx.dev` に接続できず、ツールを取得できなかった。
- 「使い方」の手順 1（`examples/runner-debian` の `docker build`）と、そのイメージを使った手順 2 と 3。`deb.debian.org` に接続できず、パッケージを取得できなかった。

### マージ後と公開時の作業

- マージ後に、GitHub の新しい issue の画面で 2 つのテンプレートが表示され、エラーが出ないことを確かめる。
- 公開時に、GitHub の設定で非公開の脆弱性報告（Private vulnerability reporting）を有効にする。有効にするまで、SECURITY.md と `config.yml` の報告先は使えない。
