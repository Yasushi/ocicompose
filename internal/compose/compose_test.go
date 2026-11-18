package compose

import (
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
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
	p, err := Load(filepath.Join("testdata", name))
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
	return strings.Join([]string{
		"image=" + s.Image,
		"entrypoint=" + formatArgs(s.Entrypoint),
		"command=" + formatArgs(s.Command),
		"environment=" + strings.Join(env, ","),
		"user=" + s.User,
		"working_dir=" + s.WorkingDir,
		"depends_on=" + formatDeps(s.DependsOn),
		"healthcheck=" + hc,
	}, " ")
}

// formatArgs は、nil と長さ 0 の列を区別して書き出す。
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
		" start_period=" + h.StartPeriod.String() + "}"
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
				// entrypoint は文字列の形式なので、単語に分かれる。
				Image:      "example/app:latest",
				Entrypoint: []string{"/app/entrypoint.sh", "--verbose"},
				Command:    []string{"/app/server", "--port", "8080"},
				// マップの形式の environment は、ファイルに書いた順を保ち、null を値なし、"" を空文字列にする。
				// 数値の 8080 は書いた文字列のまま取り出す。
				Environment: []EnvVar{
					{Name: "DB_HOST", Value: str("db")},
					{Name: "EMPTY", Value: str("")},
					{Name: "FROM_HOST"},
					{Name: "PORT", Value: str("8080")},
				},
				User:       "1000",
				WorkingDir: "/app",
				// condition 以外のキー（restart）は読み飛ばす。
				DependsOn: map[string]spec.Condition{
					"db":    spec.ConditionHealthy,
					"cache": spec.ConditionStarted,
				},
				// 文字列の test は CMD-SHELL の形になる。
				Healthcheck: &Healthcheck{
					Test:        []string{"CMD-SHELL", "curl -f http://localhost:8080/healthz"},
					Interval:    5 * time.Second,
					Timeout:     2 * time.Second,
					StartPeriod: 90 * time.Second,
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
				// 省略した timeout と start_period は 0 のままにする。既定値は 0005 で適用する。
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
				// 列の形式の environment は、最初の = で分け、= のない要素を値なしにする。
				Environment: []EnvVar{
					{Name: "NGINX_PORT", Value: str("8080")},
					{Name: "EMPTY", Value: str("")},
					{Name: "FROM_HOST"},
					{Name: "WITH_EQUALS", Value: str("a=b")},
				},
				User:       "nginx",
				WorkingDir: "/usr/share/nginx/html",
				// 列の形式の depends_on は service_started の依存になる。
				DependsOn: map[string]spec.Condition{"app": spec.ConditionStarted},
			},
		},
	}
	assertProject(t, got, want)
}

// TestLoadForms は、形式の違い、省略と空の指定の区別、単語分割、未知のキーの読み飛ばしを確かめる。
func TestLoadForms(t *testing.T) {
	got := loadTestdata(t, "forms.yml")
	want := &Project{
		Services: []Service{
			{
				Name:  "deps",
				Image: "busybox",
				// condition を省略した要素と、値が null の要素は service_started になる。
				// service_completed_successfully の要素（words）は依存に含めない。
				DependsOn: map[string]spec.Condition{
					"omitted":      spec.ConditionStarted,
					"no-condition": spec.ConditionStarted,
				},
			},
			{
				// 空の列は、長さ 0 の非 nil の列になる。
				Name:       "empty-list",
				Image:      "busybox",
				Entrypoint: []string{},
				Command:    []string{},
			},
			{
				// 空文字列も、空の列と同じく長さ 0 の非 nil の列になる。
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
				// null を書いた項目は、すべて省略と同じになる。
				Name:  "nulls",
				Image: "busybox",
			},
			{
				// 省略した entrypoint と command は nil のままにする。
				Name:  "omitted",
				Image: "busybox",
			},
			{
				// 数値、真偽値、16 進数のスカラーを、書いた文字列のまま取り出す。
				// 0s の interval は省略と同じに 0 になる。
				Name:        "scalars",
				Image:       "busybox",
				User:        "1000",
				Command:     []string{"sleep", "10", "true", "1.50", "0x1F"},
				Environment: []EnvVar{{Name: "NUM", Value: str("010")}},
				Healthcheck: &Healthcheck{Test: []string{"CMD-SHELL", "exit 0"}},
			},
			{
				// 未知のキーは読み飛ばす。healthcheck に未知のキーしかない場合も、healthcheck を書いたことは保つ。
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
					// シングルクォートの中は、バックスラッシュ、$、ダブルクォートも文字どおりである。
					`single \ $x "q"`,
					// 空のダブルクォートと空のシングルクォートは、空文字列の単語になる。
					"",
					"",
					// 単語の途中の空の引用符は、単語を区切らない。
					"ab",
					// 引用符の外のバックスラッシュは、空白とシングルクォートを文字どおりにする。
					"back slash",
					"'x",
					// バックスラッシュと改行の組は取り除かれ、前後が 1 つの単語になる。
					"continued",
				},
			},
		},
	}
	assertProject(t, got, want)
}

