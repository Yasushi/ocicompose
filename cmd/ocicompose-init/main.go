// ocicompose-init はイメージ内用バイナリである。
//
// 統合イメージには /.ocicompose/ocicompose の名前で置き、/oc にそれへのシンボリックリンク（spec.LinkPath）を置く。
// サブコマンドは引数だけで振り分け、呼び出したときの名前には依らないので、docker exec では /oc run -- cmd... のように短いパスでも呼べる。
// init サブコマンドは統合イメージの ENTRYPOINT から PID 1 として起動する。
// 次のサブコマンドを実装している。
//
//   - init：PID 1 として、サービスを起動し、ヘルスチェックで準備完了を判定して、テストコマンドを run 経由で実行する
//   - run：テストコマンドを、ケーパビリティを落とし、指定のユーザーに切り替えて、runner の rootfs で実行する
//   - wait：準備完了まで待つ
//   - exec：サービスの rootfs の中で、root のままケーパビリティを保ってコマンドを実行する。デバッグ用であり、テストコマンドに使わせない
//   - version：バージョン文字列を表示する
//
// init の処理の本体は internal/supervisor に、run、wait、exec の処理の本体は internal/runner にある。
//
// このバイナリはホスト用 CLI に埋め込んで配布するので、利用者が直接インストールすることはない。
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/Yasushi/ocicompose/internal/runner"
	"github.com/Yasushi/ocicompose/internal/supervisor"
	"github.com/Yasushi/ocicompose/internal/version"
)

// 終了コードは docs/design.md の「終了コード」の表に従う。
const (
	// exitOK は正常終了を示す。
	exitOK = 0
	// exitFailure は、引数の誤り以外の失敗を示す。init、run、wait、exec の失敗の終了コードは
	// internal/supervisor と internal/runner が決めるので、ここでは使わず、テストが期待値に使う。
	exitFailure = 1
	// exitUsage は引数の誤りを示す。
	exitUsage = 2
)

// usage は引数の誤りやヘルプの要求に対して表示する使い方である。
// 統合イメージの中での名前に合わせ、コマンド名は ocicompose と表示する。
const usage = `Usage:
  ocicompose init -- [cmd...]                         start services and run cmd when ready (PID 1)
  ocicompose wait [--timeout 3m]                      wait for services to be ready
  ocicompose run [--no-wait] [--timeout 3m] -- cmd... run a command with dropped privileges
  ocicompose exec <service> cmd...                    run a command in a service rootfs as root
                                                      (debug only; do not use for test commands)
  ocicompose version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run はサブコマンドを振り分けて実行し、終了コードを返す。
// テストから呼べるように、引数と出力先を受け取り、os.Exit を呼ばない。
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "init":
		return supervisor.Run(args[1:], stdout, stderr)
	case "run":
		return runner.Run(args[1:], stderr)
	case "wait":
		return runner.Wait(args[1:], stderr)
	case "exec":
		return runner.Exec(args[1:], stderr)
	case "version":
		if len(args) > 1 {
			fmt.Fprintf(stderr, "version: unexpected arguments: %q\n", args[1:])
			return exitUsage
		}
		fmt.Fprintln(stdout, version.String())
		return exitOK
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "unknown command: %q\n", args[0])
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
}
