# テストコマンドのユーザーを OCICOMPOSE_USER で上書きできるようにする

- Priority: Medium
- Created: 2026-11-16
- Completed: 2026-12-29
- Model: Opus 5.5
- Branch: feature/add-runner-user-override
- Polished: 2026-12-30
- Refreshed: 2026-12-28

## 前提となる issue

- `0002`（完了 2026-11-17）: `/run/ocicompose/runner.json` の型とパスを `internal/spec` に加えるため。
- `0006`（完了 2026-11-20）: `rootfs.ParseUser` でユーザーを解決し、`User.Name` が空であることを `/etc/passwd` にエントリーがない判定に使うため。
- `0007`（完了 2026-11-20）: init がユーザーを決め、`runner.json` を書くため。
- `0008`（完了 2026-11-20）: run がユーザーを `runner.json` から読むため。
- `0009`（完了 2026-11-22）: E2E テストの仕組み（`e2e/`、`make e2e`、runner イメージ `ocicompose-e2e/runner-debian:latest`）を使うため。

## 関連 issue

- `0016`（完了 2026-12-28）: `--interpolate`。`x-ocicompose.user` に `${BUILD_UID}` のような任意の名前の変数を書けば、ビルドする環境の値を焼き込める。変数は、0016 のとおりシェルの環境変数か `.env` から読む。bash の `UID` はシェル変数であって環境変数として export されないので、`${UID}` と書いても未定義の警告になり、空文字列に展開される（この環境の bash で、`env` の出力に `UID=` がないことを確かめた）。シェルの値を使うなら `BUILD_UID=$(id -u) ocicompose build --interpolate ...` のように環境変数として渡す。展開はビルド時に終わり、結果は `services.json` の `runner.user` に入る（0016 の「compose ファイルの値の展開」と「テスト方針」）。`OCICOMPOSE_USER` は init が起動時に読むコンテナの環境変数であり、展開の対象にならない。init は `runner.user` が展開した値かどうかを区別しないので、0016 の `--interpolate` による `x-ocicompose.user` の展開と、この issue の `OCICOMPOSE_USER` による上書きは互いに独立しており、どちらの issue も他方の実装を前提にしない。
- `0020`（open）: runner イメージの要件の検査。現状の build はユーザーを検査しない（「現状」を参照）。0020 を実装すると、build はビルド時に決まるユーザー（`x-ocicompose.user`、なければ runner イメージの `USER`）を runner イメージの `/etc/passwd` と `/etc/group` で解決できるかを検査する。`OCICOMPOSE_USER` は起動時の値なので 0020 の検査の対象にならず、この issue の init が起動時に解決して検査する。
- `0022`（open）: 利用者向けの文書。docs/runner.md に `OCICOMPOSE_USER` の使い方を書く。
- `0026`（open）: compose ファイルの流用方法の検討。`x-ocicompose.user` を compose ファイルの外から渡す仕組みと、役割が重なる。

## 目的

docs/design.md の「実行時にユーザーを変える」に従い、`docker run` 時の `OCICOMPOSE_USER` でテストコマンドのユーザーを上書きできるようにする。
Linux のホストで作業ディレクトリを bind mount したときに、生成物の所有者をホストのユーザーに揃えるためである。
現状では、uid を揃えるには runner イメージを作り直すか、`x-ocicompose.user` を書き換えて統合イメージを作り直す必要がある。

## 優先度根拠

Linux のホストでの利用に必要だが、uid を揃えた runner イメージを用意すれば回避できる。
macOS の Docker Desktop と colima では、ファイル共有の仕組みが所有者を変換するので、問題は起きにくい。

## 現状

コードには `OCICOMPOSE_USER` と `runner.json` を扱う箇所がない（`grep` で確かめた）。

build（`cmd/ocicompose/build.go`）：

- `build` は、`services.json` の `runner` を `spec.Runner{User: cmp.Or(project.X.User, runnerCfg.Config.User), Privileged: project.X.Privileged}` とする。`x-ocicompose.user` があればそれを、なければ runner イメージの `USER` を使う。どちらから来た値かは記録しない。
- `x-ocicompose.user` は、`internal/compose/compose.go` の `decoder` が `optionalString` で文字列として読むだけで、書式も名前の有無も検査しない（ビルド時の検査は 0020 で入る）。
- `internal/image/assemble.go` は、統合イメージの `USER` を空にし、`services.json` を 0644 で置く。そのため `docker exec` のプロセスは、`-u` を付けなければ root で、コンテナのケーパビリティを持って動く。

`internal/spec`：

- `spec.Runner` は `User`（`json:"user,omitempty"`。コメントは「空なら root で、ケーパビリティは落とす」）と `Privileged` を持つ。
- 実行時のパスは `RunDir`（`/run/ocicompose`）、`ReadyPath`、`EnvDir`（`/run/ocicompose/env`）を定義している。
- `internal/spec/env.go` の `ServiceEnv`、`WriteServiceEnv`、`LoadServiceEnv` が、init が書いてイメージ内用バイナリのサブコマンドが読む実行時のファイルの先例である。init は `prepare`（`supervisor_linux.go`）から呼ぶ `writeServiceEnvs` で書き、`exec` サブコマンド（`internal/runner/runner.go` の `Exec`）が `LoadServiceEnv` で読む。`run` サブコマンドはこのファイルを読まない。書き出しは `O_EXCL` で新しく作り、読み込みは `json.RejectUnknownMembers(true)` で未知のキーを拒否し、ファイルがなければ `fs.ErrNotExist` を包んだエラーを返す。

`internal/rootfs/user.go`：

