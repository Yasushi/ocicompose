// ocicompose はホスト用 CLI である。
//
// compose ファイルに書いた複数の OCI イメージを 1 つの統合イメージにまとめる。
// build サブコマンドで統合イメージを組み立て、version サブコマンドでバージョンを、
// info サブコマンドで不具合の報告に要る情報を表示する。
package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/Yasushi/ocicompose/internal/version"
)

// 終了コードは docs/design.md の「終了コード」の表に従う。
const (
	// exitOK は正常終了を示す。
	exitOK = 0
	// exitFailure は、取得、平坦化、書き出し、docker コマンドの失敗と、シグナルによる中断を示す。
	exitFailure = 1
	// exitUsage は compose ファイルや引数の誤りを示す。
	exitUsage = 2
)

// usageError は、compose ファイルか引数の誤りを示すエラーである。build は終了コード 2 で終える。
// 引数の解析（build.go）、サービスの起動設定の合成（service.go）、runner イメージの検査（runner.go）が返すので、ここに置く。
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// isUsageError は、err が usageError を含むかどうかを返す。
func isUsageError(err error) bool {
	_, ok := errors.AsType[usageError](err)
	return ok
}

// usage は引数の誤りやヘルプの要求に対して表示する使い方である。
const usage = `Usage:
  ` + buildSynopsis + `
  ocicompose info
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
	case "build":
		return runBuild(args[1:], stdout, stderr)
	case "info":
		return runInfo(args[1:], stdout, stderr)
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
