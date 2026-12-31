package supervisor

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// テストで使う /etc/passwd と /etc/group の内容である。
// runner は examples/runner-debian と同じ uid 1000 のユーザーで、補助グループ docker のメンバーである。
const (
	testPasswd = "root:x:0:0:root:/root:/bin/bash\nrunner:x:1000:1000::/home/runner:/bin/sh\n" //nolint:gosec // G101: パスワードを含まないテストの入力である
	testGroup  = "root:x:0:\nrunner:x:1000:\ndocker:x:999:runner\n"
	// testEntry は、init が uid 4242、gid 4343 で加えるエントリーの行である。
	testEntry = "ocicompose:x:4242:4343:ocicompose runtime user:/run/ocicompose/home:/bin/sh\n"
)

// TestSelectRunnerUser は、テストコマンドのユーザーの指定を選ぶ順序を確かめる。
func TestSelectRunnerUser(t *testing.T) {
	cases := []struct {
		name       string
		env        string
		image      string
		wantSource string
		wantSpec   string
	}{
		{name: "OCICOMPOSE_USER がイメージの値より優先する", env: "4242", image: "runner", wantSource: "OCICOMPOSE_USER", wantSpec: "4242"},
		// docker run -e OCICOMPOSE_USER= は、指定しなかったものとして扱う。
		{name: "空文字列は指定なしになる", env: "", image: "runner", wantSource: "image", wantSpec: "runner"},
		// 空白を取り除かないので、書き間違いは解決の時点でエラーになる。
		{name: "前後の空白を取り除かない", env: " 1000", image: "runner", wantSource: "OCICOMPOSE_USER", wantSpec: " 1000"},
		{name: "どちらもなければ既定の root になる", wantSource: "default", wantSpec: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, userSpec := selectRunnerUser(tc.env, tc.image)
			if source != tc.wantSource || userSpec != tc.wantSpec {
				t.Errorf("出所 %q と指定 %q が返った。期待値は %q と %q", source, userSpec, tc.wantSource, tc.wantSpec)
			}
		})
	}
}

// TestResolveRunnerUser は、指定の解決の結果と、エントリーを加える必要があるかの判定を確かめる。
func TestResolveRunnerUser(t *testing.T) {
	cases := []struct {
		name      string
		spec      string
		passwd    string
		want      spec.RunnerUser
		needEntry bool
	}{
		{
			name: "名前", spec: "runner", passwd: testPasswd,
			want: spec.RunnerUser{UID: 1000, GID: 1000, Groups: []uint32{999}, Name: "runner", Home: "/home/runner"},
		},
		{
			name: "/etc/passwd にある uid", spec: "1000", passwd: testPasswd,
			want: spec.RunnerUser{UID: 1000, GID: 1000, Groups: []uint32{999}, Name: "runner", Home: "/home/runner"},
		},
		{
			// グループを明示した指定では、runner が docker のメンバーでも補助グループを集めない。
			name: "名前とグループ名", spec: "runner:docker", passwd: testPasswd,
			want: spec.RunnerUser{UID: 1000, GID: 999, Name: "runner", Home: "/home/runner"},
		},
		{
			name: "/etc/passwd にない uid と gid", spec: "4242:4343", passwd: testPasswd,
			want: spec.RunnerUser{UID: 4242, GID: 4343, Home: "/run/ocicompose/home"}, needEntry: true,
		},
		{
			// Docker の --user と同じく、gid は 0 になる。
			name: "/etc/passwd にない uid だけ", spec: "4242", passwd: testPasswd,
			want: spec.RunnerUser{UID: 4242, Home: "/run/ocicompose/home"}, needEntry: true,
		},
		{
			// /etc/passwd を持たない runner イメージの root には、エントリーもホームディレクトリも用意しない。
			name: "/etc/passwd にない uid 0", spec: "0", passwd: "",
			want: spec.RunnerUser{},
		},
		{
			// 前回の起動で加えた行を除いてから解決するので、同じ uid でもエントリーが必要と判定する。
			name: "前回と同じ uid", spec: "4242:4343", passwd: testPasswd + testEntry,
			want: spec.RunnerUser{UID: 4242, GID: 4343, Home: "/run/ocicompose/home"}, needEntry: true,
		},
		{
			name: "前回と別の uid", spec: "5000:5000", passwd: testPasswd + testEntry,
			want: spec.RunnerUser{UID: 5000, GID: 5000, Home: "/run/ocicompose/home"}, needEntry: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, needEntry, err := resolveRunnerUser(spec.RunnerSourceEnv, tc.spec, []byte(tc.passwd), []byte(testGroup))
			if err != nil {
				t.Fatalf("resolveRunnerUser が失敗した: %v", err)
			}
			// 出所と指定は、どのケースでも渡した値がそのまま入る。
			tc.want.Source, tc.want.Spec = spec.RunnerSourceEnv, tc.spec
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("解決した結果が %#v、期待値は %#v", got, tc.want)
			}
			if needEntry != tc.needEntry {
				t.Errorf("エントリーが必要かの判定が %t、期待値は %t", needEntry, tc.needEntry)
			}
		})
	}
}