- `LookupUser(root, spec)` は、root の `/etc/passwd` と `/etc/group` を読んで `ParseUser` を呼ぶ。ファイルがなければ空として扱う。ファイルを読む `readEtc` は非公開である。
- `ParseUser(spec, passwd, group)` は `user` と `user:group` を受け付け、それぞれ名前か 10 進の数値とする。空文字列は `0` と同じに扱う。エラーは次のとおりである。
  - 書式の誤り（`a:b:c`、`:1000`、`1000:`）：`invalid user spec "<値>": want user or user:group`
  - uint32 を超える数値：`invalid user spec "<値>": id "<数値>" out of range`
  - `/etc/passwd` にない名前：`user "<名前>" not found in /etc/passwd`
  - `/etc/group` にないグループ名：`group "<名前>" not found in /etc/group`
- `/etc/passwd` にない数値の uid では、Docker と同じく gid を 0（グループの指定があればその値）にし、`Name` と `Home` を空にする。補助グループは、`Name` が空でなければ `/etc/group` のメンバーの一覧から引く。

run（`internal/runner/runner.go`、`runner_linux.go`）：

- `Run` は、`parseRunArgs`、`spec.Load(spec.SpecPath)`、`--no-wait` でなければ `waitReady`、`runCommand(s.Runner, opts.cmd)` の順に進む。
- `runCommand` は、`rootfs.LookupUser("/", r.User)` でユーザーを解決する。次に、`Privileged` でなければ `dropBoundingSet`、`clearAmbientSet`、`PR_SET_NO_NEW_PRIVS` を行い、`switchUser`（`Setgroups`、`Setgid`、`Setuid`）のあと、`Privileged` でなければ `clearCapabilities` を行う。環境変数は `replaceHome(os.Environ(), u.UID, u.Home)` で、uid が 0 でなくホームディレクトリが空でなければ `HOME` を置き換える。
- `ExitCannotExecute`（126）のコメントは、ユーザーの解決の失敗を含めている。
- `runner_other.go` の `runCommand(spec.Runner, []string)` は、Linux 以外で `errUnsupported` を返す。
- ケーパビリティを持たないプロセスが `run` を呼ぶと、`dropBoundingSet` の `PR_CAPBSET_DROP` が `EPERM`（`CAP_SETPCAP` がない）になり、終了コード 126 で終わる。権限を落としたテストコマンドが `run` を呼び直した場合がこれにあたる。

init（`internal/supervisor/supervisor.go`、`supervisor_linux.go`）：

- `Run` は、`OCICOMPOSE_READY_TIMEOUT` と `OCICOMPOSE_STOP_TIMEOUT` を `supported` の判定より前に解析し、誤りなら `ExitUsage`（2）で終わる。
- `run`（`supervisor_linux.go`）は、`spec.Load`、`checkDeps`、`runtimeEnvs`、`signal.Notify`、`prepare`、`loop` の順に進む。`spec.Load` と `checkDeps` の失敗は `ExitFailure`（1）である。
- `prepare` は、`RunDir` を 0755 で作り、`ReadyPath` を消し、`writeServiceEnvs`、`appendContainerHosts`、各サービスの `prepareRootfs` を行う。`services.json` の `runner` には触れない。
- `startCommand` は、`/.ocicompose/ocicompose run --no-wait -- <cmd>` を `os.Environ()` で起動する。テストコマンドの環境変数には、`docker run -e` で渡した変数がそのまま入る。
- `supervisor.go` のパッケージのコメントと CODEBASE.md の `internal/supervisor/` の説明は、OS に依存しない処理をビルドタグのないファイルに置くとしている。

E2E（`e2e/`）：

- `examples/runner-debian/Dockerfile` は、`useradd --create-home --uid 1000 --user-group runner` と `USER runner` を持つ。`/etc/passwd` には uid 1000 の `runner`（ホームディレクトリ `/home/runner`）がある。
- `TestMySQLRedis` の `checkPrivileges` は、`e2e/testdata/check.sh` の出力で uid、`CapEff`、`CapBnd`、`NoNewPrivs` などを確かめる。uid 0 の確認は、`x-ocicompose.user: "0"` を書き加えた compose ファイルから別の統合イメージを作って行う。
- `runContainer`、`startReady`、`containerName`、`command`、`hasLine`、`parseItems` が、コンテナの起動と結果の照合の補助関数である。

文書：

- docs/design.md の「実行時にユーザーを変える」は、次のことを定めている。
  - 決める順序（`OCICOMPOSE_USER`、`x-ocicompose.user`、runner イメージの `USER`、root）
  - `OCICOMPOSE_USER` を読むのは init だけであること
  - `/run/ocicompose/runner.json`（root 所有、0644）
  - `/etc/passwd` への `ocicompose` のエントリーの追加
  - `/run/ocicompose/home` と `HOME`
  - `x-ocicompose.privileged` を上書きできないこと
- docs/design.md の「実行時にユーザーを変える」は、`runner.json` の形式、エントリーの各フィールド、書き込めない場合、`docker exec` で `run` を呼ぶ場合、不正な値の終了コードを定めていない。
- docs/design.md の「終了コード」の表は、2 の行に `OCICOMPOSE_USER` を含めていない。
- docs/design.md の「テストコマンドの権限を落とす機能」は、この機能が安全性を保証しないこと、`docker exec` で `run` を通さずに特権で動けることを定めている。
- `examples/runner-debian/README.md` の「bind mount したファイルの所有者と uid」は、uid を揃える方法として、`useradd --uid` で runner イメージを作り直すことだけを挙げている。

## 設計方針

### ユーザーを決める順序

