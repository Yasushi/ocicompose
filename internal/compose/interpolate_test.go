package compose

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// mapVars は、vars を探索の対象にする、展開する設定の Variables を返す。
func mapVars(vars map[string]string) Variables {
	return Variables{Interpolate: true, Lookup: func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}}
}

// parseInterpolated は、yaml を vars で展開して解析する。
func parseInterpolated(yaml string, vars map[string]string) (*Project, error) {
	return Parse([]byte(yaml), "c.yml", ParseOptions{Vars: mapVars(vars)})
}

// envValue は、サービス s の environment の変数 name の値を返す。値なしの変数と、変数がない場合は ok を false にする。
func envValue(s Service, name string) (string, bool) {
	for _, v := range s.Environment {
		if v.Name == name && v.Value != nil {
			return *v.Value, true
		}
	}
	return "", false
}

// TestInterpolateForms は、docs/design.md の「変数展開」の表の各書き方と、入れ子の既定値を展開した結果を確かめる。
// 値は environment に一重引用符で書き、YAML の側ではエスケープを解釈させない。
func TestInterpolateForms(t *testing.T) {
	// SET は空でない値、EMPTY は空文字列の値を持つ。UNSET は未定義である。
	vars := map[string]string{"SET": "set", "EMPTY": ""}
	tests := []struct {
		value string
		want  string
	}{
		// 変数の値である。
		{value: "$SET", want: "set"},
		{value: "${SET}", want: "set"},
		{value: "pre-${SET}-post", want: "pre-set-post"},
		{value: "${SET}${SET}", want: "setset"},
		// :- は未定義か空なら既定値、- は未定義のときだけ既定値である。
		{value: "${UNSET:-d}", want: "d"},
		{value: "${EMPTY:-d}", want: "d"},
		{value: "${SET:-d}", want: "set"},
		{value: "${UNSET-d}", want: "d"},
		{value: "${EMPTY-d}", want: ""},
		// :+ は定義済みで空でなければ代わりの値、+ は定義済みなら代わりの値である。
		{value: "${SET:+alt}", want: "alt"},
		{value: "${EMPTY:+alt}", want: ""},
		{value: "${UNSET:+alt}", want: ""},
		{value: "${SET+alt}", want: "alt"},
		{value: "${EMPTY+alt}", want: "alt"},
		{value: "${UNSET+alt}", want: ""},
		// :? と ? は、値があればその値になる。? は空文字列を受け付ける。
		{value: "${SET:?m}", want: "set"},
		{value: "${SET?m}", want: "set"},
		{value: "${EMPTY?m}", want: ""},
		// $$ は $ そのものであり、そのあとの名前は展開しない。
		{value: "$$SET", want: "$SET"},
		{value: "$${SET}", want: "${SET}"},
		// 入れ子の既定値は、内側から評価する。
		{value: "${UNSET:-${SET}}", want: "set"},
		{value: "${UNSET:-${UNSET2:-deep}}", want: "deep"},
		{value: "${SET:+[${SET}]}", want: "[set]"},
		// $ のあとに名前も { も続かないものは記法ではなく、そのまま残る。
		{value: "5$", want: "5$"},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			p, err := parseInterpolated("services:\n  s:\n    image: x\n    environment:\n      V: '"+tt.value+"'\n", vars)
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			got, ok := envValue(p.Services[0], "V")
			if !ok || got != tt.want {
				t.Errorf("%s を展開した値が %q、期待値は %q", tt.value, got, tt.want)
			}
			// どの書き方も、修飾子で未定義を扱っているか、定義済みの変数だけを参照しているので、警告しない。
			assertWarnings(t, p.Warnings, nil)
		})
	}
}

// TestInterpolateErrors は、${VAR:?message} と、記法の誤りのエラーの位置と内容を確かめる。
// 位置は値のノードであり、理由には変数名とメッセージを含める。
func TestInterpolateErrors(t *testing.T) {
	vars := map[string]string{"SET": "set", "EMPTY": ""}
	tests := []struct {
		value string
		want  string
	}{
		{value: "${EMPTY:?must be set}", want: `c.yml:5:10: services.s.environment.V: required variable EMPTY is missing a value: must be set`},
		{value: "${UNSET?m}", want: `c.yml:5:10: services.s.environment.V: required variable UNSET is missing a value: m`},
		// メッセージを書かなければ、理由は変数名だけを挙げる。
		{value: "${UNSET:?}", want: `c.yml:5:10: services.s.environment.V: required variable UNSET is missing a value`},
		// メッセージの中の参照も展開する。
		{value: "${UNSET:?need ${SET}}", want: `c.yml:5:10: services.s.environment.V: required variable UNSET is missing a value: need set`},
		// 閉じていない ${ は記法の誤りである。理由には値の全体を挙げる。
		{value: "x${A", want: `c.yml:5:10: services.s.environment.V: invalid interpolation format "x${A"; write "$$" for a literal "$"`},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			_, err := parseInterpolated("services:\n  s:\n    image: x\n    environment:\n      V: '"+tt.value+"'\n", vars)
			var ce *Error
			if !errors.As(err, &ce) {
				t.Fatalf("*Error のエラーを期待したが、%v が返った", err)
			}
			if ce.Error() != tt.want {
				t.Errorf("エラーが期待と異なる:\n got: %s\nwant: %s", ce.Error(), tt.want)
			}
		})
	}
}

