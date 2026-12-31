package compose

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// このファイルは env_file の解析のテストである。
// .env の書式と raw の書式の期待値には、0012 の「解決方法」で docker compose v5.7.1 が返した値を使う。
// 解析器（parseDotenv、parseRawEnv）と --interpolate なしの Load は変数を展開しないので、
// docker compose が展開した値ではなく、展開する前の値と、展開の対象かどうか（Expand）を期待値にする。
// 展開の対象かどうかは、docker compose が展開した値（0012 の出力 A から E）と照らして決めている。
// 展開した値が docker compose と一致することは、interpolate_test.go の TestLoadInterpolateEnvFileCompat で確かめる。

// formatEnvFileVar は、失敗の報告のために v を読める形にする。Value の nil と空文字列を区別して書き出す。
func formatEnvFileVar(v EnvFileVar) string {
	value := "(値なし)"
	if v.Value != nil {
		value = "=" + strconv.Quote(*v.Value)
	}
	return v.Name + value + "[expand=" + strconv.FormatBool(v.Expand) + " " + v.File + ":" + strconv.Itoa(v.Line) + "]"
}

// formatEntries は、失敗の報告のために、解析器が返した定義を 1 行に 1 つずつ書き出す。
func formatEntries(es []envEntry) string {
	lines := make([]string, 0, len(es))
	for _, e := range es {
		lines = append(lines, formatEnvFileVar(EnvFileVar{Name: e.name, Value: e.value, Expand: e.expand, Line: e.line}))
	}
	return "\n  " + strings.Join(lines, "\n  ")
}

// ent は、値を持つ定義の期待値を作る。
func ent(name, value string, expand bool, line int) envEntry {
	return envEntry{name: name, value: &value, expand: expand, line: line}
}

// inh は、値なしの定義（= も : も含まない行）の期待値を作る。
func inh(name string, line int) envEntry {
	return envEntry{name: name, line: line}
}

// assertEntries は、解析器が返した定義 got が want と並びを含めて一致することを確かめる。
func assertEntries(t *testing.T, got, want []envEntry) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("解析結果が期待と異なる:\n got:%s\nwant:%s", formatEntries(got), formatEntries(want))
	}
}

// dotenvA は、0012 のディレクトリ A の a.env と同じ中身である。
// 21 行目の " SPACED = val " は前後に空白を持つので、生の文字列リテラルではなく、引用符で囲んだ文字列で書く。
const dotenvA = "# comment line\n" +
	"UNQ=${SHELLVAR}\n" +
	"UNQ2=$SHELLVAR\n" +
	`DQ="${SHELLVAR}"` + "\n" +
	`SQ='${SHELLVAR}'` + "\n" +
	"DEF=${UNSET_VAR:-dflt}\n" +
	"DEFDASH=${EMPTY_SHELL-dflt}\n" +
	"DEFCOLON=${EMPTY_SHELL:-dflt}\n" +
	"DOLLAR=a$$b\n" +
	"DOLLARSQ='a$$b'\n" +
	"DOTENVREF=${DOTENV_ONLY}\n" +
	"PREV=first\n" +
	"REFPREV=${PREV}-x\n" +
	"REFENV=${OVR}\n" +
	"INH_SHELL\n" +
	"INH_UNSET\n" +
	"INH_DOTENV\n" +
	"INH_EMPTY_SHELL\n" +
	"EMPTYV=\n" +
	"export EXPORTED=yes\n" +
	" SPACED = val \n" +
	"INLINE=val # comment\n" +
	"NOINLINE=val# not\n" +
	`DQINLINE="val # not" # comment` + "\n" +
	`DQESC="a\tb\nc"` + "\n" +
	`SQESC='a\tb'` + "\n" +
	`UNQESC=a\tb` + "\n" +
	`SQQUOTE='Let\'s go'` + "\n" +
	"MULTI=\"line1\n" +
	"line2\"\n" +
	"DUP=one\n" +
	"DUP=two\n" +
	"INFILE_DUP=a\n" +
	"OVR=from-env-file\n" +
	"NULLOVR=from-env-file\n"