- init は、次の順でテストコマンドのユーザーの指定を選ぶ。
  1. コンテナの環境変数 `OCICOMPOSE_USER` が空でなければ、その値。出所は `OCICOMPOSE_USER` とする。
  2. `services.json` の `runner.user` が空でなければ、その値。出所は `image` とする。`x-ocicompose.user` と runner イメージの `USER` は build が 1 つにまとめているので、区別しない。
  3. どちらも空なら root。出所は `default` とし、指定は空文字列とする（`ParseUser` は `0` として扱う）。
- `OCICOMPOSE_USER` の空文字列（`-e OCICOMPOSE_USER=`）は、指定しなかったものとして扱う。前後の空白は取り除かない。` 1000` は名前として扱い、見つからなければエラーになる。
- 書式は `x-ocicompose.user` と同じく、`rootfs.ParseUser` が受け付ける `uid`、`uid:gid`、`名前`、`名前:グループ`（グループも名前か数値）である。`uid` だけを指定して `/etc/passwd` にない場合は、Docker の `--user` と同じく gid を 0 にする。文書では `"$(id -u):$(id -g)"` の形を案内する。

### ユーザーの解決と失敗時の終了コード

- init は、`supervisor_linux.go` の `run` の中で `spec.Load` と `checkDeps` のあと、`runtimeEnvs` の前にユーザーを解決する。サービスを 1 つも起動する前に誤りを知らせるためである。テストコマンドを指定しない起動でも解決する。`docker exec` で `run` を使う場合に備えるためである。
- 解決には、runner の rootfs（コンテナの `/`）の `/etc/passwd` と `/etc/group` を読み、後述の init が追加したエントリーを除いた内容で `rootfs.ParseUser` を呼ぶ。ファイルがなければ空として扱う（`LookupUser` と同じ）。
- 出所が `OCICOMPOSE_USER` の解決の失敗は、利用者が `docker run` に渡した値の誤りなので、終了コード 2 で終わる。ログは `[ocicompose] OCICOMPOSE_USER: <ParseUser のエラー>` とする。例：`[ocicompose] OCICOMPOSE_USER: user "nosuch" not found in /etc/passwd`、`[ocicompose] OCICOMPOSE_USER: invalid user spec "a:b:c": want user or user:group`。
- 出所が `image` の解決の失敗は、統合イメージの設定の誤りなので、終了コード 1 で終わる。ログは `[ocicompose] runner user: <ParseUser のエラー>` とする。
- `/etc/passwd` と `/etc/group` を読めない場合（存在しない場合を除く）は、出所によらず終了コード 1 で終わる。
- 解決できたら、`[ocicompose] runner user "<指定>" from <出所の説明>: uid <uid>, gid <gid>` を 1 行出す。出所の説明は `OCICOMPOSE_USER`、`the image`（`x-ocicompose.user` か runner イメージの `USER`）、`default` とする。`default` のときは `"<指定>"` を `root` に置き換える（`runner user root from default: uid 0, gid 0`）。
- `OCICOMPOSE_USER` の解析は、`OCICOMPOSE_READY_TIMEOUT` のように `Run` の先頭（`supported` の判定より前）では行わない。名前の解決に runner の rootfs が要り、書式だけを先に検査しても終了コードは変わらないためである。

### `/etc/passwd` のエントリーと `HOME`

- 解決した uid が `/etc/passwd` になく（`User.Name` が空）、uid が 0 でない場合に、init は出所によらず次の 2 つを行う。出所によらないのは、`x-ocicompose.user: "1000:1000"` で uid が runner イメージにない場合も、`OCICOMPOSE_USER` の場合と同じく、ユーザー名を引けず `HOME` に書き込めないからである。
  - `/etc/passwd` に `ocicompose:x:<uid>:<gid>:ocicompose runtime user:/run/ocicompose/home:/bin/sh` を加える。ホームディレクトリのフィールドを `HOME` と同じにするのは、ssh などが `HOME` ではなく `getpwuid` のホームディレクトリを使うためである。シェルを `/bin/sh` にするのは、`nologin` にすると、ユーザーのシェルでコマンドを実行するツールが失敗するためである。
  - `/run/ocicompose/home` を用意し、`HOME` にする。
- uid 0 が `/etc/passwd` にない場合（`/etc/passwd` を持たない runner イメージなど）は、どちらも行わず、`HOME` は runner イメージの環境変数のままにする。uid 0 に `ocicompose` という名前を付けると、root を前提とするツールを混乱させるためである。
- 4 番目のフィールド（GECOS）の `ocicompose runtime user` は、init が追加したエントリーの目印である。init は起動のたびに、名前が `ocicompose` で GECOS がこの目印の行を `/etc/passwd` から除いてから解決し、必要なら加え直す。除くのは、初期状態を `docker commit` で焼き込むと前回の起動で加えた行がイメージに残るためである。残った行を除かないと、次の起動で別の uid を指定したときに同じ名前の行が並ぶ。
- `/etc/passwd` の書き換えは、同じディレクトリの一時ファイル `/etc/.passwd.ocicompose` に書いてから `rename` で置き換える。一時ファイルのパーミッションと所有者は元のファイルに合わせる（元のファイルがなければ 0644、root 所有）。書き換えるのは内容が変わる場合だけである。置き換えに失敗したら一時ファイルを消す。
  - その場で書き換えない理由：`docker run -v /etc/passwd:/etc/passwd` でホストのファイルを bind mount している場合に、ホストの `/etc/passwd` を書き換えないためである。bind mount したファイルへの `rename` は `EBUSY` になる（この環境で、`mount --bind` したファイルへの `mv` と Python の `os.rename` が `Device or resource busy` になることを確かめた）。
  - `/etc/passwd` がシンボリックリンクなら、書き換えない。リンクを通常のファイルに置き換えると、runner イメージの構成を変えるためである。
  - `/etc` がなければ 0755 で作る。
