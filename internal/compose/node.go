package compose

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"

	"go.yaml.in/yaml/v4"
)

// YAML の解決済みのタグのうち、解析で区別するものである。
const (
	tagNull  = "!!null"
	tagBool  = "!!bool"
	tagMerge = "!!merge"
)

// Error は compose ファイルの誤りを表す。
//
// Error() の形は <ファイル名>:<行>:<列>: <キーの位置>: <理由> である。
// 原因となった YAML のノードがない場合（ファイルを読めない場合など）は行と列を省き、
// キーの位置がない場合（YAML の構文の誤りなど）はキーの位置を省く。
type Error struct {
	// File はエラーメッセージに使うファイル名である。
	File string
	// Line と Column は原因となった YAML のノードの位置である。1 から数え、0 は位置がないことを表す。
	Line   int
	Column int
	// Path はトップレベルからのキーをドットでつないだ位置である（例：services.db.healthcheck.interval）。
	// 列の要素は [添字] で表す（例：services.app.command[1]）。
	Path string
	// Reason は誤りの理由である。
	Reason string
	// Err は誤りの原因になったエラーである。ないなら nil である。
	Err error
}

// Error は誤りを 1 行の文字列にする。
func (e *Error) Error() string {
	var b bytes.Buffer
	b.WriteString(e.File)
	if e.Line > 0 {
		fmt.Fprintf(&b, ":%d:%d", e.Line, e.Column)
	}
	if e.Path != "" {
		b.WriteString(": ")
		b.WriteString(e.Path)
	}
	b.WriteString(": ")
	b.WriteString(e.Reason)
	return b.String()
}

// Unwrap は誤りの原因になったエラーを返す。
// Load がファイルを読めなかったときに、呼び出し元が errors.Is(err, fs.ErrNotExist) で原因を確かめられるようにするためである。
func (e *Error) Unwrap() error {
	return e.Err
}

// entry はマージキーを展開したあとのマップの 1 要素である。
type entry struct {
	// key は要素のキーの文字列である。
	key string
	// keyNode はキーのノードである。キーの位置を指すエラーに使う。
	keyNode *yaml.Node
	// value は要素の値のノードである。エイリアスは解決していない。
	value *yaml.Node
}

// decoder は 1 つの compose ファイルの解析の状態を持つ。
type decoder struct {
	// file はエラーメッセージに使うファイル名である。
	file string
	// expanded は、マージキーを展開したマップの結果を、マップのノードごとに覚えておく。
	// 同じアンカーを何度もマージキーで取り込んだ場合に、展開を繰り返さないためである。
	// 繰り返すと、アンカーを入れ子にして取り込む回数を倍々に増やしたファイルで、展開の手間がファイルの大きさの指数で増える。
	expanded map[*yaml.Node][]entry
	// expanding は、マージキーの展開の途中にあるマップのノードである。
	// YAML ではアンカーを付けたノードの中からそのアンカーを参照できるので、マージキーが自分自身を取り込む循環を作れる。
	// その循環を検出するために使う。
	expanding map[*yaml.Node]bool
}

// newDecoder は file の解析に使う decoder を作る。
func newDecoder(file string) *decoder {
	return &decoder{
		file:      file,
		expanded:  map[*yaml.Node][]entry{},
		expanding: map[*yaml.Node]bool{},
	}
}

// errorf は、ノード n の位置と、キーの位置 path を持つ Error を作る。
// n が nil なら行と列を省く。
func (d *decoder) errorf(n *yaml.Node, path, format string, args ...any) *Error {
	e := &Error{File: d.file, Path: path, Reason: fmt.Sprintf(format, args...)}
	if n != nil {
		e.Line, e.Column = n.Line, n.Column
	}
	return e
}

// loadDocument は data をちょうど 1 つの YAML 文書として読み、その文書の内容のノードを返す。
// 文書がない場合、2 つ目の文書がある場合、YAML の構文が誤っている場合はエラーにする。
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
	// 文書のノードは、内容のノードを 1 つだけ持つ。
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, d.errorf(&doc, "", "unexpected YAML document structure")
	}
	return doc.Content[0], nil
}

// yamlError は YAML のライブラリが返したエラーを Error に変換する。
// 位置の情報があれば、それを行と列に使う。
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

