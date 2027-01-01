package compose

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// YAML のライブラリが各ノードに付けるタグのうち、解析で見分ける必要があるものである。
// 引用符で囲まない ~、null、空の値には !!null、true や false には !!bool、3 や -1 のような整数には !!int、マージキー << には !!merge が付く。
// 引用符で囲んだ "null" や "<<" は文字列なので !!str になり、これらとは区別される。
const (
	tagNull  = "!!null"
	tagBool  = "!!bool"
	tagInt   = "!!int"
	tagMerge = "!!merge"
)

// Error は compose ファイルの誤りを表す。Parse が返すエラーと、Load が返すプログラムの誤り以外のエラーは、すべてこの型である。
//
// Error() は、たとえば c.yml:5:17: services.a.healthcheck.interval: invalid duration "10" のような 1 行を返す。
// 形は <ファイル名>:<行>:<列>: <キーの位置>: <理由> である。
// 位置を特定できない誤り（ファイルを読めない場合など）では行と列を省き、
// 行だけを特定できる誤り（env_file のファイルの中身の誤り）では列を省いて <ファイル名>:<行>: <キーの位置>: <理由> とする。
// どのキーにも属さない誤り（YAML の構文の誤りなど）ではキーの位置を省く。
type Error struct {
	// File は、誤りのあるファイルのパスである。
	// compose ファイルの誤りでは、Load に渡したパスか Parse に渡したファイル名である。
	// Load が読む .env、--env-file、env_file のファイルの誤りでは、そのファイルを解決したパスである。
	File string
	// Line と Column は、誤りのある値やキーがファイルの中で始まる位置である。
	// どちらも 1 から数え、0 は位置を特定できないことを表す。Line が正で Column が 0 なら、行だけを特定できることを表す。
	Line   int
	Column int
	// Path は、誤りのある値をトップレベルから辿るキーを、ドットでつないだものである（例：services.db.healthcheck.interval）。
	// リストの要素は、0 から数えた添字を [] で囲んで表す（例：services.app.command[1]）。
	Path string
	// Reason は誤りの内容である（例：invalid duration "10"）。
	Reason string
	// Err は、誤りの原因になった下位のエラー（ファイルの読み込みや YAML のライブラリのエラー）である。ないなら nil である。
	Err error
}

// Error は、型の説明にある形の 1 行の文字列を返す。
func (e *Error) Error() string {
	return formatLocated(e.File, e.Line, e.Column, e.Path, e.Reason)
}

// Unwrap は Err を返す。
// Load がファイルを読めなかったときに、呼び出し元が errors.Is(err, fs.ErrNotExist) のように原因を確かめられるようにするためである。
func (e *Error) Unwrap() error {
	return e.Err
}

// Warning は、ビルドを止めないが利用者に知らせる箇所を表す。Project.Warnings に入る。
//
// 警告の対象は次のとおりである。並ぶ順は Project.Warnings のコメントに書いてある。
//   - ocicompose が対応しないキーと値、required: false で依存先がファイルにない依存、焼き込まずに無視する bind
//   - --interpolate での未定義の変数と、--interpolate なしで書いた変数の記法
//   - YAML 1.1 と 1.2 で真偽値の解釈が異なる値
//   - 読めない .env のファイル
//
// File は、compose ファイルのほか、.env、--env-file、env_file のファイルのパスにもなる。
// String() は Error.Error() と同じ形（<ファイル名>:<行>:<列>: <キーの位置>: <理由>）の 1 行を返す。
// 各フィールドの意味は Error の同じ名前のフィールドと同じである。
type Warning struct {
	File   string
	Line   int
	Column int
	Path   string
	Reason string
}

// String は、型の説明にある形の 1 行の文字列を返す。
func (w Warning) String() string {
	return formatLocated(w.File, w.Line, w.Column, w.Path, w.Reason)
}