- 次の場合は、エントリーを加えずに警告して続け、`HOME` は `/run/ocicompose/home` にする。続けるのは、テストコマンドはユーザー名なしで動くが、生成物の所有者を揃えるという目的は果たせるためである。
  - 書き換えに失敗した（読み込み専用の root ファイルシステム、bind mount、シンボリックリンクなど）。警告は `[ocicompose] runner user: cannot add uid <uid> to /etc/passwd: <理由>; the test command runs without a user name` とする。シンボリックリンクの理由は `/etc/passwd is a symbolic link` とする。
  - 目印のない `ocicompose` という名前の行がすでにある。理由は `user name "ocicompose" is already used by uid <その行の uid>` とする。
- エントリーを加えたら、`[ocicompose] runner user: added /etc/passwd entry ocicompose for uid <uid> with home /run/ocicompose/home` を出す。
- `/run/ocicompose/home` は、なければ 0700 で作り（umask に関係なく `Chmod` する）、`Lchown` で uid と gid の所有にする。すでにディレクトリがあれば中身を消さず、ディレクトリと中身の所有者を `Lchown` で変える。中身も変えるのは、Docker が mount の位置までの途中に root の所有で作るディレクトリと、`docker commit` で焼き込んだイメージに残る前回の uid のファイルに、テストコマンドが書き込めるようにするためである。ディレクトリ以外があれば、終了コード 1 で終わる。
  - ホストのファイルを変えないように、この下に mount したもの（`/proc/self/mountinfo` で判定する）とその中身の所有者は変えない。ホームディレクトリそのものが mount の位置なら、ディレクトリ自身だけを変える。
  - 所有者がすでに一致していれば何もしない。変えられなければ、警告して続ける。
- init は、起動の最初に、前回の実行の `runner.json` と準備完了のファイルを消す。`docker commit` で焼き込んだイメージに残った `runner.json` を `run` が読み、前回のユーザーでコマンドを実行するのを防ぐためである。
- uid と gid の 4294967295 は、カーネルでは -1 を表し、`setuid` と `setgid` が失敗するので、`rootfs.ParseUser` でエラーにする。
- `/etc/group` には何も加えない。ユーザー名を引けないと失敗するツール（git、ssh など）は `getpwuid` を使い、グループ名がなくても `id` や `ls -l` は数値を表示するだけだからである。また、gid は runner イメージの既存のグループと重なることが多く、名前を付けると衝突を扱う必要が生じる。
- 解決した uid が `/etc/passwd` にある場合は、そのエントリーのホームディレクトリを使う。uid 0 では `HOME` を変えない（現状の `replaceHome` と同じ）。

### `/run/ocicompose/runner.json`

- `internal/spec` に `RunnerUserPath = RunDir + "/runner.json"`、`RunnerHomePath = RunDir + "/home"`、環境変数名の定数 `RunnerUserEnv = "OCICOMPOSE_USER"` を加える。環境変数名を `spec` に置くのは、init と run の両方が使うためである。
- 型は `internal/spec/runner.go` に置く。`ServiceEnv`（init が書き、`exec` が読む）と同じく、init が書いてイメージ内用バイナリのサブコマンドが読む実行時のファイルの型だからである。

```go
// RunnerUser は、init が決めたテストコマンドのユーザー（RunnerUserPath）である。
type RunnerUser struct {
	Source string   `json:"source"`         // "OCICOMPOSE_USER"、"image"、"default" のどれか
	Spec   string   `json:"spec"`           // 解決に使った指定。default では空文字列
	UID    uint32   `json:"uid"`
	GID    uint32   `json:"gid"`
	Groups []uint32 `json:"groups"`         // 補助グループ。nil は [] として書き出す
	Name   string   `json:"name,omitempty"` // /etc/passwd のエントリーの名前。init が加えたら ocicompose
	Home   string   `json:"home,omitempty"` // ホームディレクトリ。run は uid が 0 でなく空でなければ HOME にする
}

func WriteRunnerUser(path string, u RunnerUser) error
func LoadRunnerUser(path string) (RunnerUser, error)
```

- 解決した結果（uid、gid、補助グループ、ホームディレクトリ）を書き、run は `/etc/passwd` を読み直さない。uid 0 のテストコマンドは、ケーパビリティがなくても root 所有の `/etc/passwd` を書き換えられるので、run が読み直すとユーザーを変えられるためである。
- `WriteRunnerUser` は、`<path>.tmp` を消してから `O_EXCL` で作って書き、パーミッションを 0644 に `Chmod` してから `rename` で置き換える。run が書きかけのファイルを読まないようにするためである。init は root で動くので、所有者は root になる。
- `LoadRunnerUser` は、未知のキー、キーの重複、`source` が 3 つの値以外の場合をエラーにする。ファイルがなければ `fs.ErrNotExist` を包んだエラーを返す。
- init は `prepare` の中で、`RunDir` を作って `ReadyPath` を消したあと、`writeServiceEnvs` の前に、`/etc/passwd` のエントリー、ホームディレクトリ、`runner.json` の順に用意する。`runner.json` は起動のたびに書き直し、テストコマンドを指定しない起動でも書く。失敗は、既存の `prepare` の失敗と同じく終了コード 1 である。
- `x-ocicompose.privileged` は `runner.json` に含めない。run は引き続き `services.json` の `runner.privileged` を読む。ビルド時に決める設定であり、init が実行時に決める値ではないためである。

