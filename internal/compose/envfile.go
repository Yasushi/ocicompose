package compose

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// EnvFileFormat は env_file の format の値である。
type EnvFileFormat string

// env_file の format として受け付ける値である。
const (
	// EnvFileFormatDotenv は、format を書かなかったことを表す。compose-spec の「Env_file format」の書式で読む。
	EnvFileFormatDotenv EnvFileFormat = ""
	// EnvFileFormatRaw は、format: raw を表す。docker run --env-file と同じ書式で読む。
	EnvFileFormatRaw EnvFileFormat = "raw"
)

// EnvFile は、env_file に書いた 1 つのファイルの宣言である。
// Parse はこの宣言を記録するだけで、ファイルを読まない。ファイルを読むのは Load である。
type EnvFile struct {
	// Path はファイルのパスである。compose ファイルに書いたとおりの値であり、空にはならない。
	// 相対パスは、Load が compose ファイルのあるディレクトリを起点に解決する。~ で始まるパスは、ホームディレクトリを起点に解決する（resolveHostPath）。
	Path string
	// Required は、ファイルが存在しない場合にエラーにするかどうかである。書かなかった場合は true である。
	Required bool
	// Format はファイルの書式である。
	Format EnvFileFormat
	// Line と Column は、宣言（文字列で書いた値か、マップの path の値）が compose ファイルの中で始まる位置である。
	// ファイルを読めなかったときのエラーの位置に使う。
	Line   int
	Column int
	// KeyPath は、宣言のキーの位置である。
	// env_file を文字列で書いた場合は services.<name>.env_file、リストで書いた場合は services.<name>.env_file[<添字>] である。
	// ファイルを読めなかったときのエラーと、ファイルの中身の誤りのエラーの Path に使う。
	KeyPath string
}

// EnvFileVar は、env_file のファイルから読んだ 1 つの変数である。
type EnvFileVar struct {
	// Name は変数名である。空にはならない。
	Name string
	// Value は変数の値である。引用符を外し、二重引用符の中のエスケープを処理した値である。
	// 二重引用符の値の \$ は、展開で $ になるように $$ にしてある。
	// LoadOptions.Interpolate が true なら、展開の対象の値は展開済みである。
	// false の場合と、LoadOptions.DiscardEnvValues が true の場合は展開していない。
	// nil は値なしの変数を表す。.env の書式では変数名のあとに = も : もない行である。
	// raw の書式では = を含まない行であり、: を区切りにしないので、A:b は変数名 A:b の値なしの変数である。
	// どちらの書式でも KEY= と書いた行の空文字列とは区別する。値なしの変数の扱いは EnvVar.Value と同じである。
	Value *string
	// Expand は、値がまだ展開されておらず、展開の対象かどうかである。
	// .env の書式の引用符なしの値と二重引用符の値は true、一重引用符の値と raw の書式の値は false である。
	// 値なしの変数では false である。LoadOptions.Interpolate が true なら、Load が展開したあとに false にする
	// （LoadOptions.DiscardEnvValues が true なら展開しないので、true のままである）。
	// build は、Value をそのまま使う。
	Expand bool
	// File は、変数を読んだファイルの解決したパスである。
	File string
	// Line は、変数の定義が始まる行の番号である。1 から数える。値が複数の行にまたがる場合も、定義の最初の行である。
	Line int
}