// formatLocated は、Error と Warning の 1 行の文字列を作る。形は Error の説明のとおりである。
// line が 0 なら行と列を省き、line が正で column が 0 なら列だけを省き、path が空ならキーの位置を省く。
func formatLocated(file string, line, column int, path, reason string) string {
	var b strings.Builder
	b.WriteString(file)
	switch {
	case line > 0 && column > 0:
		fmt.Fprintf(&b, ":%d:%d", line, column)
	case line > 0:
		fmt.Fprintf(&b, ":%d", line)
	}
	if path != "" {
		b.WriteString(": ")
		b.WriteString(path)
	}
	b.WriteString(": ")
	b.WriteString(reason)
	return b.String()
}

// entry は、マップに書いたキーと値の 1 組である。
// マージキー（<<）で別のマップから取り込んだ組も、マップに直接書いた組と同じ形で表す。
type entry struct {
	// key はキーの文字列である。
	key string
	// keyNode はキーのノードである。サービス名の誤りのように、キーそのものを指すエラーの位置に使う。
	keyNode *yaml.Node
	// value は値のノードである。エイリアス（*name）のまま入っていることがあるので、読む側で resolve する。
	value *yaml.Node
}

// decoder は、1 つの compose ファイルを解析する間の状態を持つ。
type decoder struct {
	// file は、エラーの File に入れるファイル名である。
	file string
	// expanded は、expand がマップのノードごとに作った entry のスライスである。
	// 同じマップを何度取り込んでも、2 回目からはこの結果を返す。
	// これがないと、1 つ前の段を 2 回ずつ取り込むアンカーを 40 段重ねたファイルで、取り込みが 2 の 40 乗回に増える。
	expanded map[*yaml.Node][]entry
	// expanding は、expand が処理している途中のマップのノードである。
	// YAML では、アンカーを付けたマップの中から、そのアンカーをマージキーで取り込める（a: &x {<<: *x}）。
	// 処理中のマップを取り込もうとしたら、この循環としてエラーにする。
	expanding map[*yaml.Node]bool
	// warnings は、解析中に見つけた警告である。見つけた順に並ぶ。解析に成功したら Project.Warnings に入れる。
	warnings []Warning
	// vars は、変数展開に使う変数である（ParseOptions.Vars）。
	vars Variables
	// visited は、interpolate がたどったノードと、その構造上の位置の組である。アンカーで共有したノードを 1 回だけたどるために使う。
	// 位置を含める理由は interpolate のコメントを参照。
	visited map[visit]bool
	// interpolated は、interpolate が展開したノードのうち、展開する前の値が $ を含んでいたものである。
	// retries などを、展開した値に限って文字列から変換するために使う。
	interpolated map[*yaml.Node]bool
	// syntaxChecked は、checkSyntax が変数の記法を確かめたノードである。アンカーで共有したノードを 1 回だけ警告するために使う。
	syntaxChecked map[*yaml.Node]bool
	// quiet は、quietly が警告を出さずに書き方だけを確かめている間 true である。
	// true の間は、warnf は警告を加えず、checkSyntax は何もしない。
	quiet bool
	// used は、compose ファイルの値の展開に使い、定義されていた変数の名前である。Project.InterpolatedVars を作るために使う。
	used map[string]bool
	// bakeBinds は、bind を焼き込むかどうかである（ParseOptions.BakeBinds）。
	bakeBinds bool
	// discardEnvValues は、environment の値を呼び出し側が捨てるかどうかである（ParseOptions.DiscardEnvValues）。
	discardEnvValues bool
	// projectName と projectNameSource は、明示したプロジェクト名とその出どころである（ParseOptions.ProjectName と ProjectNameSource）。
	projectName       string
	projectNameSource ProjectNameSource
	// dirName は、compose ファイルのディレクトリの名前である（ParseOptions.DirName）。
	dirName string
	// buildKeys は、イメージ名を補うサービスの名前から、その build のキーのノードへの対応である。
	// プロジェクト名を決められない場合のエラーの位置に使う（fillBuiltImages）。
	buildKeys map[string]*yaml.Node
}

