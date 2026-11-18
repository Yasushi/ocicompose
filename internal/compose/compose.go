// Package compose は compose ファイルを読み、ocicompose が対応する項目を解析する。
//
// 解析結果は compose ファイルに書かれた値だけを表す。
// イメージの設定（ENTRYPOINT、CMD、ENV、WORKDIR、USER、HEALTHCHECK）との合成と、ヘルスチェックの既定値の適用は、
// イメージを取得したあとでしかできないので、このパッケージでは行わない。
//
// 対応しない項目は、どの階層にあっても読み飛ばす。
package compose

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// Project は compose ファイル全体の解析結果である。
type Project struct {
	// Services はサービスの一覧である。サービス名の昇順に並ぶ。
	Services []Service
	// X はトップレベルの x-ocicompose である。
	X XOcicompose
}

// XOcicompose はトップレベルの x-ocicompose である。省略した項目はゼロ値になる。
type XOcicompose struct {
	// Base は runner イメージである（x-ocicompose.base）。
	Base string
	// User はテストコマンドを動かすユーザーである（x-ocicompose.user）。
	User string
	// Privileged は、テストコマンドのケーパビリティを落とさないかどうかである（x-ocicompose.privileged）。
	Privileged bool
}

// Service は 1 つのサービスの解析結果である。
type Service struct {
	// Name はサービス名である。
	Name string
	// Image はサービスのイメージの参照である。空にはならない。
	Image string
	// Entrypoint は entrypoint である。
	// nil は省略したことを表し、長さ 0 の非 nil の列は空を指定したことを表す。
	// 0005 は、省略ならイメージの ENTRYPOINT を使い、空の指定ならイメージの ENTRYPOINT を使わない。
	Entrypoint []string
	// Command は command である。nil と長さ 0 の区別は Entrypoint と同じである。
	Command []string
	// Environment は environment の要素である。ファイルに書いた順に並ぶ。
	Environment []EnvVar
	// User は user である。空は省略したことを表す。
	User string
	// WorkingDir は working_dir である。空は省略したことを表す。指定した場合は絶対パスである。
	WorkingDir string
	// DependsOn は、依存するサービス名と、その起動を待つ条件である。
	// condition が service_completed_successfully の依存は含まない。
	DependsOn map[string]spec.Condition
	// Healthcheck は healthcheck である。nil は省略したことを表す。
	Healthcheck *Healthcheck
}

// EnvVar は environment の 1 要素である。
type EnvVar struct {
	// Name は変数名である。空にはならない。
	Name string
	// Value は変数の値である。nil なら値なしで書いた変数であり、空文字列の値とは区別する。
	Value *string
}

// Healthcheck は healthcheck の解析結果である。
type Healthcheck struct {
	// Test はヘルスチェックのコマンドである。
	// nil は省略したことを表し、0005 はイメージの HEALTHCHECK を使う。
	// それ以外は、先頭が NONE、CMD、CMD-SHELL のどれかである。disable: true は ["NONE"] になる。
	Test []string
	// Interval は interval である。0 は省略したことを表す。
	Interval time.Duration
	// Timeout は timeout である。0 は省略したことを表す。
	Timeout time.Duration
	// StartPeriod は start_period である。0 は省略したことを表す。
	StartPeriod time.Duration
}

// healthcheck.test の列の先頭に書く種類である。
const (
	testNone     = "NONE"
	testCmd      = "CMD"
	testCmdShell = "CMD-SHELL"
)

// depends_on の condition のうち、ocicompose が対応しない値である。
// 依存に含めずに読み飛ばす。警告は 0011 で加える。
const conditionCompletedSuccessfully = "service_completed_successfully"