// dotenvAWant は、dotenvA の解析結果の期待値である。
var dotenvAWant = []envEntry{
	// 引用符なしの値と二重引用符の値は、展開の対象として、書いたとおりに残す。
	ent("UNQ", "${SHELLVAR}", true, 2),
	ent("UNQ2", "$SHELLVAR", true, 3),
	ent("DQ", "${SHELLVAR}", true, 4),
	// 一重引用符の値は展開の対象ではない。docker compose も ${SHELLVAR} のまま渡した。
	ent("SQ", "${SHELLVAR}", false, 5),
	ent("DEF", "${UNSET_VAR:-dflt}", true, 6),
	ent("DEFDASH", "${EMPTY_SHELL-dflt}", true, 7),
	ent("DEFCOLON", "${EMPTY_SHELL:-dflt}", true, 8),
	// $$ を $ にするのは展開の処理なので、ここでは $$ のまま残す。docker compose は展開して a$b にした。
	ent("DOLLAR", "a$$b", true, 9),
	ent("DOLLARSQ", "a$$b", false, 10),
	ent("DOTENVREF", "${DOTENV_ONLY}", true, 11),
	ent("PREV", "first", true, 12),
	ent("REFPREV", "${PREV}-x", true, 13),
	ent("REFENV", "${OVR}", true, 14),
	// = を含まない行は値なしの変数である。
	inh("INH_SHELL", 15),
	inh("INH_UNSET", 16),
	inh("INH_DOTENV", 17),
	inh("INH_EMPTY_SHELL", 18),
	// KEY= は空文字列の値であり、値なしの変数とは区別する。
	ent("EMPTYV", "", true, 19),
	// 行頭の export は取り除く。
	ent("EXPORTED", "yes", true, 20),
	// 変数名の前後と = の後ろの空白、値の末尾の空白は取り除く。
	ent("SPACED", "val", true, 21),
	// 空白に続く # から後ろはコメントである。空白を前に置かない # は値の一部である。
	ent("INLINE", "val", true, 22),
	ent("NOINLINE", "val# not", true, 23),
	// 引用符の中の # は値の一部であり、閉じ引用符の後ろのコメントは取り除く。
	ent("DQINLINE", "val # not", true, 24),
	// 二重引用符の中だけエスケープを処理する。
	ent("DQESC", "a\tb\nc", true, 25),
	ent("SQESC", `a\tb`, false, 26),
	ent("UNQESC", `a\tb`, true, 27),
	// 一重引用符の中の \' は ' になる。
	ent("SQQUOTE", "Let's go", false, 28),
	// 引用符で囲んだ値は改行をまたげる。行の番号は定義が始まる行である。
	ent("MULTI", "line1\nline2", true, 29),
	// 同じ名前の定義は 1 つにまとめず、両方を読んだ順に残す。
	ent("DUP", "one", true, 31),
	ent("DUP", "two", true, 32),
	ent("INFILE_DUP", "a", true, 33),
	ent("OVR", "from-env-file", true, 34),
	ent("NULLOVR", "from-env-file", true, 35),
}

// TestParseDotenvCompat は、0012 で docker compose に読ませた .env の書式のファイルを、docker compose と同じく解釈することを確かめる。
func TestParseDotenvCompat(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []envEntry
	}{
		{name: "ディレクトリ A の a.env", src: dotenvA, want: dotenvAWant},
		{
			name: "ディレクトリ B の c.env",
			src: "SHADOW=from-file\n" +
				"REFSHADOW=${SHADOW}\n" +
				"YAMLSTYLE: yaml-value\n" +
				`BSDOLLAR=\$SHELLVAR` + "\n" +
				`DQBSDOLLAR="\$SHELLVAR"` + "\n" +
				"FROMENVFILEOPT=${OPT_ONLY}\n" +
				"DOTENVREF=${DOTENV_ONLY}\n",
			want: []envEntry{
				ent("SHADOW", "from-file", true, 1),
				ent("REFSHADOW", "${SHADOW}", true, 2),
				// = の代わりに : で区切ってもよい。
				ent("YAMLSTYLE", "yaml-value", true, 3),
				// 引用符なしの \$ はエスケープではない。docker compose は \ を残したうえで展開し、\shell-value にした。
				ent("BSDOLLAR", `\$SHELLVAR`, true, 4),
				// 二重引用符の中の \$ は、展開で $ そのものになるように $$ にする。docker compose は $SHELLVAR を渡した。
				ent("DQBSDOLLAR", "$$SHELLVAR", true, 5),
				ent("FROMENVFILEOPT", "${OPT_ONLY}", true, 6),
				ent("DOTENVREF", "${DOTENV_ONLY}", true, 7),
			},
		},
		{
			// 閉じ引用符の後ろは、同じ行に書いた次の定義として読む。# で始まればコメントである。
			name: "ディレクトリ C の e.env",
			src:  "A=\"a\" B=b\nC=\"c\" JUNK\nD=\"d\"# tight comment\n",
			want: []envEntry{
				ent("A", "a", true, 1),
				ent("B", "b", true, 1),
				ent("C", "c", true, 2),
				inh("JUNK", 2),
				ent("D", "d", true, 3),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseDotenv([]byte(tt.src))
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			assertEntries(t, got, tt.want)
		})
	}
}

