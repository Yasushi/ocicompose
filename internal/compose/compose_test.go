package compose

import (
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// str は文字列のポインタを返す。EnvVar.Value の期待値を書くために使う。
func str(s string) *string {
	return &s
}

// loadTestdata は testdata/name を Load で読む。読めなければテストを止める。
func loadTestdata(t *testing.T, name string) *Project {
	t.Helper()
	p, err := Load(filepath.Join("testdata", name), LoadOptions{})
	if err != nil {
		t.Fatalf("testdata/%s の読み込みに失敗した: %v", name, err)
	}
	return p
}

// assertProject は、解析結果 got が want と一致することを確かめる。
// 一致しないときは、どのサービスのどこが違うかを追えるように、サービスごとに比べて報告する。
func assertProject(t *testing.T, got, want *Project) {
	t.Helper()
	if !reflect.DeepEqual(got.X, want.X) {
		t.Errorf("x-ocicompose が期待と異なる:\n got: %#v\nwant: %#v", got.X, want.X)
	}
	gotNames := serviceNames(got)
	wantNames := serviceNames(want)
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("サービスの並びが期待と異なる:\n got: %v\nwant: %v", gotNames, wantNames)
	}
	for i := range want.Services {
		g, w := got.Services[i], want.Services[i]
		if !reflect.DeepEqual(g, w) {
			t.Errorf("サービス %s の解析結果が期待と異なる:\n got: %s\nwant: %s", w.Name, formatService(g), formatService(w))
		}
	}
}

// assertWarnings は、警告 got が want と並びを含めて一致することを確かめる。
// 比べるのは Warning.String() の文字列である。ファイル名、行、列、キーの位置、理由のすべてが 1 行に入るためである。
// 一致しないときは、両方の警告を 1 行ずつ書き出して報告する。
func assertWarnings(t *testing.T, got []Warning, want []string) {
	t.Helper()
	gotLines := make([]string, 0, len(got))
	for _, w := range got {
		gotLines = append(gotLines, w.String())
	}
	if !slices.Equal(gotLines, want) {
		t.Errorf("警告が期待と異なる:\n got:\n  %s\nwant:\n  %s", strings.Join(gotLines, "\n  "), strings.Join(want, "\n  "))
	}
}

// checkErrorString は、err が *Error であり、文字列が want と一致することを確かめる。
// err が nil の場合と *Error でない場合は、テストを止める。
func checkErrorString(t *testing.T, err error, want string) {
	t.Helper()
	ce, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("*Error のエラーを期待したが、%v が返った", err)
	}
	if ce.Error() != want {
		t.Errorf("エラーが期待と異なる:\n got: %s\nwant: %s", ce.Error(), want)
	}
}

// serviceNames は p のサービス名を並びのまま返す。
func serviceNames(p *Project) []string {
	names := make([]string, 0, len(p.Services))
	for _, s := range p.Services {
		names = append(names, s.Name)
	}
	return names
}

// formatService は、失敗の報告のために s を読める形にする。
// ポインタのフィールド（EnvVar.Value と Healthcheck）は、%#v ではアドレスしか出ないので中身を書き出す。
func formatService(s Service) string {
	var env []string
	for _, v := range s.Environment {
		if v.Value == nil {
			env = append(env, v.Name+"(値なし)")
		} else {
			env = append(env, v.Name+"="+*v.Value)
		}
	}
	hc := "nil"
	if s.Healthcheck != nil {
		hc = formatHealthcheck(s.Healthcheck)
	}
	var files []string
	for _, f := range s.EnvFiles {
		files = append(files, f.KeyPath+"="+f.Path+"("+strconv.FormatBool(f.Required)+","+string(f.Format)+","+
			strconv.Itoa(f.Line)+":"+strconv.Itoa(f.Column)+")")
	}
	var fileVars []string
	for _, v := range s.EnvFileVars {
		fileVars = append(fileVars, formatEnvFileVar(v))
	}
	return strings.Join([]string{
		"image=" + s.Image,
		"image_from_build=" + strconv.FormatBool(s.ImageFromBuild),
		"entrypoint=" + formatArgs(s.Entrypoint),
		"command=" + formatArgs(s.Command),
		"environment=" + strings.Join(env, ","),
		"env_file=" + strings.Join(files, ","),
		"env_file_vars=" + strings.Join(fileVars, ","),
		"user=" + s.User,
		"working_dir=" + s.WorkingDir,
		"depends_on=" + formatDeps(s.DependsOn),
		"healthcheck=" + hc,
		"binds=" + formatBinds(s.Binds),
	}, " ")
}

// formatBinds は、Service.Binds を 1 行に書き出す。nil は "nil" と書き、長さ 0 のスライスと区別する。
func formatBinds(bs []Bind) string {
	if bs == nil {
		return "nil"
	}
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, b.KeyPath+"="+b.Source+"("+b.HostPath+")->"+b.Target+"@"+strconv.Itoa(b.Line)+":"+strconv.Itoa(b.Column))
	}
	return "[" + strings.Join(out, ",") + "]"
}

// formatArgs は、nil を "nil"、長さ 0 のスライスを "[]" として、2 つを区別して書き出す。
func formatArgs(a []string) string {
	if a == nil {
		return "nil"
	}
	return "[" + strings.Join(a, "|") + "]"
}