// newDecoder は、ファイル名 file の compose ファイルを、変数 vars で解析する decoder を作る。
func newDecoder(file string, vars Variables) *decoder {
	return &decoder{
		file:          file,
		expanded:      map[*yaml.Node][]entry{},
		expanding:     map[*yaml.Node]bool{},
		vars:          vars,
		visited:       map[visit]bool{},
		interpolated:  map[*yaml.Node]bool{},
		syntaxChecked: map[*yaml.Node]bool{},
		used:          map[string]bool{},
		buildKeys:     map[string]*yaml.Node{},
	}
}

// errorf は、ノード n の行と列、キーの位置 path、fmt.Sprintf(format, args...) の内容を持つ Error を作る。
// n が nil なら、行と列を 0（位置なし）にする。
func (d *decoder) errorf(n *yaml.Node, path, format string, args ...any) *Error {
	e := &Error{File: d.file, Path: path, Reason: fmt.Sprintf(format, args...)}
	if n != nil {
		e.Line, e.Column = n.Line, n.Column
	}
	return e
}

// warnf は、ノード n の行と列、キーの位置 path、fmt.Sprintf(format, args...) の内容を持つ警告を d.warnings に加える。
// n が nil なら、行と列を 0（位置なし）にする。
// d.quiet の間は何もしない（quietly を参照）。
func (d *decoder) warnf(n *yaml.Node, path, format string, args ...any) {
	if d.quiet {
		return
	}
	w := Warning{File: d.file, Path: path, Reason: fmt.Sprintf(format, args...)}
	if n != nil {
		w.Line, w.Column = n.Line, n.Column
	}
	d.warnings = append(d.warnings, w)
}

// quietly は、警告を出さずに fn を実行し、fn が返したエラーを返す。
// 書き方の誤りだけを先に確かめ、警告は改めて読むときに出す処理（volumes）に使う。
// fn の間は、warnf は警告を加えず、checkSyntax は変数の記法を確かめたノードを記録しない。
// 記録すると、アンカーで共有したノードを改めて読むときに、1 回だけの警告を出せなくなるためである。
// fn の中で読んだ結果は、d.expanded の取り込みの結果のほかには decoder に残らない。
func (d *decoder) quietly(fn func() error) error {
	d.quiet = true
	defer func() { d.quiet = false }()
	return fn()
}

// loadDocument は、data がちょうど 1 つの YAML 文書であることを確かめ、その文書のトップレベルの値のノードを返す。
// 文書がない場合（空のファイル、コメントだけのファイル）、--- で区切った 2 つ目の文書がある場合、
// YAML の構文が誤っている場合はエラーにする。
func (d *decoder) loadDocument(data []byte) (*yaml.Node, error) {
	loader, err := yaml.NewLoader(bytes.NewReader(data))
	if err != nil {
		return nil, d.yamlError(err)
	}
	var doc yaml.Node
	if err := loader.Load(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, d.errorf(nil, "", "file contains no YAML document")
		}
		return nil, d.yamlError(err)
	}
	var second yaml.Node
	switch err := loader.Load(&second); {
	case err == nil:
		return nil, d.errorf(&second, "", "file must contain exactly one YAML document")
	case !errors.Is(err, io.EOF):
		return nil, d.yamlError(err)
	}
	// ライブラリが返す文書のノードは、トップレベルの値のノードを Content に 1 つだけ持つ。
	// それ以外の形は想定していないので、先へ進まずにエラーにする。
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, d.errorf(&doc, "", "unexpected YAML document structure")
	}
	return doc.Content[0], nil
}

// yamlError は、YAML のライブラリが返したエラーを Error に変換する。
// ライブラリのエラーが位置を持っていれば、それを行と列に使う。
// 何を読んでいる途中だったかの補足（例：while parsing a flow sequence）があれば、その位置とともに括弧で添える。
func (d *decoder) yamlError(err error) *Error {
	le, ok := errors.AsType[*yaml.LoadError](err)
	if !ok {
		return &Error{File: d.file, Reason: "invalid YAML: " + err.Error(), Err: err}
	}
	reason := "invalid YAML: " + le.Message
	if le.ContextMsg != "" {
		reason += " (" + le.ContextMsg
		if le.ContextMark.Line > 0 {
			reason += fmt.Sprintf(" at %d:%d", le.ContextMark.Line, le.ContextMark.Column)
		}
		reason += ")"
	}
	return &Error{File: d.file, Line: le.Mark.Line, Column: le.Mark.Column, Reason: reason, Err: err}
}

