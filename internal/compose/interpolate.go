package compose

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/sirupsen/logrus"
	"go.yaml.in/yaml/v4"
)

// このファイルは、--interpolate による変数展開（docs/design.md の「変数展開」）を受け持つ。
//
// 展開の処理そのものは go.mod の版の compose-go の template パッケージに任せる。
// 利用者が手元で使う docker compose と同じ展開をするためである。docker compose も compose-go で展開する。

// Variables は、compose ファイルの値の展開に使う変数である。ParseOptions.Vars に入れる。
// ゼロ値は、展開しないこと（変数の記法を書いたとおりの文字列として使い、警告すること）を表す。
type Variables struct {
	// Interpolate は、変数を展開するかどうかである。
	Interpolate bool
	// Lookup は、変数の値を探す関数である。2 つ目の戻り値は、変数が定義されているかどうかである。
	// 空文字列の値と未定義を区別するためである。Interpolate が true のときだけ使う。
	// nil なら、すべての変数を未定義として扱う。
	Lookup func(name string) (value string, ok bool)
}

// tagStr は、YAML のライブラリが文字列のスカラーに付けるタグである。
// 変数展開の対象は、このタグのスカラーだけである。
const tagStr = "!!str"

// unsetWarning は、未定義の変数を空文字列にしたことの警告の理由である。%q に変数名が入る。
const unsetWarning = "variable %q is not set; using an empty string"

// logrusMu は、logrus の標準ロガーの出力先とフックを差し替えている間を守る。
// 標準ロガーはプロセス全体で共有する状態なので、複数のゴルーチンが同時に Load や Parse を呼んでも、
// 差し替えと復元が入り組まないようにするためである。
var logrusMu sync.Mutex

// unsetMessage は、compose-go の template パッケージが、未定義の変数を空文字列にしたときに logrus に書く警告である。
// compose-go v2.17.0 の DefaultReplacementAppliedFunc は、logrus.Warnf("The %q variable is not set. Defaulting to a blank string.", name) と書く。
// 1 つ目のグループは、%q で引用符を付けた変数名である。
// この形は compose-go の版に依存する。形が変わったら、未定義の変数の警告を確かめる単体テストが失敗する。
var unsetMessage = regexp.MustCompile(`^The ("(?:[^"\\]|\\.)*") variable is not set\. Defaulting to a blank string\.$`)

// unsetHook は、logrus の警告のうち unsetMessage に一致するものから変数名を集めるフックである。
type unsetHook struct {
	// names は、集めた変数名である。logrus に書かれた順に並び、重複を除かない。
	names []string
}

// Levels は、フックを呼ぶ水準を返す。compose-go は未定義の変数を警告の水準で書くので、警告だけでよい。
func (h *unsetHook) Levels() []logrus.Level {
	return []logrus.Level{logrus.WarnLevel}
}

// Fire は、警告 e が未定義の変数の警告なら、その変数名を names に加える。それ以外の警告は捨てる。
func (h *unsetHook) Fire(e *logrus.Entry) error {
	m := unsetMessage.FindStringSubmatch(e.Message)
	if m == nil {
		return nil
	}
	// 名前を取り出せない行は、ほかの logrus の行と同じく捨てる。
	// フックが返すエラーは logrus が標準エラー出力に書いてしまうので、エラーは返さない。
	name, err := strconv.Unquote(m[1])
	if err != nil {
		return nil
	}
	h.names = append(h.names, name)
	return nil
}

// captureUnset は fn を実行し、その間に compose-go が未定義の変数として logrus に警告した変数名を、警告された順に返す。
//
// compose-go は、既定値（${A:-${B}} の ${B}）、+ の値、? のメッセージの中の参照を、
// template.WithoutLogging を引き継がない template.Substitute で展開する。
// そのため、未定義の変数を logrus に書かせない手段がなく、docker compose と同じ条件で警告を出すには、logrus の警告を受け取るしかない。
// fn を実行している間だけ、標準ロガーの出力先を io.Discard にし、フックを unsetHook だけに差し替える。
// 標準ロガーの水準が警告より低い（警告を書かない）設定なら、フックが呼ばれるように水準も警告に上げる。出力先を捨てているので、ほかの出力は増えない。
// fn が戻ったら、出力先、フック、水準を元に戻す。
//
// compose.Load は、イメージの取得や docker の実行より前に、1 つのゴルーチンで動く。
// そのため、ほかの処理が logrus に書いた行を、この間に捨ててしまうことはない。
func captureUnset(fn func()) []string {
	logrusMu.Lock()
	defer logrusMu.Unlock()

	l := logrus.StandardLogger()
	hook := &unsetHook{}
	hooks := logrus.LevelHooks{}
	hooks.Add(hook)
	oldHooks := l.ReplaceHooks(hooks)
	oldOut := l.Out
	oldLevel := l.GetLevel()
	l.SetOutput(io.Discard)
	if !l.IsLevelEnabled(logrus.WarnLevel) {
		l.SetLevel(logrus.WarnLevel)
	}
	defer func() {
		l.SetLevel(oldLevel)
		l.SetOutput(oldOut)
		l.ReplaceHooks(oldHooks)
	}()

	fn()
	return hook.names
}

