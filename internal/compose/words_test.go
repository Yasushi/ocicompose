package compose

import (
	"errors"
	"reflect"
	"testing"
)

// TestSplitWords は、単語分割が POSIX sh の引用符とバックスラッシュの規則に従うことを確かめる。
// compose ファイルに書くと、YAML の側でもバックスラッシュや引用符が解釈されて読みにくくなるので、ここでは Go の文字列を直接渡す。
func TestSplitWords(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "空の文字列は長さ 0 のスライス", in: "", want: []string{}},
		{name: "空白だけの文字列は長さ 0 のスライス", in: " \t\n ", want: []string{}},
		{name: "空白で区切る", in: "a  b\tc\nd", want: []string{"a", "b", "c", "d"}},
		{name: "シングルクォートの中は文字どおり", in: `'a \ "b" $c'`, want: []string{`a \ "b" $c`}},
		{name: "ダブルクォートの中のエスケープ", in: `"\$ \` + "`" + ` \" \\"`, want: []string{"$ ` \" \\"}},
		{name: "ダブルクォートの中のほかの文字の前のバックスラッシュは残る", in: `"\a\n"`, want: []string{`\a\n`}},
		{name: "ダブルクォートの中の行の継続", in: "\"a\\\nb\"", want: []string{"ab"}},
		{name: "引用符の外のバックスラッシュ", in: `a\ b \"c \\`, want: []string{"a b", `"c`, `\`}},
		{name: "引用符の外の行の継続", in: "a\\\nb c", want: []string{"ab", "c"}},
		{name: "空の引用符は空文字列の単語", in: `"" ''`, want: []string{"", ""}},
		{name: "引用符を単語の途中でつなぐ", in: `a'b c'"d e"f`, want: []string{"ab cd ef"}},
		{name: "変数展開とグロブは行わない", in: `$HOME * $(id)`, want: []string{"$HOME", "*", "$(id)"}},
		{name: "シングルクォートの中のバックスラッシュは閉じる引用符をエスケープしない", in: `'a\'b`, want: []string{`a\b`}},
		{name: "複数バイトの文字", in: `日本 "語 です"`, want: []string{"日本", "語 です"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := splitWords(tt.in)
			if err != nil {
				t.Fatalf("エラーになった: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("単語の並びが期待と異なる:\n got: %q\nwant: %q", got, tt.want)
			}
		})
	}
}

// TestSplitWordsErrors は、閉じていない引用符と末尾のバックスラッシュをエラーにすることを確かめる。
func TestSplitWordsErrors(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want error
	}{
		{name: "閉じていないシングルクォート", in: `a 'b`, want: errUnterminatedSingleQuote},
		{name: "閉じていないダブルクォート", in: `a "b`, want: errUnterminatedDoubleQuote},
		{name: "ダブルクォートの中の末尾のバックスラッシュ", in: `"b\`, want: errUnterminatedDoubleQuote},
		{name: "末尾のバックスラッシュ", in: `a \`, want: errTrailingBackslash},
		{name: "シングルクォートの中のバックスラッシュの後で閉じていない", in: `'a\'b'`, want: errUnterminatedSingleQuote},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := splitWords(tt.in)
			if !errors.Is(err, tt.want) {
				t.Errorf("エラーが期待と異なる: got %v (結果 %q), want %v", err, got, tt.want)
			}
		})
	}
}
