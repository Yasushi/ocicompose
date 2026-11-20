# chroot 先での PATH とユーザーの解決を internal/rootfs に実装する

- Priority: High
- Created: 2026-11-16
- Completed: 2026-11-20
- Model: Opus 5.5
- Branch: feature/add-rootfs-resolve
- Polished: 2026-11-18

## 関連 issue

この issue に前提となる issue はない。
次の issue が、この issue の関数を使う。

- `0007`（open）: init が、サービスの rootfs（`/svc/<サービス名>`）でコマンドとユーザーを解決してから chroot して起動する。
- `0008`（open）: `run` が runner の rootfs（`/`）で、`exec` がサービスの rootfs で、コマンドとユーザーを解決する。コマンドが見つからない場合の終了コード 127 を、ほかの失敗の 126 と区別する。
- `0019`（open）: init が、指定された uid が runner の `/etc/passwd` にあるかどうかで、`ocicompose` のエントリーを追加するかを決める。
- `0020`（open）: build が、runner イメージのレイヤーから読んだ `/etc/passwd` で、`x-ocicompose.user` の名前を検査する。この時点では rootfs はファイルシステム上に展開されていない。

## 目的

サービスとテストコマンドは、それぞれ別の rootfs の上で動く。
サービスは統合イメージの `/svc/<サービス名>` に chroot して動き、テストコマンドは runner の rootfs（統合イメージの `/`）で動く（docs/design.md の「用語」）。
コマンドの PATH 探索と、compose の `user` や `x-ocicompose.user` の値からの uid と gid の決定は、chroot する前の init が、chroot 先の rootfs の中のファイルを読んで行う必要がある。
ホストの（統合イメージの）`/etc/passwd` や `PATH` で解決すると、サービスのイメージにあるユーザーやコマンドを引けないからである。

この issue では、rootfs のパスを起点に PATH とユーザーを解決する処理を `internal/rootfs` に実装する。
docs/design.md の「リポジトリの構成」で `internal/rootfs` に割り当てた役割（chroot 先での PATH の解決、ユーザーの解決）が対象である。

## 優先度根拠

init（0007）と run（0008）が、どちらもコマンドとユーザーの解決を必要とする。
この issue が完了しないと、統合イメージでサービスもテストコマンドも起動できない。

## 現状

### リポジトリのコード

- `internal/rootfs` は存在しない。
- `internal/spec.Service` は、サービスの rootfs の位置を `Root`（例：`/svc/db`）、環境変数を `Env`（`KEY=VALUE` の配列）、ユーザーを `User`（文字列）で持つ。`internal/spec.Runner` は、テストコマンドのユーザーを `User`（文字列。空なら root）で持つ。
- docs/design.md の「runner イメージ」の要件の表は、`x-ocicompose.user` を名前で指定した場合は runner の `/etc/passwd` にそのユーザーが必要で、数値の uid と gid なら不要としている。
- docs/design.md の「テストと CI」は、PATH とユーザーの解決を、macOS と Linux で実行する単体テストの対象としている。

### 試作の実装と、そのまま移せない点

試作（リポジトリには含めていない）は、Linux 専用のファイルに次の処理を実装していた。

- PATH の探索：コマンド名に `/` を含めば、そのまま返す。含まなければ、環境変数 `PATH`（空なら `/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin`）の各ディレクトリについて、rootfs の中でシンボリックリンクを解決し、通常のファイルで実行ビットのどれかが立っていれば、そのディレクトリとコマンド名をつないだパス（シンボリックリンクを解決する前のもの）を返す。見つからなければ、`not found in PATH inside <root>` のエラーを返す。
- シンボリックリンクの解決：パスを先頭から 1 要素ずつたどり、各要素を `os.Lstat` で調べる。シンボリックリンクなら `os.Readlink` で読み、絶対パスのリンク先は rootfs の `/` から、相対パスのリンク先はリンクのあるディレクトリからたどり直す。`..` は rootfs の `/` より上へ出ない。シンボリックリンクを 40 回より多くたどると、エラーにする。
- ユーザーの解決：`name`、`uid`、`name:group`、`uid:gid` の形を受け付ける。空文字列、`root`、`0` は、ファイルを読まずに root（ホームディレクトリ `/root`）として扱う。それ以外は、rootfs の `/etc/passwd` で名前か uid が一致する最初の行から uid、gid、ホームディレクトリを取る。一致する行がなく、指定が数値なら、uid と gid の両方をその数値にする。グループを指定した場合は `/etc/group` で名前か gid が一致する行から gid を取り、なければ数値として解釈する。補助グループは、`/etc/group` の 4 番目のフィールド（メンバーの一覧）にユーザー名を含む行の gid とする。結果は `syscall.Credential` とホームディレクトリで返す。
- `/etc/passwd` と `/etc/group` の読み込み：ファイルが読めなければ、空として扱う。空行と `#` で始まる行を飛ばし、各行を `:` で分割する。