// TestInterpolateUnset は、未定義の変数の警告の条件を確かめる。
// 警告の条件は docker compose と同じであり、評価された参照のうち、修飾子で未定義を扱っていないものを警告する。
func TestInterpolateUnset(t *testing.T) {
	vars := map[string]string{"S": "s"}
	tests := []struct {
		value string
		// want は、警告する変数名である。警告した順に並ぶ。
		want []string
	}{
		// 最上位の参照である。
		{value: "${U}", want: []string{"U"}},
		{value: "$U", want: []string{"U"}},
		// 1 つの値の中で同じ変数を 2 回参照しても、警告は 1 つである。
		{value: "${U}${U}", want: []string{"U"}},
		// 異なる変数は、参照した順に警告する。
		{value: "${U}-${V}", want: []string{"U", "V"}},
		// 既定値の中の参照は、評価されたときだけ警告する。A は修飾子で未定義を扱っているので警告しない。
		{value: "${A:-${U}}", want: []string{"U"}},
		{value: "${S:-${U}}", want: nil},
		// 代わりの値の中の参照も、評価されたときだけ警告する。
		{value: "${S:+${U}}", want: []string{"U"}},
		{value: "${A:+${U}}", want: nil},
		// 修飾子で未定義を扱った参照は警告しない。
		{value: "${U:-x}", want: nil},
		{value: "${U-x}", want: nil},
		{value: "${U:+x}", want: nil},
		{value: "${U+x}", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			p, err := parseInterpolated("services:\n  s:\n    image: x\n    environment:\n      V: '"+tt.value+"'\n", vars)
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			var want []string
			for _, name := range tt.want {
				want = append(want, `c.yml:5:10: services.s.environment.V: variable "`+name+`" is not set; using an empty string`)
			}
			assertWarnings(t, p.Warnings, want)
		})
	}
}

// TestInterpolateLogrus は、未定義の変数の警告を受け取るあいだ、logrus の標準ロガーに何も書かず、
// 展開が終わったら出力先、フック、水準を元に戻すことを確かめる。
// 標準ロガーの水準を、警告を書かない水準（エラー）にしておき、その場合でも警告を受け取れることも確かめる。
func TestInterpolateLogrus(t *testing.T) {
	l := logrus.StandardLogger()
	oldOut, oldLevel := l.Out, l.GetLevel()
	var buf bytes.Buffer
	l.SetOutput(&buf)
	l.SetLevel(logrus.ErrorLevel)
	hooks := logrus.LevelHooks{}
	oldHooks := l.ReplaceHooks(hooks)
	t.Cleanup(func() {
		l.SetOutput(oldOut)
		l.SetLevel(oldLevel)
		l.ReplaceHooks(oldHooks)
	})

	p, err := parseInterpolated("services:\n  s:\n    image: x\n    environment:\n      V: ${U}\n", nil)
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	assertWarnings(t, p.Warnings, []string{`c.yml:5:10: services.s.environment.V: variable "U" is not set; using an empty string`})
	if buf.Len() != 0 {
		t.Errorf("logrus の標準ロガーに書かれた: %q", buf.String())
	}
	if l.Out != &buf {
		t.Errorf("logrus の標準ロガーの出力先が元に戻っていない")
	}
	if l.GetLevel() != logrus.ErrorLevel {
		t.Errorf("logrus の標準ロガーの水準が %v になった。元の水準は %v", l.GetLevel(), logrus.ErrorLevel)
	}
	// 展開が終わったあとのフックは、テストが差し替えた空のフックのままである。
	if got := l.ReplaceHooks(hooks); len(got) != 0 {
		t.Errorf("logrus の標準ロガーのフックが元に戻っていない: %v", got)
	}
	// 展開の外で書いた警告は出力先に書かれる（水準を警告に戻してから確かめる）。
	l.SetLevel(logrus.WarnLevel)
	logrus.Warn("after")
	if !strings.Contains(buf.String(), "after") {
		t.Errorf("展開の外で書いた警告が出力先に書かれていない: %q", buf.String())
	}
}

// TestInterpolateTargets は、展開の対象を確かめる。
//
// 確かめること：
//   - キーは展開しない。
//   - x-ocicompose の値を展開する。
//   - ocicompose が無視するキー（未対応のキーと x- で始まるキー）の値も展開する。${VAR:?message} はエラーになり、未定義の変数は警告になる。
//   - アンカーで共有したノードは、最初にたどった位置で 1 回だけ展開し、警告する。
//   - 展開した結果が空文字列でも null にならない。
//   - !!str 以外のスカラーは変えない。
func TestInterpolateTargets(t *testing.T) {
	vars := map[string]string{"IMG": "busybox", "BASE": "runner:1", "WHO": "1000", "K": "key"}

	t.Run("値の展開", func(t *testing.T) {
		p, err := parseInterpolated(`x-common: &common
  SHARED: ${U}
x-other: ${U2}
x-ocicompose:
  base: ${BASE}
  user: ${WHO}
services:
  a:
    image: ${IMG}
    command: ["echo", "$$HOME", "${IMG}"]
    environment: *common
    healthcheck:
      retries: 3
  b:
    image: x
    environment:
      ${K}: v
      EMPTY: ${U3}
`, vars)
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		if want := (XOcicompose{Base: "runner:1", User: "1000"}); p.X != want {
			t.Errorf("x-ocicompose が %+v、期待値は %+v", p.X, want)
		}
		a, b := p.Services[0], p.Services[1]
		if a.Image != "busybox" {
			t.Errorf("image が %q、期待値は busybox", a.Image)
		}
		if want := []string{"echo", "$HOME", "busybox"}; !slices.Equal(a.Command, want) {
			t.Errorf("command が %q、期待値は %q", a.Command, want)
		}
		// アンカーで共有したノードは、x-common の位置で展開したので、environment では空文字列の値になる。
		if v, ok := envValue(a, "SHARED"); !ok || v != "" {
			t.Errorf("SHARED が %q（定義 %t）、期待値は空文字列", v, ok)
		}
		// !!int の 3 は展開の対象ではなく、整数として読む。
		if a.Healthcheck == nil || a.Healthcheck.Retries != 3 {
			t.Errorf("retries が %+v、期待値は 3", a.Healthcheck)
		}
		// キーは展開しないので、変数名は ${K} のままである。
		if v, ok := envValue(b, "${K}"); !ok || v != "v" {
			t.Errorf("キー ${K} の変数が %q（定義 %t）、期待値は v", v, ok)
		}
		// 未定義の変数の値は空文字列であり、値なし（null）にはならない。
		if v, ok := envValue(b, "EMPTY"); !ok || v != "" {
			t.Errorf("EMPTY が %q（定義 %t）、期待値は空文字列", v, ok)
		}
		// 警告は、ファイルを先頭からたどった順に並ぶ。アンカーで共有したノードの警告は、最初の位置の 1 つだけである。
		assertWarnings(t, p.Warnings, []string{
			`c.yml:2:11: x-common.SHARED: variable "U" is not set; using an empty string`,
			`c.yml:3:10: x-other: variable "U2" is not set; using an empty string`,
			`c.yml:18:14: services.b.environment.EMPTY: variable "U3" is not set; using an empty string`,
		})
	})

	t.Run("無視するキーのエラー", func(t *testing.T) {
		_, err := parseInterpolated("services:\n  s:\n    image: x\n    ports: ['${P:?ports needs P}']\n", vars)
		want := `c.yml:4:13: services.s.ports[0]: required variable P is missing a value: ports needs P`
		if err == nil || err.Error() != want {
			t.Errorf("エラーが期待と異なる:\n got: %v\nwant: %s", err, want)
		}
	})

	t.Run("image が空になる", func(t *testing.T) {
		// 展開した結果が空文字列の image は、書かなかったのと同じく image is required のエラーになる。
		_, err := parseInterpolated("services:\n  s:\n    image: ${NOIMG:-}\n", vars)
		want := `c.yml:3:5: services.s.image: image is required`
		if err == nil || err.Error() != want {
			t.Errorf("エラーが期待と異なる:\n got: %v\nwant: %s", err, want)
		}
	})
}