// envFiles は、サービスの env_file を読み、ファイルの宣言を書いた順に返す。null なら nil を返す。
//
// 次の 3 つの書き方を受け付ける。
//   - 文字列（env_file: a.env）
//   - 文字列のリスト
//   - path、required、format を持つマップのリスト。文字列とマップを 1 つのリストに混ぜてもよい。
func (d *decoder) envFiles(n *yaml.Node, p string) ([]EnvFile, error) {
	if isNull(n) {
		return nil, nil
	}
	switch resolve(n).Kind {
	case yaml.ScalarNode:
		f, err := d.envFilePath(n, p)
		if err != nil {
			return nil, err
		}
		return []EnvFile{f}, nil
	case yaml.SequenceNode:
		items, err := d.sequence(n, p)
		if err != nil {
			return nil, err
		}
		files := make([]EnvFile, 0, len(items))
		for i, c := range items {
			ip := joinIndex(p, i)
			var f EnvFile
			switch {
			case isNull(c):
				return nil, d.errorf(c, ip, "must be a string or a mapping")
			case resolve(c).Kind == yaml.ScalarNode:
				f, err = d.envFilePath(c, ip)
			case resolve(c).Kind == yaml.MappingNode:
				f, err = d.envFileEntry(c, ip)
			default:
				return nil, d.errorf(c, ip, "must be a string or a mapping")
			}
			if err != nil {
				return nil, err
			}
			files = append(files, f)
		}
		return files, nil
	default:
		return nil, d.errorf(n, p, "must be a string or a sequence")
	}
}

// envFilePath は、ファイルのパスを書いた文字列のノード n を読み、既定の required と format の宣言を返す。
// p は n のキーの位置であり、宣言の KeyPath になる。空文字列のパスはエラーにする。
func (d *decoder) envFilePath(n *yaml.Node, p string) (EnvFile, error) {
	s, err := d.requiredString(n, p)
	if err != nil {
		return EnvFile{}, err
	}
	// 空文字列のパスは compose ファイルのあるディレクトリを指すので、ファイルとして読めない。書き損じとして解析の段階で止める。
	if s == "" {
		return EnvFile{}, d.errorf(n, p, "path must not be empty")
	}
	return EnvFile{Path: s, Required: true, Line: n.Line, Column: n.Column, KeyPath: p}, nil
}

// envFileEntry は、env_file のリストの要素のうち、マップで書いたもの n を読む。p は n のキーの位置である。
//
// path は必須の文字列である。required は真偽値で、書かなかった場合と null は true にする。
// format は、書かなかった場合と null を .env の書式とし、raw 以外の値はエラーにする。
// docker compose も登録されていない書式をエラーにする（compose-go の dotenv.ParseWithFormat）。
// それ以外のキーは読み飛ばし、unsupportedKey で警告する。
func (d *decoder) envFileEntry(n *yaml.Node, p string) (EnvFile, error) {
	es, err := d.mapping(n, p)
	if err != nil {
		return EnvFile{}, err
	}
	f := EnvFile{Required: true}
	var pathSet bool
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "path":
			var decl EnvFile
			if decl, err = d.envFilePath(e.value, kp); err != nil {
				return EnvFile{}, err
			}
			f.Path, f.Line, f.Column = decl.Path, decl.Line, decl.Column
			pathSet = true
		case "required":
			// 書かなかった場合と null は、compose の仕様の既定値の true と同じに扱う。
			if f.Required, err = d.trueByDefault(e.value, kp, d.optionalBool); err != nil {
				return EnvFile{}, err
			}
		case "format":
			s, ok, err := d.optionalString(e.value, kp)
			if err != nil {
				return EnvFile{}, err
			}
			if !ok {
				continue
			}
			if EnvFileFormat(s) != EnvFileFormatRaw {
				return EnvFile{}, d.errorf(e.value, kp, "unknown format %q: must be omitted or %q", s, EnvFileFormatRaw)
			}
			f.Format = EnvFileFormatRaw
		default:
			d.unsupportedKey(e, kp, nil)
		}
	}
	if !pathSet {
		return EnvFile{}, d.errorf(n, joinKey(p, "path"), "path is required")
	}
	f.KeyPath = p
	return f, nil
}

