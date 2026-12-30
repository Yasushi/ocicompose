package main

import (
	"bytes"
	"slices"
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
		// info に余分な引数を渡すと、情報を集めずに終了コード 2 で終わる。
		{name: "info に余分な引数", args: []string{"info", "x"}, wantCode: exitUsage, wantStderr: "info: unexpected arguments"},
		// 引数なしは、引数の誤りとして使い方を標準エラー出力に出す。
		{name: "引数なし", args: nil, wantCode: exitUsage, wantStderr: "Usage:"},
		// ヘルプの要求は、使い方を標準出力に出して正常終了する。
		{name: "ヘルプ", args: []string{"--help"}, wantCode: exitOK, wantStdout: "Usage:"},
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

// TestUsageListsBuildOptions は、build のすべてのオプションが、全体の使い方と build の使い方の書式の行に載ることを確かめる。
// オプションの一覧には buildUsage の Options の節を使う。
// 節にオプションを加えて書式の行に加え忘れると、このテストが失敗する。
func TestUsageListsBuildOptions(t *testing.T) {
	// Options の節だけを取り出す。
	_, rest, ok := strings.Cut(buildUsage, "\nOptions:\n")
	if !ok {
		t.Fatal("buildUsage に Options の節がない")
	}
	section, _, ok := strings.Cut(rest, "\n\n")
	if !ok {
		t.Fatal("buildUsage の Options の節の終わりが見つからない")
	}

	// オプションの行は空白 2 つと「-」で始まる。説明の続きの行は字下げが深いので、一致しない。
	var options []string
	for line := range strings.Lines(section) {
		if strings.HasPrefix(line, "  -") {
			options = append(options, strings.Fields(line)[0])
		}
	}
	if len(options) == 0 {
		t.Fatal("buildUsage の Options の節にオプションがない")
	}

	// 利用者が見る出力で確かめるため、定数ではなく run の出力から書式の行を取り出す。
	for _, args := range [][]string{{"--help"}, {"build", "--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != exitOK {
				t.Fatalf("終了コードが %d、期待値は %d", code, exitOK)
			}
			var synopsis string
			for line := range strings.Lines(stdout.String()) {
				if strings.HasPrefix(line, "  ocicompose build ") {
					synopsis = line
				}
			}
			if synopsis == "" {
				t.Fatalf("build の書式の行がない: %q", stdout.String())
			}
			// 「-t」が「--strict」の一部に一致しないように、書式の記号を除いて語の単位で比べる。
			words := strings.FieldsFunc(synopsis, func(r rune) bool {
				return strings.ContainsRune(" []()|.\n", r)
			})
			for _, option := range options {
				if !slices.Contains(words, option) {
					t.Errorf("build の書式の行に %s がない: %q", option, synopsis)
				}
			}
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