// TestInterpolateTypes は、展開した値の型の変換を確かめる。
// healthcheck.retries、healthcheck.disable、depends_on の各依存の required は、展開した文字列を compose-go と同じ規則で変換する。
// 変数の記法を含まない値と、env_file の required、x-ocicompose.privileged は変換しない。
func TestInterpolateTypes(t *testing.T) {
	type check func(t *testing.T, p *Project)
	retries := func(want int) check {
		return func(t *testing.T, p *Project) {
			t.Helper()
			if h := p.Services[0].Healthcheck; h == nil || h.Retries != want {
				t.Errorf("retries が %+v、期待値は %d", h, want)
			}
		}
	}
	disabled := func(want bool) check {
		return func(t *testing.T, p *Project) {
			t.Helper()
			h := p.Services[0].Healthcheck
			got := h != nil && slices.Equal(h.Test, []string{HealthTestNone})
			if got != want {
				t.Errorf("disable の結果が %t、期待値は %t（Healthcheck: %+v）", got, want, h)
			}
		}
	}
	const hc = "services:\n  s:\n    image: x\n    healthcheck:\n      "
	const dep = "services:\n  s:\n    image: x\n    depends_on:\n      gone:\n        required: "
	tests := []struct {
		name  string
		yaml  string
		vars  map[string]string
		check check
		// warn は期待する警告、err は期待するエラーである。err が空でなければ、check と warn は使わない。
		warn []string
		err  string
	}{
		{name: "retries を整数にする", yaml: hc + "retries: ${R}\n", vars: map[string]string{"R": "3"}, check: retries(3)},
		// strconv.Atoi と同じく、+ の符号と先頭の 0 を受け付ける。
		{name: "retries の + の符号", yaml: hc + "retries: ${R}\n", vars: map[string]string{"R": "+3"}, check: retries(3)},
		{name: "retries の先頭の 0", yaml: hc + "retries: ${R}\n", vars: map[string]string{"R": "010"}, check: retries(10)},
		{name: "retries が整数でない", yaml: hc + "retries: ${R}\n", vars: map[string]string{"R": "x"},
			err: `c.yml:5:16: services.s.healthcheck.retries: must be an integer: the interpolated value is "x"`},
		{name: "retries が空文字列", yaml: hc + "retries: ${R}\n",
			err: `c.yml:5:16: services.s.healthcheck.retries: must be an integer: the interpolated value is ""`},
		{name: "retries が負", yaml: hc + "retries: ${R}\n", vars: map[string]string{"R": "-1"},
			err: `c.yml:5:16: services.s.healthcheck.retries: must not be negative: -1`},
		// 変数の記法を含まない "3" は展開した値ではないので、--interpolate を付けても !!int でない値としてエラーになる（retries のコメントを参照）。
		{name: "引用符で囲んだ retries", yaml: hc + "retries: \"3\"\n",
			err: `c.yml:5:16: services.s.healthcheck.retries: must be a non-negative integer`},
		// アンカーで共有したノードでも、decoder が retries として読む位置で変換する。
		{name: "アンカーで共有した retries",
			yaml: "x-hc: &hc\n  retries: ${R}\nservices:\n  s:\n    image: x\n    healthcheck: *hc\n",
			vars: map[string]string{"R": "5"}, check: retries(5)},
		// true と false は、大文字と小文字を区別しない。
		{name: "disable の TRUE", yaml: hc + "disable: ${D}\n", vars: map[string]string{"D": "TRUE"}, check: disabled(true)},
		{name: "disable の false", yaml: hc + "disable: ${D}\n", vars: map[string]string{"D": "False"}, check: disabled(false)},
		// yes と off は受け付けて警告する。
		{name: "disable の yes", yaml: hc + "disable: ${D}\n", vars: map[string]string{"D": "yes"}, check: disabled(true),
			warn: []string{`c.yml:5:16: services.s.healthcheck.disable: "yes" is read as true for compatibility with docker compose, but it is not a boolean in YAML 1.2; use true`}},
		{name: "disable の off", yaml: hc + "disable: ${D}\n", vars: map[string]string{"D": "off"}, check: disabled(false),
			warn: []string{`c.yml:5:16: services.s.healthcheck.disable: "off" is read as false for compatibility with docker compose, but it is not a boolean in YAML 1.2; use false`}},
		{name: "disable が真偽値でない", yaml: hc + "disable: ${D}\n", vars: map[string]string{"D": "maybe"},
			err: `c.yml:5:16: services.s.healthcheck.disable: must be a boolean: the interpolated value is "maybe"`},
		{name: "引用符で囲んだ disable", yaml: hc + "disable: \"true\"\n",
			err: `c.yml:5:16: services.s.healthcheck.disable: must be a boolean`},
		// required を false にした依存の依存先がなければ、警告して外す。
		{name: "required の false", yaml: dep + "${Q}\n", vars: map[string]string{"Q": "false"},
			warn: []string{`c.yml:5:7: services.s.depends_on.gone: optional dependency on undefined service "gone" is ignored`}},
		{name: "required の no", yaml: dep + "${Q}\n", vars: map[string]string{"Q": "NO"},
			warn: []string{
				`c.yml:6:19: services.s.depends_on.gone.required: "NO" is read as false for compatibility with docker compose, but it is not a boolean in YAML 1.2; use false`,
				`c.yml:5:7: services.s.depends_on.gone: optional dependency on undefined service "gone" is ignored`,
			}},
		{name: "required の true", yaml: dep + "${Q}\n", vars: map[string]string{"Q": "on"},
			err: `c.yml:5:7: services.s.depends_on.gone: depends on undefined service "gone"`},
		// env_file の required と x-ocicompose.privileged は、compose-go の変換の対象外なので、展開した文字列はエラーになる。
		{name: "env_file の required", yaml: "services:\n  s:\n    image: x\n    env_file:\n      - path: a.env\n        required: ${X}\n",
			vars: map[string]string{"X": "false"}, err: `c.yml:6:19: services.s.env_file[0].required: must be a boolean`},
		{name: "x-ocicompose.privileged", yaml: "x-ocicompose:\n  privileged: ${P}\nservices:\n  s:\n    image: x\n",
			vars: map[string]string{"P": "true"}, err: `c.yml:2:15: x-ocicompose.privileged: must be a boolean`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := parseInterpolated(tt.yaml, tt.vars)
			if tt.err != "" {
				if err == nil || err.Error() != tt.err {
					t.Fatalf("エラーが期待と異なる:\n got: %v\nwant: %s", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			if tt.check != nil {
				tt.check(t, p)
			}
			assertWarnings(t, p.Warnings, tt.warn)
		})
	}
}

// TestInterpolateUsedVars は、Project.InterpolatedVars に、展開に使い、定義されていた変数の名前を、重複を除いて昇順に入れることを確かめる。
// 未定義だった変数は含めない。展開しない場合は nil である。
func TestInterpolateUsedVars(t *testing.T) {
	const yaml = "x-ocicompose:\n  user: ${C}\nservices:\n  s:\n    image: ${B:-x}\n    environment:\n      A: ${A}-${C}\n      U: ${UNSET}\n"
	p, err := parseInterpolated(yaml, map[string]string{"A": "a", "C": "c"})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	if want := []string{"A", "C"}; !slices.Equal(p.InterpolatedVars, want) {
		t.Errorf("InterpolatedVars が %q、期待値は %q", p.InterpolatedVars, want)
	}
	p, err = Parse([]byte(yaml), "c.yml", ParseOptions{})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	if p.InterpolatedVars != nil {
		t.Errorf("展開しない場合の InterpolatedVars が %q、期待値は nil", p.InterpolatedVars)
	}
}

// TestNoInterpolateWarnings は、--interpolate なしで、decoder が読む値に変数の記法があれば警告することを確かめる。
//
// 確かめること：
//   - $VAR、${...}、$$ は警告し、記法でない $ は警告しない。警告は値の中の最初の記法を挙げる。
//   - 無視するキー（未対応のキーと x- で始まるキー）の値は警告しない。
//   - アンカーで共有したノードは、最初に読んだ位置で 1 回だけ警告する。
//   - 値は展開せず、書いたとおりに使う。
func TestNoInterpolateWarnings(t *testing.T) {
	p, err := Parse([]byte(`x-user: &user "$WHO"
x-ignored: ${IGNORED}
x-ocicompose:
  base: ${BASE}
services:
  a:
    image: x
    user: *user
    ports: ["${PORT}"]
    environment:
      A: $X
      B: ${Y:-d}-${Z}
      C: a$$b
      D: 5$
      E: plain
  b:
    image: x
    user: *user
    command: echo ${HOME}
`), "c.yml", ParseOptions{})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	// 値は書いたとおりである。
	if v, _ := envValue(p.Services[0], "B"); v != "${Y:-d}-${Z}" {
		t.Errorf("B が %q、期待値は ${Y:-d}-${Z}", v)
	}
	if p.Services[1].User != "$WHO" {
		t.Errorf("user が %q、期待値は $WHO", p.Services[1].User)
	}
	assertWarnings(t, p.Warnings, []string{
		`c.yml:4:9: x-ocicompose.base: contains variable syntax "${BASE}" but --interpolate is not set; the value is used as written`,
		`c.yml:8:11: services.a.user: contains variable syntax "$WHO" but --interpolate is not set; the value is used as written`,
		`c.yml:9:5: services.a.ports: "ports" is not supported by ocicompose and is ignored; ` +
			`the integrated image inherits EXPOSE from each image, so publish ports with "docker run -P" or "-p"`,
		`c.yml:11:10: services.a.environment.A: contains variable syntax "$X" but --interpolate is not set; the value is used as written`,
		`c.yml:12:10: services.a.environment.B: contains variable syntax "${Y:-d}" but --interpolate is not set; the value is used as written`,
		`c.yml:13:10: services.a.environment.C: contains variable syntax "$$" but --interpolate is not set; the value is used as written`,
		`c.yml:19:14: services.b.command: contains variable syntax "${HOME}" but --interpolate is not set; the value is used as written`,
	})
}

// TestFirstSyntax は、警告に挙げる記法が、compose-go が 1 つの参照として扱う範囲であることを確かめる。
func TestFirstSyntax(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"${A}-${B}", "${A}"},
		{"${A:-${B}}x${C}", "${A:-${B}}"},
		{"x $A y", "$A"},
		{"a$$b", "$$"},
		{"${", "${"},
		{"5$", ""},
		{"$1", ""},
		{"plain", ""},
	} {
		if got := firstSyntax(tt.in); got != tt.want {
			t.Errorf("firstSyntax(%q) が %q、期待値は %q", tt.in, got, tt.want)
		}
	}
}

