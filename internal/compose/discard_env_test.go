package compose

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// このファイルは、値を捨てる environment と env_file（LoadOptions.DiscardEnvValues、build の --no-bake-env）の扱いを確かめる。
// 値を捨てるのは build なので、ここで確かめるのは、展開、エラー、警告の有無だけである。

// parseDiscard は、yaml を DiscardEnvValues を true にして解析する。vars のゼロ値は、展開しないことを表す。
func parseDiscard(yaml string, vars Variables) (*Project, error) {
	return Parse([]byte(yaml), "c.yml", ParseOptions{Vars: vars, DiscardEnvValues: true})
}

// checkErrorString は、err が *Error であり、文字列が want と一致することを確かめる。
func checkErrorString(t *testing.T, err error, want string) {
	t.Helper()
	var ce *Error
	if !errors.As(err, &ce) {
		t.Fatalf("*Error のエラーを期待したが、%v が返った", err)
	}
	if ce.Error() != want {
		t.Errorf("エラーが期待と異なる:\n got: %s\nwant: %s", ce.Error(), want)
	}
}

// TestDiscardEnvInterpolate は、値を捨てる場合に、environment の値だけを展開しないことを確かめる。
// ${VAR:?message} のエラーと未定義の変数の警告を出さず、ほかの項目は展開し、値には書いたとおりの文字列を残す。
func TestDiscardEnvInterpolate(t *testing.T) {
	const yaml = `services:
  list:
    image: x:${TAG}
    command: ["${CMD}", "${UNSET}"]
    environment:
      - PW=${PW:?set PW}
      - DEFINED=${SECRET}
      - BROKEN=x${A
      - NONE
  map:
    image: x
    environment:
      PW: ${PW:?set PW}
      UNSET: ${UNSET}
      DEFINED: ${SECRET}
`
	p, err := parseDiscard(yaml, mapVars(map[string]string{"TAG": "1", "CMD": "run", "SECRET": "s"}))
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	list, m := p.Services[0], p.Services[1]
	// 値を捨てない項目の image と command は展開する。
	if list.Image != "x:1" || !slices.Equal(list.Command, []string{"run", ""}) {
		t.Errorf("image と command が展開されていない: %q %q", list.Image, list.Command)
	}
	// Project には、展開していない書かれたとおりの値を入れる。
	for _, tt := range []struct {
		svc        Service
		name, want string
	}{
		{svc: list, name: "PW", want: "${PW:?set PW}"},
		{svc: list, name: "DEFINED", want: "${SECRET}"},
		{svc: list, name: "BROKEN", want: "x${A"},
		{svc: m, name: "PW", want: "${PW:?set PW}"},
		{svc: m, name: "UNSET", want: "${UNSET}"},
	} {
		if got, ok := envValue(tt.svc, tt.name); !ok || got != tt.want {
			t.Errorf("%s の %s が %q、期待値は %q", tt.svc.Name, tt.name, got, tt.want)
		}
	}
	// 警告は command の UNSET だけであり、environment の UNSET は警告しない。
	assertWarnings(t, p.Warnings, []string{`c.yml:4:25: services.list.command[1]: variable "UNSET" is not set; using an empty string`})
	// 捨てる値だけに現れた SECRET は、展開に使った変数に含めない。
	if want := []string{"CMD", "TAG"}; !slices.Equal(p.InterpolatedVars, want) {
		t.Errorf("InterpolatedVars が %q、期待値は %q", p.InterpolatedVars, want)
	}
}