// serviceNamePattern はサービス名の規則である。
// サービス名は統合イメージの中のパス /svc/<サービス名> と /etc/hosts のホスト名に使う。
// . と .. や / を含む名前を通すと、rootfs の外を指すパスになりうるので、先頭を英数字に限り、使える文字も限る。
var serviceNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Load は path の compose ファイルを読んで解析する。
// エラーメッセージのファイル名には path を使う。
//
// 返すエラーは、ファイルを読めない場合も含めてすべて *Error であり、compose ファイルや引数の誤りにあたる。
func Load(path string) (*Project, error) {
	// 読むファイルは利用者が引数で指定したものであり、任意のパスを読むのが意図した動作である。
	data, err := os.ReadFile(path) //nolint:gosec // G304: 利用者が指定した compose ファイルを読むため。
	if err != nil {
		reason := err.Error()
		// *fs.PathError の Error() はパスを含むので、ファイル名と重ならないように操作と原因だけを書く。
		if pe, ok := errors.AsType[*fs.PathError](err); ok {
			reason = pe.Op + ": " + pe.Err.Error()
		}
		return nil, &Error{File: path, Reason: "cannot read file: " + reason, Err: err}
	}
	return Parse(data, path)
}

// Parse は data を compose ファイルとして解析する。filename はエラーメッセージに使う。
// 最初に見つけた誤りで止めて、*Error を返す。
func Parse(data []byte, filename string) (*Project, error) {
	d := newDecoder(filename)
	root, err := d.loadDocument(data)
	if err != nil {
		return nil, err
	}
	if resolve(root).Kind != yaml.MappingNode {
		return nil, d.errorf(root, "", "top level must be a mapping")
	}
	if err := d.checkDuplicateKeys(root, ""); err != nil {
		return nil, err
	}
	return d.project(root)
}

// project はトップレベルのマップを解析する。
func (d *decoder) project(root *yaml.Node) (*Project, error) {
	top, err := d.mapping(root, "")
	if err != nil {
		return nil, err
	}
	p := &Project{}
	var servicesNode *yaml.Node
	for _, e := range top {
		switch e.key {
		case "services":
			servicesNode = e.value
		case "x-ocicompose":
			if p.X, err = d.xOcicompose(e.value); err != nil {
				return nil, err
			}
		}
	}
	if servicesNode == nil {
		return nil, d.errorf(root, "", "services is required")
	}
	if p.Services, err = d.services(servicesNode); err != nil {
		return nil, err
	}
	return p, nil
}

// services はトップレベルの services を解析し、サービス名の昇順に並べる。
// 依存先の存在と、依存の循環もここで確かめる。
func (d *decoder) services(n *yaml.Node) ([]Service, error) {
	const p = "services"
	es, err := d.mapping(n, p)
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		return nil, d.errorf(n, p, "at least one service is required")
	}
	// mapping の結果は展開の結果として覚えているものなので、並べ替える前に複製する。
	es = slices.Clone(es)
	slices.SortFunc(es, func(a, b entry) int { return cmp.Compare(a.key, b.key) })

	svcs := make([]Service, 0, len(es))
	// deps は、サービス名ごとの depends_on の要素である。依存先の存在と循環の検査に使う。
	deps := map[string][]dependency{}
	for _, e := range es {
		if !serviceNamePattern.MatchString(e.key) {
			return nil, d.errorf(e.keyNode, joinKey(p, e.key), "invalid service name %q: must match %s", e.key, serviceNamePattern)
		}
		s, sdeps, err := d.service(e.key, e.value, joinKey(p, e.key))
		if err != nil {
			return nil, err
		}
		svcs = append(svcs, s)
		deps[s.Name] = sdeps
	}
	if err := d.resolveDependencies(svcs, deps); err != nil {
		return nil, err
	}
	return svcs, nil
}

