// ocicompose-init はイメージ内用バイナリである。
//
// 統合イメージには /.ocicompose/ocicompose の名前で置き、PID 1 として動かす。
// 現時点では version サブコマンドだけを実装している。
// init、wait、run、exec の各サブコマンドは docs/design.md に従って追加する。
//
// このバイナリはホスト用 CLI に埋め込んで配布するので、利用者が直接インストールすることはない。
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/Yasushi/ocicompose/internal/version"
)

// 終了コードは docs/design.md の「終了コード」の表に従う。
const (
	// exitOK は正常終了を示す。
	exitOK = 0
	// exitUsage は引数の誤りを示す。
	exitUsage = 2
)

// usage は引数の誤りやヘルプの要求に対して表示する使い方である。
// 統合イメージの中での名前に合わせ、コマンド名は ocicompose と表示する。
const usage = `Usage:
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