// TestParseDotenvForms は、0012 で確かめた以外の .env の書式の細部を確かめる。
// 規則は compose-go v2.17.0 の dotenv/parser.go に合わせている。
func TestParseDotenvForms(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []envEntry
	}{
		{name: "空のファイル", src: "", want: nil},
		{name: "空行とコメントだけのファイル", src: "\n  \n# a\n   # b\n\n", want: nil},
		{
			// 1 行目の UTF-8 の BOM は取り除く。
			name: "BOM",
			src:  "\xef\xbb\xbfA=1\n",
			want: []envEntry{ent("A", "1", true, 1)},
		},
		{
			// 改行で終わらない最後の行も読む。= を含まない最後の行は値なしの変数である。
			name: "改行で終わらない最後の行",
			src:  "A=1\nLAST",
			want: []envEntry{ent("A", "1", true, 1), inh("LAST", 2)},
		},
		{
			name: "改行で終わらない最後の行の KEY=",
			src:  "EMPTY=",
			want: []envEntry{ent("EMPTY", "", true, 1)},
		},
		{
			// 行末の \r は、引用符なしの値の末尾の空白として取り除く。値なしの変数の名前にも残らない。
			name: "CRLF",
			src:  "A=1\r\nB\r\nC='x'\r\n",
			want: []envEntry{ent("A", "1", true, 1), inh("B", 2), ent("C", "x", false, 3)},
		},
		{
			// 行頭の空白は読み飛ばす。値なしの変数の後ろの空白も読み飛ばす。
			name: "行頭と行末の空白",
			src:  "   A=1\n\tB  \n",
			want: []envEntry{ent("A", "1", true, 1), inh("B", 2)},
		},
		{
			// = の後ろの空白を読み飛ばした先に引用符があれば、引用符で囲んだ値として読む。
			name: "区切りの後ろの空白と引用符",
			src:  "A=  \"x y\"\nB:  'z'\n",
			want: []envEntry{ent("A", "x y", true, 1), ent("B", "z", false, 2)},
		},
		{
			// 引用符なしの値の途中にある引用符は、値の一部である。最初の = で分けるので、値に = を含んでよい。
			name: "引用符なしの値の途中の引用符と =",
			src:  "A=a\"b'c\nB=x=y:z\n",
			want: []envEntry{ent("A", "a\"b'c", true, 1), ent("B", "x=y:z", true, 2)},
		},
		{
			// export の後ろに空白が続かなければ、変数名の一部である。
			// export だけの行と、export の後ろに空白だけが続く行は、値なしの変数 export である。
			name: "export の扱い",
			src:  "export\tA=1\nexportB=2\nexport.C=3\nexport\nexport  \nexport=v\n",
			want: []envEntry{
				ent("A", "1", true, 1), ent("exportB", "2", true, 2), ent("export.C", "3", true, 3),
				inh("export", 4), inh("export", 5), ent("export", "v", true, 6),
			},
		},
		{
			// 変数名には、文字、数字、_、.、-、[、] を使える。compose-go は ASCII 以外の文字も受け付ける。
			name: "変数名に使える文字",
			src:  "a.b-c_d[0]=1\nÄ1=2\n",
			want: []envEntry{ent("a.b-c_d[0]", "1", true, 1), ent("Ä1", "2", true, 2)},
		},
		{
			// 二重引用符の中のエスケープである。
			//   - \" は "、\\ は \ になる。
			//   - \a、\b、\f、\n、\r、\t、\v は制御文字になる。
			//   - \0 に続く 3 桁の 8 進数は、その文字になる（\0101 は A）。
			//   - それ以外の \ は、そのまま残る（\x は \x）。
			name: "二重引用符の中のエスケープ",
			src:  `A="q\"q \\ \a\b\f\n\r\t\v \0101 \x"` + "\n",
			want: []envEntry{ent("A", "q\"q \\ \a\b\f\n\r\t\v A \\x", true, 1)},
		},
		{
			// \0 に続く桁が 3 つでなければ、compose-go と同じく、\0 を \ に置き換えた文字列が残る。
			name: "二重引用符の中の不完全な 8 進数",
			src:  `A="\0 \01"` + "\n",
			want: []envEntry{ent("A", `\ \1`, true, 1)},
		},
		{
			// 一重引用符の中では \' だけを処理し、ほかの \ はそのまま残る。
			name: "一重引用符の中のエスケープ",
			src:  `A='\n \\ \"'` + "\n",
			want: []envEntry{ent("A", `\n \\ \"`, false, 1)},
		},
		{
			// 閉じ引用符の後ろの空白と改行を読み飛ばし、次の行の定義を読む。
			name: "閉じ引用符の後ろの空白",
			src:  "A='x'   \nB=y\n",
			want: []envEntry{ent("A", "x", false, 1), ent("B", "y", true, 2)},
		},
		{
			// 複数の行にまたがる値のあとの定義は、閉じ引用符のある行より後ろの行の番号になる。
			name: "複数の行にまたがる値のあとの行の番号",
			src:  "A='1\n2\n3'\nB=4\n",
			want: []envEntry{ent("A", "1\n2\n3", false, 1), ent("B", "4", true, 4)},
		},
		{
			// 空白に続く # だけがコメントの始まりである。タブに続く # は値の一部である（compose-go と同じ）。
			name: "タブに続く #",
			src:  "A=v\t#x\n",
			want: []envEntry{ent("A", "v\t#x", true, 1)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseDotenv([]byte(tt.src))
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			assertEntries(t, got, tt.want)
		})
	}
}

