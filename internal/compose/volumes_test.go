package compose

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestSplitVolume は、短い書式の volumes の値を compose-go v2.17.0 の format.ParseVolume と同じ規則で分けることを確かめる。
// 期待値は compose-go の format.ParseVolume の実装と、docker compose v5.8.1 の docker compose config が同じ値を分けた結果に合わせている。
// format.ParseVolume と異なる規則（閉じていない ${ のエラー、すべての指定を返すこと）は splitVolume のコメントのとおりである。
func TestSplitVolume(t *testing.T) {
	tests := []struct {
		spec    string
		source  string
		target  string
		options []string
		reason  string
		// bind は、ソースを bind のソースとして扱うか（isFilePath）の期待値である。
		bind bool
	}{
		{spec: "./d:/d", source: "./d", target: "/d", bind: true},
		{spec: "/abs:/a:ro,z", source: "/abs", target: "/a", options: []string{"ro", "z"}, bind: true},
		{spec: "~/x:/x", source: "~/x", target: "/x", bind: true},
		{spec: "../up:/up", source: "../up", target: "/up", bind: true},
		{spec: "name:/v", source: "name", target: "/v"},
		// 区間が 1 つなら、匿名ボリュームのターゲットである。
		{spec: "/anon", target: "/anon"},
		// 長さが 2 以下の値は、区切らずに匿名ボリュームのターゲットにする。
		{spec: "a:", target: "a:"},
		// ${...} の中の : では区切らない。
		{spec: "${A:-/x}:/y", source: "${A:-/x}", target: "/y"},
		// 1 文字の英字に続く : は Windows のドライブ文字として区切らないので、全体が 1 つの区間（匿名ボリューム）になる。
		{spec: "a:/b", target: "a:/b"},
		// ドライブ文字で始まるソースと、\\ で始まるソースは bind である。
		{spec: `C:\data:/d`, source: `C:\data`, target: "/d", bind: true},
		{spec: `\\host\share:/d`, source: `\\host\share`, target: "/d", bind: true},
		// 3 つ目の区間はカンマで分け、空の指定も残す。警告するかは classifyVolume が決める。
		{spec: "./x:/y:ro,", source: "./x", target: "/y", options: []string{"ro", ""}, bind: true},
		{spec: "./x::/y", reason: "empty section between colons"},
		{spec: "./x:/y:", reason: "empty section between colons"},
		{spec: "./x:/y:ro:z", reason: "too many colons"},
		// 閉じていない ${ は、どの区間にあってもエラーにする。1 つ目の区間では、区間が 1 つもないまま終わる。
		{spec: "${DATA:/x", reason: `unclosed "${"`},
		{spec: "./d:/x${A", reason: `unclosed "${"`},
		{spec: "./d:/x:${A", reason: `unclosed "${"`},
		// 入れ子の ${ は、外側が閉じていなければエラーにする。
		{spec: "${A:-${B}:/x", reason: `unclosed "${"`},
		{spec: "${A:-${B}}:/x", source: "${A:-${B}}", target: "/x"},
	}
	for _, tt := range tests {
		t.Run(tt.spec, func(t *testing.T) {
			source, target, options, reason := splitVolume(tt.spec)
			if reason != tt.reason {
				t.Fatalf("理由が期待と異なる: got %q, want %q", reason, tt.reason)
			}
			if reason != "" {
				return
			}
			if source != tt.source || target != tt.target || !reflect.DeepEqual(options, tt.options) {
				t.Errorf("分けた結果が期待と異なる: got (%q, %q, %q), want (%q, %q, %q)",
					source, target, options, tt.source, tt.target, tt.options)
			}
			if got := isFilePath(source); got != tt.bind {
				t.Errorf("bind のソースとしての判定が期待と異なる: got %v, want %v", got, tt.bind)
			}
		})
	}
}

