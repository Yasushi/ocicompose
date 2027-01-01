package compose

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
)

// このファイルは、build だけを書いたサービスのイメージ名の補完と、プロジェクト名の決め方のテストである。
// プロジェクト名の規則は docker compose（compose-go v2.17.0）に合わせるので、正規化は compose-go の関数と結果を突き合わせる。
// docker compose が実際にその名前でイメージを置くことは、E2E テストの TestComposeBuild で確かめる。

// imageOf は、p のサービス name の Image と ImageFromBuild を返す。サービスがなければテストを失敗させる。
func imageOf(t *testing.T, p *Project, name string) (string, bool) {
	t.Helper()
	for _, s := range p.Services {
		if s.Name == name {
			return s.Image, s.ImageFromBuild
		}
	}
	t.Fatalf("サービス %s がない（サービスは %v）", name, serviceNames(p))
	return "", false
}

// assertImage は、p のサービス name の Image が want で、ImageFromBuild が fromBuild であることを確かめる。
func assertImage(t *testing.T, p *Project, name, want string, fromBuild bool) {
	t.Helper()
	got, gotFromBuild := imageOf(t, p, name)
	if got != want {
		t.Errorf("サービス %s の image が %q、期待値は %q", name, got, want)
	}
	if gotFromBuild != fromBuild {
		t.Errorf("サービス %s の ImageFromBuild が %t、期待値は %t", name, gotFromBuild, fromBuild)
	}
}

// assertProjectName は、p のプロジェクト名とその出どころが want と wantSource であることを確かめる。
func assertProjectName(t *testing.T, p *Project, want string, wantSource ProjectNameSource) {
	t.Helper()
	if p.Name != want || p.NameSource != wantSource {
		t.Errorf("プロジェクト名が %q（%v）、期待値は %q（%v）", p.Name, p.NameSource, want, wantSource)
	}
}

// TestNormalizeProjectName は、normalizeProjectName の結果が compose-go の loader.NormalizeProjectName と一致することを確かめる。
// loader を import するのはこのテストだけであり、ホスト用 CLI には loader とその依存を加えない（normalizeProjectName のコメントを参照）。
// あわせて、ValidateProjectName が、正規化しても変わらない名前だけを受け付けることを確かめる。
func TestNormalizeProjectName(t *testing.T) {
	inputs := []string{
		// 正規化しても変わらない名前である。
		"myapp", "my-app_2", "0app",
		// 大文字は小文字にする。
		"MyApp", "MY_PROJECT",
		// . と空白は取り除く。docker compose は、ディレクトリ My_App.Dir のプロジェクト名を my_appdir にする。
		"My_App.Dir", "www.my.project", "my app",
		// 先頭の _ と - は取り除く。途中と末尾の _ と - は残す。
		"_my_project", "-my_project", "--__a-_", "a-",
		// [a-z0-9_-] 以外の文字は、日本語や大文字にしたときに a-z にならない文字を含めて取り除く。
		"アプリ", "アプリ1", "café", "İstanbul", "ǅ",
		// 使える文字がなければ空文字列になる。
		"", "...", "_-_", "日本語",
	}
	for _, in := range inputs {
		t.Run(in, func(t *testing.T) {
			got, want := normalizeProjectName(in), loader.NormalizeProjectName(in)
			if got != want {
				t.Errorf("正規化の結果が %q、compose-go の結果は %q", got, want)
			}
			// 明示した名前は、正規化しても変わらないときだけ受け付ける。
			if err := ValidateProjectName(in); (err == nil) != (want == in) {
				t.Errorf("ValidateProjectName の結果が %v、正規化の結果 %q と入力が一致するかどうかと食い違う", err, want)
			}
		})
	}
}

// TestValidateProjectNameMessage は、明示した名前の誤りの文言が compose-go の loader.InvalidProjectNameErr と同じであることを確かめる。
// 利用者が docker compose と ocicompose で同じ誤りを同じ文言で見られるようにするためである。
func TestValidateProjectNameMessage(t *testing.T) {
	const in = "My.Project"
	err := ValidateProjectName(in)
	if err == nil {
		t.Fatalf("%q がエラーにならなかった", in)
	}
	if want := loader.InvalidProjectNameErr(in).Error(); err.Error() != want {
		t.Errorf("エラーの文言が compose-go と異なる:\n got: %s\nwant: %s", err, want)
	}
}