// substitute は、値 value の変数を lookup で探して展開する。
// 2 つ目の戻り値は、未定義だったので空文字列にした変数の名前である。重複を除き、最初に現れた順に並べる。
// 3 つ目の戻り値は、compose-go の template パッケージが返したエラーである。理由の文字列は substituteReason で作る。
//
// 展開には template.SubstituteWithOptions を使う。パターンは指定せず、既定の template.DefaultPattern のままにする。$$ は $ になる。
// template.WithoutLogging は渡さない。渡すと最上位の参照だけが警告されなくなり、入れ子の参照と条件がそろわないためである。
// docker compose（compose-go の loader）も template.Substitute で展開するので、すべての参照を警告する。
func substitute(value string, lookup func(string) (string, bool)) (string, []string, error) {
	var out string
	var err error
	names := captureUnset(func() {
		out, err = template.SubstituteWithOptions(value, lookup)
	})
	if err != nil {
		return "", nil, err
	}
	var unset []string
	for _, n := range names {
		if !slices.Contains(unset, n) {
			unset = append(unset, n)
		}
	}
	return out, unset, nil
}

// substituteReason は、substitute が返したエラー err から、Error の Reason に入れる文字列を作る。
//
// compose-go v2.18.0 以降の SubstituteWithOptions は、1 つの値の中の失敗した参照をすべて集め、errors.Join で返すことがある。
// その場合も、errors.As で最初に見つかった template.MissingRequiredError か template.InvalidTemplateError を、1 つの理由として報告する。
// compose.Load は最初に見つけた 1 つの誤りを返す形を保つためである。v2.17.0 は最初の 1 つだけを返すので、この扱いは版によらず同じ結果になる。
func substituteReason(err error) string {
	if mr, ok := errors.AsType[*template.MissingRequiredError](err); ok {
		// MissingRequiredError の Error() は、required variable NOPE is missing a value: nope is required の形であり、変数名とメッセージを含む。
		return mr.Error()
	}
	if it, ok := errors.AsType[*template.InvalidTemplateError](err); ok {
		return fmt.Sprintf(`invalid interpolation format %q; write "$$" for a literal "$"`, it.Template)
	}
	return "cannot interpolate: " + err.Error()
}

// substituteAt は、ファイル file の行 line に書いた値 value を、substitute で lookup を使って展開する。
// path はキーの位置であり、どのキーにも属さない値（.env と --env-file のファイルの変数）では空である。
// 2 つ目の戻り値は、未定義だったので空文字列にした変数の警告である。
//
// 行だけを特定できるファイル（.env、--env-file、env_file のファイル）の値の展開に使う。
// 展開のエラーと未定義の変数の警告は、File を file、Line を line、Column を 0、Path を path とする。
func substituteAt(value string, lookup func(string) (string, bool), file string, line int, path string) (string, []Warning, error) {
	v, unset, err := substitute(value, lookup)
	if err != nil {
		return "", nil, &Error{File: file, Line: line, Path: path, Reason: substituteReason(err), Err: err}
	}
	var warnings []Warning
	for _, name := range unset {
		warnings = append(warnings, Warning{File: file, Line: line, Path: path, Reason: fmt.Sprintf(unsetWarning, name)})
	}
	return v, warnings, nil
}

// firstSyntax は、値 s の中で最初に見つかった変数の記法（$VAR、${...}、$$）を返す。見つからなければ空文字列を返す。
//
// 記法の判定には、展開と同じ規則で見つけるために template.DefaultPattern を使う。
// $ のあとに名前も { も $ も続かない値（例：5$）は記法ではない。
// DefaultPattern は、${A}-${B} のように閉じ括弧のあとに続く記法まで 1 つの一致として返すことがあるので、
// ${ で始まる一致は、compose-go が 1 つの参照として扱う範囲（最初に対応の取れた閉じ括弧まで）に切り詰める。
func firstSyntax(s string) string {
	m := template.DefaultPattern.FindString(s)
	if !strings.HasPrefix(m, "${") {
		return m
	}
	depth := 0
	for i := 0; i < len(m); i++ {
		switch m[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return m[:i+1]
			}
		}
	}
	return m
}