// TestParseVolumeErrors は、volumes の書き方の誤りと、--bake-binds での焼き込みに固有の誤りを確かめる。
func TestParseVolumeErrors(t *testing.T) {
	const head = "services:\n  a:\n    image: x\n    volumes:\n"
	tests := []struct {
		name string
		yaml string
		bake bool
		want string
	}{
		{name: "リストではない", yaml: "services:\n  a:\n    image: x\n    volumes: ./d:/d\n",
			want: "c.yml:4:14: services.a.volumes: must be a sequence"},
		{name: "要素が null", yaml: head + "      - ~\n",
			want: "c.yml:5:9: services.a.volumes[0]: must be a string or a mapping"},
		{name: "要素がリスト", yaml: head + "      - [./d, /d]\n",
			want: "c.yml:5:9: services.a.volumes[0]: must be a string or a mapping"},
		{name: "空文字列", yaml: head + "      - \"\"\n",
			want: "c.yml:5:9: services.a.volumes[0]: volume must not be empty"},
		{name: "空の区間", yaml: head + "      - ./x::/y\n",
			want: `c.yml:5:9: services.a.volumes[0]: invalid volume "./x::/y": empty section between colons`},
		{name: "余分な区間", yaml: head + "      - ./x:/y:ro:z\n",
			want: `c.yml:5:9: services.a.volumes[0]: invalid volume "./x:/y:ro:z": too many colons`},
		// --bake-binds の有無によらずエラーにする。
		{name: "閉じていない ${", yaml: head + "      - ${DATA:/x\n",
			want: `c.yml:5:9: services.a.volumes[0]: invalid volume "${DATA:/x": unclosed "${"`},
		{name: "ターゲットの閉じていない ${（--bake-binds）", bake: true, yaml: head + "      - ./d:/x${A\n",
			want: `c.yml:5:9: services.a.volumes[0]: invalid volume "./d:/x${A": unclosed "${"`},
		{name: "長い書式の type がない", yaml: head + "      - source: ./d\n        target: /d\n",
			want: "c.yml:5:9: services.a.volumes[0].type: type is required"},
		{name: "長い書式の target がない", yaml: head + "      - type: volume\n        source: v\n",
			want: "c.yml:5:9: services.a.volumes[0].target: target is required"},
		{name: "長い書式の target が空", yaml: head + "      - type: volume\n        target: \"\"\n",
			want: "c.yml:6:17: services.a.volumes[0].target: target is required"},
		// docker compose も、ソースのない bind をエラーにする。
		{name: "bind の source がない", yaml: head + "      - type: bind\n        target: /d\n",
			want: "c.yml:5:9: services.a.volumes[0].source: source is required for a bind mount"},
		{name: "bind の source が空", yaml: head + "      - type: bind\n        source: \"\"\n        target: /d\n",
			want: "c.yml:6:17: services.a.volumes[0].source: source is required for a bind mount"},
		// read_only は healthcheck.disable などと同じく、引用符で囲んだ文字列を受け付けない。
		{name: "read_only が文字列", yaml: head + "      - type: bind\n        source: ./d\n        target: /d\n        read_only: \"true\"\n",
			want: "c.yml:8:20: services.a.volumes[0].read_only: must be a boolean"},
		{name: "bind の create_host_path が真偽値ではない", yaml: head +
			"      - type: bind\n        source: ./d\n        target: /d\n        bind:\n          create_host_path: \"yes\"\n",
			want: "c.yml:9:29: services.a.volumes[0].bind.create_host_path: must be a boolean"},
		// 同じターゲットのあとの要素に捨てられる要素も、書き方の誤りはエラーにする。
		{name: "捨てる要素の誤り", yaml: head + "      - type: bind\n        target: /d\n      - ./b:/d\n",
			want: "c.yml:5:9: services.a.volumes[0].source: source is required for a bind mount"},
		// 以下は --bake-binds でだけ確かめる誤りである。
		{name: "相対パスのターゲット", bake: true, yaml: head + "      - ./x:rel\n",
			want: `c.yml:5:9: services.a.volumes[0]: bind target must be an absolute path: "rel"`},
		{name: "長い書式の相対パスのターゲット", bake: true, yaml: head + "      - type: bind\n        source: ./x\n        target: rel\n",
			want: `c.yml:7:17: services.a.volumes[0].target: bind target must be an absolute path: "rel"`},
		{name: "/ のターゲット", bake: true, yaml: head + "      - ./x:/\n",
			want: `c.yml:5:9: services.a.volumes[0]: bind target must not be "/"`},
		{name: "path.Clean すると / になるターゲット", bake: true, yaml: head + "      - ./x:/a/..\n",
			want: `c.yml:5:9: services.a.volumes[0]: bind target must not be "/"`},
		{name: "Windows のドライブ文字のソース", bake: true, yaml: head + "      - 'C:\\data:/d'\n",
			want: `c.yml:5:9: services.a.volumes[0]: Windows paths are not supported as a bind source: "C:\\data"`},
		{name: "長い書式の Windows の名前付きパイプのソース", bake: true,
			yaml: head + "      - type: bind\n        source: '\\\\.\\pipe\\x'\n        target: /d\n",
			want: `c.yml:6:17: services.a.volumes[0].source: Windows paths are not supported as a bind source: "\\\\.\\pipe\\x"`},
		// .wh. で始まる名前は、イメージのレイヤーでは下のレイヤーの項目を消す印になるので、焼き込めない。最後の要素と途中の要素の両方を確かめる。
		{name: "最後の要素が .wh. で始まるターゲット", bake: true, yaml: head + "      - ./x:/etc/.wh.passwd\n",
			want: `c.yml:5:9: services.a.volumes[0]: bind target must not contain a name starting with ".wh.", ` +
				`which is reserved for whiteouts in image layers: "/etc/.wh.passwd"`},
		{name: "長い書式の途中の要素が .wh. で始まるターゲット", bake: true, yaml: head + "      - type: bind\n        source: ./x\n        target: /a/.wh.b/c\n",
			want: `c.yml:7:17: services.a.volumes[0].target: bind target must not contain a name starting with ".wh.", ` +
				`which is reserved for whiteouts in image layers: "/a/.wh.b/c"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse([]byte(tt.yaml), "c.yml", ParseOptions{BakeBinds: tt.bake})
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

// TestParseVolumesWithoutBake は、--bake-binds なしでは、焼き込みに固有の誤りをエラーにせず、bind を警告して無視することを確かめる。
// docker compose が受け付ける compose ファイルを、焼き込まないのにエラーにしないためである。
func TestParseVolumesWithoutBake(t *testing.T) {
	yaml := "services:\n  a:\n    image: x\n    volumes:\n      - ./x:rel\n      - ./y:/\n      - 'C:\\data:/d'\n      - ./z:/etc/.wh.passwd\n"
	p, err := Parse([]byte(yaml), "c.yml", ParseOptions{})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	if p.Services[0].Binds != nil {
		t.Errorf("--bake-binds なしで Binds が nil ではない: %s", formatBinds(p.Services[0].Binds))
	}
	assertWarnings(t, p.Warnings, []string{
		`c.yml:5:9: services.a.volumes[0]: bind mount of "./x" at "rel" is ignored; use --bake-binds to copy it into the image at build time`,
		`c.yml:6:9: services.a.volumes[1]: bind mount of "./y" at "/" is ignored; use --bake-binds to copy it into the image at build time`,
		`c.yml:7:9: services.a.volumes[2]: bind mount of "C:\\data" at "/d" is ignored; use --bake-binds to copy it into the image at build time`,
		`c.yml:8:9: services.a.volumes[3]: bind mount of "./z" at "/etc/.wh.passwd" is ignored; use --bake-binds to copy it into the image at build time`,
	})
}

// TestParseBinds は、--bake-binds で焼き込む bind の Service.Binds の中身と、同じターゲットの要素の扱いを確かめる。
func TestParseBinds(t *testing.T) {
	t.Run("Binds の中身", func(t *testing.T) {
		// 長い書式の ./ で始まらない相対パスも bind である。ターゲットは path.Clean する。
		// bind のマップの各キーと consistency は、焼き込みに意味を持たないので読んで捨て、警告しない。
		yaml := "services:\n  db:\n    image: x\n    volumes:\n" +
			"      - ./initdb:/docker-entrypoint-initdb.d/\n" +
			"      - type: bind\n        source: rel2\n        target: /etc//my.cnf\n        consistency: cached\n" +
			"        bind:\n          propagation: rprivate\n          create_host_path: true\n          selinux: z\n          recursive: enabled\n" +
			"        x-note: n\n" +
			"      - data:/var/lib/mysql\n" +
			"  app:\n    image: x\n"
		p, err := Parse([]byte(yaml), "c.yml", ParseOptions{BakeBinds: true})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		want := []Bind{
			{Source: "./initdb", Target: "/docker-entrypoint-initdb.d", Line: 5, Column: 9, KeyPath: "services.db.volumes[0]"},
			{Source: "rel2", Target: "/etc/my.cnf", Line: 6, Column: 9, KeyPath: "services.db.volumes[1]"},
		}
		if got := p.Services[1].Binds; !reflect.DeepEqual(got, want) {
			t.Errorf("Binds が期待と異なる:\n got: %s\nwant: %s", formatBinds(got), formatBinds(want))
		}
		// volumes を書かないサービスの Binds は nil である。
		if got := p.Services[0].Binds; got != nil {
			t.Errorf("volumes のないサービスの Binds が nil ではない: %s", formatBinds(got))
		}
		assertWarnings(t, p.Warnings, []string{
			`c.yml:16:9: services.db.volumes[2]: named volume "data" at "/var/lib/mysql" is not supported by ocicompose and is ignored`,
		})
	})

	t.Run("type: bind の volume、tmpfs、image と未知のキー", func(t *testing.T) {
		yaml := "services:\n  a:\n    image: x\n    volumes:\n" +
			"      - type: bind\n        source: ./d\n        target: /d\n        volume: {nocopy: true}\n        tmpfs: {size: 1}\n" +
			"        image: {subpath: x}\n        bogus: 1\n"
		p, err := Parse([]byte(yaml), "c.yml", ParseOptions{BakeBinds: true})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		assertWarnings(t, p.Warnings, []string{
			`c.yml:8:9: services.a.volumes[0].volume: "volume" is not supported by ocicompose and is ignored`,
			`c.yml:9:9: services.a.volumes[0].tmpfs: "tmpfs" is not supported by ocicompose and is ignored`,
			`c.yml:10:9: services.a.volumes[0].image: "image" is not supported by ocicompose and is ignored`,
			`c.yml:11:9: services.a.volumes[0].bogus: "bogus" is not supported by ocicompose and is ignored`,
		})
	})

	// 同じターゲット（/data と /data/）の要素は、docker compose と同じく最後の要素だけを残す。
	// 捨てる要素については、未知の指定と未対応のキーを含めて警告しない。
	t.Run("同じターゲット", func(t *testing.T) {
		yaml := "services:\n  a:\n    image: x\n    volumes:\n" +
			"      - ./a:/data:bogus\n" +
			"      - type: bind\n        source: ./c\n        target: /data\n        foo: 1\n" +
			"      - ./b:/data/\n" +
			"      - ./d:/other\n"
		p, err := Parse([]byte(yaml), "c.yml", ParseOptions{BakeBinds: true})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		want := []Bind{
			{Source: "./b", Target: "/data", Line: 10, Column: 9, KeyPath: "services.a.volumes[2]"},
			{Source: "./d", Target: "/other", Line: 11, Column: 9, KeyPath: "services.a.volumes[3]"},
		}
		if got := p.Services[0].Binds; !reflect.DeepEqual(got, want) {
			t.Errorf("Binds が期待と異なる:\n got: %s\nwant: %s", formatBinds(got), formatBinds(want))
		}
		assertWarnings(t, p.Warnings, nil)
	})

	// 焼き込まない bind は、ターゲットに .wh. で始まる名前があってもエラーにせず、無視する理由だけを警告する。
	// 名前の途中に .wh. を含むだけのターゲットは焼き込む。
	t.Run(".wh. を含むターゲット", func(t *testing.T) {
		yaml := "services:\n  a:\n    image: x\n    volumes:\n      - ./a:/proc/.wh.x\n      - ./b:/etc/a.wh.b\n"
		p, err := Parse([]byte(yaml), "c.yml", ParseOptions{BakeBinds: true})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		want := []Bind{{Source: "./b", Target: "/etc/a.wh.b", Line: 6, Column: 9, KeyPath: "services.a.volumes[1]"}}
		if got := p.Services[0].Binds; !reflect.DeepEqual(got, want) {
			t.Errorf("Binds が期待と異なる:\n got: %s\nwant: %s", formatBinds(got), formatBinds(want))
		}
		assertWarnings(t, p.Warnings, []string{
			`c.yml:5:9: services.a.volumes[0]: bind target "/proc/.wh.x" is under "/proc", which ocicompose mounts at startup, so the bind is ignored`,
		})
	})

	// 最後の要素が bind でなければ、同じターゲットの bind も捨てるので、焼き込まない。
	t.Run("同じターゲットの最後が名前付きボリューム", func(t *testing.T) {
		yaml := "services:\n  a:\n    image: x\n    volumes:\n      - ./a:/data\n      - data:/data\n"
		p, err := Parse([]byte(yaml), "c.yml", ParseOptions{BakeBinds: true})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		if got := p.Services[0].Binds; got != nil {
			t.Errorf("Binds が nil ではない: %s", formatBinds(got))
		}
		assertWarnings(t, p.Warnings, []string{
			`c.yml:6:9: services.a.volumes[1]: named volume "data" at "/data" is not supported by ocicompose and is ignored`,
		})
	})

	// 捨てた要素とアンカーで共有したノードの変数の記法の警告は、残した要素の位置で出る。
	// サービスはサービス名の昇順に読むので、a の捨てる要素が先に読まれる。
	t.Run("捨てた要素と共有したノードの変数の記法の警告", func(t *testing.T) {
		yaml := "x-v: &v ./a${X}:/d\nservices:\n" +
			"  a:\n    image: x\n    volumes:\n      - *v\n      - ./b:/d\n" +
			"  b:\n    image: x\n    volumes:\n      - *v\n"
		p, err := Parse([]byte(yaml), "c.yml", ParseOptions{BakeBinds: true})
		if err != nil {
			t.Fatalf("解析に失敗した: %v", err)
		}
		assertWarnings(t, p.Warnings, []string{
			`c.yml:11:9: services.b.volumes[0]: contains variable syntax "${X}" but --interpolate is not set; the value is used as written`,
		})
	})
}

// TestParseVolumesInterpolate は、docker compose と同じく volumes の値を展開してから bind かどうかを分類することを確かめる。
func TestParseVolumesInterpolate(t *testing.T) {
	yaml := "services:\n  a:\n    image: x\n    volumes:\n      - ${APP_DIR}/initdb:/docker-entrypoint-initdb.d\n" +
		"      - type: bind\n        source: ${APP_DIR}/my.cnf\n        target: ${CNF:-/etc/my.cnf}\n"

	// 展開すると、ソースが / で始まるので bind として焼き込む。
	p, err := Parse([]byte(yaml), "c.yml", ParseOptions{Vars: mapVars(map[string]string{"APP_DIR": "/home/u/app"}), BakeBinds: true})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	want := []Bind{
		{Source: "/home/u/app/initdb", Target: "/docker-entrypoint-initdb.d", Line: 5, Column: 9, KeyPath: "services.a.volumes[0]"},
		{Source: "/home/u/app/my.cnf", Target: "/etc/my.cnf", Line: 6, Column: 9, KeyPath: "services.a.volumes[1]"},
	}
	if got := p.Services[0].Binds; !reflect.DeepEqual(got, want) {
		t.Errorf("Binds が期待と異なる:\n got: %s\nwant: %s", formatBinds(got), formatBinds(want))
	}
	assertWarnings(t, p.Warnings, nil)

	// 展開しなければ、短い書式の ${APP_DIR}/initdb は . / ~ で始まらないので名前付きボリュームである。変数の記法の警告も出る。
	// 長い書式の bind は書いたとおりのソースのまま Binds に入り、Load で存在しないソースのエラーになる（TestLoadBindSourceErrors）。
	// ターゲットに変数を書くと絶対パスではなくなりエラーになるので、ここではターゲットに変数を書かない。
	plain := strings.Replace(yaml, "${CNF:-/etc/my.cnf}", "/etc/my.cnf", 1)
	p, err = Parse([]byte(plain), "c.yml", ParseOptions{BakeBinds: true})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	assertWarnings(t, p.Warnings, []string{
		`c.yml:5:9: services.a.volumes[0]: contains variable syntax "${APP_DIR}" but --interpolate is not set; the value is used as written`,
		`c.yml:5:9: services.a.volumes[0]: named volume "${APP_DIR}/initdb" at "/docker-entrypoint-initdb.d" is not supported by ocicompose and is ignored`,
		`c.yml:7:17: services.a.volumes[1].source: contains variable syntax "${APP_DIR}" but --interpolate is not set; the value is used as written`,
	})
	want = []Bind{{Source: "${APP_DIR}/my.cnf", Target: "/etc/my.cnf", Line: 6, Column: 9, KeyPath: "services.a.volumes[1]"}}
	if got := p.Services[0].Binds; !reflect.DeepEqual(got, want) {
		t.Errorf("Binds が期待と異なる:\n got: %s\nwant: %s", formatBinds(got), formatBinds(want))
	}
}

// TestParseVolumeReadOnlyInterpolate は、長い書式の read_only に変数の記法を書いた場合に、
// 展開した文字列を compose-go の loader と同じ規則で真偽値に変換することを確かめる（interpolatedBool）。
// bind.create_host_path は compose-go の変換の対象外なので、展開した文字列は真偽値の誤りになる。
func TestParseVolumeReadOnlyInterpolate(t *testing.T) {
	const head = "services:\n  a:\n    image: x\n    volumes:\n      - type: bind\n        source: ./s\n        target: /t\n"
	// readOnly は、焼き込む bind の read_only: true を無視することの警告である。read_only が true と読めたことの根拠になる。
	readOnly := `c.yml:8:9: services.a.volumes[0].read_only: "read_only"` + bakeIgnoredWarning
	tests := []struct {
		name string
		yaml string
		vars map[string]string
		// warn は警告の期待値である。err が空でないときは使わない。
		warn []string
		// err はエラーの期待値である。空ならエラーにならないことを期待する。
		err string
	}{
		// true と false は、大文字と小文字を区別しない。
		{name: "TRUE", yaml: head + "        read_only: ${RO}\n", vars: map[string]string{"RO": "TRUE"}, warn: []string{readOnly}},
		{name: "false", yaml: head + "        read_only: ${RO}\n", vars: map[string]string{"RO": "false"}},
		// yes は true として受け付け、YAML 1.2 では真偽値ではないことを警告する。
		{name: "yes", yaml: head + "        read_only: ${RO}\n", vars: map[string]string{"RO": "yes"}, warn: []string{
			`c.yml:8:20: services.a.volumes[0].read_only: "yes" is read as true for compatibility with docker compose, but it is not a boolean in YAML 1.2; use true`,
			readOnly,
		}},
		{name: "真偽値でない", yaml: head + "        read_only: ${RO}\n", vars: map[string]string{"RO": "maybe"},
			err: `c.yml:8:20: services.a.volumes[0].read_only: must be a boolean: the interpolated value is "maybe"`},
		// 変数の記法を含まない "true" は、--interpolate を付けてもエラーのままである。
		{name: "引用符で囲んだ true", yaml: head + "        read_only: \"true\"\n",
			err: `c.yml:8:20: services.a.volumes[0].read_only: must be a boolean`},
		{name: "create_host_path", yaml: head + "        bind:\n          create_host_path: ${C}\n", vars: map[string]string{"C": "true"},
			err: `c.yml:9:29: services.a.volumes[0].bind.create_host_path: must be a boolean`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse([]byte(tt.yaml), "c.yml", ParseOptions{Vars: mapVars(tt.vars), BakeBinds: true})
			if tt.err != "" {
				checkErrorString(t, err, tt.err)
				return
			}
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			assertWarnings(t, p.Warnings, tt.warn)
		})
	}
}

// TestLoadBindSources は、Load が bind のソースのホストの絶対パスを決めることを確かめる。
// 相対パスは compose ファイルのあるディレクトリを、~ は HOME を起点にし、シンボリックリンクは解決せずに残す。
func TestLoadBindSources(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	writeFile(t, root, "proj/rel/a.sql", "")
	writeFile(t, root, "proj/rel2", "")
	writeFile(t, root, "up/x", "")
	writeFile(t, root, "abs", "")
	writeFile(t, home, "x", "")
	writeFile(t, home, "foo/x", "")
	if err := os.Symlink("rel", filepath.Join(root, "proj", "link")); err != nil {
		t.Fatalf("シンボリックリンクを作れなかった: %v", err)
	}
	composePath := writeFile(t, root, "proj/compose.yml", "services:\n  s:\n    image: x\n    volumes:\n"+
		"      - ./rel:/a\n"+
		"      - type: bind\n        source: rel2\n        target: /b\n"+
		"      - ../up:/c\n"+
		"      - "+filepath.Join(root, "abs")+":/d\n"+
		"      - ~/x:/e\n"+
		"      - ~foo/x:/f\n"+
		"      - ./link:/g\n")

	p, err := Load(composePath, LoadOptions{BakeBinds: true})
	if err != nil {
		t.Fatalf("読み込みに失敗した: %v", err)
	}
	var got []string
	for _, b := range p.Services[0].Binds {
		got = append(got, b.HostPath)
	}
	want := []string{
		filepath.Join(root, "proj", "rel"),
		filepath.Join(root, "proj", "rel2"),
		filepath.Join(root, "up"),
		filepath.Join(root, "abs"),
		filepath.Join(home, "x"),
		// ~foo は、ホームディレクトリの下の foo になる（resolveHostPath のコメントを参照）。
		filepath.Join(home, "foo", "x"),
		// シンボリックリンクは解決せずに残す。焼き込むときにリンクの先を読む。
		filepath.Join(root, "proj", "link"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("HostPath が期待と異なる:\n got: %q\nwant: %q", got, want)
	}

	// --bake-binds なしでは Binds がないので、存在しないソースもエラーにならない。
	missing := writeFile(t, root, "other/compose.yml", "services:\n  s:\n    image: x\n    volumes: [./missing:/a]\n")
	if _, err := Load(missing, LoadOptions{}); err != nil {
		t.Errorf("--bake-binds なしで存在しないソースがエラーになった: %v", err)
	}
}

// TestLoadBindSourceRelativeCompose は、compose ファイルを相対パスで指定しても、HostPath が絶対パスになることを確かめる。
// ビルドのログに、焼き込んだソースを作業ディレクトリによらずに特定できる形で出すためである。
func TestLoadBindSourceRelativeCompose(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "proj/d/x", "")
	writeFile(t, root, "proj/compose.yml", "services:\n  s:\n    image: x\n    volumes: [./d:/d]\n")
	t.Chdir(root)

	p, err := Load(filepath.Join("proj", "compose.yml"), LoadOptions{BakeBinds: true})
	if err != nil {
		t.Fatalf("読み込みに失敗した: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("作業ディレクトリを読めなかった: %v", err)
	}
	if got, want := p.Services[0].Binds[0].HostPath, filepath.Join(wd, "proj", "d"); got != want {
		t.Errorf("HostPath が期待と異なる: got %q, want %q", got, want)
	}
}

// TestLoadBindSourceErrors は、bind のソースを決められない場合のエラーを確かめる。
// エラーは compose ファイルの要素の位置を指す *Error である。
func TestLoadBindSourceErrors(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(root, "dangle")); err != nil {
		t.Fatalf("シンボリックリンクを作れなかった: %v", err)
	}
	writeFile(t, root, "file", "")
	tests := []struct {
		name string
		// volume は volumes の 1 つ目の要素として書く値である。
		volume string
		// home は HOME に設定する値である。
		home string
		want string
		// notExist は、errors.Is(err, fs.ErrNotExist) で原因がソースのないことだと判定できることを期待するかどうかである。
		notExist bool
	}{
		{name: "存在しないソース", volume: "./missing:/a", notExist: true,
			want: "compose.yml:4:15: services.s.volumes[0]: bind source " + filepath.Join(root, "missing") + " does not exist"},
		{name: "存在しない先を指すシンボリックリンク", volume: "./dangle:/a", notExist: true,
			want: "compose.yml:4:15: services.s.volumes[0]: bind source " + filepath.Join(root, "dangle") + " does not exist"},
		// ファイルの下のパスは、存在しないのではなく調べられない（ENOTDIR）。
		{name: "ファイルの下のパス", volume: "./file/x:/a",
			want: "compose.yml:4:15: services.s.volumes[0]: cannot access bind source " + filepath.Join(root, "file", "x") +
				": stat: not a directory"},
		{name: "HOME が空", volume: "~/x:/a", home: "",
			want: `compose.yml:4:15: services.s.volumes[0]: cannot expand "~" in bind source "~/x": $HOME is not defined`},
		// --interpolate なしの $ を含むソースは、変数を展開していないことを案内する。
		{name: "$ を含むソース", volume: "{type: bind, source: \"${PWD}/x\", target: /a}", notExist: true,
			want: "compose.yml:4:15: services.s.volumes[0]: bind source " + filepath.Join(root, "${PWD}", "x") +
				` does not exist; the source contains "$" but --interpolate is not set`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", tt.home)
			composePath := writeFile(t, root, "compose.yml", "services:\n  s:\n    image: x\n    volumes: ["+tt.volume+"]\n")
			p, err := Load(composePath, LoadOptions{BakeBinds: true})
			if err == nil {
				t.Fatalf("エラーにならなかった: %#v", p)
			}
			if _, ok := errors.AsType[*Error](err); !ok {
				t.Errorf("エラーの型が *Error ではない: %T", err)
			}
			if got := strings.TrimPrefix(err.Error(), root+string(filepath.Separator)); got != tt.want {
				t.Errorf("エラーメッセージが期待と異なる:\n got: %s\nwant: %s", got, tt.want)
			}
			// 原因の os.Stat のエラーを Error.Err に持つので、errors.Is で原因を判定できる。
			if got := errors.Is(err, fs.ErrNotExist); got != tt.notExist {
				t.Errorf("errors.Is(err, fs.ErrNotExist) が %t、期待値は %t", got, tt.notExist)
			}
		})
	}
}