この実装には、次の不具合がある。

- `/etc/passwd` と `/etc/group` の uid と gid のフィールドを、変換の失敗を無視して数値にしている。数値でないフィールドは 0（root）になる。
- `/etc/passwd` と `/etc/group` を、rootfs のパスに `etc/passwd` をつないだだけのパスで開いている。`/etc/passwd` が絶対パスのシンボリックリンクであれば、rootfs の外（統合イメージの `/etc/passwd`）を読む。
- `syscall.Credential` を返すので、Linux 以外ではビルドできず、macOS で単体テストを実行できない。
- 数値の uid が `/etc/passwd` にない場合に、gid を uid と同じ値にしている。Docker は、この場合の gid を 0 にする。Docker デーモン（moby の `daemon/oci_linux.go` の `getUser`）は、`github.com/moby/sys/user` の `GetExecUserPath` を既定値なし（`defaults` が `nil`）で呼び、`/etc/passwd` に一致する行がなければ uid だけを指定の値にし、gid は既定値の 0 のままにする。

## 設計方針

### パッケージと公開する関数

`internal/rootfs` に、次の型と関数を置く。
Linux 固有の型（`syscall.Credential` など）とビルドタグを使わず、macOS でもビルドとテストができるようにする。

```go
// ErrNotFound は、PATH の探索でコマンドが見つからなかったことを表す。
var ErrNotFound = errors.New("executable file not found in PATH")

// User は解決したユーザーである。
type User struct {
	UID    uint32
	GID    uint32
	Groups []uint32 // 補助グループの gid。/etc/group の出現順で、重複を除く
	Name   string   // /etc/passwd のエントリーの名前。エントリーがなければ空
	Home   string   // /etc/passwd のエントリーのホームディレクトリ。エントリーがなければ空
}

// Resolve は、root を / とみなして p のシンボリックリンクをすべて解決し、root の中の絶対パスを返す。
func Resolve(root, p string) (string, error)

// LookPath は、root の中で pathEnv に従って file を探し、root の中の絶対パスを返す。
func LookPath(root, file, pathEnv string) (string, error)

// LookupUser は、root の /etc/passwd と /etc/group で spec を解決する。
func LookupUser(root, spec string) (User, error)

// ParseUser は、/etc/passwd と /etc/group の内容で spec を解決する。
func ParseUser(spec string, passwd, group []byte) (User, error)
```

- `ParseUser` を `LookupUser` と分けて公開するのは、0020 がファイルシステム上の rootfs ではなく、イメージのレイヤーから読んだ `/etc/passwd` の内容で解決するためである。`LookupUser` は、ファイルを読んで `ParseUser` を呼ぶだけにする。
- `Name` が空であることを、`/etc/passwd` にエントリーがなかったことの判定に使う。0019 が `ocicompose` のエントリーを追加するかどうかの判定に使う。
- エラーメッセージは英語にし、対象の値（rootfs のパス、指定、ファイル名と行番号）を含める。

### シンボリックリンクの解決（`Resolve`）

- 試作の手順を移す。パスを先頭から 1 要素ずつたどり、シンボリックリンクなら、絶対パスのリンク先は rootfs の `/` から、相対パスのリンク先はリンクのあるディレクトリからたどり直す。
- `..` は rootfs の `/` より上へ出さない。rootfs の `/` で `..` をたどった結果は `/` とする。
- シンボリックリンクを 40 回（Linux の `MAXSYMLINKS`）より多くたどったら、エラーにする。
- 途中の要素が存在しなければ、`os.Lstat` のエラーを包んで返す。最後の要素が存在しない場合もエラーにする。
- 返すパスは rootfs の中の絶対パス（`/` で始まる）である。ホストのパスは `filepath.Join(root, 返り値)` で得る。

### PATH の探索（`LookPath`）