// TestParseDotenvErrors は、.env の書式の誤りと、その行の番号を確かめる。
func TestParseDotenvErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{
			// 0012 の err2 と同じ行である。docker compose も line 1 で失敗した。
			name: "変数名に空白を含む",
			src:  "BAD KEY=v\n",
			want: `line 1: variable name must not contain whitespace: "BAD KEY"`,
		},
		{
			name: "変数名にタブを含む",
			src:  "A=1\nBAD\tKEY\n",
			want: `line 2: variable name must not contain whitespace: "BAD\tKEY"`,
		},
		{
			name: "変数名に使えない文字",
			src:  "A=1\n\nB!C=2\n",
			want: `line 3: unexpected character "!" in variable name "B!C=2"`,
		},
		{
			name: "空の変数名",
			src:  "=v\n",
			want: "line 1: variable name must not be empty",
		},
		{
			name: ": の前が空",
			src:  "A=1\n  : v\n",
			want: "line 2: variable name must not be empty",
		},
		{
			// 0012 の err3 と同じ行である。docker compose は line 2 と報告したが、開き引用符のある line 1 を報告する。
			name: "閉じていない引用符",
			src:  "UNTERM=\"abc\n",
			want: `line 1: unterminated quoted value "abc`,
		},
		{
			// 開き引用符のあとに複数の行が続いても、開き引用符のある行を報告する。
			name: "閉じていない引用符の後ろに行が続く",
			src:  "A=1\nB='abc\nC=2\nD=3\n",
			want: `line 2: unterminated quoted value 'abc`,
		},
		{
			// 閉じ引用符の後ろの次の定義の誤りも、その定義が始まる行で報告する。
			name: "閉じ引用符の後ろの誤った定義",
			src:  "A=1\nB=\"b\" C D=1\n",
			want: `line 2: variable name must not contain whitespace: "C D"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseDotenv([]byte(tt.src))
			if err == nil {
				t.Fatalf("エラーにならなかった:%s", formatEntries(got))
			}
			if err.Error() != tt.want {
				t.Errorf("エラーメッセージが期待と異なる:\n got: %s\nwant: %s", err, tt.want)
			}
		})
	}
}

// TestParseRawEnv は、raw の書式の解析を確かめる。
// 規則は docker/cli v29.9.3 の pkg/kvfile/kvfile.go の parseKeyValueFile に合わせている。
func TestParseRawEnv(t *testing.T) {
	// raw の値は展開の対象ではないので、Expand はすべて false である。
	raw := func(name, value string, line int) envEntry { return ent(name, value, false, line) }
	tests := []struct {
		name string
		src  string
		want []envEntry
	}{
		{
			// 0012 のディレクトリ B の raw.env と同じ中身である。docker compose は、引用符も行末のコメントも値の一部として残した。
			name: "ディレクトリ B の raw.env",
			src:  "RAWUNQ=${SHELLVAR}\nRAWDQ=\"quoted $SHELLVAR\"\nRAWCOMMENT=val # comment\nRAWINH\n",
			want: []envEntry{
				raw("RAWUNQ", "${SHELLVAR}", 1),
				raw("RAWDQ", `"quoted $SHELLVAR"`, 2),
				raw("RAWCOMMENT", "val # comment", 3),
				inh("RAWINH", 4),
			},
		},
		{name: "空のファイル", src: "", want: nil},
		{
			// 1 行目の BOM と、行頭の空白を取り除く。# で始まる行と空行は無視する。
			name: "BOM、行頭の空白、コメント、空行",
			src:  "\xef\xbb\xbf  A=1\n\n   # c\n\tB=2\n",
			want: []envEntry{raw("A", "1", 1), raw("B", "2", 4)},
		},
		{
			// 値の末尾の空白は残す。行末の \r は 1 つだけ取り除く。最初の = で分ける。
			name: "値の末尾の空白、CRLF、値の中の =",
			src:  "A=x  \nB=y\r\nC=a=b\nD=\n",
			want: []envEntry{raw("A", "x  ", 1), raw("B", "y", 2), raw("C", "a=b", 3), raw("D", "", 4)},
		},
		{
			// 改行で終わらない最後の行も読む。
			name: "改行で終わらない最後の行",
			src:  "A=1\nB",
			want: []envEntry{raw("A", "1", 1), inh("B", 2)},
		},
		{
			// .env の書式とは異なり、: は区切りではなく、変数名の一部である。
			name: ":",
			src:  "A:1=2\n",
			want: []envEntry{raw("A:1", "2", 1)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRawEnv([]byte(tt.src))
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			assertEntries(t, got, tt.want)
		})
	}
}

// TestParseRawEnvErrors は、raw の書式の誤りと、その行の番号を確かめる。
func TestParseRawEnvErrors(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{name: "UTF-8 として正しくない行", src: "A=1\nB=\xff\n", want: "line 2: invalid UTF-8 bytes"},
		{name: "空の変数名", src: "A=1\n=v\n", want: "line 2: variable name must not be empty"},
		{name: "変数名に空白を含む", src: "BAD KEY=v\n", want: `line 1: variable name must not contain whitespace: "BAD KEY"`},
		{name: "変数名の後ろに空白", src: "KEY =v\n", want: `line 1: variable name must not contain whitespace: "KEY "`},
		{name: "値なしの変数名にタブを含む", src: "A\tB\n", want: `line 1: variable name must not contain whitespace: "A\tB"`},
		// .env の書式とは異なり、export を取り除かないので、変数名 "export B" が空白を含む。docker run --env-file と同じである。
		{name: "export", src: "export B=3\n", want: `line 1: variable name must not contain whitespace: "export B"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRawEnv([]byte(tt.src))
			if err == nil {
				t.Fatalf("エラーにならなかった:%s", formatEntries(got))
			}
			if err.Error() != tt.want {
				t.Errorf("エラーメッセージが期待と異なる:\n got: %s\nwant: %s", err, tt.want)
			}
		})
	}
}