// formatDeps は依存のマップを書き出す。
func formatDeps(m map[string]spec.Condition) string {
	if m == nil {
		return "nil"
	}
	var parts []string
	for k, v := range m {
		parts = append(parts, k+":"+string(v))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// formatHealthcheck はヘルスチェックを書き出す。
func formatHealthcheck(h *Healthcheck) string {
	return "{test=" + formatArgs(h.Test) +
		" interval=" + h.Interval.String() +
		" timeout=" + h.Timeout.String() +
		" start_period=" + h.StartPeriod.String() +
		" retries=" + strconv.Itoa(h.Retries) + "}"
}

// TestLoadFull は、対応するすべての項目を書いたファイルの解析結果が期待と一致することを確かめる。
// サービスはファイルに降順で書いてあり、解析結果がサービス名の昇順に並ぶことも確かめる。
func TestLoadFull(t *testing.T) {
	got := loadTestdata(t, "full.yml")
	want := &Project{
		X: XOcicompose{Base: "ghcr.io/example/runner:1", User: "1000:1000", Privileged: true},
		Services: []Service{
			{
				Name: "app",
				// 文字列で書いた entrypoint は、空白で単語に分かれる。
				Image:      "example/app:latest",
				Entrypoint: []string{"/app/entrypoint.sh", "--verbose"},
				Command:    []string{"/app/server", "--port", "8080"},
				// マップで書いた environment は、ファイルに書いた順に並ぶ。null（FROM_HOST:）は値なし、"" は空文字列の値になる。
				// 数値の 8080 は、書いた文字のまま "8080" になる。
				Environment: []EnvVar{
					{Name: "DB_HOST", Value: str("db")},
					{Name: "EMPTY", Value: str("")},
					{Name: "FROM_HOST"},
					{Name: "PORT", Value: str("8080")},
				},
				User:       "1000",
				WorkingDir: "/app",
				// required: true の依存は、ほかの依存と同じく含める。
				DependsOn: map[string]spec.Condition{
					"db":    spec.ConditionHealthy,
					"cache": spec.ConditionStarted,
				},
				// 文字列で書いた test は、["CMD-SHELL", <文字列>] になる。
				Healthcheck: &Healthcheck{
					Test:        []string{"CMD-SHELL", "curl -f http://localhost:8080/healthz"},
					Interval:    5 * time.Second,
					Timeout:     2 * time.Second,
					StartPeriod: 90 * time.Second,
					Retries:     5,
				},
			},
			{
				Name:  "cache",
				Image: "redis:7",
				// disable: true は ["NONE"] になる。
				Healthcheck: &Healthcheck{Test: []string{"NONE"}},
			},
			{
				Name:  "db",
				Image: "mysql:8",
				// 書かなかった timeout、start_period、retries は 0 になる。既定値は build（cmd/ocicompose）が適用する。
				Healthcheck: &Healthcheck{
					Test:     []string{"CMD", "mysqladmin", "ping", "-h", "127.0.0.1"},
					Interval: 2 * time.Second,
				},
			},
			{
				Name:       "web",
				Image:      "nginx:1.27",
				Entrypoint: []string{"/docker-entrypoint.sh"},
				// シングルクォートの中の空白とセミコロンは、1 つの単語に含まれる。
				Command: []string{"nginx", "-g", "daemon off;"},
				// リストで書いた environment は、最初の = で名前と値に分かれ、= のない要素（FROM_HOST）は値なしになる。
				Environment: []EnvVar{
					{Name: "NGINX_PORT", Value: str("8080")},
					{Name: "EMPTY", Value: str("")},
					{Name: "FROM_HOST"},
					{Name: "WITH_EQUALS", Value: str("a=b")},
				},
				User:       "nginx",
				WorkingDir: "/usr/share/nginx/html",
				// リストで書いた depends_on は、service_started の依存になる。
				DependsOn: map[string]spec.Condition{"app": spec.ConditionStarted},
			},
		},
	}
	assertProject(t, got, want)
	// 対応する項目だけを書いたので、警告はない。
	assertWarnings(t, got.Warnings, nil)
}

// TestLoadForms は、同じ項目の書き方の違い（文字列とリスト、リストとマップ）、書かなかった場合と空を書いた場合の区別、
// 単語分割、未対応のキーの読み飛ばしと警告を確かめる。
func TestLoadForms(t *testing.T) {
	got := loadTestdata(t, "forms.yml")
	want := &Project{
		Services: []Service{
			{
				Name:  "deps",
				Image: "busybox",
				// condition を書かなかった依存（no-condition）と、値が null の依存（omitted）は service_started になる。
				// condition が service_completed_successfully の依存（words）は含めない。
				DependsOn: map[string]spec.Condition{
					"omitted":      spec.ConditionStarted,
					"no-condition": spec.ConditionStarted,
				},
			},
			{
				// 空のリストは、長さ 0 の（nil でない）スライスになる。
				Name:       "empty-list",
				Image:      "busybox",
				Entrypoint: []string{},
				Command:    []string{},
			},
			{
				// 空文字列も、空のリストと同じく長さ 0 の（nil でない）スライスになる。
				Name:       "empty-string",
				Image:      "busybox",
				Entrypoint: []string{},
				Command:    []string{},
			},
			{
				Name:        "no-condition",
				Image:       "busybox",
				Healthcheck: &Healthcheck{Test: []string{"NONE"}},
			},
			{
				// null を書いた項目は、すべて書かなかったのと同じになる。
				Name:  "nulls",
				Image: "busybox",
			},
			{
				// 書かなかった entrypoint と command は nil になる。
				Name:  "omitted",
				Image: "busybox",
			},
			{
				// 数値、真偽値、16 進数も、書いた文字のまま文字列になる（1.50 は "1.5" にならない）。
				// 0s の interval と 0 の retries は、書かなかったのと同じく 0 になる。
				Name:        "scalars",
				Image:       "busybox",
				User:        "1000",
				Command:     []string{"sleep", "10", "true", "1.50", "0x1F"},
				Environment: []EnvVar{{Name: "NUM", Value: str("010")}},
				Healthcheck: &Healthcheck{Test: []string{"CMD-SHELL", "exit 0"}},
			},
			{
				// 未対応のキーは読み飛ばして警告する。healthcheck に未対応のキー（start_interval）しかなくても、Healthcheck は nil にならず、値のない Healthcheck になる。
				Name:        "unknown-keys",
				Image:       "busybox",
				DependsOn:   map[string]spec.Condition{"omitted": spec.ConditionStarted},
				Healthcheck: &Healthcheck{},
			},
			{
				// スペース、タブ、改行のどれも区切りになり、連続した空白と前後の空白は単語を作らない。
				Name:       "whitespace",
				Image:      "busybox",
				Entrypoint: []string{"a", "b", "c", "d"},
			},
			{
				Name:  "words",
				Image: "busybox",
				Command: []string{
					"sh",
					"-c",
					// ダブルクォートの中では \" \$ \\ がエスケープになり、\a のバックスラッシュは残る。
					`echo "hi" $HOME \ \a`,
					// シングルクォートの中では、バックスラッシュ、$、ダブルクォートも書いたとおりの文字になる。
					`single \ $x "q"`,
					// 空のダブルクォートと空のシングルクォートは、空文字列の単語になる。
					"",
					"",
					// a""b のように単語の途中にある中身のない引用符は、単語を区切らず、何も足さない。
					"ab",
					// 引用符の外のバックスラッシュの直後の空白とシングルクォートは、区切りや引用符ではなく普通の文字になる。
					"back slash",
					"'x",
					// 行末のバックスラッシュと改行は取り除かれ、前後の行の con と tinued が 1 つの単語になる。
					"continued",
				},
			},
		},
	}
	assertProject(t, got, want)
	// 未対応のキーは、トップレベル、サービス、healthcheck、depends_on の各依存のどれでも警告になる。x-ocicompose の未知のキーも警告になる。
	// トップレベルの警告がファイルに書いた順に先に並び、サービスの警告がサービス名の昇順に続く。
	assertWarnings(t, got.Warnings, []string{
		`testdata/forms.yml:75:1: networks: "networks" is not supported by ocicompose and is ignored`,
		`testdata/forms.yml:78:3: x-ocicompose.future: unknown key "future" in x-ocicompose is ignored`,
		`testdata/forms.yml:56:9: services.deps.depends_on.no-condition.restart: "restart" is not supported by ocicompose and is ignored`,
		`testdata/forms.yml:58:20: services.deps.depends_on.words.condition: condition "service_completed_successfully" is not supported by ocicompose and the dependency is ignored; ` +
			`ocicompose treats an exited service as a failure, so it cannot wait for a service to complete`,
		`testdata/forms.yml:67:5: services.unknown-keys.ports: "ports" is not supported by ocicompose and is ignored; ` +
			`the integrated image inherits EXPOSE from each image, so publish ports with "docker run -P" or "-p"`,
		`testdata/forms.yml:68:5: services.unknown-keys.logging: "logging" is not supported by ocicompose and is ignored`,
		`testdata/forms.yml:71:7: services.unknown-keys.healthcheck.start_interval: "start_interval" is not supported by ocicompose and is ignored`,
		// command に書いた $HOME は変数の記法である。docker compose なら展開するので、--interpolate なしでは警告になる。
		// 警告は値の最初の記法だけを挙げるので、同じ値の $x は挙げない。
		`testdata/forms.yml:41:14: services.words.command: contains variable syntax "$HOME" but --interpolate is not set; the value is used as written`,
	})
}

// TestLoadMerge は、アンカー、エイリアス、マージキーで共通の設定を流用したファイルの解析結果を確かめる。
// 直接書いたキーがマージキーで取り込んだキーより優先し、マージキーにリストを書いた場合は先の要素が優先する。
func TestLoadMerge(t *testing.T) {
	got := loadTestdata(t, "merge.yml")
	want := &Project{
		Services: []Service{
			{
				// base の user は、直接書いた user: root に上書きされる。
				Name:  "first",
				Image: "busybox",
				User:  "root",
				Environment: []EnvVar{
					{Name: "TZ", Value: str("UTC")},
					{Name: "LANG", Value: str("C.UTF-8")},
				},
				Healthcheck: &Healthcheck{Test: []string{"CMD", "true"}, Interval: 3 * time.Second},
			},
			{
				// override と base の両方にある user は、リストの先に書いた override のものになる。
				Name:       "second",
				Image:      "busybox",
				User:       "2000",
				WorkingDir: "/override",
				// マージキーで取り込んだ変数（LANG）は、マージキーを書いた位置（先頭）に並ぶ。
				// 取り込んだ TZ は直接書いた TZ に上書きされるので、直接書いた位置に並ぶ。
				Environment: []EnvVar{
					{Name: "LANG", Value: str("C.UTF-8")},
					{Name: "TZ", Value: str("Asia/Tokyo")},
					{Name: "EXTRA", Value: str("1")},
				},
				Healthcheck: &Healthcheck{
					Test:     []string{"CMD", "true"},
					Interval: 3 * time.Second,
					Timeout:  time.Second,
				},
			},
			{
				// エイリアスは、文字列でもリストでも参照先の値になる。
				Name:        "third",
				Image:       "alpine:3",
				Entrypoint:  []string{"sleep", "infinity"},
				Command:     []string{"sleep", "infinity"},
				Environment: []EnvVar{{Name: "IMAGE", Value: str("alpine:3")}},
			},
		},
	}
	assertProject(t, got, want)
	// 対応する項目と x- で始まるキーだけを、マージキーで取り込んで書いたので、警告はない。
	assertWarnings(t, got.Warnings, nil)
}

// TestLoadNotExist は、存在しないパスを Load に渡すと、パスを 1 回だけ含むエラーを返すことを確かめる。
// errors.Is(err, fs.ErrNotExist) で、原因がファイルのないことだと判定できることも確かめる。
func TestLoadNotExist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yml")
	_, err := Load(path, LoadOptions{})
	checkErrorString(t, err, path+": cannot read file: open: no such file or directory")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("エラーの原因が fs.ErrNotExist ではない: %v", err)
	}
}