### run による `runner.json` の読み込みと `OCICOMPOSE_USER` の警告

- `Run` は、`spec.Load` と `waitReady` のあとに `spec.LoadRunnerUser(spec.RunnerUserPath)` を読み、`runCommand` に `RunnerUser` と `s.Runner.Privileged` を渡す。`runCommand` は `rootfs.LookupUser` を呼ばない。`services.json` の `runner.user` は、run では使わなくなる。
- `runner.json` がなければ、終了コード 126 で終わる。メッセージは `ocicompose run: test command user is not prepared by init (/run/ocicompose/runner.json not found)` とする。`services.json` の `runner.user` に戻らないのは、`OCICOMPOSE_USER` を指定した起動で、init が書く前の `run --no-wait` が別のユーザーでコマンドを実行しないようにするためである。`--no-wait` なしの `run` は準備完了を待つので、`runner.json` は必ず書かれている（init は準備完了のファイルより前に書く）。
- `run` は `OCICOMPOSE_USER` でユーザーを変えない。ただし、環境変数の `OCICOMPOSE_USER` が空でなく、次のどちらかにあたる場合は、標準エラー出力に `ocicompose run: OCICOMPOSE_USER=<値> is ignored: the test command user is decided by init at startup (uid <uid>, gid <gid>)` を出して続ける。
  - `runner.json` の出所が `OCICOMPOSE_USER` でない。
  - 環境変数の値が `runner.json` の `spec` と文字列として異なる。
- この警告は、`docker exec -e OCICOMPOSE_USER=...` で効くと誤解した利用者に知らせるためのものである。init が渡した環境変数をそのまま受け継いだ場合は値が一致するので、警告しない。
- `ExitCannotExecute` のコメントの「ユーザーの解決」を「`runner.json` の読み込み」に改める。`runner_other.go` の `runCommand` のシグネチャも合わせる。

### `docker exec` から `run` を呼ぶ場合

- `docker exec <コンテナ> /.ocicompose/ocicompose run -- <cmd>` は、root でケーパビリティを持って動くので、`runner.json` のユーザーに切り替えてコマンドを実行する。テストコマンドと同じユーザーになる。
- `docker exec -e OCICOMPOSE_USER=0 ...` の値は使わず、`OCICOMPOSE_USER=<値> is ignored` の警告を出す。
- `docker exec -u <uid> ...` で root 以外として呼ぶと、現状と同じく権限を落とす処理が `EPERM` になり、終了コード 126 で終わる。この issue では変えない。
- 権限を落としたテストコマンドが `OCICOMPOSE_USER` を書き換えて `run` を呼び直した場合は、`OCICOMPOSE_USER=<値> is ignored` の警告のあと `dropBoundingSet` が `EPERM` になって終了コード 126 で終わる（「現状」を参照）。`x-ocicompose.privileged` が true で uid 0 のテストコマンドは `run` を呼び直せるが、ユーザーは `runner.json` から読むので変わらない。

### `x-ocicompose.privileged` との組み合わせ

- `OCICOMPOSE_USER` は `x-ocicompose.privileged` を変えない。実行時に `privileged` を変える環境変数は設けない。docs/design.md のとおり、ビルド時の設定を実行時に緩められるようにしないためである。
- `x-ocicompose.privileged` が false なら、`OCICOMPOSE_USER=0` でもテストコマンドはケーパビリティを持たず、`no_new_privs` が立つ。
- `x-ocicompose.privileged` が true なら、run は現状どおりケーパビリティを落とさず、`no_new_privs` を立てない。uid が 0 でなければ、カーネルが `setuid` でケーパビリティを消す（capabilities(7)。この環境で、root のプロセスが `setuid(4242)` したあとの `CapEff` と `CapPrm` が 0 になることを確かめた）。そのため、残る違いは `no_new_privs` が立たないこと（setuid のプログラムが動くこと）である。`OCICOMPOSE_USER=0` なら、テストコマンドは root でケーパビリティを持って動く。`docker run` を実行できる利用者は `docker exec` で同じことができるので、`OCICOMPOSE_USER=0` で root にすることを禁じない。
- `x-ocicompose.privileged` が true のとき、init は解決の行に続けて `[ocicompose] runner user: x-ocicompose.privileged is set; capabilities are not dropped and no_new_privs is not set` を出す。`OCICOMPOSE_USER` で root にしたときに、ケーパビリティを持つことをログから分かるようにするためである。

### 処理を置くファイル

- 指定の選択、目印の行の除去、エントリーの行の生成、`/etc/passwd` の新しい内容の生成、ログと警告の文言の生成は、`internal/supervisor` のビルドタグのないファイルに置き、macOS でも単体テストする。一時ファイルと `rename` による `/etc/passwd` の置き換えも、パスを引数に取る関数としてビルドタグのないファイルに置く。`Lchown` を使うホームディレクトリの用意と、`/` を対象にした呼び出しは `supervisor_linux.go` に置く。
- run の警告の判定は、`internal/runner/runner.go` の関数にする。

### 更新する文書とコメント

