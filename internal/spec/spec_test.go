package spec

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fullSpec は、省略できるフィールドを含む全フィールドに値を入れた Spec を返す。
// testdata/full.json は、この値を Marshal した結果と一致する。
//
// サービスはサービス名の順に並べる（build が並べる順序と同じにする）。
// app の dependsOn には複数のキーを入れ、マップのキーの順序が出力に影響しないことを確かめられるようにする。
// db のヘルスチェックのコマンドには && を含め、HTML 向けのエスケープをしないことを確かめられるようにする。
// db の runtimeEnv には、Env にない名前と Env にある名前（MYSQL_DATABASE）の両方を入れる。build が書き出す形と同じである。
func fullSpec() *Spec {
	return &Spec{
		SchemaVersion: SchemaVersion,
		Services: []Service{
			{
				Name:    "app",
				Root:    "/svc/app",
				Argv:    []string{"/app/server", "--port", "8080"},
				Env:     []string{"PATH=/usr/local/bin:/usr/bin:/bin", "DB_HOST=db"},
				WorkDir: "/app",
				User:    "1000:1000",
				DependsOn: map[string]Condition{
					"db":    ConditionHealthy,
					"cache": ConditionStarted,
				},
			},
			{
				Name: "cache",
				Root: "/svc/cache",
				Argv: []string{"redis-server"},
				Env:  []string{"PATH=/usr/local/bin:/usr/bin:/bin"},
			},
			{
				Name:       "db",
				Root:       "/svc/db",
				Argv:       []string{"docker-entrypoint.sh", "mysqld"},
				Env:        []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "MYSQL_DATABASE=app"},
				RuntimeEnv: []string{"MYSQL_ROOT_PASSWORD", "MYSQL_DATABASE"},
				WorkDir:    "/var/lib/mysql",
				User:       "mysql",
				Health: &Health{
					Test:        []string{"/bin/sh", "-c", "mysqladmin ping -h 127.0.0.1 && echo ok"},
					Interval:    Duration(2 * time.Second),
					Timeout:     Duration(5 * time.Second),
					StartPeriod: Duration(90 * time.Second),
					Retries:     3,
				},
			},
		},
		Runner: Runner{
			User:       "1000:1000",
			Privileged: true,
		},
	}
}

// omittedSpec は、省略できるフィールド（runtimeEnv、workDir、user、dependsOn、health、privileged、startPeriod、retries）を空にした Spec を返す。
// testdata/omitted.json は、この値を Marshal した結果と一致する。
//
// health 自体を省略したサービス（cache）と、health の中の startPeriod と retries だけを省略したサービス（db）の両方を置く。
func omittedSpec() *Spec {
	return &Spec{
		SchemaVersion: SchemaVersion,
		Services: []Service{
			{
				Name: "cache",
				Root: "/svc/cache",
				Argv: []string{"redis-server"},
				Env:  []string{},
			},
			{
				Name: "db",
				Root: "/svc/db",
				Argv: []string{"mysqld"},
				Env:  []string{},
				Health: &Health{
					Test:     []string{"mysqladmin", "ping"},
					Interval: Duration(2 * time.Second),
					Timeout:  Duration(5 * time.Second),
				},
			},
		},
	}
}

// readTestdata は testdata の下のファイルを読む。
// os.DirFS で testdata の外を読めないようにしてから読む。
func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatalf("testdata/%s を読めなかった: %v", name, err)
	}
	return b
}

// TestMarshalDecodeRoundTrip は、Marshal した結果を Decode すると元の値に戻ることを確かめる。
// 全フィールドに値を入れた場合と、省略できるフィールドを空にした場合の両方を確かめる。
func TestMarshalDecodeRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		spec *Spec
	}{
		{name: "全フィールドに値がある", spec: fullSpec()},
		{name: "省略できるフィールドが空である", spec: omittedSpec()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := Marshal(tc.spec)
			if err != nil {
				t.Fatalf("Marshal が失敗した: %v", err)
			}
			got, err := Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatalf("Decode が失敗した: %v", err)
			}
			if !reflect.DeepEqual(got, tc.spec) {
				t.Errorf("往復した値が元の値と一致しない\n得られた値: %#v\n期待値: %#v", got, tc.spec)
			}
		})
	}
}

