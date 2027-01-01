package compose

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// このファイルは、build だけを書いたサービスのイメージ名を補う処理（docs/compose.md の「build だけを書いたサービス」）を受け持つ。
//
// 補う名前は docker compose と同じ <プロジェクト名>-<サービス名> である。
// docker compose v5.8.1 の api.GetImageNameOrDefault は、image が空のサービスにこの名前を付けてビルドする。
// タグは付けないので、latest になる。
// プロジェクト名の決め方は、docker compose が使う compose-go v2.17.0 の規則に合わせる（projectNameCandidates と fillBuiltImages）。

// envProjectName は、プロジェクト名を指定する環境変数の名前である。compose-go の consts.ComposeProjectName と同じである。
const envProjectName = "COMPOSE_PROJECT_NAME"

// projectNameChar は、プロジェクト名に使える 1 文字である。compose-go v2.17.0 の loader.NormalizeProjectName と同じ正規表現である。
var projectNameChar = regexp.MustCompile("[a-z0-9_-]")

// normalizeProjectName は、s をプロジェクト名として使える形に正規化する。
// compose-go v2.17.0 の loader.NormalizeProjectName と同じ 3 つの手順である。
//  1. 小文字にする。
//  2. [a-z0-9_-] 以外の文字を取り除く。
//  3. 先頭の _ と - を取り除く。
//
// compose-go の loader パッケージを import しないのは、この数行の処理のために、YAML の読み込みを含む loader とその依存を
// ホスト用 CLI に加えないためである。規則が一致することは、単体テストが loader.NormalizeProjectName と突き合わせて確かめる。
func normalizeProjectName(s string) string {
	s = strings.ToLower(s)
	s = strings.Join(projectNameChar.FindAllString(s, -1), "")
	return strings.TrimLeft(s, "_-")
}

// ValidateProjectName は、利用者が明示したプロジェクト名 s（-p と COMPOSE_PROJECT_NAME）を検査する。
// 明示した名前は正規化せずに使うので、正規化した結果と一致しなければエラーにする。
// エラーの文言は compose-go v2.17.0 の loader.InvalidProjectNameErr と同じである。
// 空文字列は正規化しても変わらないので、エラーにしない。空を明示しなかったことと扱うのは呼び出し側である。
func ValidateProjectName(s string) error {
	if normalizeProjectName(s) != s {
		return fmt.Errorf("invalid project name %q: must consist only of lowercase alphanumeric characters, hyphens, and underscores "+
			"as well as start with a letter or number", s)
	}
	return nil
}

// environLookup は、シェルの環境変数 environ（KEY=VALUE の並び）から変数を探す関数を返す。
// 同じ名前が複数あれば最初のものを使い、= を含まない要素は無視する。loadProjectEnv のシェルの環境変数と同じ扱いである。
func environLookup(environ []string) func(string) (string, bool) {
	m := environMap(environ)
	return func(name string) (string, bool) {
		v, ok := m[name]
		return v, ok
	}
}

// environMap は、environ（KEY=VALUE の並び）を名前から値への対応にする。
// 同じ名前が複数あれば、最初のものを使う。os.Getenv と同じ扱いである。= を含まない要素は無視する。
func environMap(environ []string) map[string]string {
	m := map[string]string{}
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if _, dup := m[name]; dup {
			continue
		}
		m[name] = value
	}
	return m
}

