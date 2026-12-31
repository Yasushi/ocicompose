package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Yasushi/ocicompose/internal/version"
)

// TestRun は、サブコマンドの振り分けと終了コード、出力先を確かめる。
func TestRun(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string // 標準出力に含まれるべき文字列。空なら標準出力が空であることを確かめる
		wantStderr string // 標準エラー出力に含まれるべき文字列。空なら標準エラー出力が空であることを確かめる
	}{
		// version はバージョン文字列を標準出力に出して正常終了する。
		{name: "version", args: []string{"version"}, wantCode: exitOK, wantStdout: version.String() + "\n"},
		// version に余分な引数を渡すと、引数の誤りとして終了コード 2 で終わる。
		{name: "version に余分な引数", args: []string{"version", "x"}, wantCode: exitUsage, wantStderr: "unexpected arguments"},
		// 引数なしは、引数の誤りとして使い方を標準エラー出力に出す。
		{name: "引数なし", args: nil, wantCode: exitUsage, wantStderr: "Usage:"},
		// ヘルプの要求は、使い方を標準出力に出して正常終了する。
		{name: "ヘルプ", args: []string{"--help"}, wantCode: exitOK, wantStdout: "Usage:"},
		// run、wait、exec の引数の誤りは、終了コード 2 で終わる。OS に依存せず、services.json も読まない。
		{name: "run にコマンドなし", args: []string{"run", "--"}, wantCode: exitUsage, wantStderr: "ocicompose run: invalid arguments: no command specified"},
		{name: "run に解析できない --timeout", args: []string{"run", "--timeout", "soon", "--", "true"}, wantCode: exitUsage, wantStderr: "ocicompose run: invalid arguments"},
		{name: "run に 0s の --timeout", args: []string{"run", "--timeout", "0s", "--", "true"}, wantCode: exitUsage, wantStderr: "--timeout must be positive"},
		{name: "wait に余分な引数", args: []string{"wait", "extra"}, wantCode: exitUsage, wantStderr: "ocicompose wait: invalid arguments: unexpected arguments"},
		{name: "wait に負の --timeout", args: []string{"wait", "--timeout", "-1s"}, wantCode: exitUsage, wantStderr: "--timeout must be positive"},
		{name: "exec に引数なし", args: []string{"exec"}, wantCode: exitUsage, wantStderr: "ocicompose exec: invalid arguments"},
		{name: "exec にコマンドなし", args: []string{"exec", "db"}, wantCode: exitUsage, wantStderr: "ocicompose exec: invalid arguments"},
		// init は、統合イメージの外では services.json がないか Linux でないので、終了コード 1 で終わる。
		// ログは [ocicompose] を先頭に付けて標準エラー出力に書く。
		{name: "統合イメージの外の init", args: []string{"init", "--"}, wantCode: exitFailure, wantStderr: "[ocicompose] "},
		// 未知のサブコマンドは、引数の誤りとして終了コード 2 で終わる。
		{name: "未知のサブコマンド", args: []string{"nope"}, wantCode: exitUsage, wantStderr: "unknown command"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tc.args, &stdout, &stderr)
			if code != tc.wantCode {
				t.Errorf("終了コードが %d、期待値は %d", code, tc.wantCode)
			}
			checkOutput(t, "標準出力", stdout.String(), tc.wantStdout)
			checkOutput(t, "標準エラー出力", stderr.String(), tc.wantStderr)
		})
	}
}

// checkOutput は、出力 got が want を含むこと（want が空なら got も空であること）を確かめる。
func checkOutput(t *testing.T, label, got, want string) {
	t.Helper()
	if want == "" {
		if got != "" {
			t.Errorf("%sが空であることを期待したが、%q が出力された", label, got)
		}
		return
	}
	if !strings.Contains(got, want) {
		t.Errorf("%sに %q が含まれていない: %q", label, want, got)
	}
}