// TestRunnerUserFailure は、解決できない指定のログの文言と終了コードを、出所ごとに確かめる。
// OCICOMPOSE_USER の誤りは利用者が渡した値の誤りなので 2、イメージの値の誤りは 1 になる。
func TestRunnerUserFailure(t *testing.T) {
	cases := []struct {
		name    string
		spec    string
		wantErr string
	}{
		{name: "書式の誤り", spec: "a:b:c", wantErr: `invalid user spec "a:b:c": want user or user:group`},
		{name: "範囲外の数値", spec: "4294967296", wantErr: `invalid user spec "4294967296": id "4294967296" out of range`},
		// カーネルでは -1 を表すので、サービスの起動後ではなく、解決の時点で誤りにする。
		{name: "-1 と同じ uid", spec: "4294967295", wantErr: `invalid user spec "4294967295": id "4294967295" out of range`},
		{name: "ない名前", spec: "nosuch", wantErr: `user "nosuch" not found in /etc/passwd`},
		{name: "ないグループ", spec: "runner:nosuch", wantErr: `group "nosuch" not found in /etc/group`},
		// 前回の起動で加えたエントリーの名前は、runner イメージのユーザーではないので指定できない。
		{name: "前回の起動で加えた名前", spec: "ocicompose", wantErr: `user "ocicompose" not found in /etc/passwd`},
	}
	sources := []struct {
		source string
		prefix string
		code   int
	}{
		{source: spec.RunnerSourceEnv, prefix: "OCICOMPOSE_USER: ", code: ExitUsage},
		{source: spec.RunnerSourceImage, prefix: "runner user: ", code: ExitFailure},
	}
	for _, tc := range cases {
		for _, s := range sources {
			t.Run(tc.name+"/"+s.source, func(t *testing.T) {
				_, _, err := resolveRunnerUser(s.source, tc.spec, []byte(testPasswd+testEntry), []byte(testGroup))
				if err == nil {
					t.Fatal("エラーを期待したが、エラーにならなかった")
				}
				msg, code := runnerUserFailure(err)
				if want := s.prefix + tc.wantErr; msg != want {
					t.Errorf("ログの文言が %q、期待値は %q", msg, want)
				}
				if code != s.code {
					t.Errorf("終了コードが %d、期待値は %d", code, s.code)
				}
			})
		}
	}
}

// TestRunnerUserFailureRead は、/etc/passwd か /etc/group を読めないなど、指定の解決より前の失敗を、出所によらず 1 にすることを確かめる。
// OCICOMPOSE_USER を指定した起動でも、読めないのは利用者が渡した値の誤りではないためである。
func TestRunnerUserFailureRead(t *testing.T) {
	err := &fs.PathError{Op: "open", Path: "/etc/passwd", Err: syscall.EACCES}
	msg, code := runnerUserFailure(err)
	if want := "runner user: open /etc/passwd: permission denied"; msg != want {
		t.Errorf("ログの文言が %q、期待値は %q", msg, want)
	}
	if code != ExitFailure {
		t.Errorf("終了コードが %d、期待値は %d", code, ExitFailure)
	}
}