// TestParseEnvFileDeclarations は、env_file の書き方ごとに、Parse が記録する宣言を確かめる。
// Parse はファイルを読まないので、存在しないファイルを宣言してもエラーにならず、EnvFileVars は nil のままである。
func TestParseEnvFileDeclarations(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want []EnvFile
	}{
		{
			// 文字列で書いた場合の KeyPath は、添字のない services.a.env_file である。
			name: "文字列",
			yaml: "services:\n  a:\n    image: x\n    env_file: a.env\n",
			want: []EnvFile{{Path: "a.env", Required: true, Line: 4, Column: 15, KeyPath: "services.a.env_file"}},
		},
		{
			name: "文字列のリスト",
			yaml: "services:\n  a:\n    image: x\n    env_file: [a.env, /abs/b.env]\n",
			want: []EnvFile{
				{Path: "a.env", Required: true, Line: 4, Column: 16, KeyPath: "services.a.env_file[0]"},
				{Path: "/abs/b.env", Required: true, Line: 4, Column: 23, KeyPath: "services.a.env_file[1]"},
			},
		},
		{
			// マップの宣言の位置は path の値である。required と format を書かなければ、true と .env の書式になる。
			name: "マップのリスト",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n" +
				"      - path: a.env\n" +
				"      - path: b.env\n        required: false\n        format: raw\n" +
				"      - required: true\n        path: c.env\n",
			want: []EnvFile{
				{Path: "a.env", Required: true, Line: 5, Column: 15, KeyPath: "services.a.env_file[0]"},
				{Path: "b.env", Required: false, Format: EnvFileFormatRaw, Line: 6, Column: 15, KeyPath: "services.a.env_file[1]"},
				{Path: "c.env", Required: true, Line: 10, Column: 15, KeyPath: "services.a.env_file[2]"},
			},
		},
		{
			name: "文字列とマップを混ぜたリスト",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - a.env\n      - path: b.env\n        format: raw\n      - c.env\n",
			want: []EnvFile{
				{Path: "a.env", Required: true, Line: 5, Column: 9, KeyPath: "services.a.env_file[0]"},
				{Path: "b.env", Required: true, Format: EnvFileFormatRaw, Line: 6, Column: 15, KeyPath: "services.a.env_file[1]"},
				{Path: "c.env", Required: true, Line: 8, Column: 9, KeyPath: "services.a.env_file[2]"},
			},
		},
		{
			// null の required と format は、書かなかったのと同じに扱う。
			name: "null の required と format",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - path: a.env\n        required:\n        format: ~\n",
			want: []EnvFile{{Path: "a.env", Required: true, Line: 5, Column: 15, KeyPath: "services.a.env_file[0]"}},
		},
		{
			// 数値で書いたパスも、ファイルに書いた文字のまま使う。
			name: "数値のパス",
			yaml: "services:\n  a:\n    image: x\n    env_file: 010\n",
			want: []EnvFile{{Path: "010", Required: true, Line: 4, Column: 15, KeyPath: "services.a.env_file"}},
		},
		{
			// null と空のリストは、env_file を書かなかったのと同じである。
			name: "null",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n",
			want: nil,
		},
		{
			name: "空のリスト",
			yaml: "services:\n  a:\n    image: x\n    env_file: []\n",
			want: []EnvFile{},
		},
		{
			// マージキーで取り込んだ env_file も、ほかのキーと同じく読む。位置は取り込み元である。
			name: "マージキーで取り込んだ env_file",
			yaml: "x-base: &base\n  env_file: base.env\nservices:\n  a:\n    <<: *base\n    image: x\n",
			want: []EnvFile{{Path: "base.env", Required: true, Line: 2, Column: 13, KeyPath: "services.a.env_file"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse([]byte(tt.yaml), "c.yml", ParseOptions{})
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			s := p.Services[0]
			if !reflect.DeepEqual(s.EnvFiles, tt.want) {
				t.Errorf("env_file の宣言が期待と異なる:\n got: %#v\nwant: %#v", s.EnvFiles, tt.want)
			}
			if s.EnvFileVars != nil {
				t.Errorf("Parse の結果の EnvFileVars が nil ではない: %#v", s.EnvFileVars)
			}
			assertWarnings(t, p.Warnings, nil)
		})
	}
}

