package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	"github.com/Yasushi/ocicompose/internal/compose"
)

// sp は文字列のポインタを返す。compose.EnvVar と compose.EnvFileVar の Value の期待値を書くために使う。
func sp(s string) *string {
	return &s
}

// TestServiceEnv は、イメージの ENV、env_file、environment の合成の優先順位と並びを確かめる。
// 優先順位は、低い順に、イメージの ENV、env_file（同じ名前ならあとに読んだもの）、environment である。
// 合成した結果のうち値なしの変数の名前（起動時のコンテナの環境変数から値を取る変数）の並びも確かめる。
func TestServiceEnv(t *testing.T) {
	tests := []struct {
		name        string
		image       []string
		envFile     []compose.EnvFileVar
		environment []compose.EnvVar
		want        []string
		// wantRuntime は、値なしの変数の名前の期待値である。
		wantRuntime []string
	}{
		{
			name: "すべて空",
			want: nil,
		},
		{
			// 同じファイルの中の重複も、複数のファイルにまたがる重複も、あとに読んだものが優先する。
			// 並びは最初に現れた位置である。
			name: "env_file の重複",
			envFile: []compose.EnvFileVar{
				{Name: "DUP", Value: sp("one")},
				{Name: "A", Value: sp("a")},
				{Name: "DUP", Value: sp("two")},
				{Name: "INFILE_DUP", Value: sp("a")},
				{Name: "INFILE_DUP", Value: sp("b")},
			},
			want: []string{"DUP=two", "A=a", "INFILE_DUP=b"},
		},
		{
			// environment は env_file より優先する。environment にだけある変数は末尾に加える。
			name:        "environment による上書き",
			envFile:     []compose.EnvFileVar{{Name: "OVR", Value: sp("from-env-file")}, {Name: "KEEP", Value: sp("k")}},
			environment: []compose.EnvVar{{Name: "NEW", Value: sp("n")}, {Name: "OVR", Value: sp("from-environment")}},
			want:        []string{"OVR=from-environment", "KEEP=k", "NEW=n"},
		},
		{
			// environment に値なしで書いた変数は、env_file の値を焼き込まない。
			// issues/closed/0012-investigate-env-file.md の出力 A で、docker compose も NULLOVR をコンテナに渡さなかった。
			name:        "値なしの environment",
			envFile:     []compose.EnvFileVar{{Name: "NULLOVR", Value: sp("from-env-file")}, {Name: "A", Value: sp("a")}},
			environment: []compose.EnvVar{{Name: "NULLOVR"}},
			want:        []string{"A=a"},
			wantRuntime: []string{"NULLOVR"},
		},
		{
			// 値なしの environment が env_file の値を落としても、イメージの ENV の値は残す。
			name:        "値なしの environment とイメージの ENV",
			image:       []string{"PATH=/bin", "NULLOVR=from-image"},
			envFile:     []compose.EnvFileVar{{Name: "NULLOVR", Value: sp("from-env-file")}},
			environment: []compose.EnvVar{{Name: "NULLOVR"}},
			want:        []string{"PATH=/bin", "NULLOVR=from-image"},
			// イメージの ENV に同じ名前があっても、起動時に値を補えるように名前を返す。
			wantRuntime: []string{"NULLOVR"},
		},
		{
			// env_file の値なしの変数は加えず、イメージの ENV の値を残す。
			// env_file の値なしの変数のあとに同じ名前の値のある変数を読めば、その値を使う。
			name:    "env_file の値なしの変数",
			image:   []string{"INH=from-image"},
			envFile: []compose.EnvFileVar{{Name: "INH"}, {Name: "LATER"}, {Name: "LATER", Value: sp("v")}},
			want:    []string{"INH=from-image", "LATER=v"},
			// LATER は値のある変数で上書きしたので、名前として返さない。
			wantRuntime: []string{"INH"},
		},
		{
			// env_file に値のある変数のあとに同じ名前の値なしの変数を読めば、値なしになり、焼き込まない。
			// 同じ名前ならあとに読んだものが優先するという規則を、値なしの変数にも当てはめる。
			name:        "env_file の値のある変数のあとの値なしの変数",
			envFile:     []compose.EnvFileVar{{Name: "A", Value: sp("1")}, {Name: "A"}},
			want:        []string{},
			wantRuntime: []string{"A"},
		},
		{
			// env_file の値なしの行を environment の値で上書きした場合は、値のある変数として焼き込み、名前として返さない。
			name:        "env_file の値なしの変数を environment の値で上書きする",
			envFile:     []compose.EnvFileVar{{Name: "X"}},
			environment: []compose.EnvVar{{Name: "X", Value: sp("e")}},
			want:        []string{"X=e"},
		},
		{
			// 名前は、env_file と environment を合成したときに最初に現れた順に並べ、同じ名前は 1 回だけ返す。
			// B は env_file で最初に現れるので、environment で先に書いた A より前に並ぶ。
			name:        "値なしの変数の名前の並び",
			envFile:     []compose.EnvFileVar{{Name: "B"}, {Name: "V", Value: sp("v")}},
			environment: []compose.EnvVar{{Name: "A"}, {Name: "B"}},
			want:        []string{"V=v"},
			wantRuntime: []string{"B", "A"},
		},
		{
			// env_file はイメージの ENV より優先し、イメージの ENV の位置で値を置き換える。新しい名前の変数は末尾に加える。
			name:        "イメージの ENV との優先順位",
			image:       []string{"PATH=/bin", "IMG=i", "BOTH=image"},
			envFile:     []compose.EnvFileVar{{Name: "BOTH", Value: sp("env-file")}, {Name: "IMG", Value: sp("env-file")}, {Name: "F", Value: sp("f")}},
			environment: []compose.EnvVar{{Name: "BOTH", Value: sp("environment")}},
			want:        []string{"PATH=/bin", "IMG=env-file", "BOTH=environment", "F=f"},
		},
		{
			// KEY= の空文字列は、値なしとは区別し、空文字列の値として焼き込む。名前としても返さない。
			// compose のマップ形式の空文字列（KEY: ""）も、解析の結果は同じく空文字列を指す Value になる。
			name:    "空文字列の値",
			image:   []string{"E=image"},
			envFile: []compose.EnvFileVar{{Name: "E", Value: sp("")}},
			want:    []string{"E="},
		},
		{
			// serviceEnv は env_file の値を展開せず、compose.Load が返した値をそのまま使う。
			// --interpolate なしでは、compose.Load は値を展開せずに返すので、書いたとおりの値が焼き込まれる。
			// --interpolate では compose.Load が展開済みの値を返す（internal/compose のテストで確かめる）。
			name:    "展開しない",
			envFile: []compose.EnvFileVar{{Name: "X", Value: sp("${HOME}"), Expand: true}},
			want:    []string{"X=${HOME}"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotRuntime := serviceEnv(tt.image, tt.envFile, tt.environment)
			if !slices.Equal(got, tt.want) {
				t.Errorf("合成した環境変数が %q、期待値は %q", got, tt.want)
			}
			if !slices.Equal(gotRuntime, tt.wantRuntime) {
				t.Errorf("値なしの変数の名前が %q、期待値は %q", gotRuntime, tt.wantRuntime)
			}
		})
	}
}