// TestSplitPasswdLine は、/etc/passwd の行をエントリーとして扱うかどうかの判定を確かめる。
// 判定は、ユーザーの解決に使う rootfs.ParseUser に合わせ、フィールドが 7 個以上の行をエントリーとする。
func TestSplitPasswdLine(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		want   []string
		wantOK bool
	}{
		{name: "7 個", line: "runner:x:1000:1000::/home/runner:/bin/sh\n", want: []string{"runner", "x", "1000", "1000", "", "/home/runner", "/bin/sh"}, wantOK: true},
		// CRLF の改行も除く。
		{name: "CRLF", line: "runner:x:1000:1000::/home/runner:/bin/sh\r\n", want: []string{"runner", "x", "1000", "1000", "", "/home/runner", "/bin/sh"}, wantOK: true},
		{name: "改行なし", line: "runner:x:1000:1000::/home/runner:/bin/sh", want: []string{"runner", "x", "1000", "1000", "", "/home/runner", "/bin/sh"}, wantOK: true},
		// 余分な : を含む行も、rootfs.ParseUser はエントリーとして読む。
		{name: "8 個", line: "runner:x:1000:1000::/home/runner:/bin/sh:extra\n", want: []string{"runner", "x", "1000", "1000", "", "/home/runner", "/bin/sh", "extra"}, wantOK: true},
		{name: "6 個", line: "runner:x:1000:1000::/home/runner\n", want: []string{"runner", "x", "1000", "1000", "", "/home/runner"}, wantOK: false},
		{name: "空行", line: "\n", want: []string{""}, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := splitPasswdLine([]byte(tc.line))
			if !slices.Equal(got, tc.want) || ok != tc.wantOK {
				t.Errorf("フィールドが %q（エントリーかどうかが %t）、期待値は %q（%t）", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// TestRuntimeEntryExtraFields は、余分な : を含む行も、init が加えたエントリーの除去と、名前の重複の検査で同じくエントリーとして扱うことを確かめる。
// rootfs.ParseUser はこの行を ocicompose のユーザーとして読むので、除かずに残すと、名前の重複の検査と食い違うためである。
func TestRuntimeEntryExtraFields(t *testing.T) {
	const extra = "ocicompose:x:5000:5000:ocicompose runtime user:/run/ocicompose/home:/bin/sh:extra\n"
	if got := string(removeRuntimeEntry([]byte(testPasswd + extra))); got != testPasswd {
		t.Errorf("除いた結果が %q、期待値は %q", got, testPasswd)
	}
	// 目印のない行は除かないので、名前の重複になる。
	const imageUser = "ocicompose:x:2000:2000::/home/ocicompose:/bin/sh:extra\n"
	if _, err := addRuntimeEntry([]byte(testPasswd+imageUser), 4242, 4343); err == nil {
		t.Error("同じ名前のユーザーがいるのに、エラーにならなかった")
	}
}

// TestLogRunnerUser は、決めたユーザーのログの文言を、出所ごとと privileged の有無で確かめる。
func TestLogRunnerUser(t *testing.T) {
	cases := []struct {
		name       string
		user       spec.RunnerUser
		privileged bool
		want       string
	}{
		{
			name: "OCICOMPOSE_USER", user: spec.RunnerUser{Source: spec.RunnerSourceEnv, Spec: "4242:4343", UID: 4242, GID: 4343},
			want: "[ocicompose] runner user \"4242:4343\" from OCICOMPOSE_USER: uid 4242, gid 4343\n",
		},
		{
			name: "イメージの値", user: spec.RunnerUser{Source: spec.RunnerSourceImage, Spec: "runner", UID: 1000, GID: 1000},
			want: "[ocicompose] runner user \"runner\" from the image: uid 1000, gid 1000\n",
		},
		{
			name: "既定の root", user: spec.RunnerUser{Source: spec.RunnerSourceDefault},
			want: "[ocicompose] runner user root from default: uid 0, gid 0\n",
		},
		{
			name: "privileged", user: spec.RunnerUser{Source: spec.RunnerSourceEnv, Spec: "0"}, privileged: true,
			want: "[ocicompose] runner user \"0\" from OCICOMPOSE_USER: uid 0, gid 0\n" +
				"[ocicompose] runner user: x-ocicompose.privileged is set; capabilities are not dropped and no_new_privs is not set\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logRunnerUser(tc.user, tc.privileged, &logger{w: &buf})
			if buf.String() != tc.want {
				t.Errorf("ログが %q、期待値は %q", buf.String(), tc.want)
			}
		})
	}
}

// TestReadOptional は、ファイルがなければ空として扱い、読めない場合はエラーにすることを確かめる。
// 読めない場合を空として扱うと、uid が /etc/passwd にないと誤って判定し、/etc/passwd を壊すためである。
func TestReadOptional(t *testing.T) {
	dir := t.TempDir()
	if b, err := readOptional(filepath.Join(dir, "missing")); err != nil || b != nil {
		t.Errorf("存在しないファイルで %q と %v が返った。期待値は nil と nil", b, err)
	}
	// ディレクトリは開けるが読めないので、root で実行しても読み取りが失敗する。
	if _, err := readOptional(dir); err == nil {
		t.Error("読めないパスでエラーを期待したが、エラーにならなかった")
	}
}

// writePasswd は、テスト用の passwd ファイルを perm で作り、そのパスを返す。
func writePasswd(t *testing.T, content string, perm fs.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "passwd")
	if err := os.WriteFile(p, []byte(content), perm); err != nil {
		t.Fatalf("passwd を作れなかった: %v", err)
	}
	// umask で狭まったパーミッションを戻す。
	if err := os.Chmod(p, perm); err != nil {
		t.Fatalf("passwd のパーミッションを変えられなかった: %v", err)
	}
	return p
}

// readPasswd は、テスト用の passwd ファイルの内容を返す。
func readPasswd(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec // G304: p は t.TempDir() の下にテストが組み立てたパスである。
	if err != nil {
		t.Fatalf("passwd を読めなかった: %v", err)
	}
	return string(b)
}

// TestUpdatePasswd は、passwd の内容ごとに、書き換えた結果、runner.json に書く名前、ログを確かめる。
// needEntry が true のケースは、すべて uid 4242、gid 4343 のエントリーを加える。
func TestUpdatePasswd(t *testing.T) {
	// 目印のない ocicompose は、runner イメージが持つユーザーである。書き換えてはならない。
	const imageUser = "ocicompose:x:2000:2000::/home/ocicompose:/bin/sh\n"
	const otherEntry = "ocicompose:x:5000:5000:ocicompose runtime user:/run/ocicompose/home:/bin/sh\n"
	const added = "[ocicompose] runner user: added PATH entry ocicompose for uid 4242 with home /run/ocicompose/home\n"
	cases := []struct {
		name      string
		passwd    string
		needEntry bool
		want      string
		wantName  string
		wantLog   string // PATH は passwd のパスに置き換えて比べる
	}{
		{name: "末尾に加える", passwd: testPasswd, needEntry: true, want: testPasswd + testEntry, wantName: "ocicompose", wantLog: added},
		{name: "末尾に改行がない", passwd: strings.TrimSuffix(testPasswd, "\n"), needEntry: true, want: testPasswd + testEntry, wantName: "ocicompose", wantLog: added},
		{name: "空のファイル", passwd: "", needEntry: true, want: testEntry, wantName: "ocicompose", wantLog: added},
		// docker commit で焼き込んだイメージを、別の uid で起動した場合である。古い行を残すと、同じ名前の行が並ぶ。
		{name: "前回の別の uid の行を置き換える", passwd: testPasswd + otherEntry, needEntry: true, want: testPasswd + testEntry, wantName: "ocicompose", wantLog: added},
		// コンテナを再起動した場合である。すでに同じ行があるので、書き換えず、加えたというログも出さない。
		{name: "前回と同じ行がある", passwd: testPasswd + testEntry, needEntry: true, want: testPasswd + testEntry, wantName: "ocicompose"},
		{name: "前回の行だけを除く", passwd: testPasswd + testEntry, want: testPasswd},
		{name: "加える必要がない", passwd: testPasswd, want: testPasswd},
		{
			name: "runner イメージに同じ名前のユーザーがいる", passwd: testPasswd + imageUser, needEntry: true, want: testPasswd + imageUser,
			wantLog: "[ocicompose] runner user: cannot add uid 4242 to PATH: user name \"ocicompose\" is already used by uid 2000; the test command runs without a user name\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := writePasswd(t, tc.passwd, 0o644)
			before, err := os.Stat(p)
			if err != nil {
				t.Fatalf("passwd の情報を取れなかった: %v", err)
			}
			u := spec.RunnerUser{UID: 4242, GID: 4343, Home: spec.RunnerHomePath}
			var buf bytes.Buffer
			updatePasswd(p, []byte(tc.passwd), &u, tc.needEntry, &logger{w: &buf})

			if got := readPasswd(t, p); got != tc.want {
				t.Errorf("passwd の内容が %q、期待値は %q", got, tc.want)
			}
			if u.Name != tc.wantName {
				t.Errorf("名前が %q、期待値は %q", u.Name, tc.wantName)
			}
			if want := strings.ReplaceAll(tc.wantLog, "PATH", p); buf.String() != want {
				t.Errorf("ログが %q、期待値は %q", buf.String(), want)
			}
			// 置き換えると別のファイルになるので、内容が変わらない場合に書き換えていないことを、同じファイルかどうかで確かめる。
			after, err := os.Stat(p)
			if err != nil {
				t.Fatalf("passwd の情報を取れなかった: %v", err)
			}
			if tc.passwd == tc.want && !os.SameFile(before, after) {
				t.Error("内容が変わらないのに passwd を置き換えた")
			}
		})
	}
}

// TestUpdatePasswdSymlink は、passwd がシンボリックリンクなら、リンクもリンク先も変えずに、警告して続けることを確かめる。
func TestUpdatePasswdSymlink(t *testing.T) {
	target := writePasswd(t, testPasswd+testEntry, 0o644)
	link := filepath.Join(t.TempDir(), "passwd")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("シンボリックリンクを作れなかった: %v", err)
	}
	cases := []struct {
		name      string
		needEntry bool
		wantLog   string
	}{
		{
			name: "エントリーを加える", needEntry: true,
			wantLog: "[ocicompose] runner user: cannot add uid 5000 to " + link + ": " + link + " is a symbolic link; the test command runs without a user name\n",
		},
		{
			name:    "前回の行を除くだけ",
			wantLog: "[ocicompose] runner user: cannot remove the previous ocicompose entry from " + link + ": " + link + " is a symbolic link\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := spec.RunnerUser{UID: 5000, GID: 5000, Home: spec.RunnerHomePath}
			var buf bytes.Buffer
			updatePasswd(link, []byte(testPasswd+testEntry), &u, tc.needEntry, &logger{w: &buf})
			if buf.String() != tc.wantLog {
				t.Errorf("ログが %q、期待値は %q", buf.String(), tc.wantLog)
			}
			if u.Name != "" {
				t.Errorf("名前が %q になった。エントリーを加えられないので空のはずである", u.Name)
			}
			if fi, err := os.Lstat(link); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
				t.Errorf("シンボリックリンクが置き換わった（err: %v）", err)
			}
			if got := readPasswd(t, target); got != testPasswd+testEntry {
				t.Errorf("リンク先の内容が %q に変わった", got)
			}
		})
	}
}