// TestParseEnvFileErrors は、env_file の書き方の誤りと、そのメッセージを確かめる。
// 位置は誤りのある値のノードであり、キーの位置は services.<name>.env_file[<添字>] から辿る。
func TestParseEnvFileErrors(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{
			// リストに入れないマップは、compose の仕様が受け付けない書き方である。
			name: "リストに入れないマップ",
			yaml: "services:\n  a:\n    image: x\n    env_file: {path: a.env}\n",
			want: "c.yml:4:15: services.a.env_file: must be a string or a sequence",
		},
		{
			name: "空文字列",
			yaml: "services:\n  a:\n    image: x\n    env_file: \"\"\n",
			want: "c.yml:4:15: services.a.env_file: path must not be empty",
		},
		{
			name: "リストの要素がリスト",
			yaml: "services:\n  a:\n    image: x\n    env_file: [a.env, [b.env]]\n",
			want: "c.yml:4:23: services.a.env_file[1]: must be a string or a mapping",
		},
		{
			name: "リストの要素が null",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - a.env\n      -\n",
			want: "c.yml:6:8: services.a.env_file[1]: must be a string or a mapping",
		},
		{
			name: "リストの要素が空文字列",
			yaml: "services:\n  a:\n    image: x\n    env_file: [\"\"]\n",
			want: "c.yml:4:16: services.a.env_file[0]: path must not be empty",
		},
		{
			name: "path がないマップ",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - required: false\n",
			want: "c.yml:5:9: services.a.env_file[0].path: path is required",
		},
		{
			name: "空のマップ",
			yaml: "services:\n  a:\n    image: x\n    env_file: [{}]\n",
			want: "c.yml:4:16: services.a.env_file[0].path: path is required",
		},
		{
			name: "path が null",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - path:\n",
			want: "c.yml:5:14: services.a.env_file[0].path: must be a string",
		},
		{
			name: "path がリスト",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - path: [a.env]\n",
			want: "c.yml:5:15: services.a.env_file[0].path: must be a string",
		},
		{
			name: "path が空文字列",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - path: ''\n",
			want: "c.yml:5:15: services.a.env_file[0].path: path must not be empty",
		},
		{
			// yes は YAML 1.2 では文字列であり、真偽値ではない。
			name: "required が真偽値ではない",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - path: a.env\n        required: yes\n",
			want: "c.yml:6:19: services.a.env_file[0].required: must be a boolean",
		},
		{
			name: "format が未知の値",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - path: a.env\n        format: dotenv\n",
			want: `c.yml:6:17: services.a.env_file[0].format: unknown format "dotenv": must be omitted or "raw"`,
		},
		{
			// 空文字列は、format を書かなかったこととは区別し、未知の値として扱う。
			name: "format が空文字列",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - path: a.env\n        format: \"\"\n",
			want: `c.yml:6:17: services.a.env_file[0].format: unknown format "": must be omitted or "raw"`,
		},
		{
			name: "format がリスト",
			yaml: "services:\n  a:\n    image: x\n    env_file:\n      - path: a.env\n        format: [raw]\n",
			want: "c.yml:6:17: services.a.env_file[0].format: must be a string",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse([]byte(tt.yaml), "c.yml", ParseOptions{})
			if err == nil {
				t.Fatalf("エラーにならなかった: %#v", p)
			}
			if _, ok := errors.AsType[*Error](err); !ok {
				t.Errorf("エラーの型が *Error ではない: %T", err)
			}
			if err.Error() != tt.want {
				t.Errorf("エラーメッセージが期待と異なる:\n got: %s\nwant: %s", err, tt.want)
			}
		})
	}
}

// TestParseEnvFileWarnings は、env_file のマップの未対応のキーを警告し、x- で始まるキーを警告しないことを確かめる。
func TestParseEnvFileWarnings(t *testing.T) {
	yaml := "services:\n  a:\n    image: x\n    env_file:\n" +
		"      - path: a.env\n        x-note: n\n        unknown: 1\n" +
		"      - path: b.env\n        future: true\n"
	p, err := Parse([]byte(yaml), "c.yml", ParseOptions{})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	assertWarnings(t, p.Warnings, []string{
		`c.yml:7:9: services.a.env_file[0].unknown: "unknown" is not supported by ocicompose and is ignored`,
		`c.yml:9:9: services.a.env_file[1].future: "future" is not supported by ocicompose and is ignored`,
	})
	if got := len(p.Services[0].EnvFiles); got != 2 {
		t.Errorf("宣言の数が %d、期待値は 2", got)
	}
}

// writeFile は、dir の下の name に body を書く。name に含まれるディレクトリも作る。書いたファイルのパスを返す。
func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("ディレクトリ %s を作れなかった: %v", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatalf("ファイル %s を書き出せなかった: %v", p, err)
	}
	return p
}

// TestLoadEnvFile は、Load が env_file のファイルを読み、変数を読んだ順に、読んだファイルと行の番号とともに記録することを確かめる。
//
// 確かめること：
//   - 相対パスは compose ファイルのあるディレクトリを起点に解決し、絶対パスはそのまま使う。
//   - リストの順にファイルを読み、あとのファイルの変数は前のファイルの変数の後ろに並ぶ。同じ名前の変数を 1 つにまとめない。
//   - required: false の存在しないファイルは、警告せずに読み飛ばす。
//   - format: raw のファイルは raw の書式で読む。
//   - サービスごとに、そのサービスの宣言のファイルだけを読む。同じファイルを複数のサービスが宣言してもよい。
func TestLoadEnvFile(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	writeFile(t, dir, "a.env", "A=1\nSHARED=from-a\n")
	writeFile(t, dir, "sub/raw.env", "\n\nR=\"q\" # c\nSHARED=from-raw\n")
	abs := writeFile(t, other, "abs.env", "M='multi\nline'\nLAST\n")
	composePath := writeFile(t, dir, "compose.yml", "services:\n"+
		"  s:\n    image: x\n    env_file:\n"+
		"      - a.env\n"+
		"      - path: sub/raw.env\n        format: raw\n"+
		"      - path: missing.env\n        required: false\n"+
		"      - "+strconv.Quote(abs)+"\n"+
		"  t:\n    image: x\n    env_file: ./a.env\n"+
		"  u:\n    image: x\n")

	p, err := Load(composePath, LoadOptions{})
	if err != nil {
		t.Fatalf("読み込みに失敗した: %v", err)
	}
	assertWarnings(t, p.Warnings, nil)

	aEnv := filepath.Join(dir, "a.env")
	rawEnv := filepath.Join(dir, "sub", "raw.env")
	want := map[string][]EnvFileVar{
		"s": {
			{Name: "A", Value: str("1"), Expand: true, File: aEnv, Line: 1},
			{Name: "SHARED", Value: str("from-a"), Expand: true, File: aEnv, Line: 2},
			// raw の書式では、引用符と # を値の一部として残し、展開の対象にしない。
			{Name: "R", Value: str(`"q" # c`), File: rawEnv, Line: 3},
			{Name: "SHARED", Value: str("from-raw"), File: rawEnv, Line: 4},
			// 複数の行にまたがる値の行の番号は、定義が始まる行である。
			{Name: "M", Value: str("multi\nline"), File: abs, Line: 1},
			{Name: "LAST", File: abs, Line: 3},
		},
		"t": {
			{Name: "A", Value: str("1"), Expand: true, File: aEnv, Line: 1},
			{Name: "SHARED", Value: str("from-a"), Expand: true, File: aEnv, Line: 2},
		},
		// env_file を書かなかったサービスでは nil である。
		"u": nil,
	}
	for _, s := range p.Services {
		if !reflect.DeepEqual(s.EnvFileVars, want[s.Name]) {
			t.Errorf("サービス %s の env_file の変数が期待と異なる:\n got: %s\nwant: %s",
				s.Name, formatEnvFileVars(s.EnvFileVars), formatEnvFileVars(want[s.Name]))
		}
	}
}