// TestLoadInterpolateProjectEnv は、変数の値を探す順序（プロジェクトの環境）を、Load で確かめる。
//
// 確かめること：
//   - シェルの環境変数（LoadOptions.Environ）が、.env と --env-file より優先する。同じ名前が複数あれば最初のものを使う。
//   - .env の値は、シェルの環境変数、先に読んだ行の順で値を探して展開する。一重引用符の値は展開しない。
//   - .env の値なしの行は、同じ順で見つかった値を使い、見つからなければ定義しない。
//   - --env-file を指定すると .env を読まない。複数指定すると、あとのファイルが優先し、前のファイルの値を参照できる。
//   - --env-file の相対パスは作業ディレクトリを起点に解決する。
func TestLoadInterpolateProjectEnv(t *testing.T) {
	t.Run(".env", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, ".env", "A=dot\nB=dot\nREF=${A}-x\nLOCAL=local\nREFLOCAL=${LOCAL}2\nINH\nINHNONE\n"+
			"SQ='${A}'\nDQ=\"\\$A\"\n")
		composePath := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: x\n    environment:\n"+
			"      A: ${A}\n      B: ${B}\n      REF: ${REF}\n      REFLOCAL: ${REFLOCAL}\n      INH: ${INH}\n"+
			"      INHNONE: ${INHNONE:-none}\n      SQ: ${SQ}\n      DQ: ${DQ}\n")
		p, err := Load(composePath, LoadOptions{Interpolate: true, Environ: []string{"A=shell", "A=second", "INH=from-shell", "NOEQUALS"}})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		want := map[string]string{
			// シェルの A が .env の A より優先する。同じ名前が複数あれば最初のものである。
			"A": "shell", "B": "dot",
			// .env の値の中の参照も、シェルの環境変数を先に探す。
			"REF": "shell-x", "REFLOCAL": "local2",
			// 値なしの行はシェルから値を取る。どこにもなければ定義しない。
			"INH": "from-shell", "INHNONE": "none",
			// 一重引用符の値は展開せず、compose ファイルの展開でも再び展開しない。二重引用符の \$ は $ そのものである。
			"SQ": "${A}", "DQ": "$A",
		}
		for name, w := range want {
			if v, _ := envValue(p.Services[0], name); v != w {
				t.Errorf("%s が %q、期待値は %q", name, v, w)
			}
		}
		assertWarnings(t, p.Warnings, nil)
	})

	t.Run("--env-file", func(t *testing.T) {
		dir := t.TempDir()
		// .env も置き、--env-file を指定したときに読まないことを確かめる。
		writeFile(t, dir, "proj/.env", "D=dot\n")
		writeFile(t, dir, "work/rel/f1.env", "A=1\nB=1\n")
		writeFile(t, dir, "work/rel/f2.env", "B=2\nC=${B}-${A}\nS=file\n")
		composePath := writeFile(t, dir, "proj/compose.yml", "services:\n  s:\n    image: x\n    environment:\n"+
			"      A: ${A}\n      B: ${B}\n      C: ${C}\n      D: ${D:-not-read}\n      S: ${S}\n")
		// 相対パスの起点は、compose ファイルのあるディレクトリではなく、作業ディレクトリである。
		t.Chdir(filepath.Join(dir, "work"))
		p, err := Load(composePath, LoadOptions{
			Interpolate: true, Environ: []string{"S=shell"},
			EnvFiles: []string{filepath.Join("rel", "f1.env"), filepath.Join("rel", "f2.env")},
		})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		// B はあとのファイルの値、C は同じファイルの前の行と前のファイルの値、S はシェルの値である。
		for name, w := range map[string]string{"A": "1", "B": "2", "C": "2-1", "D": "not-read", "S": "shell"} {
			if v, _ := envValue(p.Services[0], name); v != w {
				t.Errorf("%s が %q、期待値は %q", name, v, w)
			}
		}
		if want := []string{"A", "B", "C", "S"}; !slices.Equal(p.InterpolatedVars, want) {
			t.Errorf("InterpolatedVars が %q、期待値は %q", p.InterpolatedVars, want)
		}
	})

	t.Run(".env がない、ディレクトリである", func(t *testing.T) {
		for _, mkdir := range []bool{false, true} {
			dir := t.TempDir()
			if mkdir {
				if err := os.Mkdir(filepath.Join(dir, ".env"), 0o750); err != nil {
					t.Fatalf("ディレクトリを作れなかった: %v", err)
				}
			}
			composePath := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: x\n    environment:\n      A: ${A:-none}\n")
			p, err := Load(composePath, LoadOptions{Interpolate: true})
			if err != nil {
				t.Fatalf(".env がディレクトリ（%t）の読み込みに失敗した: %v", mkdir, err)
			}
			if v, _ := envValue(p.Services[0], "A"); v != "none" {
				t.Errorf(".env がディレクトリ（%t）のとき A が %q、期待値は none", mkdir, v)
			}
			assertWarnings(t, p.Warnings, nil)
		}
	})

	t.Run("--interpolate なしでは .env を読まない", func(t *testing.T) {
		dir := t.TempDir()
		// 誤りのある .env を置いても、--interpolate なしならエラーにならない。
		writeFile(t, dir, ".env", "BAD KEY=v\n")
		composePath := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: x\n")
		if _, err := Load(composePath, LoadOptions{}); err != nil {
			t.Errorf("--interpolate なしで .env を読んだ: %v", err)
		}
	})
}