// TestParseErrors は、誤った compose ファイルをエラーにすることと、そのメッセージを確かめる。
// メッセージは <ファイル名>:<行>:<列>: <キーの位置>: <理由> の形であり、全体を比べる。
func TestParseErrors(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		// ファイル全体の構造の誤りである。
		{
			name: "空のファイル",
			yaml: "",
			want: "c.yml: file contains no YAML document",
		},
		{
			name: "コメントだけのファイル",
			yaml: "# comment\n",
			want: "c.yml: file contains no YAML document",
		},
		{
			name: "トップレベルが列",
			yaml: "- a\n",
			want: "c.yml:1:1: top level must be a mapping",
		},
		{
			name: "トップレベルが null の文書",
			yaml: "---\n",
			want: "c.yml:2:1: top level must be a mapping",
		},
		{
			name: "2 つ目の文書がある",
			yaml: "services:\n  a:\n    image: x\n---\nservices: {}\n",
			want: "c.yml:4:1: file must contain exactly one YAML document",
		},
		{
			name: "YAML の構文の誤り",
			yaml: "services: [a\n",
			want: "c.yml:2:1: invalid YAML: did not find expected ',' or ']' (while parsing a flow sequence at 1:11)",
		},
		{
			name: "トップレベルのキーの重複",
			yaml: "services:\n  a:\n    image: x\nservices:\n  b:\n    image: y\n",
			want: "c.yml:4:1: services: duplicate key \"services\"",
		},
		{
			name: "サービスの中のキーの重複",
			yaml: "services:\n  a:\n    image: x\n    image: y\n",
			want: "c.yml:4:5: services.a.image: duplicate key \"image\"",
		},
		{
			name: "読み飛ばす項目の中のキーの重複",
			yaml: "services:\n  a:\n    image: x\n    labels:\n      k: 1\n      k: 2\n",
			want: "c.yml:6:7: services.a.labels.k: duplicate key \"k\"",
		},
		{
			name: "マージキーを 2 回書く",
			yaml: "x: &x {image: a}\nservices:\n  a:\n    <<: *x\n    <<: *x\n",
			want: "c.yml:5:5: services.a.<<: duplicate key \"<<\"",
		},
		{
			name: "マージキーが自分自身を取り込む",
			yaml: "services:\n  a: &a\n    <<: *a\n    image: x\n",
			want: "c.yml:3:9: services.a: merge key includes the mapping itself",
		},
		{
			name: "マージキーの値がスカラー",
			yaml: "services:\n  a:\n    <<: x\n    image: x\n",
			want: "c.yml:3:9: services.a: merge key value must be a mapping or a sequence of mappings",
		},
		{
			name: "マップのキーがスカラーでない",
			yaml: "services:\n  a:\n    [k]: v\n    image: x\n",
			want: "c.yml:3:5: services.a: mapping key must be a scalar",
		},

		// services とサービスの誤りである。
		{
			name: "services がない",
			yaml: "x-ocicompose:\n  base: b\n",
			want: "c.yml:1:1: services is required",
		},
		{
			name: "サービスが 1 つもない",
			yaml: "services: {}\n",
			want: "c.yml:1:11: services: at least one service is required",
		},
		{
			name: "services が null",
			yaml: "services:\n",
			want: "c.yml:1:10: services: at least one service is required",
		},
		{
			name: "services が列",
			yaml: "services: [a]\n",
			want: "c.yml:1:11: services: must be a mapping",
		},
		{
			name: "サービス名に / を含む",
			yaml: "services:\n  a/b:\n    image: x\n",
			want: "c.yml:2:3: services.a/b: invalid service name \"a/b\": must match ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$",
		},
		{
			name: "サービス名が ..",
			yaml: "services:\n  ..:\n    image: x\n",
			want: "c.yml:2:3: services...: invalid service name \"..\": must match ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$",
		},
		{
			name: "サービス名が空",
			yaml: "services:\n  \"\":\n    image: x\n",
			want: "c.yml:2:3: services.: invalid service name \"\": must match ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$",
		},
		{
			name: "image がない",
			yaml: "services:\n  a:\n    user: x\n",
			want: "c.yml:3:5: services.a.image: image or build is required",
		},
		{
			name: "image が空文字列",
			yaml: "services:\n  a:\n    image: \"\"\n",
			want: "c.yml:3:5: services.a.image: image or build is required",
		},
		{
			name: "サービスが null",
			yaml: "services:\n  a:\n",
			want: "c.yml:2:5: services.a.image: image or build is required",
		},
		{
			name: "サービスが文字列",
			yaml: "services:\n  a: x\n",
			want: "c.yml:2:6: services.a: must be a mapping",
		},
		{
			name: "working_dir が相対パス",
			yaml: "services:\n  a:\n    image: x\n    working_dir: app\n",
			want: "c.yml:4:18: services.a.working_dir: must be an absolute path: \"app\"",
		},

		// 単語分割の誤りである。
		{
			name: "閉じていないシングルクォート",
			yaml: "services:\n  a:\n    image: x\n    command: \"echo 'a\"\n",
			want: "c.yml:4:14: services.a.command: unterminated single quote",
		},
		{
			name: "閉じていないダブルクォート",
			yaml: "services:\n  a:\n    image: x\n    entrypoint: 'echo \"a'\n",
			want: "c.yml:4:17: services.a.entrypoint: unterminated double quote",
		},
		{
			name: "ダブルクォートの中の末尾のバックスラッシュ",
			yaml: "services:\n  a:\n    image: x\n    command: 'echo \"a\\'\n",
			want: "c.yml:4:14: services.a.command: unterminated double quote",
		},
		{
			name: "末尾のバックスラッシュ",
			yaml: "services:\n  a:\n    image: x\n    command: 'echo \\'\n",
			want: "c.yml:4:14: services.a.command: trailing backslash",
		},
		{
			name: "command がマップ",
			yaml: "services:\n  a:\n    image: x\n    command: {a: b}\n",
			want: "c.yml:4:14: services.a.command: must be a string or a sequence of strings",
		},
		{
			name: "command のリストの要素が null",
			yaml: "services:\n  a:\n    image: x\n    command: [a, ~]\n",
			want: "c.yml:4:18: services.a.command[1]: must be a string",
		},

		// environment の誤りである。
		{
			name: "リストで名前が空",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      - =v\n",
			want: "c.yml:5:9: services.a.environment[0]: variable name must not be empty",
		},
		{
			name: "マップで名前が空",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      \"\": v\n",
			want: "c.yml:5:7: services.a.environment.: variable name must not be empty",
		},
		{
			// リストは最初の = で名前と値に分けるので、= を含む名前はマップでだけ書ける。
			name: "マップで名前に = を含む",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      C=D: \"2\"\n",
			want: "c.yml:5:7: services.a.environment.C=D: variable name must not contain \"=\": \"C=D\"",
		},
		{
			name: "リストで名前が重複",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      - A=1\n      - A\n",
			want: "c.yml:6:9: services.a.environment[1]: duplicate variable \"A\"",
		},
		{
			name: "environment が文字列",
			yaml: "services:\n  a:\n    image: x\n    environment: A=1\n",
			want: "c.yml:4:18: services.a.environment: must be a sequence or a mapping",
		},
		{
			name: "environment の値がマップ",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      A: {b: c}\n",
			want: "c.yml:5:10: services.a.environment.A: must be a string",
		},
		{
			name: "environment のリストの要素がリスト",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      - [A]\n",
			want: "c.yml:5:9: services.a.environment[0]: must be a string",
		},

		// depends_on の誤りである。
		{
			name: "未知の condition",
			yaml: "services:\n  a:\n    image: x\n    depends_on:\n      b:\n        condition: service_ready\n  b:\n    image: x\n",
			want: "c.yml:6:20: services.a.depends_on.b.condition: unknown condition \"service_ready\": must be \"service_started\" or \"service_healthy\"",
		},
		{
			name: "存在しないサービスへの依存",
			yaml: "services:\n  a:\n    image: x\n    depends_on: [b]\n",
			want: "c.yml:4:18: services.a.depends_on.b: depends on undefined service \"b\"",
		},
		{
			// service_completed_successfully の依存は Service.DependsOn に含めないが、依存先のサービスがあるかは確かめる。
			name: "service_completed_successfully で存在しないサービスへの依存",
			yaml: "services:\n  a:\n    image: x\n    depends_on:\n      migrte:\n        condition: service_completed_successfully\n",
			want: "c.yml:5:7: services.a.depends_on.migrte: depends on undefined service \"migrte\"",
		},
		{
			// required: true は書かなかったのと同じであり、存在しないサービスへの依存はエラーになる。
			name: "required: true で存在しないサービスへの依存",
			yaml: "services:\n  a:\n    image: x\n    depends_on:\n      b:\n        required: true\n",
			want: "c.yml:5:7: services.a.depends_on.b: depends on undefined service \"b\"",
		},
		{
			name: "required が文字列",
			yaml: "services:\n  a:\n    image: x\n    depends_on:\n      b:\n        required: \"false\"\n  b:\n    image: x\n",
			want: "c.yml:6:19: services.a.depends_on.b.required: must be a boolean",
		},
		{
			name: "リストで依存が重複",
			yaml: "services:\n  a:\n    image: x\n    depends_on: [b, b]\n  b:\n    image: x\n",
			want: "c.yml:4:21: services.a.depends_on[1]: duplicate dependency \"b\"",
		},
		{
			name: "自分自身への依存",
			yaml: "services:\n  a:\n    image: x\n    depends_on: [a]\n",
			want: "c.yml:4:18: services.a.depends_on.a: dependency cycle: a -> a",
		},
		{
			name: "2 つのサービスの循環",
			yaml: "services:\n  b:\n    image: x\n    depends_on: [a]\n  a:\n    image: x\n    depends_on: [b]\n",
			want: "c.yml:4:18: services.b.depends_on.a: dependency cycle: a -> b -> a",
		},
		{
			// 探索はサービス名の昇順に行うので、循環は a から辿った並びで報告する。
			// 循環に入らない d も依存を持つが、報告には含めない。
			name: "3 つのサービスの循環",
			yaml: "services:\n" +
				"  d:\n    image: x\n    depends_on: [a]\n" +
				"  c:\n    image: x\n    depends_on:\n      a:\n        condition: service_healthy\n" +
				"  b:\n    image: x\n    depends_on: [c]\n" +
				"  a:\n    image: x\n    depends_on: [b]\n",
			want: "c.yml:8:7: services.c.depends_on.a: dependency cycle: a -> b -> c -> a",
		},
		{
			name: "depends_on が文字列",
			yaml: "services:\n  a:\n    image: x\n    depends_on: b\n",
			want: "c.yml:4:17: services.a.depends_on: must be a sequence or a mapping",
		},
		{
			name: "depends_on のマップの要素が文字列",
			yaml: "services:\n  a:\n    image: x\n    depends_on:\n      b: service_started\n  b:\n    image: x\n",
			want: "c.yml:5:10: services.a.depends_on.b: must be a mapping",
		},

		// healthcheck の誤りである。
		{
			name: "test が空のリスト",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: []\n",
			want: "c.yml:5:13: services.a.healthcheck.test: must not be empty",
		},
		{
			name: "test の先頭が不明",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [curl, x]\n",
			want: "c.yml:5:14: services.a.healthcheck.test[0]: must be \"NONE\", \"CMD\" or \"CMD-SHELL\", got \"curl\"",
		},
		{
			name: "NONE に要素が続く",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [NONE, x]\n",
			want: "c.yml:5:13: services.a.healthcheck.test: NONE must not be followed by arguments",
		},
		{
			name: "CMD だけ",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [CMD]\n",
			want: "c.yml:5:13: services.a.healthcheck.test: CMD must be followed by a command",
		},
		{
			name: "CMD-SHELL の要素が 3 つ",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [CMD-SHELL, a, b]\n",
			want: "c.yml:5:13: services.a.healthcheck.test: CMD-SHELL must be followed by exactly one command string",
		},
		{
			name: "CMD-SHELL だけ",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [CMD-SHELL]\n",
			want: "c.yml:5:13: services.a.healthcheck.test: CMD-SHELL must be followed by exactly one command string",
		},
		{
			name: "文字列の test が空",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: \"\"\n",
			want: "c.yml:5:13: services.a.healthcheck.test: CMD-SHELL command must not be empty",
		},
		{
			name: "文字列の test が空白だけ",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: \" \\t\"\n",
			want: "c.yml:5:13: services.a.healthcheck.test: CMD-SHELL command must not be empty",
		},
		{
			name: "CMD-SHELL のコマンドが空",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [CMD-SHELL, \"\"]\n",
			want: "c.yml:5:25: services.a.healthcheck.test[1]: CMD-SHELL command must not be empty",
		},
		{
			name: "CMD のコマンド名が空",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [CMD, \"\", x]\n",
			want: "c.yml:5:19: services.a.healthcheck.test[1]: CMD command must not be empty",
		},
		{
			name: "disable と test の同時指定",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [CMD, x]\n      disable: true\n",
			want: "c.yml:5:13: services.a.healthcheck.test: test must not be set when disable is true",
		},
		{
			name: "disable が文字列",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      disable: \"true\"\n",
			want: "c.yml:5:16: services.a.healthcheck.disable: must be a boolean",
		},
		{
			name: "解析できない時間",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      interval: 10\n",
			want: "c.yml:5:17: services.a.healthcheck.interval: invalid duration \"10\"",
		},
		{
			name: "負の時間",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      start_period: -1s\n",
			want: "c.yml:5:21: services.a.healthcheck.start_period: duration must not be negative: \"-1s\"",
		},
		{
			name: "時間が列",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      timeout: [1s]\n",
			want: "c.yml:5:16: services.a.healthcheck.timeout: must be a string",
		},
		// retries は、符号のない 10 進数の整数だけを受け付ける。
		{
			name: "負の retries",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: -1\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must not be negative: -1",
		},
		{
			// 小数は YAML の整数ではない。
			name: "retries が小数",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: 3.5\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must be a non-negative integer",
		},
		{
			name: "retries が文字列",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: three\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must be a non-negative integer",
		},
		{
			// 引用符で囲んだ数字は YAML の文字列なので、整数として扱わない。
			name: "retries が引用符で囲んだ数字",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: \"3\"\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must be a non-negative integer",
		},
		{
			name: "retries が列",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: [3]\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must be a non-negative integer",
		},
		{
			// 16 進数は YAML の整数だが、10 進数ではない。
			name: "retries が 16 進数",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: 0x10\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must be a decimal integer: 0x10",
		},
		{
			// 010 を 10 と読むか 8 と読むかは YAML のライブラリによって異なり、回数が Docker Compose と一致しなくなりうるので受け付けない。
			name: "retries の先頭が 0",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: 010\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must be a decimal integer: 010",
		},
		{
			name: "retries に + の符号",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: +3\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must be a decimal integer: +3",
		},
		{
			// 64 ビットの整数に収まらない値は、YAML のライブラリが整数として扱わないので、整数でない値と同じエラーになる。
			name: "retries が大きすぎる",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: 99999999999999999999\n",
			want: "c.yml:5:16: services.a.healthcheck.retries: must be a non-negative integer",
		},

		// 文字列と真偽値を期待する位置の誤りである。
		{
			name: "image がマップ",
			yaml: "services:\n  a:\n    image: {a: b}\n",
			want: "c.yml:3:12: services.a.image: must be a string",
		},
		{
			name: "user が列",
			yaml: "services:\n  a:\n    image: x\n    user: [a]\n",
			want: "c.yml:4:11: services.a.user: must be a string",
		},
		{
			name: "x-ocicompose の base が列",
			yaml: "x-ocicompose:\n  base: [a]\nservices:\n  a:\n    image: x\n",
			want: "c.yml:2:9: x-ocicompose.base: must be a string",
		},
		{
			name: "x-ocicompose の privileged が文字列",
			yaml: "x-ocicompose:\n  privileged: yes\nservices:\n  a:\n    image: x\n",
			want: "c.yml:2:15: x-ocicompose.privileged: must be a boolean",
		},
		{
			name: "x-ocicompose が文字列",
			yaml: "x-ocicompose: a\nservices:\n  a:\n    image: x\n",
			want: "c.yml:1:15: x-ocicompose: must be a mapping",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml), "c.yml", ParseOptions{})
			checkErrorString(t, err, tt.want)
		})
	}
}