// TestLoadEnvFileHome は、env_file のパスが ~ で始まる場合に、ホームディレクトリを起点に解決することを確かめる。
// 解決の規則は bind のソースと同じ resolveHostPath であり、~/x は <ホーム>/x、~foo/x は <ホーム>/foo/x になる。
// ホームディレクトリが分からなければ、宣言の位置を指すエラーにする。
func TestLoadEnvFileHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	homeEnv := writeFile(t, home, "a.env", "A=1\n")
	fooEnv := writeFile(t, home, "foo/b.env", "B=2\n")
	composePath := writeFile(t, root, "proj/compose.yml", "services:\n  s:\n    image: x\n    env_file:\n"+
		"      - ~/a.env\n"+
		"      - path: ~foo/b.env\n        required: true\n")

	t.Run("ホームディレクトリを起点にする", func(t *testing.T) {
		t.Setenv("HOME", home)
		p, err := Load(composePath, LoadOptions{})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		want := []EnvFileVar{
			{Name: "A", Value: str("1"), Expand: true, File: homeEnv, Line: 1},
			{Name: "B", Value: str("2"), Expand: true, File: fooEnv, Line: 1},
		}
		if got := p.Services[0].EnvFileVars; !reflect.DeepEqual(got, want) {
			t.Errorf("env_file の変数が期待と異なる:\n got: %s\nwant: %s", formatEnvFileVars(got), formatEnvFileVars(want))
		}
	})

	t.Run("HOME が空", func(t *testing.T) {
		t.Setenv("HOME", "")
		_, err := Load(composePath, LoadOptions{})
		checkErrorString(t, err, composePath+`:5:9: services.s.env_file[0]: cannot expand "~" in env file path "~/a.env": $HOME is not defined`)
	})
}

// formatEnvFileVars は、失敗の報告のために、変数を 1 行に 1 つずつ書き出す。
func formatEnvFileVars(vs []EnvFileVar) string {
	lines := make([]string, 0, len(vs))
	for _, v := range vs {
		lines = append(lines, formatEnvFileVar(v))
	}
	return "\n  " + strings.Join(lines, "\n  ")
}

// TestLoadEnvFileRelativeCompose は、compose ファイルのパスを相対パスで渡した場合に、
// env_file の相対パスを作業ディレクトリではなく compose ファイルのあるディレクトリを起点に解決することを確かめる。
func TestLoadEnvFileRelativeCompose(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "proj/a.env", "A=1\n")
	// 作業ディレクトリにも同じ名前のファイルを置き、こちらを読まないことを確かめる。
	writeFile(t, dir, "a.env", "A=wrong\n")
	writeFile(t, dir, "proj/compose.yml", "services:\n  s:\n    image: x\n    env_file: a.env\n")
	t.Chdir(dir)

	p, err := Load(filepath.Join("proj", "compose.yml"), LoadOptions{})
	if err != nil {
		t.Fatalf("読み込みに失敗した: %v", err)
	}
	want := []EnvFileVar{{Name: "A", Value: str("1"), Expand: true, File: filepath.Join("proj", "a.env"), Line: 1}}
	if got := p.Services[0].EnvFileVars; !reflect.DeepEqual(got, want) {
		t.Errorf("env_file の変数が期待と異なる:\n got: %s\nwant: %s", formatEnvFileVars(got), formatEnvFileVars(want))
	}
}