// TestLoadEnvFilesWithoutInterpolate は、Interpolate なしで EnvFiles を渡すと、*Error ではないエラーを返すことを確かめる。
// build が先に --env-file と --interpolate の組み合わせを検査するので、この組み合わせはプログラムの誤りである。
// *Error は利用者の誤り（終了コード 2）として扱われるので、それと区別できなければならない。
func TestLoadEnvFilesWithoutInterpolate(t *testing.T) {
	dir := t.TempDir()
	composePath := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: x\n")
	_, err := Load(composePath, LoadOptions{EnvFiles: []string{filepath.Join(dir, "a.env")}})
	if err == nil {
		t.Fatal("Interpolate なしの EnvFiles でエラーにならなかった")
	}
	if _, ok := errors.AsType[*Error](err); ok {
		t.Errorf("プログラムの誤りなのに *Error が返った: %v", err)
	}
	if want := "compose: LoadOptions.EnvFiles is set, but LoadOptions.Interpolate is false"; err.Error() != want {
		t.Errorf("エラーメッセージが期待と異なる:\n got: %s\nwant: %s", err, want)
	}
}

// TestLoadInterpolateProjectEnvErrors は、.env と --env-file のファイルのエラーと警告を確かめる。
func TestLoadInterpolateProjectEnvErrors(t *testing.T) {
	dir := t.TempDir()
	composePath := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: x\n")
	missing := filepath.Join(dir, "missing.env")
	tests := []struct {
		name string
		// dotenv は compose ファイルの隣に置く .env の中身である。空なら置かない。
		dotenv string
		opts   LoadOptions
		want   string
	}{
		{name: "--env-file がない", opts: LoadOptions{Interpolate: true, EnvFiles: []string{missing}},
			want: missing + ": cannot read env file: open: no such file or directory"},
		{name: "--env-file がディレクトリ", opts: LoadOptions{Interpolate: true, EnvFiles: []string{dir}},
			want: dir + ": cannot read env file: read: is a directory"},
		{name: ".env の書式の誤り", dotenv: "A=1\nBAD KEY=v\n", opts: LoadOptions{Interpolate: true},
			want: filepath.Join(dir, ".env") + `:2: variable name must not contain whitespace: "BAD KEY"`},
		{name: ".env の必須の変数", dotenv: "A=1\nREQ=${NOPE:?nope is required}\n", opts: LoadOptions{Interpolate: true},
			want: filepath.Join(dir, ".env") + `:2: required variable NOPE is missing a value: nope is required`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dotenvPath := filepath.Join(dir, ".env")
			if err := os.RemoveAll(dotenvPath); err != nil {
				t.Fatalf(".env を消せなかった: %v", err)
			}
			if tt.dotenv != "" {
				writeFile(t, dir, ".env", tt.dotenv)
			}
			_, err := Load(composePath, tt.opts)
			var ce *Error
			if !errors.As(err, &ce) {
				t.Fatalf("*Error のエラーを期待したが、%v が返った", err)
			}
			if ce.Error() != tt.want {
				t.Errorf("エラーが期待と異なる:\n got: %s\nwant: %s", ce.Error(), tt.want)
			}
		})
	}

	t.Run(".env の未定義の変数", func(t *testing.T) {
		d := t.TempDir()
		dotenv := writeFile(t, d, ".env", "A=1\nB=${NOPE}\n")
		cp := writeFile(t, d, "compose.yml", "services:\n  s:\n    image: x\n    environment:\n      V: ${U}\n")
		p, err := Load(cp, LoadOptions{Interpolate: true})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		// .env の警告が、compose ファイルの警告より先に並ぶ。.env の変数はどのキーにも属さないので、キーの位置はない。
		assertWarnings(t, p.Warnings, []string{
			dotenv + `:2: variable "NOPE" is not set; using an empty string`,
			cp + `:5:10: services.s.environment.V: variable "U" is not set; using an empty string`,
		})
	})

	t.Run(".env の情報を取得できない", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root で実行しているので、権限のエラーを起こせない")
		}
		d := t.TempDir()
		proj := filepath.Join(d, "proj")
		writeFile(t, proj, ".env", "A=1\n")
		// .env を置いたディレクトリの検索の権限を外し、os.Stat が権限のエラーを返すようにする。
		if err := os.Chmod(proj, 0o600); err != nil {
			t.Fatalf("権限を変えられなかった: %v", err)
		}
		// t.TempDir を消せるように、検索の権限を戻す。ディレクトリなので、検索の権限（実行のビット）が要る。
		t.Cleanup(func() { _ = os.Chmod(proj, 0o700) }) //nolint:gosec // G302: ディレクトリの検索の権限を戻すため。
		// compose ファイル自体も検索できないディレクトリの中にあるので Load では読めない。
		// そのため、compose ファイルのパスから .env を探す loadProjectEnv を直接呼ぶ。
		_, warnings, err := loadProjectEnv(filepath.Join(proj, "compose.yml"), LoadOptions{Interpolate: true})
		if err != nil {
			t.Fatalf("権限のエラーで失敗した: %v", err)
		}
		assertWarnings(t, warnings, []string{
			filepath.Join(proj, ".env") + ": cannot access the default env file, so it is ignored: stat: permission denied",
		})
	})
}