- docs/design.md の「実行時にユーザーを変える」に、出所に `image` を含めた決定の順序、`runner.json` の形式、エントリーの形式と目印、書き換えの方法と書き込めない場合、`HOME` の決め方、エントリーの追加が出所によらないこと、`docker exec` で `run` を呼ぶ場合の警告、不正な値の終了コード、`privileged` と組み合わせた場合を書き足す。
- docs/design.md の「終了コード」の表の 2 の行に `OCICOMPOSE_USER` の誤りを、126 の行に `run` が `/run/ocicompose/runner.json` を読めなかった場合を加える。
- docs/design.md の「要件」の表の `x-ocicompose.user` の行の理由「`run` が `/etc/passwd` からユーザーを引くため」を、init が引くことに改める。
- docs/design.md の「テストと CI」の E2E テストの対象に、`OCICOMPOSE_USER` によるユーザーの上書きを加える。
- CODEBASE.md の `internal/spec/` の説明に `runner.json` の型を、`internal/supervisor/` の説明にテストコマンドのユーザーの決定と `/etc/passwd` の内容の生成を、`e2e/` の説明に `runner-user/` と `runner-user-privileged/` を加える。
- `examples/runner-debian/README.md` の「bind mount したファイルの所有者と uid」に、`-e OCICOMPOSE_USER="$(id -u):$(id -g)"` で起動時に揃える方法を加える。
- `internal/spec` の `Runner.User` のコメントを、init が `OCICOMPOSE_USER` がない場合に使う値であることに改める。`internal/supervisor` と `internal/runner` のパッケージのコメントを実装に合わせる。

## 変更対象

- `internal/spec/spec.go`（定数と `Runner.User` のコメント）、`internal/spec/runner.go`（新規。`RunnerUser` と読み書き）とそのテスト
- `internal/supervisor/supervisor.go`、`internal/supervisor/supervisor_linux.go` とそのテスト
- `internal/runner/runner.go`、`internal/runner/runner_linux.go`、`internal/runner/runner_other.go` とそのテスト
- `e2e/runner_user_test.go`（新規）、`e2e/testdata/runner-user/compose.yml`（新規）、`e2e/testdata/runner-user-privileged/compose.yml`（新規）
- docs/design.md、CODEBASE.md、CHANGELOG.md、`examples/runner-debian/README.md`

## スコープ外

- サービスのユーザー（compose の `user`）の上書き。`OCICOMPOSE_USER` はテストコマンドだけを対象にする。
- `USER` や `LOGNAME` などの環境変数の設定。現状の run も `HOME` 以外を設定しない。
- `/etc/group` へのエントリーの追加。理由は「設計方針」に書いた。
- `docker exec -u` で root 以外として `run` を呼べるようにすること。
- 利用者向けの文書（docs/runner.md）。0022 で書く。

## テスト方針

単体テスト（`make check`）は、モックやスタブを使わず、テストの中で作ったバイト列と `t.TempDir()` のファイルで確かめる。

- `internal/spec`：`WriteRunnerUser` と `LoadRunnerUser` の往復、`Groups` が nil のときの `[]`、パーミッションが umask によらず 0644 になること、既存のファイルを置き換えて `.tmp` を残さないこと、未知のキーと未知の `source` のエラー、ファイルがないときに `errors.Is(err, fs.ErrNotExist)` になること。
- `internal/supervisor`：
  - 指定の選択：`OCICOMPOSE_USER` が `runner.user` より優先すること、空文字列は指定なしになること、前後の空白を取り除かないこと、どちらもなければ `default` になること。
  - 解決：名前、uid、`uid:gid`、`名前:グループ` の解決。`/etc/passwd` にない uid でエントリーが要ると判定し、ホームディレクトリが `/run/ocicompose/home` になること。uid 0 が `/etc/passwd` にないときにエントリーを加えないこと。目印のある `ocicompose` の行を除いてから解決すること（同じ uid と別の uid）。目印のない `ocicompose` の行があるときに警告になること。
  - エラー：出所が `OCICOMPOSE_USER` なら終了コード 2 と `OCICOMPOSE_USER:` で始まるメッセージ、`image` なら終了コード 1 と `runner user:` で始まるメッセージ。書式の誤り、範囲外の数値、ない名前、ないグループの各ケース。
  - `/etc/passwd` の内容の生成：エントリーの行の形、末尾に改行のないファイルへの追加、空のファイル、内容が変わらないときに書き換えないこと。
  - 置き換え：`t.TempDir()` の中のファイルを、パーミッションを保って置き換えること、シンボリックリンクを置き換えずにエラーにすること。
  - ログと警告の文言（解決の行、エントリーの追加、書き込めない場合、`privileged`）。
- `internal/runner`：警告の判定（環境変数なし、空文字列、一致、不一致、出所が `image` のときの値）と文言、`exitCode` が `runner.json` の不在を 126 にすること。

E2E テスト（`make e2e`）は `e2e/runner_user_test.go` に置く。compose ファイルは次の 2 つである。

```yaml
# e2e/testdata/runner-user/compose.yml
# テストコマンドのユーザーを OCICOMPOSE_USER で上書きすることの確認に使う compose ファイル。
# runner イメージ（examples/runner-debian）の USER は runner（uid 1000）で、x-ocicompose.user は書かない。
x-ocicompose:
  base: docker-daemon:ocicompose-e2e/runner-debian:latest

services:
  box:
    image: busybox
    command: ["sleep", "3600"]
```

```yaml
# e2e/testdata/runner-user-privileged/compose.yml
# x-ocicompose.privileged を OCICOMPOSE_USER で上書きできないことの確認に使う compose ファイル。
x-ocicompose:
  base: docker-daemon:ocicompose-e2e/runner-debian:latest
  user: "1000:1000"
  privileged: true

services:
  box:
    image: busybox
    command: ["sleep", "3600"]
```

テストコマンドには、次の行を出すシェルの断片を `sh -c` で渡し、`parseItems` で照合する。