// TestReplacePasswd は、ファイルの置き換えで、パーミッションを保ち、一時ファイルを残さないことを確かめる。
func TestReplacePasswd(t *testing.T) {
	t.Run("パーミッションを保つ", func(t *testing.T) {
		// 既定の 0644 と区別できるパーミッションにする。
		p := writePasswd(t, "old\n", 0o640)
		tmp := filepath.Join(filepath.Dir(p), ".passwd.ocicompose")
		// 前回の書き込みが途中で止まって残った一時ファイルがあっても、置き換えられる。
		if err := os.WriteFile(tmp, []byte("stale"), 0o600); err != nil {
			t.Fatalf("一時ファイルを作れなかった: %v", err)
		}
		if err := replacePasswd(p, []byte("new\n")); err != nil {
			t.Fatalf("replacePasswd が失敗した: %v", err)
		}
		if got := readPasswd(t, p); got != "new\n" {
			t.Errorf("内容が %q、期待値は %q", got, "new\n")
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("passwd の情報を取れなかった: %v", err)
		}
		if got := fi.Mode().Perm(); got != 0o640 {
			t.Errorf("パーミッションが %o、期待値は 640", got)
		}
		if _, err = os.Lstat(tmp); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("一時ファイルが残っている（err: %v）", err)
		}
	})
	// /etc も /etc/passwd も持たない runner イメージの場合である。
	t.Run("ディレクトリもファイルもない", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "etc", "passwd")
		if err := replacePasswd(p, []byte("new\n")); err != nil {
			t.Fatalf("replacePasswd が失敗した: %v", err)
		}
		for path, want := range map[string]fs.FileMode{p: 0o644, filepath.Dir(p): 0o755} {
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatalf("%s の情報を取れなかった: %v", path, err)
			}
			if got := fi.Mode().Perm(); got != want {
				t.Errorf("%s のパーミッションが %o、期待値は %o", path, got, want)
			}
		}
	})
	// rename が失敗する場合の代わりに、置き換える先をディレクトリにする。一時ファイルを消すことを確かめる。
	t.Run("置き換えに失敗したら一時ファイルを消す", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "passwd")
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatalf("ディレクトリを作れなかった: %v", err)
		}
		if err := replacePasswd(p, []byte("new\n")); err == nil {
			t.Error("エラーを期待したが、エラーにならなかった")
		}
		if _, err := os.Lstat(filepath.Join(dir, ".passwd.ocicompose")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("一時ファイルが残っている（err: %v）", err)
		}
	})
}