// service は 1 つのサービスを解析する。
// 2 つ目の戻り値は depends_on の要素であり、依存に含めない要素（service_completed_successfully）も含む。
// Service.DependsOn は、全サービスを読んだあとに resolveDependencies がこの要素から作る。
func (d *decoder) service(name string, n *yaml.Node, p string) (Service, []dependency, error) {
	s := Service{Name: name}
	es, err := d.mapping(n, p)
	if err != nil {
		return s, nil, err
	}
	var deps []dependency
	var imageSet bool
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "image":
			s.Image, imageSet, err = d.optionalString(e.value, kp)
		case "entrypoint":
			s.Entrypoint, err = d.argv(e.value, kp)
		case "command":
			s.Command, err = d.argv(e.value, kp)
		case "environment":
			s.Environment, err = d.environment(e.value, kp)
		case "user":
			s.User, _, err = d.optionalString(e.value, kp)
		case "working_dir":
			s.WorkingDir, err = d.workingDir(e.value, kp)
		case "depends_on":
			deps, err = d.dependsOn(e.value, kp)
		case "healthcheck":
			s.Healthcheck, err = d.healthcheck(e.value, kp)
		}
		if err != nil {
			return s, nil, err
		}
	}
	if !imageSet || s.Image == "" {
		return s, nil, d.errorf(n, joinKey(p, "image"), "image is required")
	}
	return s, deps, nil
}

// argv は entrypoint と command を解析する。
// 文字列なら splitWords で単語に分け、列ならそのまま使う。
// null なら nil（省略）を返し、空文字列と空の列なら長さ 0 の非 nil の列（空の指定）を返す。
func (d *decoder) argv(n *yaml.Node, p string) ([]string, error) {
	if isNull(n) {
		return nil, nil
	}
	r := resolve(n)
	switch r.Kind {
	case yaml.ScalarNode:
		words, err := splitWords(r.Value)
		if err != nil {
			return nil, d.errorf(n, p, "%v", err)
		}
		return words, nil
	case yaml.SequenceNode:
		return d.stringSequence(n, p)
	default:
		return nil, d.errorf(n, p, "must be a string or a sequence of strings")
	}
}

// workingDir は working_dir を解析する。指定した場合は絶対パスでなければエラーにする。
// サービスの rootfs の中のパスなので、ホストの OS によらず / で始まるパスを絶対パスとする。
func (d *decoder) workingDir(n *yaml.Node, p string) (string, error) {
	s, ok, err := d.optionalString(n, p)
	if err != nil || !ok {
		return "", err
	}
	if !path.IsAbs(s) {
		return "", d.errorf(n, p, "must be an absolute path: %q", s)
	}
	return s, nil
}

// environment は environment を解析する。
//
// 列の形式は、各要素を最初の = で名前と値に分け、= を含まない要素を値なしにする。
// マップの形式は、値が null の要素を値なしにする。空文字列は空文字列の値である。
// 名前が空の要素と、同じ名前が 2 回出てくる場合はエラーにする。
// マップの形式のキーの重複は checkDuplicateKeys がエラーにするので、列の形式も同じ扱いに揃える。
func (d *decoder) environment(n *yaml.Node, p string) ([]EnvVar, error) {
	if isNull(n) {
		return nil, nil
	}
	var vars []EnvVar
	// seen は、変数名の重複を確かめるために、読んだ変数名を持つ。
	seen := map[string]bool{}
	add := func(v EnvVar, at *yaml.Node, ap string) error {
		if v.Name == "" {
			return d.errorf(at, ap, "variable name must not be empty")
		}
		// 変数は NAME=VALUE の形でプロセスに渡すので、名前に = を含むと、最初の = までが名前として読まれてしまう。
		// 列の形式は最初の = で分けるので、ここに来るのはマップの形式のキーだけである。
		if strings.Contains(v.Name, "=") {
			return d.errorf(at, ap, "variable name must not contain \"=\": %q", v.Name)
		}
		if seen[v.Name] {
			return d.errorf(at, ap, "duplicate variable %q", v.Name)
		}
		seen[v.Name] = true
		vars = append(vars, v)
		return nil
	}

	switch resolve(n).Kind {
	case yaml.SequenceNode:
		items, err := d.sequence(n, p)
		if err != nil {
			return nil, err
		}
		for i, c := range items {
			ip := joinIndex(p, i)
			s, err := d.requiredString(c, ip)
			if err != nil {
				return nil, err
			}
			v := EnvVar{Name: s}
			if name, value, found := strings.Cut(s, "="); found {
				v = EnvVar{Name: name, Value: &value}
			}
			if err := add(v, c, ip); err != nil {
				return nil, err
			}
		}
	case yaml.MappingNode:
		es, err := d.mapping(n, p)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			kp := joinKey(p, e.key)
			value, ok, err := d.optionalString(e.value, kp)
			if err != nil {
				return nil, err
			}
			v := EnvVar{Name: e.key}
			if ok {
				v.Value = &value
			}
			if err := add(v, e.keyNode, kp); err != nil {
				return nil, err
			}
		}
	default:
		return nil, d.errorf(n, p, "must be a sequence or a mapping")
	}
	return vars, nil
}