```sh
echo "uid: $(id -u)"; echo "gid: $(id -g)"; echo "name: $(id -un 2>/dev/null || echo none)"; echo "home: $HOME"
echo "CapEff: $(sed -n 's/^CapEff:[[:space:]]*//p' /proc/self/status)"
echo "NoNewPrivs: $(sed -n 's/^NoNewPrivs:[[:space:]]*//p' /proc/self/status)"
```

`docker run` には `privilegedRunArgs` を付ける。確かめる内容は次のとおりである。

| ケース | `docker run` の追加の引数 | 期待する結果 |
|---|---|---|
| 指定なし | なし | uid 1000、gid 1000、name `runner`、home `/home/runner`。init のログに `runner user "runner" from the image: uid 1000, gid 1000` |
| 空文字列 | `-e OCICOMPOSE_USER=` | 指定なしと同じ |
| `/etc/passwd` にない uid | `-e OCICOMPOSE_USER=4242:4343` | uid 4242、gid 4343、name `ocicompose`、home `/run/ocicompose/home`、CapEff `0000000000000000`、NoNewPrivs 1。テストコマンドで `stat -c '%u %g %a' "$HOME"` が `4242 4343 700`、`touch "$HOME/x"` が成功、`grep '^ocicompose:' /etc/passwd` が `ocicompose:x:4242:4343:ocicompose runtime user:/run/ocicompose/home:/bin/sh`。init のログにエントリーの追加の行 |
| 名前 | `-e OCICOMPOSE_USER=runner` | uid 1000、home `/home/runner` |
| root | `-e OCICOMPOSE_USER=root` | uid 0、CapEff `0000000000000000`、NoNewPrivs 1 |
| ホストの uid で bind mount | `-e OCICOMPOSE_USER=<os.Getuid()>:<os.Getgid()>`、`t.TempDir()` を `/work` に bind mount | `touch /work/out` が成功する。Linux のホストでは、ホストから見た `out` の uid と gid が `os.Getuid()` と `os.Getgid()` に一致する。macOS ではファイル共有が所有者を変換するので、所有者は照合せずログに残す |
| 書き込めない `/etc/passwd` | `t.TempDir()` の `passwd`（`root` と `runner` の 2 行）を `-v <file>:/etc/passwd:ro`、`-e OCICOMPOSE_USER=4242:4242` | 終了コード 0、uid 4242、name `none`、home `/run/ocicompose/home`。init のログに `cannot add uid 4242 to /etc/passwd`。テストの後でホストのファイルの内容が変わっていない |
| 不正な名前 | `-e OCICOMPOSE_USER=nosuch` | 終了コード 2。init のログに `OCICOMPOSE_USER: user "nosuch" not found in /etc/passwd`。`box: started` を含む行がない |
| 不正な書式 | `-e OCICOMPOSE_USER=a:b:c` | 終了コード 2。init のログに `invalid user spec "a:b:c"` |
| テストコマンドから呼び直す | `-e OCICOMPOSE_USER=4242:4242`、テストコマンド `sh -c 'OCICOMPOSE_USER=0 /.ocicompose/ocicompose run --no-wait -- id -u; echo "rerun: $?"'` | `rerun: 126` の行があり、`0` だけの行がない |
| `docker exec` から `run` | `-e OCICOMPOSE_USER=4242:4242` で `startReady`（テストコマンドなし）、`docker exec -e OCICOMPOSE_USER=0 <c> /.ocicompose/ocicompose run -- id -u` | 標準出力が `4242`、標準エラー出力に `OCICOMPOSE_USER=0 is ignored`。`docker exec <c> stat -c '%U %a' /run/ocicompose/runner.json` が `root 644`、`cat` した内容の `source` が `OCICOMPOSE_USER` |
| `privileged` と uid 4242 | runner-user-privileged の統合イメージ、`-e OCICOMPOSE_USER=4242:4242` | uid 4242、CapEff `0000000000000000`、NoNewPrivs 0。init のログに `x-ocicompose.privileged is set` |
| `privileged` と root | runner-user-privileged の統合イメージ、`-e OCICOMPOSE_USER=0` | uid 0、CapEff が `0000000000000000` でない、NoNewPrivs 0 |

- 統合イメージは `buildImage` で `runner-user` と `runner-user-privileged` の 2 つを作り、ケースごとに作り直さない。
- 既存の `TestMySQLRedis` の「権限を落とした結果（uid 0）」は、統合イメージを作り直す方法のまま残す。`x-ocicompose.user` の経路を確かめるテストだからである。

## 完了条件

- 設計方針のとおりに実装され、単体テストが `make check` で、E2E テストが `make e2e` で通る。
- run が `rootfs.LookupUser` を呼ばず、`/run/ocicompose/runner.json` からユーザーを読む。
- docs/design.md の「要件」「実行時にユーザーを変える」「終了コード」「テストと CI」、CODEBASE.md、`examples/runner-debian/README.md`、「設計方針」に挙げたコメントが、実装と一致している。
- `make check` と `make e2e` を実行した環境（ホストの OS とアーキテクチャ、Docker の種類と版）を `## 解決方法` に書いている。macOS のホストで実行した場合は、bind mount の所有者の照合を Linux のホストで確かめていないことを書く。
- CHANGELOG.md の `## develop` の `ADD` に、次の趣旨のエントリーを加えている。「`docker run` 時の環境変数 `OCICOMPOSE_USER`（`x-ocicompose.user` と同じ書式）で、テストコマンドのユーザーを上書きできるようにした。init が起動時にユーザーを決めて `/run/ocicompose/runner.json` に書き、`run` はこのファイルからユーザーを読む。uid が runner イメージの `/etc/passwd` になければ、`ocicompose` のエントリーを加え、`HOME` を `/run/ocicompose/home` にする。値の誤りは終了コード 2 で終わる。`x-ocicompose.privileged` は上書きできない」