// TestParseAccepts は、誤りと紛らわしいが正しい compose ファイルを受け付けることを確かめる。
func TestParseAccepts(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		// check は解析結果を確かめる。
		check func(t *testing.T, p *Project)
	}{
		{
			// service_completed_successfully の依存は Service.DependsOn に含めないので、循環を探すときも辿らない。
			name: "service_completed_successfully の要素は循環をなさない",
			yaml: "services:\n" +
				"  a:\n    image: x\n    depends_on:\n      b:\n        condition: service_completed_successfully\n" +
				"  b:\n    image: x\n    depends_on: [a]\n",
			check: func(t *testing.T, p *Project) {
				if p.Services[0].DependsOn != nil {
					t.Errorf("a の依存が空ではない: %v", p.Services[0].DependsOn)
				}
				if !reflect.DeepEqual(p.Services[1].DependsOn, map[string]spec.Condition{"a": spec.ConditionStarted}) {
					t.Errorf("b の依存が期待と異なる: %v", p.Services[1].DependsOn)
				}
			},
		},
		{
			// required: false の依存先が存在しなければ、エラーにせずに依存から外す。
			// 存在する依存先は、required: false でも依存に含める。
			name: "required: false の依存",
			yaml: "services:\n" +
				"  a:\n    image: x\n    depends_on:\n" +
				"      missing:\n        condition: service_healthy\n        required: false\n" +
				"      b:\n        condition: service_healthy\n        required: false\n" +
				"  b:\n    image: x\n",
			check: func(t *testing.T, p *Project) {
				want := map[string]spec.Condition{"b": spec.ConditionHealthy}
				if !reflect.DeepEqual(p.Services[0].DependsOn, want) {
					t.Errorf("a の依存が期待と異なる: got %v, want %v", p.Services[0].DependsOn, want)
				}
			},
		},
		{
			// required: false の依存の依存先がどれもなければ、DependsOn は nil になる。
			// service_completed_successfully の依存でも、required: false なら依存先がなくてよい。
			name: "required: false の依存先がすべてない",
			yaml: "services:\n  a:\n    image: x\n    depends_on:\n" +
				"      m1:\n        required: false\n" +
				"      m2:\n        condition: service_completed_successfully\n        required: false\n",
			check: func(t *testing.T, p *Project) {
				if p.Services[0].DependsOn != nil {
					t.Errorf("a の依存が nil ではない: %v", p.Services[0].DependsOn)
				}
			},
		},
		{
			// retries に null を書いた場合も、書かなかった場合と同じく 0 になる。retries は対応するキーなので、警告しない。
			name: "retries が null",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      retries: null\n",
			check: func(t *testing.T, p *Project) {
				if h := p.Services[0].Healthcheck; h == nil || h.Retries != 0 {
					t.Errorf("retries が 0 ではない: %+v", h)
				}
				if len(p.Warnings) != 0 {
					t.Errorf("警告がある: %v", p.Warnings)
				}
			},
		},
		{
			// 引用符で囲んだ "<<" は文字列のキーであり、マージキーとは別のキーなので、重複ではない。
			name: "文字列のキー << とマージキーの併記",
			yaml: "services:\n  a:\n    \"<<\": 1\n    <<: {user: u}\n    image: x\n",
			check: func(t *testing.T, p *Project) {
				if p.Services[0].User != "u" {
					t.Errorf("マージキーで取り込んだ user が期待と異なる: %q", p.Services[0].User)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse([]byte(tt.yaml), "c.yml", ParseOptions{})
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			tt.check(t, p)
		})
	}
}