// TestLoadInterpolateEnvFileCompat は、env_file の値の展開が 0012 で確かめた docker compose v5.7.1 の出力と一致することを確かめる。
// 0012 の「確かめに使ったファイル」と同じファイルを置き、同じ環境変数で Load する。
func TestLoadInterpolateEnvFileCompat(t *testing.T) {
	// value は、変数 name の期待する値である。nil は値なし（起動時に値を取る変数）を表す。
	type value struct {
		name  string
		value *string
	}
	check := func(t *testing.T, s Service, want []value) {
		t.Helper()
		got := make([]value, 0, len(s.EnvFileVars))
		for _, v := range s.EnvFileVars {
			got = append(got, value{v.Name, v.Value})
			// 展開したあとは、展開の対象ではなくなる。
			if v.Expand {
				t.Errorf("%s:%d の %s の Expand が true のまま", v.File, v.Line, v.Name)
			}
		}
		if !reflect.DeepEqual(got, want) {
			var gl, wl []string
			for _, v := range got {
				gl = append(gl, formatEnvFileVar(EnvFileVar{Name: v.name, Value: v.value}))
			}
			for _, v := range want {
				wl = append(wl, formatEnvFileVar(EnvFileVar{Name: v.name, Value: v.value}))
			}
			t.Errorf("サービス %s の env_file の変数が期待と異なる:\n got: %s\nwant: %s", s.Name, strings.Join(gl, "\n      "), strings.Join(wl, "\n      "))
		}
	}

	// 出力 A：ディレクトリ A のコンテナの環境変数。
	t.Run("出力 A", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "a.env", envFileA)
		writeFile(t, dir, "b.env", "INFILE_DUP=b\n")
		writeFile(t, dir, ".env", "DOTENV_ONLY=dotenv-value\nINH_DOTENV=dotenv-inh\n")
		cp := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: debian:13\n    env_file:\n      - a.env\n      - b.env\n"+
			"    environment:\n      OVR: from-environment\n      NULLOVR:\n")
		p, err := Load(cp, LoadOptions{Interpolate: true, Environ: []string{
			"SHELLVAR=shell-value", "INH_SHELL=shell-inh", "EMPTY_SHELL=", "INH_EMPTY_SHELL=",
		}})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		check(t, p.Services[0], []value{
			{"UNQ", str("shell-value")}, {"UNQ2", str("shell-value")}, {"DQ", str("shell-value")},
			// 一重引用符の値は展開しない。
			{"SQ", str("${SHELLVAR}")},
			{"DEF", str("dflt")}, {"DEFDASH", str("")}, {"DEFCOLON", str("dflt")},
			{"DOLLAR", str("a$b")}, {"DOLLARSQ", str("a$$b")},
			{"DOTENVREF", str("dotenv-value")},
			{"PREV", str("first")}, {"REFPREV", str("first-x")},
			// environment の値を参照する。
			{"REFENV", str("from-environment")},
			// 値なしの変数は展開せず、起動時に値を取る（EnvVar.Value を参照）。
			// 0012 の docker compose は compose を実行したときに値を探すが、ocicompose は起動時に値を取るので、この 4 つは 0012 の出力によらず値なしを期待する。
			{"INH_SHELL", nil}, {"INH_UNSET", nil}, {"INH_DOTENV", nil}, {"INH_EMPTY_SHELL", nil},
			{"EMPTYV", str("")}, {"EXPORTED", str("yes")}, {"SPACED", str("val")},
			{"INLINE", str("val")}, {"NOINLINE", str("val# not")}, {"DQINLINE", str("val # not")},
			{"DQESC", str("a\tb\nc")}, {"SQESC", str(`a\tb`)}, {"UNQESC", str(`a\tb`)},
			{"SQQUOTE", str("Let's go")}, {"MULTI", str("line1\nline2")},
			{"DUP", str("one")}, {"DUP", str("two")}, {"INFILE_DUP", str("a")},
			{"OVR", str("from-env-file")}, {"NULLOVR", str("from-env-file")},
			{"INFILE_DUP", str("b")},
		})
		assertWarnings(t, p.Warnings, nil)
	})

	// 出力 B：ディレクトリ B の docker compose config。シェルの SHADOW が、同じファイルの前の行の SHADOW より優先する。
	t.Run("出力 B", func(t *testing.T) {
		dir := writeEnvFileDirB(t)
		cp := filepath.Join(dir, "compose.yml")
		p, err := Load(cp, LoadOptions{Interpolate: true, Environ: []string{"SHELLVAR=shell-value", "SHADOW=from-shell", "RAWINH=shell-inh"}})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		check(t, p.Services[0], []value{
			{"SHADOW", str("from-file")}, {"REFSHADOW", str("from-shell")}, {"YAMLSTYLE", str("yaml-value")},
			{"BSDOLLAR", str(`\shell-value`)}, {"DQBSDOLLAR", str("$SHELLVAR")},
			{"FROMENVFILEOPT", str("")}, {"DOTENVREF", str("dotenv-value")},
		})
		// raw の書式の値は展開しない。
		check(t, p.Services[1], []value{
			{"RAWUNQ", str("${SHELLVAR}")}, {"RAWDQ", str(`"quoted $SHELLVAR"`)}, {"RAWCOMMENT", str("val # comment")}, {"RAWINH", nil},
		})
		// 未定義の変数の警告は、env_file のファイルと定義の行と宣言の位置を指す。
		assertWarnings(t, p.Warnings, []string{
			filepath.Join(dir, "c.env") + `:6: services.s.env_file: variable "OPT_ONLY" is not set; using an empty string`,
		})
		// env_file の値の展開に使った変数の名前も含む。
		if want := []string{"DOTENV_ONLY", "SHADOW", "SHELLVAR"}; !slices.Equal(p.InterpolatedVars, want) {
			t.Errorf("InterpolatedVars が %q、期待値は %q", p.InterpolatedVars, want)
		}
	})

	// 出力 C：ディレクトリ B で --env-file を指定した docker compose config。.env を読まず、シェルの SHADOW もない。
	t.Run("出力 C", func(t *testing.T) {
		dir := writeEnvFileDirB(t)
		cp := filepath.Join(dir, "compose.yml")
		p, err := Load(cp, LoadOptions{Interpolate: true, Environ: []string{"SHELLVAR=shell-value"}, EnvFiles: []string{filepath.Join(dir, "opt.env")}})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		check(t, p.Services[0], []value{
			{"SHADOW", str("from-file")}, {"REFSHADOW", str("from-file")}, {"YAMLSTYLE", str("yaml-value")},
			{"BSDOLLAR", str(`\shell-value`)}, {"DQBSDOLLAR", str("$SHELLVAR")},
			{"FROMENVFILEOPT", str("opt-value")}, {"DOTENVREF", str("")},
		})
		assertWarnings(t, p.Warnings, []string{
			filepath.Join(dir, "c.env") + `:7: services.s.env_file: variable "DOTENV_ONLY" is not set; using an empty string`,
		})
	})

	// 出力 D の err1：${NOPE:?...} のエラーに、env_file のファイル名と行と宣言の位置が含まれる。
	t.Run("必須の変数", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "e.env", "A=1\nREQ=${NOPE:?nope is required}\n")
		cp := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: debian:13\n    env_file: e.env\n")
		_, err := Load(cp, LoadOptions{Interpolate: true})
		want := filepath.Join(dir, "e.env") + `:2: services.s.env_file: required variable NOPE is missing a value: nope is required`
		if err == nil || err.Error() != want {
			t.Errorf("エラーが期待と異なる:\n got: %v\nwant: %s", err, want)
		}
	})
}