// TestParseBuiltImage は、build だけを書いたサービスに <プロジェクト名>-<サービス名> を補い、
// image を書いたサービスには補わないことを確かめる。プロジェクト名はディレクトリ名（DirName）から決める。
func TestParseBuiltImage(t *testing.T) {
	const yaml = `services:
  # build を文字列で書き、image を書かない。
  web:
    build: .
  # build をマップで書き、image を書かない。中身は読まないので、未知のキーも警告しない。
  worker:
    build:
      context: ./worker
      dockerfile: Dockerfile.dev
      unknown: 1
  # image に空文字列を書いたサービスは、image を書かなかったものとして扱う。
  blank:
    build: .
    image: ""
  # image と build の両方を書いたサービスは、image を使う。
  api:
    build: .
    image: example/api:dev
  # build を書かないサービスは、今までどおり image を使う。
  db:
    image: mysql:8.4
`
	p, err := Parse([]byte(yaml), "c.yml", ParseOptions{DirName: "My_App.Dir"})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	// docker compose と同じく、ディレクトリ名 My_App.Dir を正規化した my_appdir をプロジェクト名にする。
	assertProjectName(t, p, "my_appdir", ProjectNameDir)
	assertImage(t, p, "web", "my_appdir-web", true)
	assertImage(t, p, "worker", "my_appdir-worker", true)
	assertImage(t, p, "blank", "my_appdir-blank", true)
	assertImage(t, p, "api", "example/api:dev", false)
	assertImage(t, p, "db", "mysql:8.4", false)
	// image を補ったサービスと、image と build の両方を書いたサービスのどちらでも、build を警告しない。
	assertWarnings(t, p.Warnings, nil)
}

// TestParseWithoutBuiltImage は、イメージ名を補うサービスがなければ、プロジェクト名を決めないことを確かめる。
// 不正な明示した名前も、使わないので検査しない。
// build を使わない compose ファイルのビルドが、シェルに残った COMPOSE_PROJECT_NAME の誤りで失敗しないようにするためである。
func TestParseWithoutBuiltImage(t *testing.T) {
	const yaml = "name: Top.Level\nservices:\n  api:\n    build: .\n    image: example/api:dev\n  db:\n    image: mysql:8.4\n"
	p, err := Parse([]byte(yaml), "c.yml", ParseOptions{ProjectName: "Bad Name", ProjectNameSource: ProjectNameEnv, DirName: "dir"})
	if err != nil {
		t.Fatalf("イメージ名を補うサービスがないのに、解析に失敗した: %v", err)
	}
	assertProjectName(t, p, "", ProjectNameUnset)
	// トップレベルの name は、使わない場合も未対応のキーとして警告しない。
	assertWarnings(t, p.Warnings, nil)
}