// TestServiceEnvDoesNotModifyImage は、serviceEnv がイメージの ENV のスライスを書き換えないことを確かめる。
// イメージの設定は、取得したイメージから読んだ値であり、ほかの処理と共有しうるためである。
func TestServiceEnvDoesNotModifyImage(t *testing.T) {
	image := []string{"A=image"}
	serviceEnv(image, []compose.EnvFileVar{{Name: "A", Value: sp("env-file")}}, nil)
	if !slices.Equal(image, []string{"A=image"}) {
		t.Errorf("イメージの ENV が書き換えられた: %q", image)
	}
}

// TestServiceHealthRetries は、ヘルスチェックの Retries に、compose の値、イメージの HEALTHCHECK の値、0（上限なし）の順に見て、
// 最初の正の値を使うことを確かめる。compose の 0 とイメージの負の値は、書かなかったのと同じく未指定として扱う。
func TestServiceHealthRetries(t *testing.T) {
	// test はすべてのケースで同じにし、Retries の決まり方だけを比べる。
	test := []string{compose.HealthTestCmd, "/bin/check"}
	cases := []struct {
		name string
		// c は compose の healthcheck の値である。nil は healthcheck を書かなかったことを表す。
		c *compose.Healthcheck
		// img はイメージの HEALTHCHECK の値である。
		img  *v1.HealthConfig
		want int
	}{
		// compose の値がイメージの値より優先する。
		{name: "compose とイメージの両方", c: &compose.Healthcheck{Retries: 5}, img: &v1.HealthConfig{Test: test, Retries: 2}, want: 5},
		// compose の healthcheck を書かなければ、イメージの値を引き継ぐ。
		{name: "イメージだけ", c: nil, img: &v1.HealthConfig{Test: test, Retries: 2}, want: 2},
		// compose の 0 は書かなかったことを表すので、イメージの値を使う。Docker Engine の merge と同じである。
		{name: "compose が 0", c: &compose.Healthcheck{Retries: 0}, img: &v1.HealthConfig{Test: test, Retries: 2}, want: 2},
		// compose の healthcheck に retries 以外を書いても、retries はイメージの値を引き継ぐ。
		{name: "compose に interval だけ", c: &compose.Healthcheck{Interval: time.Second}, img: &v1.HealthConfig{Test: test, Retries: 2}, want: 2},
		// イメージに HEALTHCHECK がなければ、compose の値を使う。
		{name: "compose だけ", c: &compose.Healthcheck{Test: test, Retries: 4}, img: nil, want: 4},
		// どちらにもなければ、Docker の既定値（3）ではなく 0（上限なし）にする。
		{name: "どちらにもない", c: &compose.Healthcheck{Test: test}, img: nil, want: 0},
		{name: "イメージが 0", c: nil, img: &v1.HealthConfig{Test: test}, want: 0},
		// イメージの負の値は、0 と同じく未指定として扱う。負の値は spec.Marshal がエラーにするためである。
		{name: "イメージが負", c: nil, img: &v1.HealthConfig{Test: test, Retries: -1}, want: 0},
		// イメージの値が負でも、compose に正の値があればそれを使う。
		{name: "イメージが負で compose が正", c: &compose.Healthcheck{Retries: 3}, img: &v1.HealthConfig{Test: test, Retries: -1}, want: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, err := serviceHealth(tc.c, tc.img, nil)
			if err != nil {
				t.Fatalf("serviceHealth が失敗した: %v", err)
			}
			if h == nil {
				t.Fatal("ヘルスチェックが nil になった")
			}
			if h.Retries != tc.want {
				t.Errorf("Retries が %d、期待値は %d", h.Retries, tc.want)
			}
		})
	}
}