// envFileA は、0012 のディレクトリ A の a.env である。
const envFileA = `# comment line
UNQ=${SHELLVAR}
UNQ2=$SHELLVAR
DQ="${SHELLVAR}"
SQ='${SHELLVAR}'
DEF=${UNSET_VAR:-dflt}
DEFDASH=${EMPTY_SHELL-dflt}
DEFCOLON=${EMPTY_SHELL:-dflt}
DOLLAR=a$$b
DOLLARSQ='a$$b'
DOTENVREF=${DOTENV_ONLY}
PREV=first
REFPREV=${PREV}-x
REFENV=${OVR}
INH_SHELL
INH_UNSET
INH_DOTENV
INH_EMPTY_SHELL
EMPTYV=
export EXPORTED=yes
 SPACED = val
INLINE=val # comment
NOINLINE=val# not
DQINLINE="val # not" # comment
DQESC="a\tb\nc"
SQESC='a\tb'
UNQESC=a\tb
SQQUOTE='Let\'s go'
MULTI="line1
line2"
DUP=one
DUP=two
INFILE_DUP=a
OVR=from-env-file
NULLOVR=from-env-file
`

// writeEnvFileDirB は、0012 のディレクトリ B を一時ディレクトリに作り、そのパスを返す。
func writeEnvFileDirB(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "c.env", "SHADOW=from-file\nREFSHADOW=${SHADOW}\nYAMLSTYLE: yaml-value\nBSDOLLAR=\\$SHELLVAR\n"+
		"DQBSDOLLAR=\"\\$SHELLVAR\"\nFROMENVFILEOPT=${OPT_ONLY}\nDOTENVREF=${DOTENV_ONLY}\n")
	writeFile(t, dir, "raw.env", "RAWUNQ=${SHELLVAR}\nRAWDQ=\"quoted $SHELLVAR\"\nRAWCOMMENT=val # comment\nRAWINH\n")
	writeFile(t, dir, ".env", "DOTENV_ONLY=dotenv-value\n")
	writeFile(t, dir, "opt.env", "OPT_ONLY=opt-value\n")
	writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: debian:13\n    env_file: c.env\n"+
		"  t:\n    image: debian:13\n    env_file:\n      - path: raw.env\n        format: raw\n      - path: missing.env\n        required: false\n")
	return dir
}