// TestDiscardEnvPosition は、展開しないのがサービスの environment だけであることを、紛らわしい位置の environment で確かめる。
// どの値も未定義の変数を必須にしているので、展開した位置ではエラーになる。
func TestDiscardEnvPosition(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		// want はエラーの文字列である。空なら、解析に成功することを表す。
		want string
	}{
		{
			// マージキーで取り込むマップのキーは、サービスのキーになる。
			name: "マージキーで取り込んだ environment",
			yaml: "services:\n  a:\n    <<: {image: x, environment: {PW: \"${PW:?m}\"}}\n",
		},
		{
			// マージキーの値のリストの要素も同じである。
			name: "マージキーのリストで取り込んだ environment",
			yaml: "services:\n  a:\n    <<: [{image: x}, {environment: {PW: \"${PW:?m}\"}}]\n",
		},
		{
			// サービス名に . を含んでも、サービスの environment として見分ける。
			name: ". を含むサービス名",
			yaml: "services:\n  a.b:\n    image: x\n    environment: {PW: \"${PW:?m}\"}\n",
		},
		{
			// environment どうしで共有した値は、どの位置でも展開しない。
			name: "environment どうしの共有",
			yaml: "services:\n  a:\n    image: x\n    environment: &e {PW: \"${PW:?m}\"}\n  b:\n    image: x\n    environment: *e\n",
		},
		{
			// environment という名前のサービスは、サービスの設定であって環境変数ではない。
			name: "environment という名前のサービス",
			yaml: "services:\n  environment:\n    image: \"${PW:?m}\"\n",
			want: "c.yml:3:12: services.environment.image: required variable PW is missing a value: m",
		},
		{
			// サービスの設定の直下にない environment は、ほかの未対応のキーと同じく展開する。
			name: "build の下の environment",
			yaml: "services:\n  a:\n    image: x\n    build: {environment: {PW: \"${PW:?m}\"}}\n",
			want: "c.yml:4:31: services.a.build.environment.PW: required variable PW is missing a value: m",
		},
		{
			// x- で始まるキーの下は environment の位置ではないので、共有していても展開する。
			name: "x- のキーで先に定義して共有",
			yaml: "x-env: &e {PW: \"${PW:?m}\"}\nservices:\n  a:\n    image: x\n    environment: *e\n",
			want: "c.yml:1:16: x-env.PW: required variable PW is missing a value: m",
		},
		{
			// environment を先にたどっても、ほかの位置で展開することは変わらない。
			name: "environment で定義して x- のキーで共有",
			yaml: "services:\n  a:\n    image: x\n    environment: &e {PW: \"${PW:?m}\"}\nx-env: *e\n",
			want: "c.yml:4:26: x-env.PW: required variable PW is missing a value: m",
		},
		{
			// サービスの設定ごと共有した場合も、x- のキーの下の environment は展開する。
			name: "サービスの設定を x- のキーで共有",
			yaml: "services:\n  a: &a\n    image: x\n    environment: {PW: \"${PW:?m}\"}\nx-a: *a\n",
			want: "c.yml:4:23: x-a.environment.PW: required variable PW is missing a value: m",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseDiscard(tt.yaml, mapVars(nil))
			if tt.want != "" {
				checkErrorString(t, err, tt.want)
				return
			}
			if err != nil {
				t.Errorf("解析に失敗した: %v", err)
			}
		})
	}
}

// TestDiscardEnvSharedOnce は、サービスの設定を 2 つの位置で共有しても、値を 1 回だけ展開することを確かめる。
// 2 回展開すると、$$ から作った $ をもう一度展開してしまう。
func TestDiscardEnvSharedOnce(t *testing.T) {
	p, err := parseDiscard("services:\n  a: &a\n    image: x\n    user: $$U\nx-a: *a\n", mapVars(map[string]string{"U": "u"}))
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	if got := p.Services[0].User; got != "$U" {
		t.Errorf("user が %q、期待値は %q", got, "$U")
	}
}