// TestServiceSpecNoBakeEnv は、--no-bake-env のとき、env_file と environment のすべての変数を値なしとして扱うことを確かめる。
// 変数は compose.Load で実際のファイルから読み、書き方ごとの違い（リスト、マップ、空文字列、値なし、raw）が残った状態で渡す。
func TestServiceSpecNoBakeEnv(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		// DUP はファイルの中で重複し、OVR は environment と重複する。
		"a.env":   "FILE=v\nDUP=one\nFILE_EMPTY=\nDUP=two\nOVR=file\nFILE_NONE\n",
		"raw.env": "RAW=\"r\"\n",
		"compose.yml": `services:
  list:
    image: x
    env_file:
      - a.env
      - {path: raw.env, format: raw}
    environment: [NEW=n, OVR=env, EMPTY=, NONE, IMG=compose]
  map:
    image: x
    environment: {VALUE: v, EMPTY: "", NONE: null}
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("ファイルを書き出せなかった: %v", err)
		}
	}
	// load は、比べるために 2 回読む。1 つは serviceSpec に渡し、もう 1 つは書き換えられていないことの確認に使う。
	load := func() *compose.Project {
		p, err := compose.Load(filepath.Join(dir, "compose.yml"), compose.LoadOptions{DiscardEnvValues: true})
		if err != nil {
			t.Fatalf("compose ファイルを読めなかった: %v", err)
		}
		return p
	}
	p, orig := load(), load()
	cfg := &v1.Config{Cmd: []string{"/bin/svc"}, Env: []string{"PATH=/bin", "IMG=image"}}
	// 名前は最初に現れた位置に 1 回だけ並ぶ。イメージの ENV と同じ名前の IMG も含む。
	want := map[string][]string{
		"list": {"FILE", "DUP", "FILE_EMPTY", "OVR", "FILE_NONE", "RAW", "NEW", "EMPTY", "NONE", "IMG"},
		"map":  {"VALUE", "EMPTY", "NONE"},
	}
	for i := range p.Services {
		svc := &p.Services[i]
		got, err := serviceSpec(svc, cfg, true)
		if err != nil {
			t.Fatalf("serviceSpec が失敗した: %v", err)
		}
		// Env はイメージの ENV だけであり、IMG にはイメージの値が残る。
		if !slices.Equal(got.Env, cfg.Env) {
			t.Errorf("%s の Env が %q、期待値は %q", svc.Name, got.Env, cfg.Env)
		}
		if !slices.Equal(got.RuntimeEnv, want[svc.Name]) {
			t.Errorf("%s の RuntimeEnv が %q、期待値は %q", svc.Name, got.RuntimeEnv, want[svc.Name])
		}
	}
	if !reflect.DeepEqual(p, orig) {
		t.Error("serviceSpec が compose の値を書き換えた")
	}

	// --no-bake-env を付けなければ、同じ入力の値を焼き込む。
	got, err := serviceSpec(&p.Services[1], cfg, false)
	if err != nil {
		t.Fatalf("serviceSpec が失敗した: %v", err)
	}
	if want := []string{"PATH=/bin", "IMG=image", "VALUE=v", "EMPTY="}; !slices.Equal(got.Env, want) {
		t.Errorf("--no-bake-env なしの Env が %q、期待値は %q", got.Env, want)
	}
	if want := []string{"NONE"}; !slices.Equal(got.RuntimeEnv, want) {
		t.Errorf("--no-bake-env なしの RuntimeEnv が %q、期待値は %q", got.RuntimeEnv, want)
	}
}
