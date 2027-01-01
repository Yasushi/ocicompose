package spec

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestServiceEnvRoundTrip は、WriteServiceEnv で書いたファイルを LoadServiceEnv で読むと元の値に戻ることを確かめる。
// 空の値、= を含む値、空でない値の変数を含め、exec がサービスと同じ値を使えることを確かめる。
// nil の Env は空の配列として書き、読むと空のスライスになる。
func TestServiceEnvRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		env  []string
		want []string
	}{
		{name: "値がある", env: []string{"PATH=/bin", "EMPTY=", "EQ=a=b", "PW=secret"}, want: []string{"PATH=/bin", "EMPTY=", "EQ=a=b", "PW=secret"}},
		{name: "nil", env: nil, want: []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "svc.json")
			if err := WriteServiceEnv(p, tc.env); err != nil {
				t.Fatalf("WriteServiceEnv が失敗した: %v", err)
			}
			got, err := LoadServiceEnv(p)
			if err != nil {
				t.Fatalf("LoadServiceEnv が失敗した: %v", err)
			}
			if got == nil || !slices.Equal(got, tc.want) {
				t.Errorf("読んだ環境変数が %#v、期待値は %#v", got, tc.want)
			}
		})
	}
}

// TestWriteServiceEnvPermission は、WriteServiceEnv がファイルのパーミッションを 0600 にすることを確かめる。
// 値にパスワードを含みうるので、所有者以外に読ませない。
func TestWriteServiceEnvPermission(t *testing.T) {
	p := filepath.Join(t.TempDir(), "svc.json")
	if err := WriteServiceEnv(p, []string{"PW=secret"}); err != nil {
		t.Fatalf("WriteServiceEnv が失敗した: %v", err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("書いたファイルの情報を取れなかった: %v", err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("パーミッションが %o、期待値は 600", got)
	}
}

// TestWriteServiceEnvErrors は、WriteServiceEnv が次の場合にエラーを返すことを確かめる。
//   - ファイルがすでにある。init は EnvDir を作り直してから書くので、ファイルがあるのは想定外の状態である
//   - 値に UTF-8 として不正なバイト列が含まれる。置き換えて書くと、サービスと exec で値が一致しなくなる
func TestWriteServiceEnvErrors(t *testing.T) {
	t.Run("ファイルがすでにある", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "svc.json")
		if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
			t.Fatalf("既存のファイルを作れなかった: %v", err)
		}
		if err := WriteServiceEnv(p, []string{"A=1"}); !errors.Is(err, fs.ErrExist) {
			t.Errorf("fs.ErrExist を包んだエラーを期待したが、%v が返った", err)
		}
		// 既存のファイルの中身は変えない。
		b, err := os.ReadFile(p) //nolint:gosec // G304: p は t.TempDir() の下にテストが組み立てたパスである。
		if err != nil || string(b) != "old" {
			t.Errorf("既存のファイルの中身が %q（err: %v）、期待値は %q", b, err, "old")
		}
	})
	t.Run("UTF-8 として不正なバイト列", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "svc.json")
		if err := WriteServiceEnv(p, []string{"A=\xff"}); err == nil {
			t.Error("エラーを期待したが、エラーにならなかった")
		}
		// 書き出す前に失敗するので、ファイルを作らない。
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ファイルが作られている（err: %v）", err)
		}
	})
}

// TestLoadServiceEnvNotExist は、ファイルがない場合に、LoadServiceEnv が fs.ErrNotExist を包んだエラーを返すことを確かめる。
// exec はこのエラーでファイルの有無を判別する。
func TestLoadServiceEnvNotExist(t *testing.T) {
	_, err := LoadServiceEnv(filepath.Join(t.TempDir(), "missing.json"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("fs.ErrNotExist を包んだエラーを期待したが、%v が返った", err)
	}
}

// TestLoadServiceEnvErrors は、不正なファイルの読み込みがエラーになり、そのエラーが fs.ErrNotExist と区別されることを確かめる。
// exec は、ファイルがない場合と読めない場合で動作を変えるためである。
func TestLoadServiceEnvErrors(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{name: "未知のキーがある", input: `{"env": [], "home": "/root"}`},
		{name: "キーが重複する", input: `{"env": [], "env": []}`},
		{name: "env が文字列の配列でない", input: `{"env": "A=1"}`},
		{name: "JSON として不正である", input: `{"env": [`},
		{name: "JSON の値のあとにデータが続く", input: `{"env": []} {}`},
		{name: "入力が空である", input: ``},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "svc.json")
			if err := os.WriteFile(p, []byte(tc.input), 0o600); err != nil {
				t.Fatalf("ファイルを書けなかった: %v", err)
			}
			got, err := LoadServiceEnv(p)
			if err == nil {
				t.Fatalf("エラーを期待したが、%#v が返った", got)
			}
			if errors.Is(err, fs.ErrNotExist) {
				t.Errorf("ファイルがあるのに fs.ErrNotExist を包んだエラーが返った: %v", err)
			}
		})
	}
}

// TestLookupEnv は、同じ名前の環境変数が複数あれば最初のものを返し、名前が前方一致するだけの変数を使わないことを確かめる。
// 値が空文字列の変数は定義されているものとし、存在しない変数と区別できることも確かめる。
func TestLookupEnv(t *testing.T) {
	env := []string{"PATHX=/x", "PATH=/first", "PATH=/second", "EMPTY="}
	cases := []struct {
		name   string
		key    string
		want   string
		wantOK bool
	}{
		// PATHX は PATH で始まるが、別の変数なので使わない。
		{name: "同じ名前が複数ある", key: "PATH", want: "/first", wantOK: true},
		{name: "値が空文字列", key: "EMPTY", want: "", wantOK: true},
		{name: "存在しない", key: "NONE", want: "", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := LookupEnv(env, tc.key)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("%s の値が (%q, %t)、期待値は (%q, %t)", tc.key, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