// TestLoadEnvFileErrors は、env_file のファイルを読めない場合と、ファイルの中身に誤りがある場合のエラーを確かめる。
//
// ファイルを読めない場合のエラーは、compose ファイルの宣言の位置を指し、解決したパスと原因を理由に含める。
// ファイルの中身の誤りのエラーは、<env_file のパス>:<行>: services.<name>.env_file[<添字>]: <理由> の形であり、列を含まない。
func TestLoadEnvFileErrors(t *testing.T) {
	tests := []struct {
		name string
		// files は、compose ファイルと同じディレクトリに置くファイルの名前と中身である。
		files map[string]string
		// compose は compose ファイルの中身である。
		compose string
		// want は、期待するエラーメッセージである。{dir} は compose ファイルのあるディレクトリに置き換える。
		want string
		// notExist は、エラーの原因が fs.ErrNotExist であることを確かめるかどうかである。
		notExist bool
	}{
		{
			// 0012 の err4 と同じく、required を書かなかったファイルが存在しなければエラーにする。
			name:     "存在しないファイル（文字列）",
			compose:  "services:\n  s:\n    image: x\n    env_file: missing.env\n",
			want:     "{dir}/compose.yml:4:15: services.s.env_file: cannot read env file {dir}/missing.env: open: no such file or directory",
			notExist: true,
		},
		{
			name:     "存在しないファイル（required: true のマップ）",
			files:    map[string]string{"a.env": "A=1\n"},
			compose:  "services:\n  s:\n    image: x\n    env_file:\n      - a.env\n      - path: missing.env\n        required: true\n",
			want:     "{dir}/compose.yml:6:15: services.s.env_file[1]: cannot read env file {dir}/missing.env: open: no such file or directory",
			notExist: true,
		},
		{
			// ディレクトリは、存在しても読めないので、required: false でもエラーにする。
			name:    "ディレクトリ",
			files:   map[string]string{"d/.keep": ""},
			compose: "services:\n  s:\n    image: x\n    env_file:\n      - path: d\n        required: false\n",
			want:    "{dir}/compose.yml:5:15: services.s.env_file[0]: cannot read env file {dir}/d: read: is a directory",
		},
		{
			// 0012 の err2 と同じ行である。
			name:    ".env の書式の誤り",
			files:   map[string]string{"a.env": "A=1\n", "e.env": "# c\nBAD KEY=v\n"},
			compose: "services:\n  s:\n    image: x\n    env_file: [a.env, e.env]\n",
			want:    `{dir}/e.env:2: services.s.env_file[1]: variable name must not contain whitespace: "BAD KEY"`,
		},
		{
			// 0012 の err3 と同じ行である。開き引用符のある行を報告する。
			name:    "閉じていない引用符",
			files:   map[string]string{"e.env": "UNTERM=\"abc\n"},
			compose: "services:\n  s:\n    image: x\n    env_file: e.env\n",
			want:    `{dir}/e.env:1: services.s.env_file: unterminated quoted value "abc`,
		},
		{
			name:    "raw の書式の誤り",
			files:   map[string]string{"r.env": "A=1\nB=\xfe\n"},
			compose: "services:\n  s:\n    image: x\n    env_file:\n      - path: r.env\n        format: raw\n",
			want:    "{dir}/r.env:2: services.s.env_file[0]: invalid UTF-8 bytes",
		},
		{
			// サービスはサービス名の昇順に読むので、ファイルに後ろに書いた a の誤りを先に報告する。
			name:    "複数のサービスの誤り",
			files:   map[string]string{"a.env": "=1\n", "b.env": "=2\n"},
			compose: "services:\n  b:\n    image: x\n    env_file: b.env\n  a:\n    image: x\n    env_file: a.env\n",
			want:    "{dir}/a.env:1: services.a.env_file: variable name must not be empty",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range tt.files {
				writeFile(t, dir, name, body)
			}
			composePath := writeFile(t, dir, "compose.yml", tt.compose)
			p, err := Load(composePath, LoadOptions{})
			if err == nil {
				t.Fatalf("エラーにならなかった: %#v", p)
			}
			if _, ok := errors.AsType[*Error](err); !ok {
				t.Errorf("エラーの型が *Error ではない: %T", err)
			}
			want := strings.ReplaceAll(tt.want, "{dir}", dir)
			if err.Error() != want {
				t.Errorf("エラーメッセージが期待と異なる:\n got: %s\nwant: %s", err, want)
			}
			if tt.notExist && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("エラーの原因が fs.ErrNotExist ではない: %v", err)
			}
		})
	}
}

// TestErrorFormat は、Error.Error() と Warning.String() が、Line と Column の有無に応じて位置を書き出すことを確かめる。
func TestErrorFormat(t *testing.T) {
	tests := []struct {
		name string
		err  Error
		want string
	}{
		{name: "行と列", err: Error{File: "c.yml", Line: 3, Column: 5, Path: "services.a", Reason: "r"}, want: "c.yml:3:5: services.a: r"},
		{name: "行だけ", err: Error{File: "a.env", Line: 3, Path: "services.a.env_file[0]", Reason: "r"}, want: "a.env:3: services.a.env_file[0]: r"},
		{name: "位置なし", err: Error{File: "c.yml", Reason: "r"}, want: "c.yml: r"},
		// Line が 0 なら、Column が正でも位置を書き出さない。
		{name: "列だけ", err: Error{File: "c.yml", Column: 5, Reason: "r"}, want: "c.yml: r"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.err.Error(); got != tt.want {
				t.Errorf("Error() が %q、期待値は %q", got, tt.want)
			}
			w := Warning{File: tt.err.File, Line: tt.err.Line, Column: tt.err.Column, Path: tt.err.Path, Reason: tt.err.Reason}
			if got := w.String(); got != tt.want {
				t.Errorf("String() が %q、期待値は %q", got, tt.want)
			}
		})
	}
}
