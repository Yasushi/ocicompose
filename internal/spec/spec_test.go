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
				Name:    "db",
				Root:    "/svc/db",
				Argv:    []string{"docker-entrypoint.sh", "mysqld"},
				Env:     []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "MYSQL_DATABASE=app"},
				WorkDir: "/var/lib/mysql",
				User:    "mysql",
				Health: &Health{
					Test:        []string{"/bin/sh", "-c", "mysqladmin ping -h 127.0.0.1 && echo ok"},
					Interval:    Duration(2 * time.Second),
					Timeout:     Duration(5 * time.Second),
					StartPeriod: Duration(90 * time.Second),
				},
			},
		},
		Runner: Runner{
			User:       "1000:1000",
			Privileged: true,
		},
	}
}

// omittedSpec は、省略できるフィールド（workDir、user、dependsOn、health、privileged、startPeriod）を空にした Spec を返す。
// testdata/omitted.json は、この値を Marshal した結果と一致する。
//
// health 自体を省略したサービス（cache）と、health の中の startPeriod だけを省略したサービス（db）の両方を置く。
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
	for _, key := range []string{"workDir", "user", "dependsOn", "privileged", "startPeriod"} {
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
			input:          `{"schemaVersion": 1, "services": [{"name": "db", "root": "/svc/db", "argv": [], "env": [], "health": {"test": [], "interval": "2s", "timeout": "5s", "retries": 3}}], "runner": {}}`,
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