// TestParseBuiltImageProjectNamePrecedence は、プロジェクト名の優先順位を確かめる。
// 下位の候補だけの状態から 1 つずつ上位の候補を足し、足した候補が使われることを確かめる。
// 順位は compose-go v2.17.0 と同じく、明示した名前（-p か COMPOSE_PROJECT_NAME）、トップレベルの name、ディレクトリ名である。
// -p と COMPOSE_PROJECT_NAME の間の順位は Load が決めるので、TestLoadProjectNamePrecedence で確かめる。
func TestParseBuiltImageProjectNamePrecedence(t *testing.T) {
	const services = "services:\n  web:\n    build: .\n"
	cases := []struct {
		name string
		yaml string
		opts ParseOptions
		// want と wantSource は、期待するプロジェクト名とその出どころである。
		want       string
		wantSource ProjectNameSource
	}{
		{
			name: "ディレクトリ名だけ", yaml: services, opts: ParseOptions{DirName: "Dir"},
			want: "dir", wantSource: ProjectNameDir,
		},
		{
			// name は正規化して使う。
			name: "name を足す", yaml: "name: Named.Proj\n" + services, opts: ParseOptions{DirName: "Dir"},
			want: "namedproj", wantSource: ProjectNameTopLevel,
		},
		{
			// 明示した名前は正規化せずにそのまま使う。
			name: "明示した名前を足す", yaml: "name: Named.Proj\n" + services,
			opts: ParseOptions{ProjectName: "explicit", ProjectNameSource: ProjectNameEnv, DirName: "Dir"},
			want: "explicit", wantSource: ProjectNameEnv,
		},
		{
			// name: "" と name: null は、compose-go と同じく書かなかったものとして扱い、ディレクトリ名を使う。
			name: "name が空文字列", yaml: "name: \"\"\n" + services, opts: ParseOptions{DirName: "Dir"},
			want: "dir", wantSource: ProjectNameDir,
		},
		{
			name: "name が null", yaml: "name:\n" + services, opts: ParseOptions{DirName: "Dir"},
			want: "dir", wantSource: ProjectNameDir,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Parse([]byte(tc.yaml), "c.yml", tc.opts)
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			assertProjectName(t, p, tc.want, tc.wantSource)
			assertImage(t, p, "web", tc.want+"-web", true)
		})
	}
}

// TestParseBuiltImageErrors は、イメージ名を補えない場合のエラーの内容と位置を確かめる。
// 明示した名前とディレクトリ名の誤りは、名前を補う最初のサービス（サービス名の昇順）の build のキーの位置にし、
// name の誤りは name の値の位置にする。
func TestParseBuiltImageErrors(t *testing.T) {
	// 名前を補うサービスは a と b で、サービス名の昇順で最初の a の build の位置がエラーの位置になる。
	const services = "services:\n  b:\n    build: .\n  a:\n    build: .\n"
	cases := []struct {
		name string
		yaml string
		opts ParseOptions
		want string
	}{
		{
			name: "正規化されていない COMPOSE_PROJECT_NAME", yaml: services,
			opts: ParseOptions{ProjectName: "MyProj", ProjectNameSource: ProjectNameEnv, DirName: "dir"},
			want: `c.yml:5:5: services.a.build: cannot use the project name from COMPOSE_PROJECT_NAME for the image built by docker compose: ` +
				`invalid project name "MyProj": must consist only of lowercase alphanumeric characters, hyphens, and underscores ` +
				`as well as start with a letter or number`,
		},
		{
			// -p の値は build と Load が先に検査するが、Parse に直接渡した場合も同じく検査する。
			name: "正規化されていない -p", yaml: services,
			opts: ParseOptions{ProjectName: "_proj", ProjectNameSource: ProjectNameFlag, DirName: "dir"},
			want: `c.yml:5:5: services.a.build: cannot use the project name from -p for the image built by docker compose: ` +
				`invalid project name "_proj": must consist only of lowercase alphanumeric characters, hyphens, and underscores ` +
				`as well as start with a letter or number`,
		},
		{
			name: "name の正規化の結果が空", yaml: "name: ...\n" + services, opts: ParseOptions{DirName: "dir"},
			want: `c.yml:1:7: name: the project name "..." has no characters allowed in a project name ` +
				`(lowercase alphanumeric characters, hyphens, and underscores), so the image built by docker compose cannot be named`,
		},
		{
			name: "ディレクトリ名の正規化の結果が空", yaml: services, opts: ParseOptions{DirName: "日本語"},
			want: `c.yml:5:5: services.a.build: the directory name "日本語" of the compose file has no characters allowed in a project name ` +
				`(lowercase alphanumeric characters, hyphens, and underscores), so the image built by docker compose cannot be named; ` +
				`set the project name with -p or COMPOSE_PROJECT_NAME`,
		},
		{
			// build を null にしたサービスは、build を書かなかったものとして扱う。compose-go と同じである。
			name: "build が null で image がない", yaml: "services:\n  a:\n    build:\n", opts: ParseOptions{DirName: "dir"},
			want: `c.yml:3:5: services.a.image: image or build is required`,
		},
		{
			// 名前を補うサービスの build は、マージキーで取り込んでもよい。エラーの位置は取り込み元のキーになる。
			name: "マージキーで取り込んだ build", yaml: "x-b: &b\n  build: .\nservices:\n  a:\n    <<: *b\n",
			opts: ParseOptions{DirName: "..."},
			want: `c.yml:2:3: services.a.build: the directory name "..." of the compose file has no characters allowed in a project name ` +
				`(lowercase alphanumeric characters, hyphens, and underscores), so the image built by docker compose cannot be named; ` +
				`set the project name with -p or COMPOSE_PROJECT_NAME`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), "c.yml", tc.opts)
			checkErrorString(t, err, tc.want)
		})
	}
}