// TestRemoveStale は、前回の実行のファイルと、ファイルを含むディレクトリを消し、ないファイルを無視することを確かめる。
// ディレクトリは、サービスの環境変数のファイルを置く spec.EnvDir にあたる。
// シンボリックリンクはリンク自身を消し、リンク先を消さないことも確かめる。
func TestRemoveStale(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "runner.json")
	if err := os.WriteFile(stale, []byte("old"), 0o600); err != nil {
		t.Fatalf("前回のファイルを作れなかった: %v", err)
	}
	envDir := filepath.Join(dir, "env")
	if err := os.Mkdir(envDir, 0o700); err != nil {
		t.Fatalf("前回のディレクトリを作れなかった: %v", err)
	}
	if err := os.WriteFile(filepath.Join(envDir, "db.json"), []byte("{}"), 0o600); err != nil {
		t.Fatalf("前回のディレクトリの中のファイルを作れなかった: %v", err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatalf("リンク先のファイルを作れなかった: %v", err)
	}
	link := filepath.Join(dir, "ready")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("シンボリックリンクを作れなかった: %v", err)
	}
	// ないファイルを先に渡し、そこで止まらずに残りを消すことも確かめる。
	if err := removeStale(filepath.Join(dir, "missing"), stale, envDir, link); err != nil {
		t.Fatalf("removeStale が失敗した: %v", err)
	}
	for _, p := range []string{stale, envDir, link} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("前回の %s が残っている（err: %v）", p, err)
		}
	}
	if _, err := os.Lstat(target); err != nil {
		t.Errorf("リンク先のファイルが消えた: %v", err)
	}
}

