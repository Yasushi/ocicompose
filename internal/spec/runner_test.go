package spec

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestRunnerUserRoundTrip は、WriteRunnerUser で書いたファイルを LoadRunnerUser で読むと元の値に戻ることを確かめる。
// 出所の 3 つの値を 1 回ずつ使う。Groups が nil の場合は [] として書き、読むと空のスライスになる。
func TestRunnerUserRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		in   RunnerUser
		want RunnerUser
	}{
		{
			name: "すべてのフィールドがある",
			in:   RunnerUser{Source: RunnerSourceEnv, Spec: "runner:docker", UID: 1000, GID: 999, Groups: []uint32{10, 20}, Name: "runner", Home: "/home/runner"},
			want: RunnerUser{Source: RunnerSourceEnv, Spec: "runner:docker", UID: 1000, GID: 999, Groups: []uint32{10, 20}, Name: "runner", Home: "/home/runner"},
		},
		{
			// uid と gid として使える最大値が、JSON の数値を経ても変わらないことも確かめる。
			name: "補助グループと名前がない",
			in:   RunnerUser{Source: RunnerSourceImage, Spec: "4294967294:4294967294", UID: 4294967294, GID: 4294967294},
			want: RunnerUser{Source: RunnerSourceImage, Spec: "4294967294:4294967294", UID: 4294967294, GID: 4294967294, Groups: []uint32{}},
		},
		{
			name: "既定の root",
			in:   RunnerUser{Source: RunnerSourceDefault},
			want: RunnerUser{Source: RunnerSourceDefault, Groups: []uint32{}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "runner.json")
			if err := WriteRunnerUser(p, tc.in); err != nil {
				t.Fatalf("WriteRunnerUser が失敗した: %v", err)
			}
			got, err := LoadRunnerUser(p)
			if err != nil {
				t.Fatalf("LoadRunnerUser が失敗した: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("読んだ値が %#v、期待値は %#v", got, tc.want)
			}
		})
	}
}

// TestWriteRunnerUserReplace は、既存のファイルと、前回の書き込みで残った一時ファイルがあっても、
// 新しい内容に置き換わり、一時ファイルが残らないことを確かめる。
// コンテナを再起動した場合と、docker commit で焼き込んだイメージを起動した場合に、前回のファイルが残っているためである。
//
// パーミッションは 0644 になる。既存のファイルを 0600 にしておき、元のパーミッションを引き継がないことも確かめる。
func TestWriteRunnerUserReplace(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "runner.json")
	for _, f := range []string{p, p + ".tmp"} {
		if err := os.WriteFile(f, []byte("old"), 0o600); err != nil {
			t.Fatalf("既存のファイルを作れなかった: %v", err)
		}
	}
	if err := WriteRunnerUser(p, RunnerUser{Source: RunnerSourceDefault}); err != nil {
		t.Fatalf("WriteRunnerUser が失敗した: %v", err)
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: p は t.TempDir() の下にテストが組み立てたパスである。
	if err != nil {
		t.Fatalf("書いたファイルを読めなかった: %v", err)
	}
	// nil の補助グループは null ではなく [] になる。
	if !strings.Contains(string(b), `"groups": []`) {
		t.Errorf("groups が [] になっていない: %s", b)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("書いたファイルの情報を取れなかった: %v", err)
	}
	if got := fi.Mode().Perm(); got != 0o644 {
		t.Errorf("パーミッションが %o、期待値は 644", got)
	}
	if _, err := os.Lstat(p + ".tmp"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("一時ファイルが残っている（err: %v）", err)
	}
}

// TestWriteRunnerUserUnknownSource は、定義済みの値でない出所を書き出さず、ファイルも作らないことを確かめる。
// 書き出すと、run が読めないファイルになるためである。
func TestWriteRunnerUserUnknownSource(t *testing.T) {
	p := filepath.Join(t.TempDir(), "runner.json")
	if err := WriteRunnerUser(p, RunnerUser{Source: "compose"}); err == nil {
		t.Error("エラーを期待したが、エラーにならなかった")
	}
	if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ファイルが作られている（err: %v）", err)
	}
}

// TestLoadRunnerUserErrors は、ファイルがない場合と不正な場合のエラーを確かめる。
// run は fs.ErrNotExist で「init がまだ書いていない」ことを判別するので、不正なファイルのエラーとは区別できなければならない。
func TestLoadRunnerUserErrors(t *testing.T) {
	t.Run("ファイルがない", func(t *testing.T) {
		_, err := LoadRunnerUser(filepath.Join(t.TempDir(), "missing.json"))
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("fs.ErrNotExist を包んだエラーを期待したが、%v が返った", err)
		}
	})
	cases := []struct {
		name  string
		input string
	}{
		{name: "未知のキーがある", input: `{"source": "default", "spec": "", "uid": 0, "gid": 0, "groups": [], "privileged": true}`},
		{name: "キーが重複する", input: `{"source": "default", "spec": "", "uid": 1000, "uid": 0, "gid": 0, "groups": []}`},
		{name: "未知の source である", input: `{"source": "compose", "spec": "", "uid": 0, "gid": 0, "groups": []}`},
		{name: "source がない", input: `{"spec": "", "uid": 0, "gid": 0, "groups": []}`},
		{name: "入力が空である", input: ``},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "runner.json")
			if err := os.WriteFile(p, []byte(tc.input), 0o600); err != nil {
				t.Fatalf("ファイルを書けなかった: %v", err)
			}
			got, err := LoadRunnerUser(p)
			if err == nil {
				t.Fatalf("エラーを期待したが、%#v が返った", got)
			}
			if errors.Is(err, fs.ErrNotExist) {
				t.Errorf("ファイルがあるのに fs.ErrNotExist を包んだエラーが返った: %v", err)
			}
		})
	}
}