// syntaxWarning は、--interpolate なしで変数の記法を書いた値の警告の理由を作る。syntax は firstSyntax が返した記法である。
func syntaxWarning(syntax string) string {
	return fmt.Sprintf("contains variable syntax %q but --interpolate is not set; the value is used as written", syntax)
}

// lookup は、compose ファイルの値の展開に使う探索関数である。
// d.vars.Lookup で見つかった変数の名前を d.used に記録する。Project.InterpolatedVars を作るためである。
func (d *decoder) lookup(name string) (string, bool) {
	if d.vars.Lookup == nil {
		return "", false
	}
	v, ok := d.vars.Lookup(name)
	if ok {
		d.used[name] = true
	}
	return v, ok
}

// position は、interpolate がたどるノードの、compose ファイルの構造の中での位置である。
// 値を捨てる environment を、キーの位置の文字列（サービス名が . を含みうる）に頼らずに見分けるために使う。
type position int

const (
	// posOther は、次のどれでもない位置である。
	posOther position = iota
	// posRoot は、トップレベルのマップである。
	posRoot
	// posServices は、トップレベルの services の値である。
	posServices
	// posService は、services の下の 1 つのサービスの設定である。
	posService
	// posEnvironment は、サービスの environment の値である。
	posEnvironment
)

// child は、位置 p のマップの、キー key の値の位置を返す。
func (p position) child(key string) position {
	switch {
	case p == posRoot && key == "services":
		return posServices
	case p == posServices:
		return posService
	case p == posService && key == "environment":
		return posEnvironment
	}
	return posOther
}

// visit は、interpolate がたどったノードと、その位置の組である。
type visit struct {
	node *yaml.Node
	pos  position
}

// interpolate は、ノード n とその下のすべての値を展開する。p は n の位置、pos は構造の中での位置である。
// Parse が、checkDuplicateKeys のあと、decoder の各関数が値を読む前に呼ぶ。
// docker compose が、型の変換とスキーマの検証の前に展開するのと同じ順序である。
//
// 展開の対象は、マップの値とリストの要素のうち、タグが !!str のスカラーだけである。
//   - キーは展開しない。キーの下（[k]: v の [k]）もたどらない。
//   - !!null、!!bool、!!int などのスカラーは変数の記法を含みえないので、そのまま残す。
//   - ocicompose が無視するキー（未対応のキーと x- で始まるキー）の値も展開する。
//     docker compose はファイル全体を展開するので、${VAR:?message} のエラーと未定義の変数の警告をそろえるためである。
//
// アンカーとエイリアスで共有したノードは、最初にたどった位置で 1 回だけ展開する。エラーと警告の位置は、その最初の位置である。
// 展開した結果はノードの Value に書き戻し、タグは !!str のまま変えない。${X} が空文字列になっても null にはならない。
// 展開する前の値が $ を含んでいたノードは d.interpolated に記録する。retries などの型の変換を、展開した値だけに行うためである。
//
// d.discardEnvValues なら、サービスの environment の値（posEnvironment）はたどらない。値を捨てるので、展開の結果もエラーも警告も要らないためである。
// アンカーで共有したノードは、environment 以外の位置（x- で始まるキーの下など）からもたどれば、その位置で展開する。
// マップとリストを、ノードと位置の組ごとに 1 回たどるのはこのためである。
// 同じサービスの設定を services の下と x- のキーの下で共有した場合に、先に services の下でたどっても、x- のキーの下の environment を展開できる。
// スカラーは位置によらず 1 回だけ展開する。2 回展開すると、展開した値に含まれる $ をさらに展開してしまうためである。
//
// 未定義の変数は空文字列にして、値のノードの位置で警告する。
// ${VAR:?message} と閉じていない ${ などのエラーは、値のノードの位置の *Error にする。
func (d *decoder) interpolate(n *yaml.Node, p string, pos position) error {
	if d.discardEnvValues && pos == posEnvironment {
		return nil
	}
	if n.Kind == yaml.AliasNode {
		if n.Alias == nil {
			return nil
		}
		return d.interpolate(n.Alias, p, pos)
	}
	key := visit{node: n, pos: pos}
	if n.Kind == yaml.ScalarNode {
		key.pos = posOther
	}
	if d.visited[key] {
		return nil
	}
	d.visited[key] = true
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := resolve(n.Content[i]), n.Content[i+1]
			// マージキー（<<）で取り込むマップのキーは、このマップのキーになるので、位置は p のままにする。
			// 文字列でないキー（[k]: v）は、expand がエラーにする位置でなければ読まれないので、位置は p のままにする。
			// 構造の中での位置も、マージキーでは pos のままにする。
			cp, cpos := p, pos
			if k.Kind == yaml.ScalarNode && k.Tag != tagMerge {
				cp, cpos = joinKey(p, k.Value), pos.child(k.Value)
			}
			if err := d.interpolate(v, cp, cpos); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		// posRoot、posServices、posService のリストは、マージキーの値（<<: [*a, *b]）である。
		// その要素のマップのキーは、取り込む先のマップのキーになるので、位置は pos のままにする。
		for i, c := range n.Content {
			if err := d.interpolate(c, joinIndex(p, i), pos); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		if n.Tag != tagStr || !strings.Contains(n.Value, "$") {
			return nil
		}
		v, unset, err := substitute(n.Value, d.lookup)
		if err != nil {
			return d.errorf(n, p, "%s", substituteReason(err))
		}
		for _, name := range unset {
			d.warnf(n, p, unsetWarning, name)
		}
		n.Value = v
		d.interpolated[n] = true
	}
	return nil
}