// TestParseWarnings は、ocicompose が無視する箇所の警告の内容と並びを確かめる。
// 警告は Warning.String() の 1 行で比べ、ファイル名、行、列、キーの位置、理由をまとめて確かめる。
func TestParseWarnings(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		// bake は、ParseOptions.BakeBinds に渡す値である。
		bake bool
		// want は、期待する警告を並びのとおりに書いたものである。nil は警告がないことを表す。
		want []string
	}{
		{
			// トップレベルの未対応のキーには、案内を添えない。トップレベルの volumes も、未対応のキーとして警告する。version だけは案内を添える。
			// トップレベルの name はプロジェクト名に使うキーなので、イメージ名を補うサービスがなくても警告しない。
			name: "トップレベルの未対応のキー",
			yaml: "version: \"3.8\"\nname: p\nservices:\n  a:\n    image: x\nvolumes:\n  data: {}\nnetworks: {}\nconfigs: {}\nsecrets: {}\n",
			want: []string{
				`c.yml:1:1: version: "version" is not supported by ocicompose and is ignored; ` +
					`the top-level "version" is obsolete in the compose specification and can be removed`,
				`c.yml:6:1: volumes: "volumes" is not supported by ocicompose and is ignored`,
				`c.yml:8:1: networks: "networks" is not supported by ocicompose and is ignored`,
				`c.yml:9:1: configs: "configs" is not supported by ocicompose and is ignored`,
				`c.yml:10:1: secrets: "secrets" is not supported by ocicompose and is ignored`,
			},
		},
		{
			// サービスの networks には案内を添え、restart、tmpfs、profiles には添えない。
			// env_file は対応するキーなので警告しない（Parse はファイルを読まないので、.env がなくてもよい）。
			name: "サービスの未対応のキー",
			yaml: "services:\n  a:\n    image: x\n    networks: [n]\n    restart: always\n    tmpfs: /tmp\n" +
				"    profiles: [p]\n    env_file: .env\n",
			want: []string{
				`c.yml:4:5: services.a.networks: "networks" is not supported by ocicompose and is ignored; ` +
					`all services share the network namespace of the container and reach each other by service name`,
				`c.yml:5:5: services.a.restart: "restart" is not supported by ocicompose and is ignored`,
				`c.yml:6:5: services.a.tmpfs: "tmpfs" is not supported by ocicompose and is ignored`,
				`c.yml:7:5: services.a.profiles: "profiles" is not supported by ocicompose and is ignored`,
			},
		},
		{
			// pull_policy には、ビルド全体の取得元を決める --pull を案内する。
			name: "pull_policy の案内",
			yaml: "services:\n  a:\n    image: x\n    pull_policy: always\n",
			want: []string{
				`c.yml:4:5: services.a.pull_policy: "pull_policy" is not supported by ocicompose and is ignored; ` +
					`ocicompose chooses where to get images with "ocicompose build --pull missing|always|never" for all services`,
			},
		},
		{
			// volumes は要素ごとに警告する。位置は、短い書式では要素の文字列、長い書式では要素のマップである。
			// --bake-binds なしの bind は、--bake-binds を案内して無視する。
			name: "volumes の警告",
			yaml: "services:\n  a:\n    image: x\n    volumes:\n" +
				"      - data:/var/lib/data\n" +
				"      - /anon\n" +
				"      - type: tmpfs\n        target: /run/t\n" +
				"      - ./initdb:/docker-entrypoint-initdb.d:ro\n" +
				"      - type: bind\n        source: ./my.cnf\n        target: /etc/my.cnf\n",
			want: []string{
				`c.yml:5:9: services.a.volumes[0]: named volume "data" at "/var/lib/data" is not supported by ocicompose and is ignored`,
				`c.yml:6:9: services.a.volumes[1]: anonymous volume at "/anon" is not supported by ocicompose and is ignored`,
				`c.yml:7:9: services.a.volumes[2]: volume of type "tmpfs" at "/run/t" is not supported by ocicompose and is ignored`,
				`c.yml:9:9: services.a.volumes[3]: bind mount of "./initdb" at "/docker-entrypoint-initdb.d" is ignored; ` +
					`use --bake-binds to copy it into the image at build time`,
				`c.yml:10:9: services.a.volumes[4]: bind mount of "./my.cnf" at "/etc/my.cnf" is ignored; ` +
					`use --bake-binds to copy it into the image at build time`,
			},
		},
		{
			// --bake-binds では、焼き込む bind の :ro、read_only: true、未知の指定を警告する。
			// rw、z、cached は焼き込みに意味を持たないので警告しない。
			// /proc の下と /etc/hosts へのターゲットは、init が起動時に隠すか作り直すので、警告して無視する。
			name: "volumes の警告（--bake-binds）",
			bake: true,
			yaml: "services:\n  a:\n    image: x\n    volumes:\n" +
				"      - ./initdb:/docker-entrypoint-initdb.d:ro\n" +
				"      - type: bind\n        source: ./my.cnf\n        target: /etc/my.cnf\n        read_only: true\n" +
				"      - ./x:/x:rw,z,cached,bogus\n" +
				"      - ./p:/proc/x\n" +
				"      - ./h:/etc/hosts:ro\n",
			want: []string{
				`c.yml:5:9: services.a.volumes[0]: ":ro" is ignored when baking; ` +
					`the baked files are writable in the container and changes are not written back to the host`,
				`c.yml:9:9: services.a.volumes[1].read_only: "read_only" is ignored when baking; ` +
					`the baked files are writable in the container and changes are not written back to the host`,
				`c.yml:10:9: services.a.volumes[2]: unknown volume option "bogus" is ignored`,
				`c.yml:11:9: services.a.volumes[3]: bind target "/proc/x" is under "/proc", which ocicompose mounts at startup, so the bind is ignored`,
				`c.yml:12:9: services.a.volumes[4]: bind target "/etc/hosts" is rewritten by ocicompose at startup, so the bind is ignored`,
			},
		},
		{
			// 未対応のキーの値の中身は確かめない。要素が 3 つある ports も、警告は 1 つである。
			name: "未対応のキーの値の中身",
			yaml: "services:\n  a:\n    image: x\n    ports:\n      - \"80:80\"\n      - \"443:443\"\n      - target: 8080\n        unknown: 1\n",
			want: []string{
				`c.yml:4:5: services.a.ports: "ports" is not supported by ocicompose and is ignored; ` +
					`the integrated image inherits EXPOSE from each image, so publish ports with "docker run -P" or "-p"`,
			},
		},
		{
			name: "healthcheck の未対応のキー",
			yaml: "services:\n  a:\n    image: x\n    healthcheck:\n      test: [CMD, \"true\"]\n      start_interval: 1s\n",
			want: []string{
				`c.yml:6:7: services.a.healthcheck.start_interval: "start_interval" is not supported by ocicompose and is ignored`,
			},
		},
		{
			// required: false の依存先がなければ警告する。依存先がある required: false の依存は警告しない。
			name: "required: false の依存先がない",
			yaml: "services:\n  a:\n    image: x\n    depends_on:\n" +
				"      missing:\n        required: false\n" +
				"      b:\n        required: false\n" +
				"  b:\n    image: x\n",
			want: []string{
				`c.yml:5:7: services.a.depends_on.missing: optional dependency on undefined service "missing" is ignored`,
			},
		},
		{
			// x- で始まるキーは、トップレベル、サービス、healthcheck、depends_on の各依存のどれでも警告しない。
			name: "x- で始まるキー",
			yaml: "x-common: {a: 1}\nservices:\n  a:\n    image: x\n    x-note: n\n" +
				"    healthcheck:\n      x-note: n\n    depends_on:\n      b:\n        x-note: n\n  b:\n    image: x\n",
			want: nil,
		},
		{
			// x-ocicompose の中では、x- で始まるキーも未知のキーとして警告する。
			name: "x-ocicompose の中の未知のキー",
			yaml: "x-ocicompose:\n  privilege: true\n  x-note: n\nservices:\n  a:\n    image: x\n",
			want: []string{
				`c.yml:2:3: x-ocicompose.privilege: unknown key "privilege" in x-ocicompose is ignored`,
				`c.yml:3:3: x-ocicompose.x-note: unknown key "x-note" in x-ocicompose is ignored`,
			},
		},
		{
			// マージキーで取り込んだ未対応のキーは、取り込み元の位置で、取り込んだサービスごとに警告になる。
			name: "マージキーで取り込んだ未対応のキー",
			yaml: "x-base: &base\n  image: x\n  restart: always\nservices:\n  b:\n    <<: *base\n  a:\n    <<: *base\n",
			want: []string{
				`c.yml:3:3: services.a.restart: "restart" is not supported by ocicompose and is ignored`,
				`c.yml:3:3: services.b.restart: "restart" is not supported by ocicompose and is ignored`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse([]byte(tt.yaml), "c.yml", ParseOptions{BakeBinds: tt.bake})
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			assertWarnings(t, p.Warnings, tt.want)
		})
	}
}