// TestDiscardEnvListName は、リスト形式の要素の名前の部分に書いた変数の扱いを確かめる。
// docker compose は要素を展開してから名前と値に分けるので、展開しないと名前が一致しない。
// 展開するときはエラーにし、展開しないときは警告する。
func TestDiscardEnvListName(t *testing.T) {
	const syntaxSuffix = " but --interpolate is not set; the value is used as written"
	tests := []struct {
		item string
		// wantErr は展開するときのエラーの理由、wantWarn は展開しないときの警告の理由である。空なら、出さないことを表す。
		wantErr  string
		wantWarn string
	}{
		{
			item:     "${P}_HOST=x",
			wantErr:  `variable name "${P}_HOST" contains "$", but environment is not interpolated with --no-bake-env`,
			wantWarn: `contains variable syntax "${P}"` + syntaxSuffix,
		},
		{
			// = のない要素は、全体が名前である。
			item:     "$P",
			wantErr:  `variable name "$P" contains "$", but environment is not interpolated with --no-bake-env`,
			wantWarn: `contains variable syntax "$P"` + syntaxSuffix,
		},
		{
			// 記法の中の = で分かれても、記法は名前の部分から始まる。
			item:     "${P:-A=b}",
			wantErr:  `variable name "${P:-A" contains "$", but environment is not interpolated with --no-bake-env`,
			wantWarn: `contains variable syntax "${P:-A=b}"` + syntaxSuffix,
		},
		// 値の部分だけに書いた変数は、値を捨てるので、エラーにも警告にもしない。
		{item: "A=${P}"},
		{item: "A=$$x"},
	}
	for _, tt := range tests {
		t.Run(tt.item, func(t *testing.T) {
			yaml := "services:\n  s:\n    image: x\n    environment:\n      - '" + tt.item + "'\n"
			const at = "c.yml:5:9: services.s.environment[0]: "

			_, err := parseDiscard(yaml, mapVars(map[string]string{"P": "DB"}))
			switch {
			case tt.wantErr != "":
				checkErrorString(t, err, at+tt.wantErr)
			case err != nil:
				t.Errorf("展開するときの解析に失敗した: %v", err)
			}

			p, err := parseDiscard(yaml, Variables{})
			if err != nil {
				t.Fatalf("展開しないときの解析に失敗した: %v", err)
			}
			var want []string
			if tt.wantWarn != "" {
				want = []string{at + tt.wantWarn}
			}
			assertWarnings(t, p.Warnings, want)
		})
	}

	// ほかの位置と共有して展開した要素は、名前も docker compose と同じになるので、エラーにしない。
	t.Run("ほかの位置で展開した要素", func(t *testing.T) {
		p, err := parseDiscard("x-env: &e ['${P}_HOST=x']\nservices:\n  s:\n    image: x\n    environment: *e\n", mapVars(map[string]string{"P": "DB"}))
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		if got := p.Services[0].Environment; len(got) != 1 || got[0].Name != "DB_HOST" {
			t.Errorf("environment の変数名が DB_HOST でない: %+v", got)
		}
	})
}

// TestDiscardEnvNoInterpolateWarnings は、展開しないときに、environment の値の記法だけを警告しないことを確かめる。
// 捨てる値とアンカーで共有した command は、値を捨てない項目なので、変数の記法を警告する。
func TestDiscardEnvNoInterpolateWarnings(t *testing.T) {
	p, err := parseDiscard(`services:
  s:
    image: x
    environment:
      A: &v ${A}
      B: $$b
    command: [*v]
`, Variables{})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	assertWarnings(t, p.Warnings, []string{
		`c.yml:7:15: services.s.command[0]: contains variable syntax "${A}" but --interpolate is not set; the value is used as written`,
	})
}

// TestLoadDiscardEnvFile は、env_file の値を、--interpolate の有無によらず展開も警告もせず、書いたとおりに返すことを確かめる。
func TestLoadDiscardEnvFile(t *testing.T) {
	dir := t.TempDir()
	composePath := filepath.Join(dir, "compose.yml")
	for name, body := range map[string]string{
		"compose.yml": "services:\n  s:\n    image: x\n    env_file: a.env\n",
		"a.env":       "PW=${PW:?set PW}\nUNSET=${UNSET}\nDEFINED=\"${SECRET}\"\nNONE\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("ファイルを書き出せなかった: %v", err)
		}
	}
	for name, opts := range map[string]LoadOptions{
		"展開する":  {DiscardEnvValues: true, Interpolate: true, Environ: []string{"SECRET=s"}},
		"展開しない": {DiscardEnvValues: true},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := Load(composePath, opts)
			if err != nil {
				t.Fatalf("読み込みに失敗した: %v", err)
			}
			var got []string
			for _, v := range p.Services[0].EnvFileVars {
				s := v.Name
				if v.Value != nil {
					s += "=" + *v.Value
				}
				got = append(got, s)
			}
			if want := []string{"PW=${PW:?set PW}", "UNSET=${UNSET}", "DEFINED=${SECRET}", "NONE"}; !slices.Equal(got, want) {
				t.Errorf("env_file の変数が %q、期待値は %q", got, want)
			}
			assertWarnings(t, p.Warnings, nil)
			if p.InterpolatedVars != nil {
				t.Errorf("展開していないのに InterpolatedVars が %q", p.InterpolatedVars)
			}
		})
	}
}