// checkSyntax は、--interpolate なしのときに、decoder が読む値 n が変数の記法を含めば警告する。p は n の位置である。
// 展開するとき（d.vars.Interpolate が true）と、quietly の中（d.quiet が true）では何もしない。
// アンカーで共有したノードは、最初に読んだ位置で 1 回だけ警告する。
// 無視するキーの値は decoder が読まないので、この関数は呼ばれない。無視することをすでに警告しているので、重ねて警告しないためである。
func (d *decoder) checkSyntax(n *yaml.Node, p string) {
	if d.vars.Interpolate || d.quiet {
		return
	}
	r := resolve(n)
	if r.Kind != yaml.ScalarNode || d.syntaxChecked[r] {
		return
	}
	d.syntaxChecked[r] = true
	if s := firstSyntax(r.Value); s != "" {
		d.warnf(n, p, "%s", syntaxWarning(s))
	}
}

// interpolatedBool は、healthcheck.disable、depends_on の各依存の required、長い書式の volumes の read_only を真偽値として読む。null なら false を返す。
//
// 展開した値（展開する前に $ を含んでいた文字列）は、compose-go の loader と同じ規則で真偽値に変換する。
//   - true と false は、大文字と小文字を区別せずに受け付ける。
//   - y、yes、on、n、no、off も大文字と小文字を区別せずに受け付け、警告する。YAML 1.2 では真偽値ではないためである。
//   - それ以外はエラーにする。
//
// 展開していない値は、optionalBool と同じくタグで判定する。引用符で囲んだ "true" は、--interpolate を付けてもエラーのままである。
// env_file の required、x-ocicompose.privileged、volumes の bind.create_host_path はこの関数を使わない。compose-go の変換の対象外だからである。
func (d *decoder) interpolatedBool(n *yaml.Node, p string) (bool, error) {
	r := resolve(n)
	if r.Kind != yaml.ScalarNode || r.Tag != tagStr || !d.interpolated[r] {
		return d.optionalBool(n, p)
	}
	switch v := strings.ToLower(r.Value); v {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "y", "yes", "on":
		d.warnf(n, p, "%q is read as true for compatibility with docker compose, but it is not a boolean in YAML 1.2; use true", r.Value)
		return true, nil
	case "n", "no", "off":
		d.warnf(n, p, "%q is read as false for compatibility with docker compose, but it is not a boolean in YAML 1.2; use false", r.Value)
		return false, nil
	default:
		return false, d.errorf(n, p, "must be a boolean: the interpolated value is %q", r.Value)
	}
}

// projectEnv は、変数の値を探すプロジェクトの環境である。シェルの環境変数と、.env か --env-file のファイルの変数を持つ。
type projectEnv struct {
	// shell は、シェルの環境変数である（LoadOptions.Environ）。
	shell map[string]string
	// files は、.env か --env-file のファイルから読んだ変数である。同じ名前ならあとに読んだ値が入る。
	files map[string]string
}