// loadEnvFiles は、p の各サービスの env_file のファイルを読み、Service.EnvFileVars に入れる。
// composePath は Load に渡した compose ファイルのパスであり、相対パスの起点とエラーの File に使う。
//
// サービスは p.Services の並び（サービス名の昇順）に、各サービスの中では宣言の順に読む。
// 同じファイルからは、いつも同じエラーが出るようにするためである。
//
// penv が nil でなければ（--interpolate）、展開の対象の値を、envFileLookup の探索関数を使って expandEnvFileVar で展開する。
// nil なら展開せず、展開の対象の値が変数の記法を含めば警告する。
// discard が true（--no-bake-env）なら、penv によらず、値を展開せず警告もしない。変数の値は build が捨てるためである。
// ファイルは変数名を得るために読むので、ファイルがない場合や中身の誤りの扱いは変わらない。
// 警告は p.Warnings の末尾に加え、展開に使った変数の名前は p.InterpolatedVars に加える。
func loadEnvFiles(p *Project, composePath string, penv *projectEnv, discard bool) error {
	base := filepath.Dir(composePath)
	used := map[string]bool{}
	for _, name := range p.InterpolatedVars {
		used[name] = true
	}
	for i := range p.Services {
		s := &p.Services[i]
		// env は、同じサービスの environment で値を持つ変数である。environment の値は Parse が展開済みである。
		env := map[string]string{}
		for _, v := range s.Environment {
			if v.Value != nil {
				env[v.Name] = *v.Value
			}
		}
		// prev は、同じサービスの env_file で先に読んだ変数である。同じ名前なら、最後に読んだ値が入る。
		prev := map[string]string{}
		var lookup func(string) (string, bool)
		if penv != nil {
			lookup = envFileLookup(penv, env, prev, used)
		}
		for _, decl := range s.EnvFiles {
			vars, err := readEnvFile(decl, base, composePath)
			if err != nil {
				return err
			}
			if discard {
				s.EnvFileVars = append(s.EnvFileVars, vars...)
				continue
			}
			for j := range vars {
				v := &vars[j]
				switch {
				case penv != nil:
					warnings, err := expandEnvFileVar(v, decl.KeyPath, lookup)
					if err != nil {
						return err
					}
					p.Warnings = append(p.Warnings, warnings...)
				case v.Expand && v.Value != nil:
					if syn := firstSyntax(*v.Value); syn != "" {
						p.Warnings = append(p.Warnings, Warning{File: v.File, Line: v.Line, Path: decl.KeyPath, Reason: syntaxWarning(syn)})
					}
				}
				if v.Value != nil {
					prev[v.Name] = *v.Value
				}
			}
			s.EnvFileVars = append(s.EnvFileVars, vars...)
		}
	}
	p.InterpolatedVars = sortedNames(used)
	return nil
}

// envFileLookup は、1 つのサービスの env_file の値の展開に使う探索関数を返す。
//
// 展開に使う値は、次の順で探し、先に見つかったものを使う。
// compose-go の resolveEnvironment が loadEnvFile に渡す探索関数と、dotenv の expandVariables の順序である（docs/design.md の「変数展開」）。
//  1. プロジェクトの環境 penv（シェルの環境変数、次に .env か --env-file のファイル）。
//  2. 同じサービスの environment で値を持つ変数 env。
//  3. 同じサービスの env_file で先に読んだ変数 prev。
//
// prev は呼び出し側が読み進めながら書き足すので、探索関数は呼ばれた時点の prev を見る。
// 見つかった変数の名前は used に記録する。
func envFileLookup(penv *projectEnv, env, prev map[string]string, used map[string]bool) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := penv.lookup(name)
		if !ok {
			v, ok = env[name]
		}
		if !ok {
			v, ok = prev[name]
		}
		if ok {
			used[name] = true
		}
		return v, ok
	}
}

// expandEnvFileVar は、env_file のファイルから読んだ変数 v が展開の対象なら、lookup で値を探して展開し、v.Value に入れて v.Expand を false にする。
// 展開の対象でない変数（一重引用符、raw の書式、値なし）は変えない。keyPath は、v を読んだ env_file の宣言の KeyPath である。
// 戻り値は、未定義の変数の警告である。
// 警告とエラーの File は env_file のファイルのパス、Line は定義が始まる行、Column は 0、Path は keyPath である。
func expandEnvFileVar(v *EnvFileVar, keyPath string, lookup func(string) (string, bool)) ([]Warning, error) {
	if !v.Expand || v.Value == nil {
		return nil, nil
	}
	value, warnings, err := substituteAt(*v.Value, lookup, v.File, v.Line, keyPath)
	if err != nil {
		return nil, err
	}
	v.Value = &value
	v.Expand = false
	return warnings, nil
}