// TestParseWarningsDeterministic は、同じファイルを繰り返し解析しても、警告の並びが一致することを確かめる。
// 警告をマップの反復順に依存して集めると、実行のたびに並びが変わりうるためである。
func TestParseWarningsDeterministic(t *testing.T) {
	const yaml = "services:\n" +
		"  c:\n    image: x\n    ports: [\"1:1\"]\n    depends_on:\n      m1:\n        required: false\n      m2:\n        required: false\n" +
		"  a:\n    image: x\n    restart: always\n    depends_on:\n      m3:\n        required: false\n" +
		"  b:\n    image: x\n    tmpfs: /t\n"
	first, err := Parse([]byte(yaml), "c.yml", ParseOptions{})
	if err != nil {
		t.Fatalf("1 回目の解析に失敗した: %v", err)
	}
	if len(first.Warnings) != 6 {
		t.Fatalf("警告の数が %d、期待値は 6: %v", len(first.Warnings), first.Warnings)
	}
	for i := range 20 {
		again, err := Parse([]byte(yaml), "c.yml", ParseOptions{})
		if err != nil {
			t.Fatalf("%d 回目の解析に失敗した: %v", i+2, err)
		}
		if !slices.Equal(again.Warnings, first.Warnings) {
			t.Fatalf("%d 回目の解析の警告の並びが 1 回目と異なる:\n got: %v\nwant: %v", i+2, again.Warnings, first.Warnings)
		}
	}
}