// TestLoadInterpolateEnvFileLookup は、env_file の値の展開に使う値を探す順序を確かめる。
//
// 確かめること：
//   - プロジェクトの環境（シェルの環境変数）が、environment と前の行より優先する。
//   - environment で値を持つ変数を参照でき、その値は展開したあとの値である。値なしの environment の変数は探さない。
//   - 前のファイルの変数を参照できる。同じ名前が複数あれば、最後に読んだものを使う。一重引用符の値も参照できる。
func TestLoadInterpolateEnvFileLookup(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "first.env", "P=first\nP=second\nQ='${LIT}'\nSH=from-file\n")
	writeFile(t, dir, "second.env", "R1=${P}\nR2=${Q}\nR3=${E}\nR4=${N:-n-not-found}\nR5=${SH}\n")
	cp := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: x\n    env_file: [first.env, second.env]\n"+
		"    environment:\n      E: ${BASE}-e\n      N:\n")
	p, err := Load(cp, LoadOptions{Interpolate: true, Environ: []string{"BASE=b", "SH=shell"}})
	if err != nil {
		t.Fatalf("読み込みに失敗した: %v", err)
	}
	got := map[string]string{}
	for _, v := range p.Services[0].EnvFileVars {
		if v.Value != nil {
			got[v.Name] = *v.Value
		}
	}
	for name, w := range map[string]string{"R1": "second", "R2": "${LIT}", "R3": "b-e", "R4": "n-not-found", "R5": "shell"} {
		if got[name] != w {
			t.Errorf("%s が %q、期待値は %q", name, got[name], w)
		}
	}
}

// TestLoadNoInterpolateEnvFileWarnings は、--interpolate なしで、env_file の展開の対象の値が変数の記法を含めば、
// env_file のファイル名と行の番号を挙げて警告し、値は書いたとおりに使うことを確かめる。
// 一重引用符の値と raw の書式の値は展開の対象ではないので警告しない。
func TestLoadNoInterpolateEnvFileWarnings(t *testing.T) {
	dir := writeEnvFileDirB(t)
	writeFile(t, dir, "sq.env", "SQ='${A}'\n")
	cp := writeFile(t, dir, "compose.yml", "services:\n  s:\n    image: x\n    env_file: [c.env, sq.env]\n"+
		"  t:\n    image: x\n    env_file:\n      - path: raw.env\n        format: raw\n")
	p, err := Load(cp, LoadOptions{})
	if err != nil {
		t.Fatalf("読み込みに失敗した: %v", err)
	}
	cenv := filepath.Join(dir, "c.env")
	w := func(line, path, syntax string) string {
		return cenv + ":" + line + ": " + path + `: contains variable syntax "` + syntax + `" but --interpolate is not set; the value is used as written`
	}
	assertWarnings(t, p.Warnings, []string{
		w("2", "services.s.env_file[0]", "${SHADOW}"),
		w("4", "services.s.env_file[0]", "$SHELLVAR"),
		// 二重引用符の \$ は $$ として記録しているので、$$ を挙げる。docker compose は $ にするので、値が一致しない。
		w("5", "services.s.env_file[0]", "$$"),
		w("6", "services.s.env_file[0]", "${OPT_ONLY}"),
		w("7", "services.s.env_file[0]", "${DOTENV_ONLY}"),
	})
	// 値は書いたとおりであり、展開の対象のままである。
	v := p.Services[0].EnvFileVars[1]
	if v.Name != "REFSHADOW" || v.Value == nil || *v.Value != "${SHADOW}" || !v.Expand {
		t.Errorf("REFSHADOW が期待と異なる: %s", formatEnvFileVar(v))
	}
	if p.InterpolatedVars != nil {
		t.Errorf("InterpolatedVars が %q、期待値は nil", p.InterpolatedVars)
	}
}

// TestLoadInterpolateDependsOnSpec は、--interpolate で展開した depends_on の値が、spec の条件として読まれることを確かめる。
// 展開は decoder が値を読む前に行うので、condition の値も展開してから確かめる。
func TestLoadInterpolateDependsOnSpec(t *testing.T) {
	p, err := parseInterpolated("services:\n  a:\n    image: x\n    depends_on:\n      b:\n        condition: ${C}\n  b:\n    image: x\n",
		map[string]string{"C": "service_healthy"})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	if got := p.Services[0].DependsOn["b"]; got != spec.ConditionHealthy {
		t.Errorf("依存の条件が %q、期待値は %q", got, spec.ConditionHealthy)
	}
}