// TestMarshalDeterministic は、同じ Spec を何度 Marshal しても同じバイト列になることを確かめる。
// 統合イメージのレイヤーの中身を、入力が同じなら同じにするための性質である。
// dependsOn のマップは反復の順序が実行ごとに変わるので、回数を重ねて確かめる。
func TestMarshalDeterministic(t *testing.T) {
	first, err := Marshal(fullSpec())
	if err != nil {
		t.Fatalf("Marshal が失敗した: %v", err)
	}
	for i := range 20 {
		// 毎回新しい値を作り、マップを作り直した場合も同じ結果になることを確かめる。
		got, err := Marshal(fullSpec())
		if err != nil {
			t.Fatalf("%d 回目の Marshal が失敗した: %v", i+2, err)
		}
		if !bytes.Equal(got, first) {
			t.Fatalf("%d 回目の Marshal の結果が 1 回目と異なる\n1 回目:\n%s\n%d 回目:\n%s", i+2, first, i+2, got)
		}
	}
}

// TestMarshalGolden は、Marshal の出力が testdata の期待する JSON と一致することを確かめる。
//
// 期待する JSON によって、次の性質を確かめる。
//   - キーが lowerCamelCase で、"schemaVersion": 1 を含む
//   - 時間が "2s" や "1m30s" の形の文字列で書かれる
//   - 空の省略できるフィールドのキーが含まれない
//   - 2 空白で字下げし、末尾に改行が付く
//   - && などの文字が HTML 向けにエスケープされない
func TestMarshalGolden(t *testing.T) {
	cases := []struct {
		name   string
		spec   *Spec
		golden string
	}{
		{name: "全フィールドに値がある", spec: fullSpec(), golden: "full.json"},
		{name: "省略できるフィールドが空である", spec: omittedSpec(), golden: "omitted.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Marshal(tc.spec)
			if err != nil {
				t.Fatalf("Marshal が失敗した: %v", err)
			}
			want := readTestdata(t, tc.golden)
			if !bytes.Equal(got, want) {
				t.Errorf("Marshal の出力が testdata/%s と一致しない\n得られた出力:\n%s\n期待する出力:\n%s", tc.golden, got, want)
			}
		})
	}
}

// TestMarshalOmitsEmptyFields は、空の省略できるフィールドのキーが出力に含まれないことを、キー名で直接確かめる。
// TestMarshalGolden の期待する JSON を誤って書き換えた場合にも、この性質を見落とさないためである。
func TestMarshalOmitsEmptyFields(t *testing.T) {
	b, err := Marshal(omittedSpec())
	if err != nil {
		t.Fatalf("Marshal が失敗した: %v", err)
	}
	out := string(b)
	for _, key := range []string{"runtimeEnv", "workDir", "user", "dependsOn", "privileged", "startPeriod", "retries"} {
		if strings.Contains(out, `"`+key+`"`) {
			t.Errorf("空の %s のキーが出力に含まれている\n%s", key, out)
		}
	}
	// cache には health がないので、health のキーは db の 1 回だけ現れる。
	if n := strings.Count(out, `"health"`); n != 1 {
		t.Errorf("health のキーは 1 回だけ現れるはずだが、%d 回現れた\n%s", n, out)
	}
	if !strings.Contains(out, `"schemaVersion": 1`) {
		t.Errorf(`出力に "schemaVersion": 1 が含まれていない`+"\n%s", out)
	}
	if !strings.Contains(out, `"interval": "2s"`) {
		t.Errorf(`出力に "interval": "2s" が含まれていない`+"\n%s", out)
	}
}

// TestMarshalRejectsSchemaVersion は、SchemaVersion が対応する版と一致しない Spec の書き出しをエラーにすることを確かめる。
// 0 は呼び出し側が版を設定し忘れた場合、2 はまだ存在しない版を指定した場合にあたる。
func TestMarshalRejectsSchemaVersion(t *testing.T) {
	for _, v := range []int{0, 2} {
		s := fullSpec()
		s.SchemaVersion = v
		_, err := Marshal(s)
		if !errors.Is(err, ErrUnsupportedSchemaVersion) {
			t.Errorf("schemaVersion %d で ErrUnsupportedSchemaVersion を期待したが、%v が返った", v, err)
		}
	}
}