// TestParseBuiltImageNameInterpolate は、トップレベルの name の変数が、--interpolate の有無で扱いが変わることを確かめる。
//   - --interpolate では展開してから正規化する。
//   - --interpolate なしでは、ほかの値と同じく変数の記法を警告し、書いたまま正規化する。
//   - 展開した結果が空文字列の name は、compose-go と同じく書いたものとして扱い、エラーにする。
//     compose-go は、展開する前の値が空でないかで name を書いたかを判定するためである。
func TestParseBuiltImageNameInterpolate(t *testing.T) {
	const yaml = "name: ${PROJ}\nservices:\n  web:\n    build: .\n"

	t.Run("--interpolate", func(t *testing.T) {
		p, err := Parse([]byte(yaml), "c.yml", ParseOptions{Vars: mapVars(map[string]string{"PROJ": "Expanded"}), DirName: "dir"})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		assertProjectName(t, p, "expanded", ProjectNameTopLevel)
		assertImage(t, p, "web", "expanded-web", true)
		assertWarnings(t, p.Warnings, nil)
		// name の展開に使った変数も、ほかの値と同じく展開に使った変数として記録する。
		if strings.Join(p.InterpolatedVars, ",") != "PROJ" {
			t.Errorf("展開に使った変数が %v、期待値は [PROJ]", p.InterpolatedVars)
		}
	})
	t.Run("--interpolate なし", func(t *testing.T) {
		p, err := Parse([]byte(yaml), "c.yml", ParseOptions{DirName: "dir"})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		// ${PROJ} から [a-z0-9_-] 以外の文字を取り除くと proj になる。
		assertProjectName(t, p, "proj", ProjectNameTopLevel)
		assertImage(t, p, "web", "proj-web", true)
		assertWarnings(t, p.Warnings, []string{
			`c.yml:1:7: name: contains variable syntax "${PROJ}" but --interpolate is not set; the value is used as written`,
		})
	})
	t.Run("展開した結果が空文字列", func(t *testing.T) {
		_, err := Parse([]byte(yaml), "c.yml", ParseOptions{Vars: mapVars(map[string]string{"PROJ": ""}), DirName: "dir"})
		checkErrorString(t, err, `c.yml:1:7: name: the project name "" has no characters allowed in a project name `+
			`(lowercase alphanumeric characters, hyphens, and underscores), so the image built by docker compose cannot be named`)
	})
	t.Run("image の展開の結果が空文字列", func(t *testing.T) {
		// image の展開の結果が空文字列なら、image を書かなかったものとして扱い、名前を補う。
		p, err := Parse([]byte("services:\n  web:\n    build: .\n    image: ${IMG:-}\n"), "c.yml",
			ParseOptions{Vars: mapVars(nil), DirName: "dir"})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		assertImage(t, p, "web", "dir-web", true)
	})
}