// checkDuplicateKeys は、n とその中のすべてのマップについて、1 つのマップに同じキーを 2 回書いていないことを確かめる。
// YAML のライブラリは、yaml.Node に読み込むときにはキーの重複を検出しないので、ここで確かめる。
//
// ports や networks のように解析では読み飛ばす項目の中も確かめる。
// 重複したキーは YAML として誤りであり、どこにあっても書き損じだからである。
//
// エイリアス（*name）は参照先へ辿らない。参照先は、アンカー（&name）を付けて書いた場所で確かめ済みだからである。
// 辿らないので、自分自身を参照するアンカー（a: &x [*x]）があっても止まる。
//
// 比べるのは、1 つのマップに直接書いたキー同士だけである。
// マージキー（<<）で取り込んだキーと直接書いたキーが同じ名前なのは、上書きのための正しい書き方なので、重複として扱わない。
// マージキーそのものを 2 回書いた場合は重複として扱う。
// マージキーと、引用符で囲んだ文字列のキー "<<" は、別のキーとして比べる。expand もこの 2 つを別のキーとして扱うからである。
func (d *decoder) checkDuplicateKeys(n *yaml.Node, path string) error {
	// keyID は、2 つのキーを同じキーとみなすかどうかを決める値である。マージキーかどうかと、キーの文字列の両方で比べる。
	type keyID struct {
		merge bool
		value string
	}
	switch n.Kind {
	case yaml.MappingNode:
		seen := map[keyID]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			kr := resolve(k)
			var childPath string
			if kr.Kind == yaml.ScalarNode {
				id := keyID{merge: kr.Tag == tagMerge, value: kr.Value}
				if seen[id] {
					return d.errorf(k, joinKey(path, kr.Value), "duplicate key %q", kr.Value)
				}
				seen[id] = true
				childPath = joinKey(path, kr.Value)
			} else {
				// リストやマップをキーにしたもの（[k]: v）は、文字列として比べられないので重複を確かめない。
				// 解析で読む位置にあれば、expand がキーは文字列でなければならないとしてエラーにする。
				childPath = path
			}
			if err := d.checkDuplicateKeys(k, childPath); err != nil {
				return err
			}
			if err := d.checkDuplicateKeys(v, childPath); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			if err := d.checkDuplicateKeys(c, joinIndex(path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolve は、n がエイリアス（*name）なら、アンカー（&name）を付けた参照先のノードを返す。エイリアスでなければ n を返す。
// YAML ではエイリアスにアンカーを付けられないので、参照先がさらにエイリアスであることはなく、1 回辿れば足りる。
func resolve(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		return n.Alias
	}
	return n
}

// isNull は、n が null（引用符のない ~ や null、または key: のように値を書かずに終えたもの）かどうかを返す。
// compose ファイルの値の null は、その項目を書かなかったのと同じに扱う。
func isNull(n *yaml.Node) bool {
	r := resolve(n)
	return r.Kind == yaml.ScalarNode && r.Tag == tagNull
}

// mapping は、n をマップとして読み、マージキーで取り込んだ組も含めて、キーと値の組を返す。組の決め方と並びは expand のとおりである。
// n が null なら nil を返す。マップでも null でもなければエラーにする。
//
// 返すスライスは、d.expanded が持つ結果の複製である。
// 呼び出し側が並べ替えなどの書き換えをしても、同じマップを次に読むときの結果が変わらないようにするためである。
func (d *decoder) mapping(n *yaml.Node, path string) ([]entry, error) {
	if isNull(n) {
		return nil, nil
	}
	r := resolve(n)
	if r.Kind != yaml.MappingNode {
		return nil, d.errorf(n, path, "must be a mapping")
	}
	es, err := d.expand(r, path)
	if err != nil {
		return nil, err
	}
	return slices.Clone(es), nil
}

// expand は、マップのノード m に直接書いた組と、マージキー（<<）で取り込んだ組を、1 つのスライスにまとめて返す。
// 結果は d.expanded に入れ、同じ m について再び呼ばれたらそれを返す。
//
// 同じキーの組が複数あれば、1 つだけを残す。残す組は YAML 1.1 の merge の規則で決める。
//   - m に直接書いた組は、マージキーで取り込んだ組より優先する。
//   - マージキーにリスト（<<: [*a, *b]）を書いた場合は、リストの先の要素から取り込んだ組が優先する。
//
// 組はファイルに書いた順に並べる。直接書いた組は書いた位置に、取り込んだ組はマージキーを書いた位置に置く。
// environment をマップで書いた場合の変数の並びは、この順になる。
func (d *decoder) expand(m *yaml.Node, path string) ([]entry, error) {
	if es, ok := d.expanded[m]; ok {
		return es, nil
	}
	d.expanding[m] = true
	defer delete(d.expanding, m)

	// m に直接書いたキーを先に集める。マージキーで取り込む組のうち、これらと同じキーのものは捨てる。
	explicit := map[string]bool{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := resolve(m.Content[i])
		if k.Kind != yaml.ScalarNode {
			return nil, d.errorf(m.Content[i], path, "mapping key must be a scalar")
		}
		if k.Tag != tagMerge {
			explicit[k.Value] = true
		}
	}

	var es []entry
	// added は、es に入れた組のキーである。リストの後の要素から取り込む同じキーの組を捨てるために使う。
	added := map[string]bool{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		kr := resolve(k)
		if kr.Tag != tagMerge {
			es = append(es, entry{key: kr.Value, keyNode: k, value: v})
			added[kr.Value] = true
			continue
		}
		sources, err := d.mergeSources(v, path)
		if err != nil {
			return nil, err
		}
		for _, src := range sources {
			// 処理している途中のマップを取り込むと、取り込みが終わらない。
			// エラーの位置は、そのマップを取り込もうとしたマージキーの値（*name）にする。
			if d.expanding[src] {
				return nil, d.errorf(v, path, "merge key includes the mapping itself")
			}
			merged, err := d.expand(src, path)
			if err != nil {
				return nil, err
			}
			for _, e := range merged {
				if explicit[e.key] || added[e.key] {
					continue
				}
				es = append(es, e)
				added[e.key] = true
			}
		}
	}
	d.expanded[m] = es
	return es, nil
}

// mergeSources は、マージキーの値 v から、取り込むマップのノードを書いた順に返す。
// v は、マップ（<<: *a）か、マップを要素とするリスト（<<: [*a, *b]）でなければならない。それ以外はエラーにする。
func (d *decoder) mergeSources(v *yaml.Node, path string) ([]*yaml.Node, error) {
	r := resolve(v)
	switch r.Kind {
	case yaml.MappingNode:
		return []*yaml.Node{r}, nil
	case yaml.SequenceNode:
		sources := make([]*yaml.Node, 0, len(r.Content))
		for _, c := range r.Content {
			cr := resolve(c)
			if cr.Kind != yaml.MappingNode {
				return nil, d.errorf(c, path, "merge key value must be a mapping or a sequence of mappings")
			}
			sources = append(sources, cr)
		}
		return sources, nil
	default:
		return nil, d.errorf(v, path, "merge key value must be a mapping or a sequence of mappings")
	}
}

// sequence は、n をリストとして読み、要素のノードを返す。
// n が null なら nil を返す。リストでも null でもなければエラーにする。
func (d *decoder) sequence(n *yaml.Node, path string) ([]*yaml.Node, error) {
	if isNull(n) {
		return nil, nil
	}
	r := resolve(n)
	if r.Kind != yaml.SequenceNode {
		return nil, d.errorf(n, path, "must be a sequence")
	}
	return r.Content, nil
}

// stringSequence は、n を文字列のリストとして読み、文字列のスライスを返す。
// リストでも null でもなければエラーにし、文字列でない要素（null を含む）もエラーにする。
// n が null でも空のリストでも、長さ 0 の（nil でない）スライスを返す。
// null を書かなかったものとして nil にしたい呼び出し側は、この関数を呼ぶ前に null を扱う。
func (d *decoder) stringSequence(n *yaml.Node, path string) ([]string, error) {
	items, err := d.sequence(n, path)
	if err != nil {
		return nil, err
	}
	ss := make([]string, 0, len(items))
	for i, c := range items {
		s, err := d.requiredString(c, joinIndex(path, i))
		if err != nil {
			return nil, err
		}
		ss = append(ss, s)
	}
	return ss, nil
}

// optionalString は、n を文字列として読む。
// null なら ok を false にして返す。リストやマップならエラーにする。
//
// 数値や真偽値も、ファイルに書いた文字のまま返す（user: 1000 は "1000"、NUM: 010 は "010"）。
// 数値として読んでから文字列に戻すと、8 進数として読んだ 010 が "8" になるように、書いた値と変わることがあるためである。
// --interpolate なしなら、checkSyntax で変数の記法を警告する。
func (d *decoder) optionalString(n *yaml.Node, path string) (s string, ok bool, err error) {
	s, ok, err = d.scalarString(n, path)
	if ok {
		d.checkSyntax(n, path)
	}
	return s, ok, err
}

// scalarString は、optionalString と同じ規則で n を文字列として読む。変数の記法は確かめない。
func (d *decoder) scalarString(n *yaml.Node, path string) (s string, ok bool, err error) {
	if isNull(n) {
		return "", false, nil
	}
	r := resolve(n)
	if r.Kind != yaml.ScalarNode {
		return "", false, d.errorf(n, path, "must be a string")
	}
	return r.Value, true, nil
}

// requiredString は、n を文字列として読む。optionalString と違い、null もエラーにする。
// リストの要素のように、null に書かなかったという意味を持たせられない位置で使う。
func (d *decoder) requiredString(n *yaml.Node, path string) (string, error) {
	s, ok, err := d.optionalString(n, path)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", d.errorf(n, path, "must be a string")
	}
	return s, nil
}

// optionalBool は、n を真偽値として読む。null なら false を返す。
// 受け付けるのは、引用符で囲まない true、True、TRUE、false、False、FALSE だけである。
// 引用符で囲んだ "true" や、YAML 1.1 では真偽値だった yes と no は文字列なので、エラーにする。
func (d *decoder) optionalBool(n *yaml.Node, path string) (bool, error) {
	if isNull(n) {
		return false, nil
	}
	r := resolve(n)
	if r.Kind == yaml.ScalarNode && r.Tag == tagBool {
		if b, err := strconv.ParseBool(r.Value); err == nil {
			return b, nil
		}
	}
	return false, d.errorf(n, path, "must be a boolean")
}

// trueByDefault は、compose の仕様で既定値が true の真偽値 n を、read で読む。null なら、書かなかった場合と同じく true を返す。
// read には optionalBool か interpolatedBool を渡す。どちらも null を false として返すので、read を呼ぶ前に null を除く。
// 書かなかった場合の true は、呼び出し側が初期値として持つ。
func (d *decoder) trueByDefault(n *yaml.Node, path string, read func(*yaml.Node, string) (bool, error)) (bool, error) {
	if isNull(n) {
		return true, nil
	}
	return read(n, path)
}

// joinKey は、キーの位置 path の下にあるキー key の位置を返す（services と a から services.a）。
func joinKey(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// joinIndex は、キーの位置 path にあるリストの、0 から数えて i 番目の要素の位置を返す（services.a.command と 1 から services.a.command[1]）。
func joinIndex(path string, i int) string {
	return path + "[" + strconv.Itoa(i) + "]"
}