// TestParseErrorWithoutWarnings は、解析がエラーになるファイルでは、警告を返さないことを確かめる。
// エラーの箇所より前に未対応のキー（ports）を書いたファイルでも、Project を返さない（したがって警告も返さない）ことを確かめる。
func TestParseErrorWithoutWarnings(t *testing.T) {
	p, err := Parse([]byte("ports: [1]\nservices:\n  a:\n    image: x\n    user: [u]\n"), "c.yml", ParseOptions{})
	if err == nil {
		t.Fatalf("エラーにならなかった: %#v", p)
	}
	if p != nil {
		t.Errorf("エラーと一緒に Project を返した: %#v", p)
	}
}

// TestParseMergeExponential は、1 つ前の段のマップを 2 回ずつ取り込むアンカーを 40 段重ねたファイルを、すぐに解析できることを確かめる。
// expand が結果を d.expanded に入れて使い回さなければ、取り込みが 2 の 40 乗回になり、テストが終わらない。
func TestParseMergeExponential(t *testing.T) {
	var b strings.Builder
	b.WriteString("x0: &a0 {image: busybox}\n")
	const depth = 40
	for i := 1; i <= depth; i++ {
		// 各段は、1 つ前の段を 2 回取り込む。
		b.WriteString("x" + strconv.Itoa(i) + ": &a" + strconv.Itoa(i) + " {<<: [*a" + strconv.Itoa(i-1) + ", *a" + strconv.Itoa(i-1) + "]}\n")
	}
	b.WriteString("services:\n  s:\n    <<: *a" + strconv.Itoa(depth) + "\n")
	p, err := Parse([]byte(b.String()), "c.yml", ParseOptions{})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	if len(p.Services) != 1 || p.Services[0].Image != "busybox" {
		t.Errorf("取り込んだ image が期待と異なる: %#v", p.Services)
	}
}