// readEnvFile は、宣言 decl のファイルを読んで解析し、変数を定義の順に返す。
// base は相対パスの起点のディレクトリ、composePath は宣言を書いた compose ファイルのパスである。
// パスは resolveHostPath で解決する。compose-go も env_file のパスの ~ を展開する（paths の absPath）。
// ホームディレクトリが分からなければエラーにする。
//
// required: false のファイルが存在しなければ、警告せずに nil を返す。docker compose も警告しない。
// 存在しないこと以外の理由（権限がないなど）で読めない場合は、required: false でもエラーにする。
// docker compose も、存在するファイルを読めない場合はエラーにする（compose-go の loadEnvFile）。
func readEnvFile(decl EnvFile, base, composePath string) ([]EnvFileVar, error) {
	resolved, err := resolveHostPath(decl.Path, base)
	if err != nil {
		return nil, &Error{
			File:   composePath,
			Line:   decl.Line,
			Column: decl.Column,
			Path:   decl.KeyPath,
			Reason: fmt.Sprintf("cannot expand %q in env file path %q: %v", "~", decl.Path, err),
			Err:    err,
		}
	}
	data, err := os.ReadFile(resolved) //nolint:gosec // G304: 利用者が compose ファイルの env_file に書いたファイルを読むため。
	if err != nil {
		if !decl.Required && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		// *fs.PathError の Error() はパスを含むので、Load と同じく、操作と原因だけを書き、パスは解決したものを 1 回だけ書く。
		reason := pathErrorReason(err)
		return nil, &Error{
			File:   composePath,
			Line:   decl.Line,
			Column: decl.Column,
			Path:   decl.KeyPath,
			Reason: fmt.Sprintf("cannot read env file %s: %s", resolved, reason),
			Err:    err,
		}
	}

	var entries []envEntry
	var se *envSyntaxError
	if decl.Format == EnvFileFormatRaw {
		entries, se = parseRawEnv(data)
	} else {
		entries, se = parseDotenv(data)
	}
	if se != nil {
		// ファイルの中身の誤りでは、列を 0（特定しない）にする。
		// compose-go と docker CLI の解析は列を報告せず、行の中のどの位置を指すかの規則がないためである。
		return nil, &Error{File: resolved, Line: se.line, Path: decl.KeyPath, Reason: se.reason}
	}
	vars := make([]EnvFileVar, 0, len(entries))
	for _, e := range entries {
		vars = append(vars, EnvFileVar{Name: e.name, Value: e.value, Expand: e.expand, File: resolved, Line: e.line})
	}
	return vars, nil
}

// envEntry は、env ファイルの解析器が読んだ 1 つの定義である。各フィールドの意味は EnvFileVar の同じ名前のフィールドと同じである。
type envEntry struct {
	name   string
	value  *string
	expand bool
	line   int
}

// envSyntaxError は、env ファイルの中身の誤りである。readEnvFile が *Error に変換する。
// 解析の関数は、error ではなくこの型のポインタを返す。readEnvFile が型を確かめずに行の番号を取り出せるようにするためである。
type envSyntaxError struct {
	// line は、誤りのある定義が始まる行の番号である。1 から数える。
	line int
	// reason は誤りの内容である。
	reason string
}

func (e *envSyntaxError) Error() string {
	return "line " + strconv.Itoa(e.line) + ": " + e.reason
}

// utf8BOM は UTF-8 の BOM である。Windows の一部のエディターがファイルの先頭に付ける。
const utf8BOM = "\xef\xbb\xbf"

// dotenvEscape は、二重引用符の値の中で処理するエスケープである。compose-go v2.17.0 の dotenv/parser.go の escapeSeqRegex と同じである。
var dotenvEscape = regexp.MustCompile(`(\\(?:[abcfnrtv$"\\]|0\d{0,3}))`)