// TestLoadProjectNamePrecedence は、Load が決めるプロジェクト名の候補の優先順位を確かめる。
// ディレクトリ名だけの状態から、トップレベルの name、環境変数 COMPOSE_PROJECT_NAME、-p を 1 つずつ足し、足した候補が使われることを確かめる。
// compose ファイルは、プロジェクトのディレクトリ My_App.Dir の下に置く。
func TestLoadProjectNamePrecedence(t *testing.T) {
	const services = "services:\n  web:\n    build: .\n"
	cases := []struct {
		name string
		// top はトップレベルの name の行である。空なら書かない。
		top  string
		opts LoadOptions
		// want と wantSource は、期待するプロジェクト名とその出どころである。
		want       string
		wantSource ProjectNameSource
	}{
		{name: "ディレクトリ名", want: "my_appdir", wantSource: ProjectNameDir},
		{name: "name を足す", top: "name: named\n", want: "named", wantSource: ProjectNameTopLevel},
		{
			name: "COMPOSE_PROJECT_NAME を足す", top: "name: named\n",
			opts: LoadOptions{Environ: []string{"COMPOSE_PROJECT_NAME=fromenv"}},
			want: "fromenv", wantSource: ProjectNameEnv,
		},
		{
			name: "-p を足す", top: "name: named\n",
			opts: LoadOptions{Environ: []string{"COMPOSE_PROJECT_NAME=fromenv"}, ProjectName: "fromflag"},
			want: "fromflag", wantSource: ProjectNameFlag,
		},
		{
			// 空の COMPOSE_PROJECT_NAME は、compose-go と同じく指定しなかったものとして扱う。
			name: "空の COMPOSE_PROJECT_NAME", top: "name: named\n",
			opts: LoadOptions{Environ: []string{"COMPOSE_PROJECT_NAME="}},
			want: "named", wantSource: ProjectNameTopLevel,
		},
		{
			// 同じ名前の環境変数が複数あれば、変数展開と同じく最初のものを使う。
			name: "重複した COMPOSE_PROJECT_NAME",
			opts: LoadOptions{Environ: []string{"COMPOSE_PROJECT_NAME=first", "COMPOSE_PROJECT_NAME=second"}},
			want: "first", wantSource: ProjectNameEnv,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeFile(t, filepath.Join(t.TempDir(), "My_App.Dir"), "compose.yml", tc.top+services)
			p, err := Load(path, tc.opts)
			if err != nil {
				t.Fatalf("読み込みに失敗した: %v", err)
			}
			assertProjectName(t, p, tc.want, tc.wantSource)
			assertImage(t, p, "web", tc.want+"-web", true)
		})
	}
}

// TestLoadProjectNameDirectory は、ディレクトリ名を compose ファイルのディレクトリの絶対パスから決めることを確かめる。
//   - 相対パスの compose ファイルでも、作業ディレクトリを起点にした絶対パスの最後の要素を使う。
//   - シンボリックリンクは解決しない。compose-go と同じく、リンクの名前を使う。
//
// 作業ディレクトリを変えるので、並列には実行しない。
func TestLoadProjectNameDirectory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "real"), "compose.yml", "services:\n  web:\n    build: .\n")
	if err := os.Symlink("real", filepath.Join(root, "link")); err != nil {
		t.Fatalf("シンボリックリンクを作れなかった: %v", err)
	}
	t.Chdir(filepath.Join(root, "real"))

	t.Run("相対パス", func(t *testing.T) {
		p, err := Load("compose.yml", LoadOptions{})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		assertProjectName(t, p, "real", ProjectNameDir)
	})
	t.Run("シンボリックリンク", func(t *testing.T) {
		p, err := Load(filepath.Join(root, "link", "compose.yml"), LoadOptions{})
		if err != nil {
			t.Fatalf("読み込みに失敗した: %v", err)
		}
		assertProjectName(t, p, "link", ProjectNameDir)
	})
}