## 解決方法

設計方針のとおり、init がテストコマンドのユーザーを決めて `/run/ocicompose/runner.json` に書き、`run` がそれを読むようにした。

変更は次のとおりである。

- `internal/spec`：`spec.go` に定数 `RunnerUserPath`、`RunnerHomePath`、`RunnerUserEnv` を加え、`runner.go` に `RunnerUser` 型と `WriteRunnerUser`、`LoadRunnerUser` を置いた。
- `internal/supervisor/runner_user.go`（新規、ビルドタグなし）：指定の選択（`selectRunnerUser`）、解決（`resolveRunnerUser`）、エラーの文言と終了コード（`runnerUserFailure`）、`/etc/passwd` の書き換え（`updatePasswd`、`replacePasswd`）、ホームディレクトリの所有者の変更（`chownHome`、`mountPoints`）を置いた。
- `internal/supervisor/supervisor_linux.go`：`decideRunnerUser` を `checkDeps` のあとに、`prepareRunnerUser` を `prepare` の中で呼ぶ。
- `internal/runner`：`Run` が `loadRunnerUser` で `runner.json` を読み、`ignoredUserWarning` で警告を判定する。`runCommand` は `rootfs.LookupUser` を呼ばない。
- `e2e/runner_user_test.go`（新規）：`TestRunnerUser`、`TestRunnerUserPrivileged`、`TestRunnerUserHome` を加えた。
- 文書：docs/design.md の「終了コード」「要件」「実行時にユーザーを変える」「テストと CI」、CODEBASE.md、CHANGELOG.md、`examples/runner-debian/README.md` を更新した。

### 設計方針とテスト方針に書いた内容との違い

- GECOS のフィールドは、「設計方針」では 4 番目と書いたが、正しくは 5 番目である。エントリーの形は「設計方針」の例と同じである。
- 前回の起動で加えたエントリーを除くだけの書き換えに失敗した場合の扱いは、「設計方針」になかった。`runner user: cannot remove the previous ocicompose entry from /etc/passwd: <理由>` を警告して続ける。
- E2E テストのシェルの断片のうち、`name` の行を変えた。`id -un` は、名前を引けないと標準出力に uid を書いて失敗するので、「テスト方針」の書き方では `none` だけにならないためである。

### コードレビューで直した点

PR のコードレビューで見つかった次の 5 点を直し、「設計方針」にも反映した。検証の結果は、直したあとのものである。

- ホームディレクトリの下に mount すると、途中のディレクトリに書き込めなかった。中身の所有者も変えるようにした。
- ホームディレクトリに読み込み専用で mount すると、起動に失敗した。警告して続けるようにした。
- `docker commit` で焼き込んだイメージの起動直後に、`run` が前回の `runner.json` を読む可能性があった。init が起動の最初に消すようにした。init が動き始めてから消すまでのごく短い間は、前回のファイルが残る。
- `OCICOMPOSE_USER=4294967295` が、サービスの起動後に 126 で失敗した。`rootfs.ParseUser` でエラーにし、起動時に 2 で終わるようにした。`ParseUser` を共有するので、サービスの `user` でも同じ値がエラーになる。
- `docker commit` が `OCICOMPOSE_USER` をイメージに引き継ぐことを書いていなかった。docs/design.md に、値を空にする方法を加えた。

### 検証

- `make check` にあたる `go vet ./...`、`golangci-lint run`、`go test -race ./...`：成功した。
- E2E テスト：`make build` のあと、`make e2e` と同じビルドタグとホスト用 CLI で、テストを 3 つのグループに分けて同時に実行し、10 個すべてが成功した。時間を縮めるために分けたので、`make e2e` のコマンドそのものは実行していない。
- `main`（0018 の完了後、`8a671f7`）の上に rebase したあと：上の 2 つをやり直し、`TestPull` を加えた E2E テスト 11 個を含めてすべて成功した。衝突したのは CHANGELOG.md、CODEBASE.md、docs/design.md の、両方が書き足した箇所だけである。次の手動の確認はやり直していない。
- 手動で次のことを確かめた。
  - コンテナを `docker restart` しても、`ocicompose` のエントリーは 1 行のままである。
  - uid 4242 で起動したコンテナを `docker commit` し、uid 5000 で起動すると、エントリーが uid 5000 の 1 行に置き換わり、ホームディレクトリの所有者も変わる。`OCICOMPOSE_USER` を空にして起動すると、エントリーが消え、`runner` で動く。`-e` も `--change` も付けずに commit と起動をすると、commit 前の uid 4242 で動く。
  - uid 12345、gid 12346 が所有する 0700 のディレクトリを bind mount し、`OCICOMPOSE_USER=12345:12346` で起動すると、ファイルを作れ、ホストから見た所有者も 12345:12346 になる。指定しなければ作れない。E2E テストを root で実行したので、`TestRunnerUser` の所有者の照合は uid 0 でしか行っていない。

実行した環境は次のとおりである。

- ホスト：Ubuntu 24.04.5 LTS（クラウドのコンテナ、Linux 6.18）、x86_64
- Docker：Docker Engine 29.10.2（linux/amd64）
- Go：go1.27.5 linux/amd64

macOS では実行していない。

### PR とマージコミット

- PR: https://github.com/Yasushi/ocicompose/pull/32
- マージコミット: `cfe7da0` (`0019 テストコマンドのユーザーを OCICOMPOSE_USER で上書きできるようにする (#32)`)