// dotenvParser は、.env の書式のファイル 1 つを解析する間の状態を持つ。
// env_file のファイルと、変数展開に使う .env と --env-file のファイルの両方を、この解析器で読む。
//
// 解析の規則は compose-go v2.17.0 の dotenv/parser.go に合わせる。
// ただし、compose-go の解析と次の点で異なる。
//   - 変数を展開しない。展開の対象かどうかを envEntry.expand に記録し、展開は呼び出し側（Load）が行う。
//     compose-go と同じく、展開に使う値を探す範囲は、前の行の展開したあとの値を含む。
//   - 値なしの変数を、値を探さずに値なし（value が nil）として返す。
//     env_file では起動時に値を取り（EnvVar.Value を参照）、.env と --env-file では loadProjectEnv が compose-go と同じく値を探す。
//   - 空白を含む変数名をエラーにする。compose-go は空白のうち ' ' を含む名前だけを拒み、タブなどを含む名前を受け付ける。
//     空の変数名は、compose-go v2.17.0 もエラーにする（key cannot be empty）。
//   - export だけの行（export の後ろに空白だけが続く行を含む）を変数名 export の値なしの変数とする。
//     compose-go v2.17.0 は export と、後ろの改行を含む空白を取り除き、変数名を空として key cannot be empty のエラーにする。
//     ocicompose はこの行をエラーにせず、export を変数名として読む。
//   - 誤りの行の番号を、定義が始まる行にする。compose-go は、閉じていない引用符を、閉じ引用符を探して読み進めたファイルの末尾の行として報告する。
type dotenvParser struct {
	src string
	pos int
	// newlines は、src の中の改行の位置を昇順に並べたものである。位置から行の番号を求めるのに使う。
	newlines []int
}