// TestMarshalNil は、nil の Spec の書き出しをエラーにすることを確かめる。
func TestMarshalNil(t *testing.T) {
	if _, err := Marshal(nil); err == nil {
		t.Error("nil の Spec でエラーを期待したが、エラーにならなかった")
	}
}

// TestDecodeErrors は、不正な services.json の読み込みがエラーになることを確かめる。
// 版の誤りは ErrUnsupportedSchemaVersion で判別できること、それ以外の誤りはそれと区別されることも確かめる。
func TestDecodeErrors(t *testing.T) {
	cases := []struct {
		name string
		// input は読み込ませる services.json の内容である。
		input string
		// wantVersionErr は、ErrUnsupportedSchemaVersion を包んだエラーになるべきかどうかである。
		wantVersionErr bool
	}{
		{
			name:           "schemaVersion がない",
			input:          `{"services": [], "runner": {}}`,
			wantVersionErr: true,
		},
		{
			name:           "schemaVersion が 2 である",
			input:          `{"schemaVersion": 2, "services": [], "runner": {}}`,
			wantVersionErr: true,
		},
		{
			// 新しい版はフィールドが増えている可能性がある。未知のキーより版の誤りを優先して伝える。
			name:           "schemaVersion が 2 で未知のキーもある",
			input:          `{"schemaVersion": 2, "services": [], "runner": {}, "volumes": []}`,
			wantVersionErr: true,
		},
		{
			name:           "最上位に未知のキーがある",
			input:          `{"schemaVersion": 1, "services": [], "runner": {}, "volumes": []}`,
			wantVersionErr: false,
		},
		{
			name:           "サービスに未知のキーがある",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "ports": []}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "ヘルスチェックに未知のキーがある",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "interval": "2s", "timeout": "5s", "startInterval": "1s"}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			// 負の retries は、0（上限なし）とも正の回数とも解釈できない。
			name:           "retries が負である",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "interval": "2s", "timeout": "5s", "retries": -1}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "retries が整数ではない",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "interval": "2s", "timeout": "5s", "retries": 3.5}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "retries が文字列である",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "interval": "2s", "timeout": "5s", "retries": "3"}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "時間の文字列が解析できない",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "interval": "2 seconds", "timeout": "5s"}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "時間が負である",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "interval": "2s", "timeout": "-5s"}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "時間が文字列ではなく数値である",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "interval": 2000000000, "timeout": "5s"}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "JSON の値が 2 つ続く",
			input:          `{"schemaVersion": 1, "services": [], "runner": {}} {"schemaVersion": 1, "services": [], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "JSON の値のあとに JSON でない文字列が続く",
			input:          `{"schemaVersion": 1, "services": [], "runner": {}} garbage`,
			wantVersionErr: false,
		},
		{
			// 大文字と小文字だけが違うキーは、未知のキーとして扱う。
			name:           "最上位のキーの大文字と小文字だけが違う",
			input:          `{"schemaVersion": 1, "Services": [], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "サービスのキーの大文字と小文字だけが違う",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "WorkDir": "/x"}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "ヘルスチェックのキーの大文字と小文字だけが違う",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "Interval": "2s", "timeout": "5s"}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			// 最後の値だけを残して読むと、それより前の値が失われる。
			name:           "同じキーが重複している",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "workDir": "/x", "workDir": "/y"}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "dependsOn のキーが重複している",
			input:          `{"schemaVersion": 1, "services": [{"name": "app", "root": "/svc/app", "argv": [], "env": [], "dependsOn": {"db": "service_started", "db": "service_healthy"}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "dependsOn の値が未知の条件である",
			input:          `{"schemaVersion": 1, "services": [{"name": "app", "root": "/svc/app", "argv": [], "env": [], "dependsOn": {"db": "bogus"}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "dependsOn の値が空文字列である",
			input:          `{"schemaVersion": 1, "services": [{"name": "app", "root": "/svc/app", "argv": [], "env": [], "dependsOn": {"db": ""}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			// null は空文字列として読むので、未知の条件としてエラーになる。
			name:           "dependsOn の値が null である",
			input:          `{"schemaVersion": 1, "services": [{"name": "app", "root": "/svc/app", "argv": [], "env": [], "dependsOn": {"db": null}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "dependsOn の値が数値である",
			input:          `{"schemaVersion": 1, "services": [{"name": "app", "root": "/svc/app", "argv": [], "env": [], "dependsOn": {"db": 1}}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			// U+FFFD に置き換えて読むと、書いた値と異なる値になる。
			name:           "文字列に UTF-8 として不正なバイトが含まれる",
			input:          "{\"schemaVersion\": 1, \"services\": [{\"name\": \"a\xff\", \"root\": \"/svc/a\", \"argv\": [], \"env\": []}], \"runner\": {}}",
			wantVersionErr: false,
		},
		{
			// issue 0025 の再現手順の入力である。大文字と小文字の違い、キーの重複、未知の条件を含む。
			// "SCHEMAVERSION" は schemaVersion として扱わないので、版の検査の時点で、版がない場合としてエラーになる。
			// 大文字と小文字の違い、キーの重複、未知の条件それぞれの検査は、ほかの場合で確かめる。
			name:           "大文字と小文字の違い、重複、未知の条件を同時に含む",
			input:          `{"SCHEMAVERSION":1,"Services":[{"NAME":"db","root":"/svc/db","argv":[],"env":[],"WorkDir":"/x","workdir":"/y","dependsOn":{"a":"bogus"}}],"runner":{}}`,
			wantVersionErr: true,
		},
		{
			// 大文字と小文字だけが違う "SchemaVersion" は schemaVersion として扱わないので、版がない場合にあたる。
			name:           "schemaVersion のキーの大文字と小文字だけが違う",
			input:          `{"SchemaVersion": 1}`,
			wantVersionErr: true,
		},
		{
			// init は名前に = を付けてコンテナの環境変数を探すので、空の名前はすべての変数に一致しうる。
			name:           "runtimeEnv の名前が空である",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "runtimeEnv": [""]}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "runtimeEnv の名前が = を含む",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "runtimeEnv": ["A=B"]}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "runtimeEnv の名前が同じサービスの中で重複する",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "runtimeEnv": ["A", "B", "A"]}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "runtimeEnv が文字列の配列でない",
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "runtimeEnv": "A"}], "runner": {}}`,
			wantVersionErr: false,
		},
		{
			name:           "入力が空である",
			input:          ``,
			wantVersionErr: false,
		},
		{
			name:           "JSON として不正である",
			input:          `{"schemaVersion": 1,`,
			wantVersionErr: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Decode(strings.NewReader(tc.input))
			if err == nil {
				t.Fatalf("エラーを期待したが、%#v が返った", s)
			}
			if got := errors.Is(err, ErrUnsupportedSchemaVersion); got != tc.wantVersionErr {
				t.Errorf("errors.Is(err, ErrUnsupportedSchemaVersion) = %v、期待値は %v（err: %v）", got, tc.wantVersionErr, err)
			}
		})
	}
}

// TestDecodeVersionErrorMessage は、版の誤りのエラーメッセージに、読んだ版と対応している版の両方が含まれることを確かめる。
// どの版の ocicompose で作ったイメージかを、エラーメッセージから調べられるようにするためである。
func TestDecodeVersionErrorMessage(t *testing.T) {
	_, err := Decode(strings.NewReader(`{"schemaVersion": 7, "services": [], "runner": {}}`))
	if err == nil {
		t.Fatal("エラーを期待したが、エラーにならなかった")
	}
	msg := err.Error()
	for _, want := range []string{"got 7", "want 1"} {
		if !strings.Contains(msg, want) {
			t.Errorf("エラーメッセージに %q が含まれていない: %s", want, msg)
		}
	}
}

// TestDecodeAcceptsTrailingWhitespace は、JSON の値のあとに空白や改行だけが続く入力を受け入れることを確かめる。
// Marshal の出力は末尾に改行を持つので、これを読めなければならない。
func TestDecodeAcceptsTrailingWhitespace(t *testing.T) {
	s, err := Decode(strings.NewReader("{\"schemaVersion\": 1, \"services\": [], \"runner\": {}}\n\n  \t\n"))
	if err != nil {
		t.Fatalf("Decode が失敗した: %v", err)
	}
	if s.SchemaVersion != SchemaVersion {
		t.Errorf("SchemaVersion = %d、期待値は %d", s.SchemaVersion, SchemaVersion)
	}
}

// TestLoad は、testdata に置いたファイルを Load で読むと、期待する値になることを確かめる。
func TestLoad(t *testing.T) {
	cases := []struct {
		name string
		file string
		want *Spec
	}{
		{name: "全フィールドに値がある", file: "full.json", want: fullSpec()},
		{name: "省略できるフィールドが空である", file: "omitted.json", want: omittedSpec()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Load(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatalf("Load が失敗した: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("読んだ値が期待値と一致しない\n得られた値: %#v\n期待値: %#v", got, tc.want)
			}
		})
	}
}

// TestLoadNotExist は、存在しないパスを Load するとエラーになり、そのエラーが os.ErrNotExist で判別できることを確かめる。
func TestLoadNotExist(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "services.json"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("os.ErrNotExist を期待したが、%v が返った", err)
	}
}

// TestLoadInvalid は、内容が不正なファイルを Load するとエラーになり、エラーメッセージにパスが含まれることを確かめる。
func TestLoadInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "services.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion": 2, "services": [], "runner": {}}`), 0o600); err != nil {
		t.Fatalf("テスト用のファイルを書けなかった: %v", err)
	}
	_, err := Load(path)
	if !errors.Is(err, ErrUnsupportedSchemaVersion) {
		t.Fatalf("ErrUnsupportedSchemaVersion を期待したが、%v が返った", err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("エラーメッセージにパス %s が含まれていない: %v", path, err)
	}
}

// TestPaths は、統合イメージの中のパスの定数が docs/design.md の定める値であることを確かめる。
// 書く側と読む側の両方がこの定数を使うので、値が変わると既存の統合イメージを読めなくなる。
func TestPaths(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{name: "Dir", got: Dir, want: "/.ocicompose"},
		{name: "BinPath", got: BinPath, want: "/.ocicompose/ocicompose"},
		{name: "SpecPath", got: SpecPath, want: "/.ocicompose/services.json"},
		{name: "RunDir", got: RunDir, want: "/run/ocicompose"},
		{name: "ReadyPath", got: ReadyPath, want: "/run/ocicompose/ready"},
		{name: "EnvDir", got: EnvDir, want: "/run/ocicompose/env"},
		{name: "ServiceEnvPath", got: ServiceEnvPath("db"), want: "/run/ocicompose/env/db.json"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %q、期待値は %q", tc.name, tc.got, tc.want)
		}
	}
}

// TestDurationJSON は、Duration の JSON の読み書きを値ごとに確かめる。
// 書き出しは time.Duration.String の形式になり、それを読み込むと元の値に戻る。
func TestDurationJSON(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{d: 0, want: `"0s"`},
		{d: 500 * time.Millisecond, want: `"500ms"`},
		{d: 2 * time.Second, want: `"2s"`},
		{d: 90 * time.Second, want: `"1m30s"`},
		{d: time.Hour, want: `"1h0m0s"`},
	}
	for _, tc := range cases {
		t.Run(tc.want, func(t *testing.T) {
			b, err := Duration(tc.d).MarshalJSON()
			if err != nil {
				t.Fatalf("MarshalJSON が失敗した: %v", err)
			}
			if string(b) != tc.want {
				t.Errorf("MarshalJSON = %s、期待値は %s", b, tc.want)
			}
			var got Duration
			if err := got.UnmarshalJSON(b); err != nil {
				t.Fatalf("UnmarshalJSON が失敗した: %v", err)
			}
			if time.Duration(got) != tc.d {
				t.Errorf("UnmarshalJSON = %v、期待値は %v", time.Duration(got), tc.d)
			}
		})
	}
}

// TestMarshalRejectsInvalidValues は、次の Spec の書き出しがエラーになることを確かめる。
//   - 負の時間、負の retries、または未知の依存の条件を持つ。書き出すと Decode が読めず、起動時に init が止まる統合イメージになる
//   - UTF-8 として不正なバイト列を含む。U+FFFD に置き換えて書き出すと、compose に書いた値と異なる値が統合イメージに入る
//
// どちらも build の時点でエラーにする。
func TestMarshalRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		// modify は fullSpec の値を書き換えて不正にする。
		modify func(s *Spec)
	}{
		{name: "Interval が負である", modify: func(s *Spec) { s.Services[2].Health.Interval = Duration(-2 * time.Second) }},
		{name: "Timeout が負である", modify: func(s *Spec) { s.Services[2].Health.Timeout = Duration(-1) }},
		{name: "StartPeriod が負である", modify: func(s *Spec) { s.Services[2].Health.StartPeriod = Duration(-time.Minute) }},
		{name: "Retries が負である", modify: func(s *Spec) { s.Services[2].Health.Retries = -1 }},
		{name: "DependsOn の値が未知の条件である", modify: func(s *Spec) { s.Services[0].DependsOn["db"] = "bogus" }},
		{name: "DependsOn の値が空文字列である", modify: func(s *Spec) { s.Services[0].DependsOn["db"] = "" }},
		{name: "Name に UTF-8 として不正なバイトが含まれる", modify: func(s *Spec) { s.Services[0].Name = "a\xff" }},
		{name: "Argv に UTF-8 として不正なバイトが含まれる", modify: func(s *Spec) { s.Services[0].Argv[1] = "--p\xffort" }},
		{name: "Env に UTF-8 として不正なバイトが含まれる", modify: func(s *Spec) { s.Services[0].Env[1] = "DB_HOST=\xfe" }},
		{name: "RuntimeEnv の名前が空である", modify: func(s *Spec) { s.Services[2].RuntimeEnv[0] = "" }},
		{name: "RuntimeEnv の名前が = を含む", modify: func(s *Spec) { s.Services[2].RuntimeEnv[0] = "A=B" }},
		{name: "RuntimeEnv の名前が同じサービスの中で重複する", modify: func(s *Spec) { s.Services[2].RuntimeEnv[1] = s.Services[2].RuntimeEnv[0] }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := fullSpec()
			tc.modify(s)
			b, err := Marshal(s)
			if err == nil {
				t.Fatalf("エラーを期待したが、次の出力が返った\n%s", b)
			}
			if errors.Is(err, ErrUnsupportedSchemaVersion) {
				t.Errorf("版の誤りではないのに ErrUnsupportedSchemaVersion が返った: %v", err)
			}
		})
	}
}

// TestMarshalNilSlices は、argv と env が nil の Spec を書き出すと空の配列 [] になり、
// それを読み込むと空のスライス（nil ではない）になることを確かめる。
// issue 0002 の実装（encoding/json v1）は null を書き出していた。issue 0025 で encoding/json/v2 に移し、[] に変えた。
func TestMarshalNilSlices(t *testing.T) {
	s := &Spec{
		SchemaVersion: SchemaVersion,
		Services:      []Service{{Name: "db", Root: "/svc/db"}},
	}
	b, err := Marshal(s)
	if err != nil {
		t.Fatalf("Marshal が失敗した: %v", err)
	}
	out := string(b)
	for _, want := range []string{`"argv": []`, `"env": []`} {
		if !strings.Contains(out, want) {
			t.Errorf("出力に %s が含まれていない\n%s", want, out)
		}
	}
	if strings.Contains(out, "null") {
		t.Errorf("出力に null が含まれている\n%s", out)
	}
	got, err := Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("Decode が失敗した: %v", err)
	}
	svc := got.Services[0]
	if svc.Argv == nil || len(svc.Argv) != 0 {
		t.Errorf("Argv = %#v、期待値は空のスライス", svc.Argv)
	}
	if svc.Env == nil || len(svc.Env) != 0 {
		t.Errorf("Env = %#v、期待値は空のスライス", svc.Env)
	}
}

// TestMarshalNilServices は、Services が nil の Spec を書き出すと "services": [] になることを確かめる。
func TestMarshalNilServices(t *testing.T) {
	b, err := Marshal(&Spec{SchemaVersion: SchemaVersion})
	if err != nil {
		t.Fatalf("Marshal が失敗した: %v", err)
	}
	if !strings.Contains(string(b), `"services": []`) {
		t.Errorf(`出力に "services": [] が含まれていない`+"\n%s", b)
	}
}

// TestMarshalOmitsEmptyDependsOn は、nil ではない空の DependsOn のキーが出力に含まれないことを確かめる。
// dependsOn のタグを omitempty にした理由はこの性質である。omitzero では、空のマップが {} として書き出される。
func TestMarshalOmitsEmptyDependsOn(t *testing.T) {
	s := omittedSpec()
	s.Services[0].DependsOn = map[string]Condition{}
	b, err := Marshal(s)
	if err != nil {
		t.Fatalf("Marshal が失敗した: %v", err)
	}
	if want := readTestdata(t, "omitted.json"); !bytes.Equal(b, want) {
		t.Errorf("空の DependsOn を持つ Spec の出力が testdata/omitted.json と一致しない\n得られた出力:\n%s", b)
	}
}

// TestDurationMarshalNegative は、負の Duration の MarshalJSON がエラーになることを確かめる。
func TestDurationMarshalNegative(t *testing.T) {
	for _, d := range []time.Duration{-1, -2 * time.Second} {
		if b, err := Duration(d).MarshalJSON(); err == nil {
			t.Errorf("%v でエラーを期待したが、%s が返った", d, b)
		}
	}
}

// TestConditionJSON は、Condition の JSON の読み書きを値ごとに確かめる。
// ConditionStarted と ConditionHealthy は往復して元の値に戻り、それ以外の値は読み書きの両方でエラーになる。
func TestConditionJSON(t *testing.T) {
	cases := []struct {
		name string
		c    Condition
		// wantErr は、読み書きがエラーになるべきかどうかである。
		wantErr bool
	}{
		{name: "service_started", c: ConditionStarted, wantErr: false},
		{name: "service_healthy", c: ConditionHealthy, wantErr: false},
		{name: "未知の値", c: "bogus", wantErr: true},
		{name: "空文字列", c: "", wantErr: true},
		{name: "大文字と小文字だけが違う", c: "Service_Started", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := tc.c.MarshalJSON()
			if tc.wantErr {
				if err == nil {
					t.Errorf("MarshalJSON でエラーを期待したが、%s が返った", b)
				}
			} else if err != nil {
				t.Fatalf("MarshalJSON が失敗した: %v", err)
			} else if want := `"` + string(tc.c) + `"`; string(b) != want {
				t.Errorf("MarshalJSON = %s、期待値は %s", b, want)
			}

			// 読み込みは、MarshalJSON の結果ではなく、値をそのまま JSON の文字列にしたものを渡して確かめる。
			var got Condition
			err = got.UnmarshalJSON([]byte(`"` + string(tc.c) + `"`))
			if tc.wantErr {
				if err == nil {
					t.Errorf("UnmarshalJSON でエラーを期待したが、%q が返った", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("UnmarshalJSON が失敗した: %v", err)
			}
			if got != tc.c {
				t.Errorf("UnmarshalJSON = %q、期待値は %q", got, tc.c)
			}
		})
	}
}

// TestConditionUnmarshalNonString は、文字列でない値の Condition の読み込みがエラーになることを確かめる。
// null は空文字列として読むので、未知の条件としてエラーになる。
func TestConditionUnmarshalNonString(t *testing.T) {
	for _, in := range []string{`null`, `1`, `true`, `["service_started"]`, `{}`} {
		var c Condition
		if err := c.UnmarshalJSON([]byte(in)); err == nil {
			t.Errorf("%s でエラーを期待したが、%q が返った", in, c)
		}
	}
}

// TestConditionErrorMessage は、未知の条件のエラーメッセージに、読んだ値と受け入れる 2 つの値が含まれることを確かめる。
// 利用者がメッセージだけから修正後の値を決められるようにするためである。
func TestConditionErrorMessage(t *testing.T) {
	var c Condition
	unmarshalErr := c.UnmarshalJSON([]byte(`"bogus"`))
	_, marshalErr := Condition("bogus").MarshalJSON()
	for name, err := range map[string]error{"UnmarshalJSON": unmarshalErr, "MarshalJSON": marshalErr} {
		if err == nil {
			t.Errorf("%s でエラーを期待したが、エラーにならなかった", name)
			continue
		}
		for _, want := range []string{"bogus", "service_started", "service_healthy"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s のエラーメッセージに %q が含まれていない: %v", name, want, err)
			}
		}
	}
}