// projectNameCandidates は、Load が Parse に渡すプロジェクト名の候補を決める。composePath は compose ファイルのパスである。
//
// 1 つ目と 2 つ目の戻り値は、明示したプロジェクト名とその出どころである。compose-go と同じく、次の順で最初に空でないものを使う。
//  1. flagName（build の -p）
//  2. lookup で探した環境変数 COMPOSE_PROJECT_NAME
//
// どちらも空なら、明示した名前は空である。トップレベルの name は compose ファイルを解析しないと読めないので、Parse が扱う。
// 3 つ目の戻り値は、compose ファイルのディレクトリの絶対パスの最後の要素である。
// compose-go と同じく、シンボリックリンクは解決しない。
//
// ここでは明示した名前を検査しない。プロジェクト名はイメージ名を補うサービスがあるときだけ決めるので、
// build を使わない compose ファイルのビルドが、シェルに残った COMPOSE_PROJECT_NAME の誤りで失敗しないようにするためである。
func projectNameCandidates(composePath, flagName string, lookup func(string) (string, bool)) (name string, src ProjectNameSource, dir string, err error) {
	switch {
	case flagName != "":
		name, src = flagName, ProjectNameFlag
	default:
		// compose-go も、空の COMPOSE_PROJECT_NAME は指定しなかったものとして扱う。
		if v, ok := lookup(envProjectName); ok && v != "" {
			name, src = v, ProjectNameEnv
		}
	}
	abs, err := filepath.Abs(filepath.Dir(composePath))
	if err != nil {
		return "", ProjectNameUnset, "", &Error{File: composePath, Reason: "cannot determine the directory of the compose file: " + err.Error(), Err: err}
	}
	return name, src, filepath.Base(abs), nil
}

// fillBuiltImages は、イメージ名を補うサービス（Service.ImageFromBuild）があれば、プロジェクト名を決めて各サービスの Image を埋める。
// nameNode はトップレベルの name の値のノード（書かなかったなら nil）、topName はその文字列である（--interpolate なら展開済み）。
//
// プロジェクト名は compose-go v2.17.0 と同じく、次の順で決める。
//  1. 明示した名前（d.projectName）。正規化した結果と一致しなければエラーにする。
//  2. トップレベルの name。正規化して使う。
//     展開する前の値が空でなければ（展開した結果が空文字列でも）書いたものとして扱う。compose-go が展開する前の値で name の有無を判定するためである。
//  3. compose ファイルのディレクトリの名前（d.dirName）を正規化したもの。
//
// 決まった名前が空文字列ならエラーにする。
// 明示した名前とディレクトリ名の誤りは、イメージ名を補う最初のサービス（サービス名の昇順）の build のキーの位置の *Error にし、
// name の誤りは name の値の位置の *Error にする。
func (d *decoder) fillBuiltImages(p *Project, nameNode *yaml.Node, topName string) error {
	first := slices.IndexFunc(p.Services, func(s Service) bool { return s.ImageFromBuild })
	if first < 0 {
		return nil
	}
	firstName := p.Services[first].Name
	at, ap := d.buildKeys[firstName], joinKey(joinKey("services", firstName), "build")

	name, src := d.projectName, d.projectNameSource
	switch {
	case name != "":
		if err := ValidateProjectName(name); err != nil {
			return d.errorf(at, ap, "cannot use the project name from %s for the image built by docker compose: %v", src, err)
		}
	case nameNode != nil && (topName != "" || d.interpolated[resolve(nameNode)]):
		name, src = normalizeProjectName(topName), ProjectNameTopLevel
		if name == "" {
			return d.errorf(nameNode, "name", "the project name %q has no characters allowed in a project name "+
				"(lowercase alphanumeric characters, hyphens, and underscores), so the image built by docker compose cannot be named", topName)
		}
	default:
		name, src = normalizeProjectName(d.dirName), ProjectNameDir
		if name == "" {
			return d.errorf(at, ap, "the directory name %q of the compose file has no characters allowed in a project name "+
				"(lowercase alphanumeric characters, hyphens, and underscores), so the image built by docker compose cannot be named; "+
				"set the project name with -p or COMPOSE_PROJECT_NAME", d.dirName)
		}
	}
	p.Name, p.NameSource = name, src
	for i := range p.Services {
		if s := &p.Services[i]; s.ImageFromBuild {
			// docker compose の api.Separator は "-" である。
			s.Image = name + "-" + s.Name
		}
	}
	return nil
}
