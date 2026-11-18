package compose

import (
	"errors"
	"strings"
)

// 単語分割の誤りである。理由として Error の Reason に入れる。
var (
	errUnterminatedSingleQuote = errors.New("unterminated single quote")
	errUnterminatedDoubleQuote = errors.New("unterminated double quote")
	errTrailingBackslash       = errors.New("trailing backslash")
)

// splitWords は、文字列で書いた entrypoint と command を、POSIX sh の引用符とバックスラッシュの規則で単語に分ける。
//
// 区切りは空白（スペース、タブ、改行）である。
// 引用符の外のバックスラッシュは、次の 1 文字を文字どおりにする。バックスラッシュと改行の組は取り除く（行の継続）。
// シングルクォートの中は、すべて文字どおりである。
// ダブルクォートの中のバックスラッシュは、$、`、"、\、改行の前でだけエスケープとして働き、それ以外の前では文字どおりに残る。
// 変数展開、コマンド置換、グロブは行わない。$ や * は、ほかの文字と同じく単語の一部になる。
//
// 空の引用符（ダブルクォート 2 つとシングルクォート 2 つ）は、空文字列の単語を 1 つ作る。空の文字列と空白だけの文字列からは、長さ 0 の非 nil の列を返す。
// 閉じていない引用符と、末尾のバックスラッシュはエラーにする。
func splitWords(s string) ([]string, error) {
	words := []string{}
	var cur strings.Builder
	// inWord は、単語を読んでいる途中かどうかである。
	// 引用符を読んだ時点で true にする。空の引用符も単語を作るからである。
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
				// 行の継続は、単語を区切りも作りもしない。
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

// readDoubleQuoted は、s[start:] をダブルクォートの中として読み、内容を cur に書く。
// 戻り値は、閉じるダブルクォートの添字である。
func readDoubleQuoted(s string, start int, cur *strings.Builder) (int, error) {
	for i := start; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			return i, nil
		case '\\':
			if i+1 >= len(s) {
				// ダブルクォートの中の末尾のバックスラッシュは、閉じていないダブルクォートとして扱う。
				// sh でも、続く文字がないまま入力が終わるのは、ダブルクォートが閉じていないためである。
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