// TestLoadMerge は、アンカー、エイリアス、マージキーで共通の設定を流用したファイルの解析結果を確かめる。
// 明示したキーがマージキーの値より優先し、マージキーの列では先の要素が優先する。
func TestLoadMerge(t *testing.T) {
	got := loadTestdata(t, "merge.yml")
	want := &Project{
		Services: []Service{
			{
				// base の user は、明示した user: root に上書きされる。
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
				// override と base の両方にある user は、列の先の override が優先する。
				Name:       "second",
				Image:      "busybox",
				User:       "2000",
				WorkingDir: "/override",
				// マージキーで取り込んだ要素は、マージキーを書いた位置（先頭）に並ぶ。
				// 取り込んだ TZ は明示した TZ に上書きされるので、明示した位置に並ぶ。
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
				// エイリアスはスカラーと列の両方で参照先の値になる。
				Name:        "third",
				Image:       "alpine:3",
				Entrypoint:  []string{"sleep", "infinity"},
				Command:     []string{"sleep", "infinity"},
				Environment: []EnvVar{{Name: "IMAGE", Value: str("alpine:3")}},
			},
		},
	}
	assertProject(t, got, want)
}

// TestLoadNotExist は、存在しないパスを Load に渡すと、ファイル名を含むエラーを返すことを確かめる。
// 原因は errors.Is で fs.ErrNotExist として取り出せる。
func TestLoadNotExist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.yml")
	_, err := Load(path)
	if err == nil {
		t.Fatal("存在しないファイルでエラーにならなかった")
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("エラーの原因が fs.ErrNotExist ではない: %v", err)
	}
	want := path + ": cannot read file: open: no such file or directory"
	if err.Error() != want {
		t.Errorf("エラーメッセージが期待と異なる:\n got: %s\nwant: %s", err, want)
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
			want: "c.yml:3:5: services.a.image: image is required",
		},
		{
			name: "image が空文字列",
			yaml: "services:\n  a:\n    image: \"\"\n",
			want: "c.yml:3:5: services.a.image: image is required",
		},
		{
			name: "サービスが null",
			yaml: "services:\n  a:\n",
			want: "c.yml:2:5: services.a.image: image is required",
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
			name: "command の列の要素が null",
			yaml: "services:\n  a:\n    image: x\n    command: [a, ~]\n",
			want: "c.yml:4:18: services.a.command[1]: must be a string",
		},

		// environment の誤りである。
		{
			name: "列の形式で名前が空",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      - =v\n",
			want: "c.yml:5:9: services.a.environment[0]: variable name must not be empty",
		},
		{
			name: "マップの形式で名前が空",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      \"\": v\n",
			want: "c.yml:5:7: services.a.environment.: variable name must not be empty",
		},
		{
			// 列の形式は最初の = で分けるので、= を含む名前はマップの形式でだけ書ける。
			name: "マップの形式で名前に = を含む",
			yaml: "services:\n  a:\n    image: x\n    environment:\n      C=D: \"2\"\n",
			want: "c.yml:5:7: services.a.environment.C=D: variable name must not contain \"=\": \"C=D\"",
		},
		{
			name: "列の形式で名前が重複",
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
			name: "environment の列の要素が列",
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
			// service_completed_successfully の要素は依存に含めないが、依存先の存在は確かめる。
			name: "service_completed_successfully で存在しないサービスへの依存",
			yaml: "services:\n  a:\n    image: x\n    depends_on:\n      migrte:\n        condition: service_completed_successfully\n",
			want: "c.yml:5:7: services.a.depends_on.migrte: depends on undefined service \"migrte\"",
		},
		{
			// required: true は省略と同じであり、存在しないサービスへの依存はエラーになる。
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
			name: "列の形式で依存が重複",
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
			name: "test が空の列",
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
			p, err := Parse([]byte(tt.yaml), "c.yml")
			if err == nil {
				t.Fatalf("エラーにならなかった: %#v", p)
			}
			if _, ok := errors.AsType[*Error](err); !ok {
				t.Errorf("エラーの型が *Error ではない: %T", err)
			}
			if err.Error() != tt.want {
				t.Errorf("エラーメッセージが期待と異なる:\n got: %s\nwant: %s", err, tt.want)
			}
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
			// service_completed_successfully の要素は依存に含めないので、循環の探索でも辿らない。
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
			// 依存先がすべて存在しない required: false の要素なら、依存は nil になる。
			// service_completed_successfully の要素でも、required: false なら依存先がなくてよい。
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
			p, err := Parse([]byte(tt.yaml), "c.yml")
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			tt.check(t, p)
		})
	}
}

// TestParseMergeExponential は、アンカーを入れ子にして倍々に取り込むファイルを、展開を繰り返さずに解析できることを確かめる。
// 展開の結果を覚えていなければ、取り込みの回数が 2 の 40 乗になり、テストが終わらない。
func TestParseMergeExponential(t *testing.T) {
	var b strings.Builder
	b.WriteString("x0: &a0 {image: busybox}\n")
	const depth = 40
	for i := 1; i <= depth; i++ {
		// 各段は、1 つ前の段を 2 回取り込む。
		b.WriteString("x" + strconv.Itoa(i) + ": &a" + strconv.Itoa(i) + " {<<: [*a" + strconv.Itoa(i-1) + ", *a" + strconv.Itoa(i-1) + "]}\n")
	}
	b.WriteString("services:\n  s:\n    <<: *a" + strconv.Itoa(depth) + "\n")
	p, err := Parse([]byte(b.String()), "c.yml")
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	if len(p.Services) != 1 || p.Services[0].Image != "busybox" {
		t.Errorf("取り込んだ image が期待と異なる: %#v", p.Services)
	}
}
