# 変更履歴

- UPDATE
  - 後方互換がある変更
- ADD
  - 後方互換がある追加
- CHANGE
  - 後方互換のない変更
- FIX
  - バグ修正

## develop

- UPDATE
  - サービスの `volumes` の警告を、名前付きボリュームなどの bind 以外のもの、`--bake-binds` なしの bind、焼き込みで無視する `:ro` と `read_only` に分けた。これまでは `volumes` を 1 つの未対応のキーとして警告していた
  - mount を拒否されたとき（EACCES）の init の案内に、SELinux が有効なホスト向けの `--security-opt label=disable` を加えた。これまでは AppArmor 向けの `--security-opt apparmor=unconfined` だけを案内していた
- ADD
  - 統合イメージの起動設定 `/.ocicompose/services.json` の型と読み書きを `internal/spec` に定義した
  - compose ファイルの解析を `internal/compose` に実装した。試作で対応していた項目（`image`、`entrypoint`、`command`、`environment`、`user`、`working_dir`、`depends_on`、`healthcheck`、`x-ocicompose`）を読み、誤りを位置つきのエラーとして返す
  - イメージの取得と平坦化を `internal/image` に実装した。`docker-daemon:`、`docker-archive:`、接頭辞なしの参照からイメージを取得し、`os` と `architecture` が対象のプラットフォームと一致しなければエラーにする。サービスのイメージは、whiteout を適用して `svc/<サービス名>/` の下に移した 1 枚のレイヤーに平坦化する。平坦化したレイヤーでは、ハードリンクをリンク先より後ろに置く
  - ホスト用 CLI に `build` サブコマンドを実装した。compose ファイルのイメージを取得して平坦化し、runner イメージ、サービスのレイヤー、イメージ内用バイナリと `services.json` を収めた制御用のレイヤーを重ねた統合イメージを組み立てて、`-o` で tar に書き出すか `--load` で Docker に読み込む。対応するオプションは `-f`、`-t`、`--load`、`-o`、`--platform` である。サービスのヘルスチェックは、`interval`、`timeout`、`start_period` を項目ごとにイメージの `HEALTHCHECK` から引き継ぎ、`CMD-SHELL` の形のコマンドをイメージの `SHELL`（なければ `/bin/sh -c`）で実行する。作業ディレクトリは、失敗とシグナルによる中断を含めてビルドの終了時に消す
  - chroot 先の rootfs での PATH とユーザーの解決を `internal/rootfs` に実装した。シンボリックリンクは rootfs の `/` を起点に解決するので、解決したパスが rootfs の外を指すことはない。ユーザーの指定は `user` と `user:group` の形を受け付け、rootfs の `/etc/passwd` と `/etc/group` で uid、gid、補助グループ、ホームディレクトリを決める。`/etc/passwd` にない数値の uid では、Docker と同じく gid を 0 にする
  - イメージ内用バイナリに `run`、`wait`、`exec` サブコマンドを実装した。`run` は、ケーパビリティを落とし、`no_new_privs` を立て、`x-ocicompose.user` のユーザーに切り替えて、runner の rootfs でコマンドを実行する。`x-ocicompose.privileged` が true なら、ケーパビリティを落とさない。`wait` は準備完了まで待ち、待つ時間（`--timeout`、既定 3 分）を超えたら終了コード 1 で終わる。`exec` は、サービスの rootfs の中で root のままコマンドを実行する。デバッグ用であり、テストコマンドには使わない。`run` と `exec` は、コマンドが見つからなければ終了コード 127 で、そのほかの理由でコマンドを実行できなければ終了コード 126 で終わる
  - イメージ内用バイナリに `init` サブコマンドを実装した。統合イメージの PID 1 として、各サービスの rootfs に `/etc/hosts`、`/etc/resolv.conf`、`/proc`、`/dev`、`/sys` を用意し、`depends_on` の条件が満たされたサービスから順に chroot して起動する。`mount` できなければ、`/dev` の基本的なデバイスを作る代替モードで続け、mount の失敗の errno に応じて、付けるべき `docker run` のオプションをログで案内する。全サービスがヘルスチェックに成功したら `/run/ocicompose/ready` を作り、テストコマンドを `run --no-wait` 経由で実行して、その終了コードで終わる。準備完了を待つ時間は `OCICOMPOSE_READY_TIMEOUT`（既定 180 秒）で変えられる。テストコマンドを指定して SIGTERM か SIGINT で停止したときは 128 + シグナル番号で、指定せずに停止したときは 0 で終わる
  - runner イメージのサンプル `examples/runner-debian` と、公式の mysql と redis を使う結合テストの例 `examples/mysql-redis` を追加した
  - 手元の Docker で統合イメージを起動して、結合テスト、テストコマンドの終了コード、権限を落とした結果（uid、CapEff、CapBnd、NoNewPrivs、mount、ほかのサービスのファイルへの書き込み、ほかのサービスへのシグナル）、代替モードを確かめる E2E テストを `e2e/` に追加した。`make e2e` で実行する
  - init の停止の処理を変えた。テストコマンドが動いていれば先に SIGTERM を送って終わるのを待ち、サービスは `depends_on` で依存する側から順に SIGTERM を送って止める。SIGKILL に切り替えるまでの待ち時間を、手順全体で既定 8 秒にした
  - SIGKILL に切り替えるまでの待ち時間を、環境変数 `OCICOMPOSE_STOP_TIMEOUT`（`time.ParseDuration` の書式、既定 `8s`）で変えられるようにした。値の誤りは終了コード 2 で終わる
  - `build` が、compose ファイルのうち ocicompose が無視する箇所を警告するようにした。対象は、未対応のキー（トップレベル、サービス、`healthcheck`、`depends_on` の各依存）、`x-ocicompose` の中の未知のキー、`depends_on` の `condition: service_completed_successfully`、依存先がない `required: false` の依存である。`x-ocicompose` 以外の `x-` で始まるキーは警告しない。`ports`、`networks`、`build`、トップレベルの `version` の警告には、ocicompose での代わりの方法か、削除してよいことを添える
  - `build` に `--strict` を加えた。compose ファイルに警告があれば、すべての警告を表示し、イメージを取得する前に終了コード 2 で終わる
  - サービスの `env_file` に対応した。文字列、文字列のリスト、`path`、`required`、`format` を持つマップのリストを受け付ける。`format` を省略したファイルは compose-spec の「Env_file format」の書式で、`format: raw` のファイルは `docker run --env-file` と同じ書式で読む。相対パスは compose ファイルのあるディレクトリを起点に解決する。`services.json` の環境変数の優先順位は、低い順に、イメージの `ENV`、`env_file`（同じ名前ならあとに読んだもの）、`environment` である。`environment` に値なしで書いた変数は、`env_file` の値を焼き込まない。`env_file` の値はまだ変数展開しない
  - `healthcheck.retries` に対応した。ヘルスチェックが `retries` 回続けて失敗したサービスを unhealthy とし、init は準備完了を待たずに終了コード 1 で終わる。`start_period` の間に起動したヘルスチェックの失敗は数えない。`retries` を省略した場合と 0 の場合は、イメージの `HEALTHCHECK` の `Retries` を引き継ぐ。どちらにもない場合は、Docker の既定値（3）と異なり、回数の上限を設けない。`services.json` のヘルスチェックに `retries` を加えた
  - `environment` に値なしで書いた変数（リスト形式の `=` を含まない要素とマップ形式の null の要素）と、`env_file` の `=` を含まない行を、統合イメージを起動したときのコンテナの環境変数から値を取る変数として扱うようにした。init は、起動時に定義されている変数をサービスとヘルスチェックの環境変数に加え、定義されていない変数はイメージの `ENV` の値を残す。`exec` も同じ値を使えるように、init はサービスごとの環境変数を `/run/ocicompose/env/<サービス名>.json`（root 所有、0600）に書く。変数の名前は、`services.json` の `runtimeEnv`、ビルドのログ、統合イメージのラベル `io.ocicompose.runtime-env.<サービス名>` に記録する
  - `build` に `--interpolate` と `--env-file` を加えた。`--interpolate` を付けると、compose ファイルの値と `env_file` の値（引用符なしと二重引用符）の変数を、compose の仕様の書き方（`$VAR`、`${VAR}`、`:-`、`-`、`:?`、`?`、`:+`、`+`、`$$`）で展開する。展開には compose-go v2.17.0（docker compose v5.8.1 と同じ版）の `template` パッケージを使う。変数の値は、シェルの環境変数、次に `--env-file` で指定したファイル（指定がなければ compose ファイルと同じディレクトリの `.env`）の順で探す。`--env-file` は複数回指定でき、あとのファイルが優先する。`env_file` の値の展開では、同じサービスの `environment` と、先に読んだ `env_file` の変数も探す。未定義の変数は空文字列にして警告し、`${VAR:?message}` が満たされなければ終了コード 2 で終わる。`healthcheck.retries`、`healthcheck.disable`、`depends_on` の `required` に変数を書いた場合は、展開した値を整数か真偽値に変換する。展開に使った変数の名前を、ビルドのログに `interpolated variables:` の行で出す。展開した値は統合イメージに平文で残る
  - `build` が、`--interpolate` なしで compose ファイルと `env_file` の値に変数の記法（`$VAR`、`${...}`、`$$`）を書いた箇所を警告するようにした。値は書いたとおりに使う。`--strict` ではエラーになる
  - `build` に `--bake-binds` を加えた。ホストのファイルやディレクトリを bind する `volumes`（短い書式でソースが `.`、`/`、`~` で始まるものと、長い書式の `type: bind`）を、サービスごとに 1 枚のレイヤーにしてサービスの rootfs に焼き込む。ターゲットはイメージの中でシンボリックリンクを解決して決め、ディレクトリには opaque whiteout を置く。所有者は root、更新時刻は固定値にする。存在しないソースはエラーにし、ソケットなどは警告して焼き込まない。焼き込んだソースとターゲットをビルドのログに出す
  - 統合イメージに `/oc` から `/.ocicompose/ocicompose` へのシンボリックリンクを置き、`docker exec <コンテナ> /oc run -- <cmd>` のように短く呼べるようにした。`/.ocicompose/ocicompose` もこれまでどおり使える
  - `build` に `--pull missing|always|never` を加えた。既定の `missing` では、接頭辞なしの参照（`image` と `x-ocicompose.base`）をローカルの Docker から先に探し、なければレジストリから取得する。`always` は常にレジストリから、`never` はローカルの Docker だけから取得する。ローカルのイメージに対象のプラットフォームがない場合と、Docker のデーモンに接続できない場合は、レジストリに切り替えずにエラーにする。docker CLI が見つからない場合は、`missing` ではレジストリから取得し、取得に失敗したときはローカルを探していないことをエラーに含める。`docker-daemon:` と `docker-archive:` の参照には効かない。ビルドのログに各イメージの取得元を出す。サービスの `pull_policy` の警告に `--pull` の案内を添える
  - `docker run` 時の環境変数 `OCICOMPOSE_USER`（`x-ocicompose.user` と同じ書式）で、テストコマンドのユーザーを上書きできるようにした。init が起動時にユーザーを決めて `/run/ocicompose/runner.json` に書き、`run` はこのファイルからユーザーを読む。uid が runner イメージの `/etc/passwd` になければ、`ocicompose` のエントリーを加え、`HOME` を `/run/ocicompose/home` にする。値の誤りは終了コード 2 で終わる。`x-ocicompose.privileged` は上書きできない
  - `build` に `--no-bake-env` を加えた。`environment` と `env_file` のすべての変数を値なしとして扱い、値を統合イメージに焼き込まずに、起動時のコンテナの環境変数から取る。サービスのイメージの `ENV` は焼き込む。`--interpolate` を同時に付けても `environment` と `env_file` の値は展開せず、リスト形式の `environment` の変数名に `$` を含む要素はエラーにする
  - ホスト用 CLI に `info` サブコマンドを加えた。不具合の報告に要る情報（ocicompose のバージョン、ホスト OS、コンテナランタイム、`docker version` の出力）を、報告に貼れる Markdown で表示する。ホスト名、パス、プロキシの設定などは出力しない。Docker が使えない場合も、集められた情報を表示して終了コード 0 で終わる
  - `build` が、サービスのイメージを取得する前に runner イメージを検査するようにした。whiteout を適用したあとのファイルシステムに `/svc`、`/.ocicompose`、`/oc` のどれかが空のディレクトリ以外の形であれば、エラーにする（終了コード 1）。そのため、統合イメージは runner イメージに使えない。テストコマンドのユーザー（`x-ocicompose.user`、なければ runner イメージの `USER`）を runner イメージの `/etc/passwd` と `/etc/group` で解決できなければ、エラーにする（終了コード 2）。runner イメージに `ENTRYPOINT` があれば、統合イメージでは使われないことを警告する。この警告は `--strict` でもエラーにしない
  - Apache License 2.0 の LICENSE と、README.md、CONTRIBUTING.md、SECURITY.md、issue のテンプレート（不具合の報告と機能の要望）を追加した
  - 利用者向けの文書 docs/background.md（背景と起動方式の比較）、docs/compose.md（compose の対応範囲とビルドのオプション）、docs/runner.md（runner イメージの作り方）、docs/run.md（統合イメージの起動と初期状態の焼き込み）を追加した
  - 手動で開始する GitHub Actions の CI を追加した。`ubuntu-26.04` と `macos-26` で `make check` と `make build` を、`ubuntu-26.04` と `ubuntu-26.04-arm` で `make e2e` を実行する。push、プルリクエスト、merge では自動で動かさない。あわせて、`go.mod` の依存と GitHub Actions のアクションの更新を週 1 回追う Dependabot の設定を追加し、`make lint` でワークフローと dependabot.yml を arbitre で検査するようにした
- FIX
  - `services.json` の読み込みで、大文字と小文字だけが違うキー、重複したキー、未知の依存の条件を拒否するようにした。負の時間と未知の依存の条件を書き出さないようにした。読み込みと書き出しで、UTF-8 として不正なバイト列を U+FFFD に置き換えずに拒否するようにした
  - `build` が、API の版が 1.48 より古いデーモン（podman と Docker Engine 27 以前）で、ローカルのイメージを読めずに失敗しないようにした。podman で、ローカルにないイメージを既定の `--pull missing` でレジストリから取得できるようにした
  - 引数なしや `--help` で表示する使い方の `build` の行に、抜けていた `--pull` と `--no-bake-env` を加えた
  - `build` が、`--bake-binds` で `.wh.` から始まる名前の項目を焼き込み、ファイルが欠けるか起動できない統合イメージを作らないようにした。この名前は、イメージのレイヤーでは下のレイヤーの項目を消す印になる。ソースの中の項目は警告して焼き込まず、ターゲット（シンボリックリンクを解決したものを含む）に含まれる場合はエラーにする
