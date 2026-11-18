package compose

import (
	"errors"
	"strings"
)

// splitWords が返すエラーである。
// argv は、このエラーのメッセージに誤りの位置を付けて、compose ファイルのエラーとして返す。
var (
	errUnterminatedSingleQuote = errors.New("unterminated single quote")
	errUnterminatedDoubleQuote = errors.New("unterminated double quote")
	errTrailingBackslash       = errors.New("trailing backslash")
)

// splitWords は、entrypoint や command に文字列で書いたコマンドを、sh と同じ規則で単語に分ける。
// たとえば `nginx -g 'daemon off;'` は ["nginx", "-g", "daemon off;"] になる。
//
// 規則は POSIX sh の引用符とバックスラッシュの扱いに合わせる。
//   - スペース、タブ、改行で単語を区切る。
//   - 引用符の外のバックスラッシュは、直後の 1 文字を普通の文字として扱わせる（`a\ b` は "a b" の 1 語）。
//     バックスラッシュの直後が改行なら、その 2 文字を取り除いて前後の行をつなぐ。
//   - シングルクォートの中では、バックスラッシュを含むすべての文字を書いたとおりに扱う。
//   - ダブルクォートの中のバックスラッシュは、直後が $、`、"、\、改行のときだけ働き、それ以外のときは文字として残る。
//
// 変数展開、コマンド置換、グロブは行わない。$ や * は、ほかの文字と同じく単語の一部になる。
//
// 中身のない引用符（ダブルクォート 2 つ、またはシングルクォート 2 つ）は、空文字列の単語を 1 つ作る。
// 空の文字列と空白だけの文字列からは、長さ 0 の（nil でない）スライスを返す。
// 閉じていない引用符と、文字列の末尾のバックスラッシュはエラーにする。
func splitWords(s string) ([]string, error) {
	words := []string{}
	// cur は、読んでいる途中の単語である。
	var cur strings.Builder
	// inWord は、読んでいる途中の単語があるかどうかである。
	// cur が空でも、引用符を読んだら true にする。中身のない引用符も単語を 1 つ作るためである。
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case ' ', '\t', '\n':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case '\\':
			if i+1 >= len(s) {
				return nil, errTrailingBackslash
			}
			i++
			if s[i] == '\n' {
				// 行をつなぐだけで、単語の区切りにも単語の始まりにもならない。
				continue
			}
			cur.WriteByte(s[i])
			inWord = true
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, errUnterminatedSingleQuote
			}
			cur.WriteString(s[i+1 : i+1+end])
			i += 1 + end
			inWord = true
		case '"':
			next, err := readDoubleQuoted(s, i+1, &cur)
			if err != nil {
				return nil, err
			}
			i = next
			inWord = true
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}

// readDoubleQuoted は、開きのダブルクォートの直後 s[start] から閉じのダブルクォートまでを読み、
// 引用符の中身を cur に書き足す。戻り値は、閉じのダブルクォートの位置（s の添字）である。
func readDoubleQuoted(s string, start int, cur *strings.Builder) (int, error) {
	for i := start; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			return i, nil
		case '\\':
			if i+1 >= len(s) {
				// 文字列がバックスラッシュで終わり、閉じのダブルクォートがない。
				// sh でも入力がここで終われば閉じていないダブルクォートになるので、同じエラーにする。
				return 0, errUnterminatedDoubleQuote
			}
			switch n := s[i+1]; n {
			case '$', '`', '"', '\\':
				cur.WriteByte(n)
				i++
			case '\n':
				i++
			default:
				cur.WriteByte(c)
			}
		default:
			cur.WriteByte(c)
		}
	}
	return 0, errUnterminatedDoubleQuote
}