// dependency は depends_on の 1 要素の解析結果である。
type dependency struct {
	// name は依存するサービス名である。
	name string
	// cond は起動を待つ条件である。skipped が true なら使わない。
	cond spec.Condition
	// skipped は、condition が service_completed_successfully であり、依存に含めないことを表す。
	// 依存に含めない要素も、依存先が存在することは確かめる。サービス名の書き損じを見逃さないためである。
	skipped bool
	// optional は required: false を書いたことを表す。
	// 依存先が存在しなければ、エラーにせずに依存から外す。存在すれば、ほかの要素と同じく依存に含める。
	// compose の仕様は、required: false の依存先がないことを警告にとどめるためである。警告は 0011 で加える。
	optional bool
	// node は要素のノードである。依存の検査のエラーの位置に使う。
	node *yaml.Node
}

// dependsOn は depends_on を解析し、要素をファイルに書いた順に返す。
//
// 列の形式は、各要素を service_started の依存にする。
// マップの形式は、condition を省略した要素を service_started にし、service_started と service_healthy をそのまま使う。
// service_completed_successfully の要素は、skipped を true にして依存に含めない。それ以外の condition はエラーにする。
// required: false の要素は optional を true にする。
//
// 依存先の存在と循環は、全サービスを読んだあとに resolveDependencies で確かめる。
func (d *decoder) dependsOn(n *yaml.Node, p string) ([]dependency, error) {
	if isNull(n) {
		return nil, nil
	}
	var deps []dependency
	switch resolve(n).Kind {
	case yaml.SequenceNode:
		items, err := d.sequence(n, p)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for i, c := range items {
			ip := joinIndex(p, i)
			name, err := d.requiredString(c, ip)
			if err != nil {
				return nil, err
			}
			// compose の仕様は depends_on の列の要素に重複を許さない（JSON Schema の uniqueItems）。
			if seen[name] {
				return nil, d.errorf(c, ip, "duplicate dependency %q", name)
			}
			seen[name] = true
			deps = append(deps, dependency{name: name, cond: spec.ConditionStarted, node: c})
		}
	case yaml.MappingNode:
		es, err := d.mapping(n, p)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			dep, err := d.dependencyEntry(e.value, joinKey(p, e.key))
			if err != nil {
				return nil, err
			}
			dep.name, dep.node = e.key, e.keyNode
			deps = append(deps, dep)
		}
	default:
		return nil, d.errorf(n, p, "must be a sequence or a mapping")
	}
	return deps, nil
}

// dependencyEntry は、depends_on のマップの形式の 1 要素の値から、condition と required を読む。
// 戻り値の name と node は呼び出し側が設定する。
// condition と required 以外のキー（restart など）は読み飛ばす。
func (d *decoder) dependencyEntry(n *yaml.Node, p string) (dependency, error) {
	dep := dependency{cond: spec.ConditionStarted}
	es, err := d.mapping(n, p)
	if err != nil {
		return dep, err
	}
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "condition":
			s, ok, err := d.optionalString(e.value, kp)
			if err != nil {
				return dep, err
			}
			if !ok {
				continue
			}
			switch c := spec.Condition(s); c {
			case spec.ConditionStarted, spec.ConditionHealthy:
				dep.cond = c
			case conditionCompletedSuccessfully:
				dep.skipped = true
			default:
				return dep, d.errorf(e.value, kp, "unknown condition %q: must be %q or %q",
					s, spec.ConditionStarted, spec.ConditionHealthy)
			}
		case "required":
			// 省略と null は、compose の仕様の既定値 true と同じに扱う。
			if isNull(e.value) {
				continue
			}
			required, err := d.optionalBool(e.value, kp)
			if err != nil {
				return dep, err
			}
			dep.optional = !required
		}
	}
	return dep, nil
}