// TestMountPoints は、mountinfo から mount の位置を取り出し、8 進数で書かれた文字を戻すことを確かめる。
// 位置を取り違えると、mount したホストのファイルの所有者を変えてしまう。
func TestMountPoints(t *testing.T) {
	const mountinfo = `22 1 0:21 / / rw,relatime - overlay overlay rw
30 22 8:1 /src /run/ocicompose/home/.cache/go-build rw,relatime shared:5 - ext4 /dev/sda1 rw
31 22 8:1 /src /run/ocicompose/home/a\040b\134c ro - ext4 /dev/sda1 rw
`
	want := map[string]bool{
		"/":                                    true,
		"/run/ocicompose/home/.cache/go-build": true,
		`/run/ocicompose/home/a b\c`:           true,
	}
	if got := mountPoints([]byte(mountinfo)); !reflect.DeepEqual(got, want) {
		t.Errorf("mount の位置が %v、期待値は %v", got, want)
	}
}

// TestChownHome は、home の中身のうち、mount の位置とその中身を除いて所有者を変えることを確かめる。
// 所有者を別のユーザーに変えるには root の権限が要るので、root 以外では飛ばす。
// 実際の mount を使う確認は、E2E テストの TestRunnerUserHome で行う。
func TestChownHome(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("所有者を変えるには root の権限が要る")
	}
	const uid, gid = 4242, 4343
	// owned は、期待どおり所有者を変えたパスを、home からの相対パスで並べて返す。
	owned := func(t *testing.T, home string) []string {
		t.Helper()
		var out []string
		err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid == uid && st.Gid == gid {
				rel, err := filepath.Rel(home, p)
				if err != nil {
					return err
				}
				out = append(out, rel)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("所有者を調べられなかった: %v", err)
		}
		return out
	}
	// home は .cache/mounted/host、.cache/other、.netrc（mount したファイル）、z を持つ。
	// .netrc より後ろに z を置き、mount したファイルで残りを飛ばさないことを確かめる。
	newHome := func(t *testing.T) string {
		t.Helper()
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".cache", "mounted"), 0o700); err != nil {
			t.Fatalf("ディレクトリを作れなかった: %v", err)
		}
		for _, f := range []string{".cache/mounted/host", ".cache/other", ".netrc", "z"} {
			if err := os.WriteFile(filepath.Join(home, f), nil, 0o600); err != nil {
				t.Fatalf("ファイルを作れなかった: %v", err)
			}
		}
		return home
	}
	t.Run("途中のディレクトリと前回のファイル", func(t *testing.T) {
		home := newHome(t)
		mounts := map[string]bool{filepath.Join(home, ".cache/mounted"): true, filepath.Join(home, ".netrc"): true}
		if err := chownHome(home, uid, gid, mounts); err != nil {
			t.Fatalf("chownHome が失敗した: %v", err)
		}
		if got, want := owned(t, home), []string{".", ".cache", ".cache/other", "z"}; !reflect.DeepEqual(got, want) {
			t.Errorf("所有者を変えたパスが %v、期待値は %v", got, want)
		}
	})
	// home 自身に mount した場合は、ホストのファイルである中身を変えない。
	t.Run("home が mount の位置である", func(t *testing.T) {
		home := newHome(t)
		if err := chownHome(home, uid, gid, map[string]bool{home: true}); err != nil {
			t.Fatalf("chownHome が失敗した: %v", err)
		}
		if got, want := owned(t, home), []string{"."}; !reflect.DeepEqual(got, want) {
			t.Errorf("所有者を変えたパスが %v、期待値は %v", got, want)
		}
	})
}