// TestLoadProjectNameDotenv は、COMPOSE_PROJECT_NAME の出どころが --interpolate の有無で変わることを確かめる。
//   - シェルの環境変数の COMPOSE_PROJECT_NAME は、--interpolate の有無によらず使う。
//   - .env と --env-file の COMPOSE_PROJECT_NAME は、--interpolate のときだけ使う。.env を --interpolate のときだけ読むためである。
//   - 両方にあれば、変数展開と同じくシェルの環境変数を優先する。
func TestLoadProjectNameDotenv(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "proj")
	path := writeFile(t, dir, "compose.yml", "services:\n  web:\n    build: .\n")
	writeFile(t, dir, ".env", "COMPOSE_PROJECT_NAME=fromdotenv\n")
	envFile := writeFile(t, t.TempDir(), "other.env", "COMPOSE_PROJECT_NAME=fromenvfile\n")
	cases := []struct {
		name       string
		opts       LoadOptions
		want       string
		wantSource ProjectNameSource
	}{
		{name: "--interpolate なしでは .env を使わない", want: "proj", wantSource: ProjectNameDir},
		{name: "--interpolate では .env を使う", opts: LoadOptions{Interpolate: true}, want: "fromdotenv", wantSource: ProjectNameEnv},
		{
			name: "--interpolate では --env-file を使う", opts: LoadOptions{Interpolate: true, EnvFiles: []string{envFile}},
			want: "fromenvfile", wantSource: ProjectNameEnv,
		},
		{
			name: "--interpolate なしでもシェルの環境変数を使う", opts: LoadOptions{Environ: []string{"COMPOSE_PROJECT_NAME=fromshell"}},
			want: "fromshell", wantSource: ProjectNameEnv,
		},
		{
			name: "シェルの環境変数が .env より優先する",
			opts: LoadOptions{Interpolate: true, Environ: []string{"COMPOSE_PROJECT_NAME=fromshell"}},
			want: "fromshell", wantSource: ProjectNameEnv,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Load(path, tc.opts)
			if err != nil {
				t.Fatalf("読み込みに失敗した: %v", err)
			}
			assertProjectName(t, p, tc.want, tc.wantSource)
			assertImage(t, p, "web", tc.want+"-web", true)
		})
	}
}

// TestLoadProjectNameErrors は、Load のプロジェクト名の誤りを確かめる。
//   - 正規化されていない COMPOSE_PROJECT_NAME は、名前を補うサービスがあれば compose ファイルの誤り（*Error）になる。
//   - 名前を補うサービスがなければ、同じ COMPOSE_PROJECT_NAME でも誤りにならない。
//   - 正規化されていない LoadOptions.ProjectName は、build が先に検査するので、プログラムの誤り（*Error ではない error）になる。
func TestLoadProjectNameErrors(t *testing.T) {
	dir := t.TempDir()
	built := writeFile(t, dir, "built.yml", "services:\n  web:\n    build: .\n")
	plain := writeFile(t, dir, "plain.yml", "services:\n  db:\n    image: mysql:8.4\n")
	badEnv := []string{"COMPOSE_PROJECT_NAME=Bad.Name"}

	t.Run("名前を補うサービスがある", func(t *testing.T) {
		_, err := Load(built, LoadOptions{Environ: badEnv})
		checkErrorString(t, err, built+`:3:5: services.web.build: cannot use the project name from COMPOSE_PROJECT_NAME `+
			`for the image built by docker compose: invalid project name "Bad.Name": must consist only of lowercase alphanumeric characters, `+
			`hyphens, and underscores as well as start with a letter or number`)
	})
	t.Run("名前を補うサービスがない", func(t *testing.T) {
		if _, err := Load(plain, LoadOptions{Environ: badEnv}); err != nil {
			t.Errorf("名前を補うサービスがないのに、不正な COMPOSE_PROJECT_NAME でエラーになった: %v", err)
		}
	})
	t.Run("不正な LoadOptions.ProjectName", func(t *testing.T) {
		// -p は利用者が明示した値なので、名前を補うサービスがなくても検査する。
		_, err := Load(plain, LoadOptions{ProjectName: "Bad"})
		if err == nil {
			t.Fatal("不正な LoadOptions.ProjectName がエラーにならなかった")
		}
		if _, ok := errors.AsType[*Error](err); ok {
			t.Errorf("プログラムの誤りなのに *Error が返った: %v", err)
		}
		if !strings.Contains(err.Error(), `invalid project name "Bad"`) {
			t.Errorf("エラーメッセージに不正な名前が含まれない: %v", err)
		}
	})
}