// parseDotenv は、data を .env の書式として解析し、定義を書いた順に返す。同じ名前の定義があっても 1 つにまとめない。
// 誤りがあれば、その誤りを返す。
func parseDotenv(data []byte) ([]envEntry, *envSyntaxError) {
	src := strings.TrimPrefix(string(data), utf8BOM)
	p := &dotenvParser{src: src}
	for i := range len(src) {
		if src[i] == '\n' {
			p.newlines = append(p.newlines, i)
		}
	}
	var entries []envEntry
	for p.skipToStatement() {
		e, err := p.statement()
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// lineAt は、src の位置 off がある行の番号を返す。1 から数える。
func (p *dotenvParser) lineAt(off int) int {
	return sort.SearchInts(p.newlines, off) + 1
}

// skipToStatement は、空白（改行を含む）とコメントの行を読み飛ばし、次の定義の始まりへ進む。定義が残っていなければ false を返す。
// コメントは # で始まり、行末までである。
func (p *dotenvParser) skipToStatement() bool {
	for {
		i := strings.IndexFunc(p.src[p.pos:], func(r rune) bool { return !unicode.IsSpace(r) })
		if i < 0 {
			p.pos = len(p.src)
			return false
		}
		p.pos += i
		if p.src[p.pos] != '#' {
			return true
		}
		nl := strings.IndexByte(p.src[p.pos:], '\n')
		if nl < 0 {
			p.pos = len(p.src)
			return false
		}
		p.pos += nl
	}
}

// statement は、p.pos から始まる 1 つの定義を読み、その次の位置へ進む。
//
// 定義は [export ]<変数名><区切り><値> の形である。区切りは =、:、改行のどれかであり、改行で終えた行は値なしの変数とする。
// 変数名の後ろの空白と、区切りの後ろの空白は読み飛ばす。
func (p *dotenvParser) statement() (envEntry, *envSyntaxError) {
	start := p.pos
	line := p.lineAt(start)
	rest := p.src[p.pos:]
	// 行頭の export は取り除く。compose-go の exportRegex（^export\s+）と同じく、後ろに空白が続く場合だけである。
	// ただし、空白の後ろが行末なら取り除かず、export を変数名として読む（compose-go との違いは dotenvParser のコメントを参照）。
	if after, ok := strings.CutPrefix(rest, "export"); ok && after != "" && strings.ContainsRune("\t\f\r ", rune(after[0])) {
		if trimmed := strings.TrimLeftFunc(after, isEnvSpace); trimmed != "" && trimmed[0] != '\n' {
			rest = trimmed
		}
	}

	// 変数名の終わりを探しながら、変数名の文字を確かめる。
	end, delim := -1, rune(0)
	for i, r := range rest {
		if isEnvSpace(r) {
			continue
		}
		if r == '=' || r == ':' || r == '\n' {
			end, delim = i, r
			break
		}
		if !isEnvNameChar(r) {
			first, _, _ := strings.Cut(rest, "\n")
			return envEntry{}, &envSyntaxError{line: line, reason: fmt.Sprintf("unexpected character %q in variable name %q", string(r), first)}
		}
	}
	var name string
	if end < 0 {
		// 改行で終わらない最後の行は、改行で終えた行と同じく値なしの変数とする。
		name, delim = rest, '\n'
		rest = ""
	} else {
		name = rest[:end]
		rest = rest[end+1:]
	}
	name = strings.TrimRightFunc(name, unicode.IsSpace)
	if name == "" {
		return envEntry{}, &envSyntaxError{line: line, reason: "variable name must not be empty"}
	}
	if strings.ContainsFunc(name, unicode.IsSpace) {
		return envEntry{}, &envSyntaxError{line: line, reason: fmt.Sprintf("variable name must not contain whitespace: %q", name)}
	}
	if delim == '\n' {
		p.pos = len(p.src) - len(rest)
		return envEntry{name: name, line: line}, nil
	}

	rest = strings.TrimLeftFunc(rest, isEnvSpace)
	p.pos = len(p.src) - len(rest)
	value, expand, err := p.value()
	if err != nil {
		return envEntry{}, err
	}
	return envEntry{name: name, value: &value, expand: expand, line: line}, nil
}

// value は、p.pos から始まる値を読み、値の後ろへ進む。2 つ目の戻り値は、値が変数展開の対象かどうかである。
//
// 引用符なしの値は、行末まで読み、空白に続く # から後ろを取り除いたうえで、末尾の空白を取り除く。エスケープは処理しない。
// 引用符で囲んだ値は、閉じ引用符まで読む。改行をまたいでよい。閉じ引用符の後ろは、次の定義の始まりとして skipToStatement が読む。
//   - 二重引用符：\" を " にし、dotenvEscape のエスケープを処理する。展開の対象である。
//   - 一重引用符：\' を ' にし、それ以外のエスケープは処理しない。展開の対象ではない。
//
// 閉じていない引用符はエラーにする。行の番号は開き引用符のある行である。
func (p *dotenvParser) value() (string, bool, *envSyntaxError) {
	rest := p.src[p.pos:]
	if rest == "" || (rest[0] != '"' && rest[0] != '\'') {
		v, _, found := strings.Cut(rest, "\n")
		p.pos += len(v)
		if found {
			p.pos++
		}
		// compose-go と同じく、# の前の空白は ' ' だけを見る。
		v, _, _ = strings.Cut(v, " #")
		return strings.TrimRightFunc(v, unicode.IsSpace), true, nil
	}

	quote := rest[0]
	var b strings.Builder
	escaped := false
	for i := 1; i < len(rest); i++ {
		c := rest[i]
		if c != quote {
			if !escaped && c == '\\' {
				escaped = true
				continue
			}
			if escaped {
				escaped = false
				b.WriteByte('\\')
			}
			b.WriteByte(c)
			continue
		}
		// \" と \' は、閉じ引用符ではなく引用符そのものにする。
		if escaped {
			escaped = false
			b.WriteByte(c)
			continue
		}
		p.pos += i + 1
		if quote == '"' {
			return expandDotenvEscapes(b.String()), true, nil
		}
		return b.String(), false, nil
	}
	first, _, _ := strings.Cut(rest, "\n")
	return "", false, &envSyntaxError{line: p.lineAt(p.pos), reason: "unterminated quoted value " + first}
}

// expandDotenvEscapes は、二重引用符の値 s の中のエスケープを処理する。compose-go v2.17.0 の dotenv/parser.go の expandEscapes と同じである。
//
// \$ は、変数展開で $ そのものになるように $$ にする。
// \0 で始まる 8 進数は、\0 を \ に置き換えてから strconv.UnquoteChar で解釈する（\0101 は A）。
// 解釈できないもの（\0 の後ろの桁が 3 つでないものなど）は、\0 を \ に置き換えた文字列を残す。compose-go と同じ挙動である。
func expandDotenvEscapes(s string) string {
	return dotenvEscape.ReplaceAllStringFunc(s, func(m string) string {
		if m == `\$` {
			return "$$"
		}
		if strings.HasPrefix(m, `\0`) {
			m = strings.Replace(m, `\0`, `\`, 1)
		}
		v, _, _, err := strconv.UnquoteChar(m, '"')
		if err != nil {
			return m
		}
		return string(v)
	})
}

// isEnvSpace は、.env の書式で、変数名の前後と区切りの後ろで読み飛ばす空白かどうかを返す。改行は含まない。
// compose-go v2.17.0 の dotenv/parser.go の isSpace と同じ文字である。
func isEnvSpace(r rune) bool {
	switch r {
	case '\t', '\v', '\f', '\r', ' ', 0x85, 0xA0:
		return true
	}
	return false
}

// isEnvNameChar は、.env の書式の変数名に使える文字かどうかを返す。
// 文字（unicode.IsLetter）、数字（unicode.IsNumber）、_、.、-、[、] である。compose-go v2.17.0 の locateKeyName と同じである。
func isEnvNameChar(r rune) bool {
	switch r {
	case '_', '.', '-', '[', ']':
		return true
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

// parseRawEnv は、data を raw の書式として解析し、定義を書いた順に返す。誤りがあれば、その誤りを返す。
//
// 解析の規則は docker/cli v29.9.3 の pkg/kvfile/kvfile.go の parseKeyValueFile に合わせる。
//   - 行は改行で分け、行末の \r を 1 つ取り除く（bufio.ScanLines と同じ）。1 行目の UTF-8 の BOM を取り除く。
//   - UTF-8 として正しくない行はエラーにする。
//   - 行頭の空白を取り除き、# で始まる行と空行を無視する。
//   - 最初の = で変数名と値に分ける。値は、引用符や # を含めて、行末までそのまま使う。末尾の空白も残す。
//   - 変数名が空の行と、変数名に空白（' ' と '\t'）を含む行はエラーにする。
//   - = を含まない行は、値なしの変数にする。
//
// docker CLI と異なり、行の長さに上限を設けない。docker CLI の上限（bufio.Scanner の 64 KiB）は読み込みの都合によるもので、書式の規則ではないためである。
func parseRawEnv(data []byte) ([]envEntry, *envSyntaxError) {
	src := string(data)
	src = strings.TrimSuffix(src, "\n")
	if src == "" {
		return nil, nil
	}
	var entries []envEntry
	for i, l := range strings.Split(src, "\n") {
		line := i + 1
		l = strings.TrimSuffix(l, "\r")
		if !utf8.ValidString(l) {
			return nil, &envSyntaxError{line: line, reason: "invalid UTF-8 bytes"}
		}
		if i == 0 {
			l = strings.TrimPrefix(l, utf8BOM)
		}
		l = strings.TrimLeftFunc(l, unicode.IsSpace)
		if l == "" || l[0] == '#' {
			continue
		}
		name, value, hasValue := strings.Cut(l, "=")
		if name == "" {
			return nil, &envSyntaxError{line: line, reason: "variable name must not be empty"}
		}
		if strings.ContainsAny(name, " \t") {
			return nil, &envSyntaxError{line: line, reason: fmt.Sprintf("variable name must not contain whitespace: %q", name)}
		}
		e := envEntry{name: name, line: line}
		if hasValue {
			e.value = &value
		}
		entries = append(entries, e)
	}
	return entries, nil
}