// checkDuplicateKeys は、n 以下のすべてのマップについて、同じマップの中にキーの重複がないことを確かめる。
//
// 解析が読み飛ばす項目（未対応のキーの値など）の中も確かめる。
// 重複したキーは YAML として誤りであり、どの位置にあっても利用者の書き損じだからである。
// エイリアスは辿らない。エイリアスの参照先はアンカーを付けた位置で確かめるので、辿る必要がない。
// 辿らないことで、自分自身を参照する循環したノードでも止まる。
//
// マージキーで取り込んだキーと明示したキーの関係は、ここでは扱わない。
// ここで比べるのは、ファイルに書いたキー同士だけである。マージキー（<<）を 2 回書いた場合も重複として扱う。
// マージキーと、引用符で囲んだ文字列のキー "<<" は別のキーとして比べる。expand もこの 2 つを別に扱うからである。
func (d *decoder) checkDuplicateKeys(n *yaml.Node, path string) error {
	// keyID はキーを比べるときの同一性である。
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
				// スカラーでないキーは、文字列のキーとして比べられないので重複を確かめない。
				// 解析する位置にあれば、マップを読む段階でエラーになる。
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

// resolve は、n がエイリアスならその参照先を返し、そうでなければ n を返す。
// YAML ではエイリアスにアンカーを付けられないので、参照先がさらにエイリアスであることはない。
func resolve(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		return n.Alias
	}
	return n
}

// isNull は、n が null（~、null、値の省略）かどうかを返す。
func isNull(n *yaml.Node) bool {
	r := resolve(n)
	return r.Kind == yaml.ScalarNode && r.Tag == tagNull
}

// mapping は、n をマップとして読み、マージキーを展開した要素を返す。
// n が null なら、要素のない結果を返す。マップでも null でもなければエラーにする。
//
// 要素の並びは、明示したキーをファイルに書いた位置に置き、マージキーで取り込んだキーをマージキーを書いた位置に置く。
// 同じキーが複数あれば、明示したキーが優先し、次にマージキーに書いた列の先の要素が優先する（YAML 1.1 の merge の意味）。
func (d *decoder) mapping(n *yaml.Node, path string) ([]entry, error) {
	if isNull(n) {
		return nil, nil
	}
	r := resolve(n)
	if r.Kind != yaml.MappingNode {
		return nil, d.errorf(n, path, "must be a mapping")
	}
	return d.expand(r, path)
}

// expand は、マップのノード m のマージキーを展開した要素を返す。
// 結果は d.expanded に覚えておき、同じノードを再び展開しない。
func (d *decoder) expand(m *yaml.Node, path string) ([]entry, error) {
	if es, ok := d.expanded[m]; ok {
		return es, nil
	}
	d.expanding[m] = true
	defer delete(d.expanding, m)

	// 明示したキーを先に集める。マージキーで取り込むキーより優先させるためである。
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
			// 展開の途中にあるマップを取り込むと、展開が終わらない。
			// エラーの位置は、循環を閉じたマージキーの値にする。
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
// v はマップか、マップの列でなければならない。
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

// sequence は、n を列として読み、要素のノードを返す。
// n が null なら nil を返す。列でも null でもなければエラーにする。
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

// stringSequence は、n を文字列の列として読む。
// 列でも null でもなければエラーにし、null の要素もエラーにする。
// null と空の列からは長さ 0 の非 nil の列を返す。呼び出し側は、省略の意味を持たせたい null を先に扱う。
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
// null なら ok を false にして返す。スカラーでなければエラーにする。
//
// スカラーは YAML のタグによらず、書かれた文字列のまま返す（user: 1000 は "1000"）。
// compose の項目の多くは文字列であり、数値や真偽値として解釈し直すと書いた値と変わることがあるためである（0700 と 448 など）。
func (d *decoder) optionalString(n *yaml.Node, path string) (s string, ok bool, err error) {
	if isNull(n) {
		return "", false, nil
	}
	r := resolve(n)
	if r.Kind != yaml.ScalarNode {
		return "", false, d.errorf(n, path, "must be a string")
	}
	return r.Value, true, nil
}

// requiredString は、n を文字列として読む。null も含めて、スカラーでなければエラーにする。
// 列の要素のように、省略という意味を持たない位置で使う。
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
// タグが !!bool のスカラー（true、True、TRUE、false、False、FALSE）だけを受け付ける。
// 引用符で囲んだ "true" は文字列なので、エラーにする。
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

// joinKey は、キーの位置 path の下のキー key の位置を返す。
func joinKey(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// joinIndex は、キーの位置 path の列の i 番目の要素の位置を返す。
func joinIndex(path string, i int) string {
	return path + "[" + strconv.Itoa(i) + "]"
}