// lookup は、変数 name の値を、シェルの環境変数、ファイルの変数の順で探す。
// compose-go が、ファイルの変数をシェルの環境変数に Merge し、同じ名前ならシェルの値を残すのと同じ順序である。
func (e *projectEnv) lookup(name string) (string, bool) {
	if v, ok := e.shell[name]; ok {
		return v, true
	}
	v, ok := e.files[name]
	return v, ok
}

// loadProjectEnv は、Load の opts からプロジェクトの環境を作る。composePath は compose ファイルのパスである。
// 2 つ目の戻り値は、ファイルを読んだときの警告である。
//
// ファイルは、opts.EnvFiles を指定順に読む。指定がなければ、compose ファイルと同じディレクトリの .env を読む。
//   - --env-file のファイルがない、ディレクトリである、読めない場合はエラーにする。相対パスは作業ディレクトリを起点にする。
//   - .env がない場合とディレクトリである場合は、読まずに続ける。
//   - .env の情報を権限がなくて取得できない（os.Stat が権限のエラーを返す）場合は、警告して読まずに続ける。
//     compose-go v2.17.0 の cli.WithEnvFiles と同じである。情報を取得できたファイルを読めない場合は、compose-go と同じくエラーにする。
//
// ファイルは parseDotenv で解析し、compose-go の dotenv.GetEnvFromFile と同じく次のとおりに扱う。
//   - 展開の対象の値（引用符なしと二重引用符）は、シェルの環境変数、先に読んだ行（前のファイルを含む）の順で値を探して展開する。
//   - 値なしの行は、同じ順で見つかった値を使い、見つからなければ定義しない。
//
// ファイルの中身の誤りと展開のエラーは、File をそのファイルのパス、Line を定義が始まる行とする *Error にする。
// 未定義の変数の警告も、同じ位置にする。ファイルの変数はどのキーにも属さないので、Path は空である。
func loadProjectEnv(composePath string, opts LoadOptions) (*projectEnv, []Warning, error) {
	e := &projectEnv{shell: map[string]string{}, files: map[string]string{}}
	for _, kv := range opts.Environ {
		name, value, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		// 同じ名前が複数あれば、最初のものを使う。os.Getenv と同じ扱いである。
		if _, dup := e.shell[name]; dup {
			continue
		}
		e.shell[name] = value
	}

	var warnings []Warning
	files := opts.EnvFiles
	if len(files) == 0 {
		def := filepath.Join(filepath.Dir(composePath), ".env")
		st, err := os.Stat(def)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return e, nil, nil
		case errors.Is(err, fs.ErrPermission):
			warnings = append(warnings, Warning{File: def, Reason: "cannot access the default env file, so it is ignored: " + pathErrorReason(err)})
			return e, warnings, nil
		case err != nil:
			return nil, nil, &Error{File: def, Reason: "cannot read env file: " + pathErrorReason(err), Err: err}
		case st.IsDir():
			return e, nil, nil
		}
		files = []string{def}
	}

	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // G304: 利用者が --env-file で指定したファイルか、compose ファイルの隣の .env を読むため。
		if err != nil {
			return nil, nil, &Error{File: f, Reason: "cannot read env file: " + pathErrorReason(err), Err: err}
		}
		entries, se := parseDotenv(data)
		if se != nil {
			return nil, nil, &Error{File: f, Line: se.line, Reason: se.reason}
		}
		for _, en := range entries {
			if en.value == nil {
				if v, ok := e.lookup(en.name); ok {
					e.files[en.name] = v
				}
				continue
			}
			v := *en.value
			if en.expand {
				var ws []Warning
				if v, ws, err = substituteAt(v, e.lookup, f, en.line, ""); err != nil {
					return nil, nil, err
				}
				warnings = append(warnings, ws...)
			}
			e.files[en.name] = v
		}
	}
	return e, warnings, nil
}

// pathErrorReason は、ファイルの操作のエラー err から、Error の Reason に入れる文字列を作る。
// *fs.PathError の Error() は「open c.yml: no such file or directory」のようにパスを含む。
// Error の File にもパスが入るので、2 回出ないように、操作（open）と原因だけを返す。
func pathErrorReason(err error) string {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Op + ": " + pe.Err.Error()
	}
	return err.Error()
}

// sortedNames は、名前の集合 set を昇順に並べて返す。空なら nil を返す。
func sortedNames(set map[string]bool) []string {
	if len(set) == 0 {
		return nil
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}