- `file` が空なら、エラーにする。
- `file` が `/` を含めば、探索せずにそのまま返す。存在の確認は、実行する側（0007、0008）に任せる。
- `pathEnv` が空なら、`/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin` を使う。この値は Docker がコンテナに設定する既定の `PATH` と同じである。
- `pathEnv` を `:` で分割し、先頭から順に調べる。空の要素と、`/` で始まらない要素は飛ばす。chroot 先の作業ディレクトリが init の作業ディレクトリと一致する保証がなく、相対パスを解決する基準が決まらないからである。
- 各ディレクトリについて、ディレクトリとコマンド名をつないだパスを `Resolve` で解決し、通常のファイルで実行ビット（所有者、グループ、その他のどれか）が立っていれば、ディレクトリとコマンド名をつないだパスを返す。返すのはシンボリックリンクを解決する前のパスである。シェルと Go の `exec.LookPath` も、解決する前のパスを返す。
- 各候補での `Resolve` の失敗と `os.Stat` の失敗は、その候補を飛ばす理由として扱い、次の候補へ進む。
- どの候補も該当しなければ、`ErrNotFound` を `%w` で包み、コマンド名と rootfs のパスを含めたエラーを返す。0008 は `errors.Is(err, rootfs.ErrNotFound)` で終了コード 127 を選ぶ。

### ユーザーの解決（`ParseUser`、`LookupUser`）

指定の形：

- 受け付ける形は `user` と `user:group` である。`user` と `group` は、それぞれ名前か 10 進の数値である。
- 空文字列は `0` と同じに扱う。`internal/spec.Runner.User` は、空を root と定めている。
- `:` を 2 つ以上含む指定、`user` か `group` が空の指定（`:1000`、`1000:`）は、エラーにする。
- `0` 以上 `4294967295` 以下の 10 進の数字だけからなる値を数値として扱い、それ以外を名前として扱う。この範囲を超える数字の列はエラーにする。

uid と gid の決定：

- `user` が数値なら、`/etc/passwd` で uid が一致する最初の行を探す。名前なら、名前が一致する最初の行を探す。
- 行が見つかれば、その行の uid、gid、名前、ホームディレクトリを使う。
- 行が見つからず、`user` が数値なら、uid をその数値、gid を 0、名前とホームディレクトリを空にする。gid を 0 にするのは、Docker の `--user` と同じ結果にするためである（現状の「試作の実装と、そのまま移せない点」を参照）。
- 行が見つからず、`user` が名前なら、エラーにする。
- `group` があれば、`group` が数値なら `/etc/group` で gid が一致する行を、名前なら名前が一致する行を探す。行があればその gid を、数値で行がなければその数値を使い、名前で行がなければエラーにする。`group` の gid は、`/etc/passwd` の gid より優先する。
- 補助グループは、名前が空でなければ、`/etc/group` の 4 番目のフィールド（`,` 区切りのメンバーの一覧）にその名前を含む行の gid とする。主グループの gid と同じ値も、そのまま含める。

ファイルの読み方：

- `LookupUser` は、`Resolve(root, "/etc/passwd")` と `Resolve(root, "/etc/group")` で解決したパスを読む。シンボリックリンクが rootfs の外を指すことはない。
- `Resolve` か読み込みのエラーが `errors.Is(err, fs.ErrNotExist)` を満たす（ファイルが存在しない）場合は、内容を空として扱う。distroless のように `/etc/passwd` を持たないイメージでも、数値の指定なら動かせるようにするためである。それ以外の読み込みの失敗は、エラーにする。
- 空行と `#` で始まる行は飛ばす。
- フィールドの数が足りない行（`/etc/passwd` は 7 未満、`/etc/group` は 3 未満）は、照合の対象から外す。形式の誤った 1 行のために、ほかの行のユーザーまで解決できなくなるのを避けるためである。`/etc/group` の 4 番目のフィールドがない行は、メンバーなしとして扱う。
- 照合に使った行の uid と gid のフィールドが 10 進の数値でなければ、ファイル名と行番号を含めたエラーにする。0 として扱わない。照合に使わなかった行のフィールドは検査しない。

## テスト方針

単体テストで確かめる。
rootfs の断片は、各テストの中で `t.TempDir()` の下にファイル、ディレクトリ、シンボリックリンクを作って用意する。
`testdata/` に置かないのは、rootfs の外を指す絶対パスのシンボリックリンクと実行ビットを、リポジトリに置かずに済ませるためである。
モックとスタブは使わない。

`Resolve`：

