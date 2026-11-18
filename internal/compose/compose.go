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
	"maps"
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
	// deps は、依存の検査でエラーの位置に使う depends_on の要素のノードを、サービスごとに持つ。
	deps := map[string]map[string]*yaml.Node{}
	for _, e := range es {
		if !serviceNamePattern.MatchString(e.key) {
			return nil, d.errorf(e.keyNode, joinKey(p, e.key), "invalid service name %q: must match %s", e.key, serviceNamePattern)
		}
		s, depNodes, err := d.service(e.key, e.value, joinKey(p, e.key))
		if err != nil {
			return nil, err
		}
		svcs = append(svcs, s)
		deps[s.Name] = depNodes
	}
	if err := d.checkDependencies(svcs, deps); err != nil {
		return nil, err
	}
	return svcs, nil
}

// service は 1 つのサービスを解析する。
// 2 つ目の戻り値は、依存するサービス名から、その depends_on の要素のノードへのマップである。
func (d *decoder) service(name string, n *yaml.Node, p string) (Service, map[string]*yaml.Node, error) {
	s := Service{Name: name}
	es, err := d.mapping(n, p)
	if err != nil {
		return s, nil, err
	}
	var depNodes map[string]*yaml.Node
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
			s.DependsOn, depNodes, err = d.dependsOn(e.value, kp)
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
	return s, depNodes, nil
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
		args := make([]string, 0, len(r.Content))
		for i, c := range r.Content {
			s, err := d.requiredString(c, joinIndex(p, i))
			if err != nil {
				return nil, err
			}
			args = append(args, s)
		}
		return args, nil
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

// dependsOn は depends_on を解析する。
//
// 列の形式は、各要素を service_started の依存にする。
// マップの形式は、condition を省略した要素を service_started にし、service_started と service_healthy をそのまま使う。
// service_completed_successfully の要素は依存に含めない。それ以外の condition はエラーにする。
//
// 2 つ目の戻り値は、依存するサービス名から、その要素のノードへのマップである。
// 依存先の存在と循環は、全サービスを読んだあとに checkDependencies で確かめる。
func (d *decoder) dependsOn(n *yaml.Node, p string) (map[string]spec.Condition, map[string]*yaml.Node, error) {
	if isNull(n) {
		return nil, nil, nil
	}
	deps := map[string]spec.Condition{}
	nodes := map[string]*yaml.Node{}
	switch resolve(n).Kind {
	case yaml.SequenceNode:
		items, err := d.sequence(n, p)
		if err != nil {
			return nil, nil, err
		}
		for i, c := range items {
			ip := joinIndex(p, i)
			name, err := d.requiredString(c, ip)
			if err != nil {
				return nil, nil, err
			}
			// compose の仕様は depends_on の列の要素に重複を許さない（JSON Schema の uniqueItems）。
			if _, dup := nodes[name]; dup {
				return nil, nil, d.errorf(c, ip, "duplicate dependency %q", name)
			}
			deps[name] = spec.ConditionStarted
			nodes[name] = c
		}
	case yaml.MappingNode:
		es, err := d.mapping(n, p)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range es {
			kp := joinKey(p, e.key)
			cond, skip, err := d.dependencyCondition(e.value, kp)
			if err != nil {
				return nil, nil, err
			}
			if skip {
				continue
			}
			deps[e.key] = cond
			nodes[e.key] = e.keyNode
		}
	default:
		return nil, nil, d.errorf(n, p, "must be a sequence or a mapping")
	}
	if len(deps) == 0 {
		return nil, nil, nil
	}
	return deps, nodes, nil
}

// dependencyCondition は、depends_on のマップの形式の 1 要素の値から、起動を待つ条件を読む。
// condition 以外のキー（restart、required など）は読み飛ばす。
// skip が true なら、condition が service_completed_successfully であり、依存に含めない。
func (d *decoder) dependencyCondition(n *yaml.Node, p string) (cond spec.Condition, skip bool, err error) {
	es, err := d.mapping(n, p)
	if err != nil {
		return "", false, err
	}
	cond = spec.ConditionStarted
	for _, e := range es {
		if e.key != "condition" {
			continue
		}
		cp := joinKey(p, e.key)
		s, ok, err := d.optionalString(e.value, cp)
		if err != nil {
			return "", false, err
		}
		if !ok {
			continue
		}
		switch c := spec.Condition(s); c {
		case spec.ConditionStarted, spec.ConditionHealthy:
			cond = c
		case conditionCompletedSuccessfully:
			return "", true, nil
		default:
			return "", false, d.errorf(e.value, cp, "unknown condition %q: must be %q or %q",
				s, spec.ConditionStarted, spec.ConditionHealthy)
		}
	}
	return cond, false, nil
}

// checkDependencies は、依存先のサービスが存在することと、依存が循環していないことを確かめる。
// deps は、サービス名ごとに、依存するサービス名から depends_on の要素のノードへのマップである。
//
// 探索はサービス名の昇順で行い、依存先もサービス名の昇順に辿る。同じ入力から同じメッセージが出るようにするためである。
func (d *decoder) checkDependencies(svcs []Service, deps map[string]map[string]*yaml.Node) error {
	byName := make(map[string]*Service, len(svcs))
	for i := range svcs {
		byName[svcs[i].Name] = &svcs[i]
	}
	for _, s := range svcs {
		for _, dep := range slices.Sorted(maps.Keys(s.DependsOn)) {
			if _, ok := byName[dep]; !ok {
				return d.errorf(deps[s.Name][dep], joinKey("services."+s.Name+".depends_on", dep),
					"depends on undefined service %q", dep)
			}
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
		for _, dep := range slices.Sorted(maps.Keys(byName[name].DependsOn)) {
			switch state[dep] {
			case visiting:
				// stack の中の dep から現在のサービスまでと、dep に戻る辺が循環をなす。
				start := slices.Index(stack, dep)
				cycle := append(slices.Clone(stack[start:]), dep)
				return d.errorf(deps[name][dep], joinKey("services."+name+".depends_on", dep),
					"dependency cycle: %s", strings.Join(cycle, " -> "))
			case unvisited:
				if err := visit(dep); err != nil {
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
// null なら nil（省略）を返す。
func (d *decoder) healthTest(n *yaml.Node, p string) ([]string, error) {
	if isNull(n) {
		return nil, nil
	}
	r := resolve(n)
	switch r.Kind {
	case yaml.ScalarNode:
		return []string{testCmdShell, r.Value}, nil
	case yaml.SequenceNode:
	default:
		return nil, d.errorf(n, p, "must be a string or a sequence of strings")
	}
	test := make([]string, 0, len(r.Content))
	for i, c := range r.Content {
		s, err := d.requiredString(c, joinIndex(p, i))
		if err != nil {
			return nil, err
		}
		test = append(test, s)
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
	case testCmdShell:
		if len(test) != 2 {
			return nil, d.errorf(n, p, "%s must be followed by exactly one command string", testCmdShell)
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