// resolveDependencies は、依存先のサービスが存在することと、依存が循環していないことを確かめ、
// 各サービスの Service.DependsOn を作る。deps は、サービス名ごとの depends_on の要素である。
//
// 依存先の存在は、依存に含めない要素（skipped）についても確かめる。
// required: false の要素（optional）は、依存先が存在しなければエラーにせず、依存から外す。
// 循環は、依存に含める要素だけで探す。
//
// 探索はサービス名の昇順で行い、依存先もサービス名の昇順に辿る。同じ入力から同じメッセージが出るようにするためである。
func (d *decoder) resolveDependencies(svcs []Service, deps map[string][]dependency) error {
	// edges は、サービス名ごとの、依存に含める要素をサービス名の昇順に並べたものである。
	edges := make(map[string][]dependency, len(svcs))
	for i := range svcs {
		s := &svcs[i]
		sorted := slices.SortedFunc(slices.Values(deps[s.Name]), func(a, b dependency) int { return cmp.Compare(a.name, b.name) })
		for _, dep := range sorted {
			if _, ok := deps[dep.name]; !ok {
				if dep.optional {
					continue
				}
				return d.errorf(dep.node, joinKey("services."+s.Name+".depends_on", dep.name),
					"depends on undefined service %q", dep.name)
			}
			if dep.skipped {
				continue
			}
			edges[s.Name] = append(edges[s.Name], dep)
			if s.DependsOn == nil {
				s.DependsOn = map[string]spec.Condition{}
			}
			s.DependsOn[dep.name] = dep.cond
		}
	}

	// 深さ優先探索で循環を探す。
	// visiting は探索の途中にあるサービス（stack に積んだもの）、done は循環がないと確かめ終えたサービスである。
	const (
		unvisited = iota
		visiting
		done
	)
	state := map[string]int{}
	var stack []string
	var visit func(name string) error
	visit = func(name string) error {
		state[name] = visiting
		stack = append(stack, name)
		for _, dep := range edges[name] {
			switch state[dep.name] {
			case visiting:
				// stack の中の dep から現在のサービスまでと、dep に戻る辺が循環をなす。
				start := slices.Index(stack, dep.name)
				cycle := append(slices.Clone(stack[start:]), dep.name)
				return d.errorf(dep.node, joinKey("services."+name+".depends_on", dep.name),
					"dependency cycle: %s", strings.Join(cycle, " -> "))
			case unvisited:
				if err := visit(dep.name); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = done
		return nil
	}
	for _, s := range svcs {
		if state[s.Name] == unvisited {
			if err := visit(s.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// healthcheck は healthcheck を解析する。null なら nil（省略）を返す。
func (d *decoder) healthcheck(n *yaml.Node, p string) (*Healthcheck, error) {
	if isNull(n) {
		return nil, nil
	}
	es, err := d.mapping(n, p)
	if err != nil {
		return nil, err
	}
	h := &Healthcheck{}
	var disable bool
	var testNode *yaml.Node
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "test":
			h.Test, err = d.healthTest(e.value, kp)
			if h.Test != nil {
				testNode = e.value
			}
		case "disable":
			disable, err = d.optionalBool(e.value, kp)
		case "interval":
			h.Interval, err = d.duration(e.value, kp)
		case "timeout":
			h.Timeout, err = d.duration(e.value, kp)
		case "start_period":
			h.StartPeriod, err = d.duration(e.value, kp)
		}
		if err != nil {
			return nil, err
		}
	}
	if disable {
		if testNode != nil {
			return nil, d.errorf(testNode, joinKey(p, "test"), "test must not be set when disable is true")
		}
		h.Test = []string{testNone}
	}
	return h, nil
}

// healthTest は healthcheck.test を解析する。
// 文字列なら ["CMD-SHELL", <文字列>] にする。
// 列なら、先頭が NONE で長さが 1、先頭が CMD で長さが 2 以上、先頭が CMD-SHELL で長さがちょうど 2 のどれかでなければエラーにする。
// CMD に続くコマンド名が空文字列の場合と、CMD-SHELL のコマンド（文字列の形式を含む）が空白だけの場合もエラーにする。
// null なら nil（省略）を返す。
func (d *decoder) healthTest(n *yaml.Node, p string) ([]string, error) {
	if isNull(n) {
		return nil, nil
	}
	r := resolve(n)
	switch r.Kind {
	case yaml.ScalarNode:
		if strings.TrimSpace(r.Value) == "" {
			return nil, d.errorf(n, p, "%s command must not be empty", testCmdShell)
		}
		return []string{testCmdShell, r.Value}, nil
	case yaml.SequenceNode:
	default:
		return nil, d.errorf(n, p, "must be a string or a sequence of strings")
	}
	test, err := d.stringSequence(n, p)
	if err != nil {
		return nil, err
	}
	if len(test) == 0 {
		return nil, d.errorf(n, p, "must not be empty")
	}
	switch test[0] {
	case testNone:
		if len(test) != 1 {
			return nil, d.errorf(n, p, "%s must not be followed by arguments", testNone)
		}
	case testCmd:
		if len(test) < 2 {
			return nil, d.errorf(n, p, "%s must be followed by a command", testCmd)
		}
		// 空の名前のコマンドは実行できない。
		if test[1] == "" {
			return nil, d.errorf(r.Content[1], joinIndex(p, 1), "%s command must not be empty", testCmd)
		}
	case testCmdShell:
		if len(test) != 2 {
			return nil, d.errorf(n, p, "%s must be followed by exactly one command string", testCmdShell)
		}
		// 空白だけのコマンドを sh -c に渡すと、何もせずに成功する。
		// ヘルスチェックが常に成功し、service_healthy の依存が準備の前に起動してしまうので、エラーにする。
		if strings.TrimSpace(test[1]) == "" {
			return nil, d.errorf(r.Content[1], joinIndex(p, 1), "%s command must not be empty", testCmdShell)
		}
	default:
		return nil, d.errorf(r.Content[0], joinIndex(p, 0), "must be %q, %q or %q, got %q",
			testNone, testCmd, testCmdShell, test[0])
	}
	return test, nil
}

// duration は healthcheck の時間を time.ParseDuration で解析する。
// null と 0 は 0（省略）を返す。解析できない値と負の値はエラーにする。
func (d *decoder) duration(n *yaml.Node, p string) (time.Duration, error) {
	s, ok, err := d.optionalString(n, p)
	if err != nil || !ok {
		return 0, err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return 0, d.errorf(n, p, "invalid duration %q", s)
	}
	if v < 0 {
		return 0, d.errorf(n, p, "duration must not be negative: %q", s)
	}
	return v, nil
}

// xOcicompose はトップレベルの x-ocicompose を解析する。
// base と user は文字列、privileged は真偽値として読み、それ以外のキーは読み飛ばす。
func (d *decoder) xOcicompose(n *yaml.Node) (XOcicompose, error) {
	const p = "x-ocicompose"
	var x XOcicompose
	es, err := d.mapping(n, p)
	if err != nil {
		return x, err
	}
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "base":
			x.Base, _, err = d.optionalString(e.value, kp)
		case "user":
			x.User, _, err = d.optionalString(e.value, kp)
		case "privileged":
			x.Privileged, err = d.optionalBool(e.value, kp)
		}
		if err != nil {
			return x, err
		}
	}
	return x, nil
}