- 通常のパス、相対パスのシンボリックリンク、絶対パスのシンボリックリンク、途中のディレクトリのシンボリックリンクを解決できる。
- 絶対パスのリンク先（例：`/etc/passwd` を指す `etc/passwd`）を、ホストではなく rootfs の中で解決する。
- `..` を多く含むリンク先（例：`../../../../etc`）が rootfs の `/` で止まる。
- シンボリックリンクの循環で、エラーになる。
- 存在しないパスで、エラーになる。

`LookPath`：

- `PATH` の先頭のディレクトリにあるコマンドを優先する。
- 実行ビットのないファイル、ディレクトリ、壊れたシンボリックリンクを飛ばして、後ろのディレクトリのコマンドを返す。
- シンボリックリンクのコマンドで、解決する前のパスを返す。
- `pathEnv` が空のときに、既定の `PATH` で探す。
- 空の要素と相対パスの要素を飛ばす。
- `/` を含むコマンド名を、そのまま返す。
- 見つからない場合のエラーが `errors.Is(err, ErrNotFound)` を満たす。

`ParseUser` と `LookupUser`：

- 名前、uid、`name:group`、`uid:gid`、`name:gid`、`uid:group` を解決する。
- 空文字列で、uid 0 の行の値を返す。
- `/etc/passwd` にない数値の uid で、gid 0、名前とホームディレクトリが空になる。
- `/etc/passwd` にない名前と、`/etc/group` にないグループ名で、エラーになる。
- 補助グループを、`/etc/group` のメンバーの一覧から集める。
- 照合に使った行の uid か gid が数値でない場合に、エラーになる。
- `:` を 2 つ以上含む指定、片側が空の指定、範囲を超える数値で、エラーになる。
- `/etc/passwd` がない rootfs で、数値の指定を解決できる。
- `/etc/passwd` が rootfs の外を指す絶対パスのシンボリックリンクでも、rootfs の中のファイルを読む。

## 完了条件

- `internal/rootfs` に、設計方針のとおりの `ErrNotFound`、`User`、`Resolve`、`LookPath`、`LookupUser`、`ParseUser` がある。
- テスト方針の単体テストがあり、`make check` が通る。macOS と Linux のどちらか一方（作業した環境）で通ればよい。
- `make check` を実行した環境（ホストの OS とアーキテクチャ）を `## 解決方法` に書いている。
- `CODEBASE.md` の「コードの配置」の表に `internal/rootfs/` を加えている。
- `CHANGELOG.md` の `## develop` の ADD に、chroot 先の rootfs での PATH とユーザーの解決を `internal/rootfs` に実装した旨のエントリがある。

## 解決方法

`internal/rootfs` に、設計方針のとおり `ErrNotFound`、`User`、`Resolve`、`LookPath`、`LookupUser`、`ParseUser` を実装した。
Linux 固有の型とビルドタグは使っていない。

### 変更したファイル

- `internal/rootfs/rootfs.go`：`ErrNotFound`、`Resolve`、`LookPath`。既定の PATH は公開しない定数 `defaultPath` に置いた。
- `internal/rootfs/user.go`：`User`、`LookupUser`、`ParseUser`。`/etc/passwd` と `/etc/group` の各行は、末尾の `\r` を除いてから照合する。
- `internal/rootfs/rootfs_test.go`、`internal/rootfs/user_test.go`：テスト方針の各項目の単体テスト。テスト方針にない次の場合も確かめている。
  - シンボリックリンクを 40 回までたどれ、41 回目でエラーになる。
  - CRLF の改行の行を照合できる。
  - 補助グループの照合に使った `/etc/group` の行の gid が数値でない場合に、エラーになる。
  - `/etc/passwd` がディレクトリで読めない場合に、エラーになる。
  - 空のコマンド名のエラーが `ErrNotFound` を満たさない。
- `CODEBASE.md`：「コードの配置」の表に `internal/rootfs/` を加えた。
- `CHANGELOG.md`：`## develop` の ADD にエントリを加えた。

テストデータの `/etc/passwd` の形式の文字列は gosec の G101 に該当するため、理由を書いた `nolint` を付けた。

### 検証

`make check`（`go vet`、`golangci-lint run`、`go test -race ./...`）が通った。
実行した環境は macOS（Darwin arm64）である。Linux では実行していない。

### コミットと PR

- 実装のコミット：`0a8bc41`（ブランチ `feature/add-rootfs-resolve`）
- PR：#8（https://github.com/Yasushi/ocicompose/pull/8）
- マージコミット：`8a6663c`（`main` への squash merge）
