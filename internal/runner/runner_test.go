package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/Yasushi/ocicompose/internal/rootfs"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// TestParseRunArgs は、run の引数の解析を確かめる。
func TestParseRunArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want runOptions
	}{
		// フラグがなければ、準備完了を待ち、待つ時間は既定の 3 分になる。
		{name: "フラグなし", args: []string{"--", "ls", "-la"}, want: runOptions{timeout: spec.DefaultReadyTimeout, cmd: []string{"ls", "-la"}}},
		// -- がなくても、最初のフラグでない引数からをコマンドとする。コマンドのフラグ -la は run のフラグとして扱わない。
		{name: "-- なし", args: []string{"ls", "-la"}, want: runOptions{timeout: spec.DefaultReadyTimeout, cmd: []string{"ls", "-la"}}},
		{name: "--no-wait", args: []string{"--no-wait", "--", "true"}, want: runOptions{noWait: true, timeout: spec.DefaultReadyTimeout, cmd: []string{"true"}}},
		// --timeout と -timeout のどちらも受け付ける。
		{name: "--timeout", args: []string{"--timeout", "1m", "--", "true"}, want: runOptions{timeout: time.Minute, cmd: []string{"true"}}},
		{name: "-timeout", args: []string{"-timeout", "1m", "--", "true"}, want: runOptions{timeout: time.Minute, cmd: []string{"true"}}},
		// -- の後のフラグの形の引数は、コマンドの一部になる。
		{name: "-- の後のフラグ", args: []string{"--", "--no-wait"}, want: runOptions{timeout: spec.DefaultReadyTimeout, cmd: []string{"--no-wait"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRunArgs(tt.args)
			if err != nil {
				t.Fatalf("解析に失敗した: %v", err)
			}
			if got.noWait != tt.want.noWait || got.timeout != tt.want.timeout || !slices.Equal(got.cmd, tt.want.cmd) {
				t.Errorf("解析の結果が期待と異なる: got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestParseRunArgsError は、run の引数の誤りが errUsage になることを確かめる。
func TestParseRunArgsError(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "引数なし", args: nil},
		{name: "-- の後にコマンドなし", args: []string{"--"}},
		{name: "フラグだけでコマンドなし", args: []string{"--no-wait"}},
		{name: "解析できない --timeout", args: []string{"--timeout", "soon", "--", "true"}},
		{name: "0s の --timeout", args: []string{"--timeout", "0s", "--", "true"}},
		{name: "負の --timeout", args: []string{"--timeout", "-1s", "--", "true"}},
		{name: "未知のフラグ", args: []string{"--nope", "--", "true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseRunArgs(tt.args)
			if !errors.Is(err, errUsage) {
				t.Errorf("errUsage を期待したが、%v が返った", err)
			}
		})
	}
}

// TestParseWaitArgs は、wait の引数の解析と、その誤りが errUsage になることを確かめる。
func TestParseWaitArgs(t *testing.T) {
	got, err := parseWaitArgs(nil)
	if err != nil {
		t.Fatalf("引数なしの解析に失敗した: %v", err)
	}
	if got.timeout != spec.DefaultReadyTimeout {
		t.Errorf("既定の待つ時間が期待と異なる: got %s, want %s", got.timeout, spec.DefaultReadyTimeout)
	}
	got, err = parseWaitArgs([]string{"--timeout", "5s"})
	if err != nil {
		t.Fatalf("--timeout の解析に失敗した: %v", err)
	}
	if got.timeout != 5*time.Second {
		t.Errorf("待つ時間が期待と異なる: got %s, want %s", got.timeout, 5*time.Second)
	}

	for _, args := range [][]string{
		// フラグの後の余分な引数。
		{"extra"},
		{"--timeout", "5s", "extra"},
		// --timeout の誤り。
		{"--timeout", "soon"},
		{"--timeout", "0s"},
		{"--timeout", "-5s"},
	} {
		if _, err := parseWaitArgs(args); !errors.Is(err, errUsage) {
			t.Errorf("%q: errUsage を期待したが、%v が返った", args, err)
		}
	}
}

// TestShortDuration は、使い方に書く待つ時間から、末尾の 0 の分と 0 の秒だけを除くことを確かめる。
// 除いた結果を time.ParseDuration で解析すると、元の値に戻ることも確かめる。
func TestShortDuration(t *testing.T) {
	tests := []struct {
		name string
		d    time.Duration
		want string
	}{
		{name: "分だけ", d: 3 * time.Minute, want: "3m"},
		// 10m の 0 を、0 の分と取り違えて除かない。
		{name: "10 分", d: 10 * time.Minute, want: "10m"},
		{name: "時間だけ", d: time.Hour, want: "1h"},
		{name: "時間と分", d: 90 * time.Minute, want: "1h30m"},
		// 秒が 0 でなければ、何も除かない。
		{name: "分と秒", d: 90 * time.Second, want: "1m30s"},
		{name: "秒だけ", d: 30 * time.Second, want: "30s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shortDuration(tt.d)
			if got != tt.want {
				t.Errorf("表記が %q、期待値は %q", got, tt.want)
			}
			back, err := time.ParseDuration(got)
			if err != nil {
				t.Fatalf("%q の解析に失敗した: %v", got, err)
			}
			if back != tt.d {
				t.Errorf("%q を解析した値が %s、期待値は %s", got, back, tt.d)
			}
		})
	}
}

// TestUsage は、run と wait の使い方に、--timeout の既定値が利用者の書く形で入ることを確かめる。
// 既定値は spec.DefaultReadyTimeout から組み立てるので、docs/design.md のサブコマンドの一覧に書いた 3m と一致することを確かめる。
func TestUsage(t *testing.T) {
	if want := "usage: ocicompose run [--no-wait] [--timeout 3m] -- cmd..."; runUsage != want {
		t.Errorf("run の使い方が %q、期待値は %q", runUsage, want)
	}
	if want := "usage: ocicompose wait [--timeout 3m]"; waitUsage != want {
		t.Errorf("wait の使い方が %q、期待値は %q", waitUsage, want)
	}
}

// TestParseExecArgs は、exec の引数の解析と、引数が 2 つ未満のときに errUsage になることを確かめる。
func TestParseExecArgs(t *testing.T) {
	// コマンドのフラグの形の引数も、そのままコマンドの一部になる。
	got, err := parseExecArgs([]string{"db", "ls", "-la"})
	if err != nil {
		t.Fatalf("解析に失敗した: %v", err)
	}
	if got.service != "db" || !slices.Equal(got.cmd, []string{"ls", "-la"}) {
		t.Errorf("解析の結果が期待と異なる: %+v", got)
	}

	for _, args := range [][]string{nil, {"db"}} {
		if _, err := parseExecArgs(args); !errors.Is(err, errUsage) {
			t.Errorf("%q: errUsage を期待したが、%v が返った", args, err)
		}
	}
}

// TestWaitReadyExists は、ファイルが最初からあれば、待たずに返ることを確かめる。
func TestWaitReadyExists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("ファイルの作成に失敗した: %v", err)
	}
	// 確認の間隔を長くしても、最初の確認は待たずに行うので、すぐに返る。
	start := time.Now()
	if err := waitReady(path, time.Minute, time.Minute); err != nil {
		t.Fatalf("準備完了を待つ処理が失敗した: %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("最初の確認の前に待った: %s", d)
	}
}

// TestWaitReadyCreated は、待っている間にファイルができれば返ることを確かめる。
func TestWaitReadyCreated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready")
	done := make(chan error, 1)
	go func() {
		done <- waitReady(path, time.Minute, 10*time.Millisecond)
	}()
	// ファイルがない状態で何回か確認させてから、ファイルを作る。
	time.Sleep(50 * time.Millisecond)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("ファイルの作成に失敗した: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("準備完了を待つ処理が失敗した: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("ファイルを作った後も準備完了を待つ処理が返らない")
	}
}

// TestWaitReadyTimeout は、待つ時間を超えたらエラーを返し、そのメッセージに待つ時間を含むことを確かめる。
func TestWaitReadyTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready")
	timeout := 50 * time.Millisecond
	start := time.Now()
	err := waitReady(path, timeout, 10*time.Millisecond)
	if err == nil {
		t.Fatal("ファイルがないのにエラーにならなかった")
	}
	if d := time.Since(start); d < timeout {
		t.Errorf("待つ時間より前に返った: %s", d)
	}
	if want := "services not ready after 50ms"; err.Error() != want {
		t.Errorf("エラーメッセージが期待と異なる: got %q, want %q", err.Error(), want)
	}
}

// TestWaitReadyStatError は、ない以外の理由でファイルの有無を確かめられなければ、待つ時間を使い切らずにそのエラーを返すことを確かめる。
// 通常のファイルの下のパスは ENOTDIR になり、root で実行しても確かめられる。
func TestWaitReadyStatError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatalf("ファイルの作成に失敗した: %v", err)
	}
	start := time.Now()
	err := waitReady(filepath.Join(file, "ready"), time.Minute, 10*time.Millisecond)
	if !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("エラーが %v、ENOTDIR を期待した", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("エラーを返すまでに待った: %s", d)
	}
}

// TestExitCode は、エラーから終了コードを決める規則を確かめる。
func TestExitCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		// PATH の探索で見つからなかったコマンド。
		{name: "rootfs.ErrNotFound を包んだエラー", err: fmt.Errorf("lookup: %w", rootfs.ErrNotFound), want: ExitNotFound},
		// / を含むコマンド名で、exec の時点で見つからないと分かった場合。
		{name: "exec の ENOENT", err: &ExecError{Path: "./missing.sh", Err: syscall.ENOENT}, want: ExitNotFound},
		{name: "exec の EACCES", err: &ExecError{Path: "/bin/x", Err: syscall.EACCES}, want: ExitCannotExecute},
		{name: "exec の ENOEXEC", err: &ExecError{Path: "/bin/x", Err: syscall.ENOEXEC}, want: ExitCannotExecute},
		// exec 以外の処理の ENOENT（services.json がないなど）は、コマンドが見つからないことを表さない。
		{name: "exec 以外の ENOENT", err: &os.PathError{Op: "open", Path: spec.SpecPath, Err: syscall.ENOENT}, want: ExitCannotExecute},
		{name: "そのほかのエラー", err: errors.New("set uid 1000: operation not permitted"), want: ExitCannotExecute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exitCode(tt.err); got != tt.want {
				t.Errorf("終了コードが %d、期待値は %d", got, tt.want)
			}
		})
	}
}

// TestReplaceHome は、HOME の置き換えの規則を確かめる。
func TestReplaceHome(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		uid  uint32
		home string
		want []string
	}{
		// uid 0 では、ホームディレクトリがあっても HOME を変えない。
		{name: "uid 0", env: []string{"PATH=/bin", "HOME=/root"}, uid: 0, home: "/root2", want: []string{"PATH=/bin", "HOME=/root"}},
		// uid 0 以外で、ホームディレクトリがあれば HOME を置き換える。位置は変えない。
		{name: "uid 0 以外で HOME あり", env: []string{"HOME=/root", "PATH=/bin"}, uid: 1000, home: "/home/app", want: []string{"HOME=/home/app", "PATH=/bin"}},
		// HOME がなければ、末尾に加える。
		{name: "uid 0 以外で HOME なし", env: []string{"PATH=/bin"}, uid: 1000, home: "/home/app", want: []string{"PATH=/bin", "HOME=/home/app"}},
		// ホームディレクトリが空（/etc/passwd にない数値の uid）なら、HOME を変えない。
		{name: "ホームディレクトリなしで HOME あり", env: []string{"HOME=/root"}, uid: 1000, home: "", want: []string{"HOME=/root"}},
		{name: "ホームディレクトリなしで HOME なし", env: []string{"PATH=/bin"}, uid: 1000, home: "", want: []string{"PATH=/bin"}},
		// HOME が複数あれば、最初のものを置き換え、残りを除く。
		{name: "HOME が複数", env: []string{"HOME=/a", "PATH=/bin", "HOME=/b"}, uid: 1000, home: "/home/app", want: []string{"HOME=/home/app", "PATH=/bin"}},
		// HOMEDIR のように HOME で始まる別の変数は置き換えない。
		{name: "HOME で始まる別の変数", env: []string{"HOMEDIR=/x"}, uid: 1000, home: "/home/app", want: []string{"HOMEDIR=/x", "HOME=/home/app"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := slices.Clone(tt.env)
			got := replaceHome(tt.env, tt.uid, tt.home)
			if !slices.Equal(got, tt.want) {
				t.Errorf("置き換えた環境変数が期待と異なる: got %q, want %q", got, tt.want)
			}
			if !slices.Equal(tt.env, orig) {
				t.Errorf("引数の環境変数が書き換わった: got %q, want %q", tt.env, orig)
			}
		})
	}
}

// TestFindService は、名前が一致するサービスを返し、存在しないサービスでは false を返すことを確かめる。
func TestFindService(t *testing.T) {
	s := &spec.Spec{Services: []spec.Service{
		{Name: "db", Root: "/svc/db"},
		{Name: "cache", Root: "/svc/cache"},
	}}
	svc, ok := findService(s, "cache")
	if !ok {
		t.Fatal("存在するサービスが見つからなかった")
	}
	if svc.Root != "/svc/cache" {
		t.Errorf("見つかったサービスが期待と異なる: %+v", svc)
	}
	if _, ok := findService(s, "web"); ok {
		t.Error("存在しないサービスが見つかった")
	}
}

// TestExecEnv は、exec がサービスのコマンドに渡す環境変数を、init が書いたファイルの有無と services.json の値から選ぶ規則を確かめる。
func TestExecEnv(t *testing.T) {
	// readErr は、ファイルがあるのに読めない場合のエラーである。fs.ErrNotExist を包まない。
	readErr := errors.New("decode service env: invalid")
	notExist := fmt.Errorf("read service env: %w", fs.ErrNotExist)
	cases := []struct {
		name    string
		svc     spec.Service
		fileEnv []string
		fileErr error
		want    []string
		// wantErr は、エラーになるべきかどうかである。
		wantErr bool
	}{
		{
			// ファイルがあれば、起動時の値を適用したその値を使う。services.json の Env は使わない。
			name:    "ファイルがある",
			svc:     spec.Service{Name: "db", Env: []string{"PW=image"}, RuntimeEnv: []string{"PW"}},
			fileEnv: []string{"PW=secret"},
			want:    []string{"PW=secret"},
		},
		{
			// 値なしの変数がないサービスは、ファイルがなくても services.json の Env がサービスと同じ値になる。
			name:    "ファイルがなく RuntimeEnv が空である",
			svc:     spec.Service{Name: "db", Env: []string{"PATH=/bin"}},
			fileErr: notExist,
			want:    []string{"PATH=/bin"},
		},
		{
			// 値なしの変数を欠いたままコマンドを実行しないように、エラーにする。
			name:    "ファイルがなく RuntimeEnv が空でない",
			svc:     spec.Service{Name: "db", Env: []string{"PATH=/bin"}, RuntimeEnv: []string{"PW"}},
			fileErr: notExist,
			wantErr: true,
		},
		{
			// ファイルが壊れている場合は、RuntimeEnv が空でも services.json の Env に切り替えず、エラーにする。
			name:    "ファイルがあるのに読めない",
			svc:     spec.Service{Name: "db", Env: []string{"PATH=/bin"}},
			fileErr: readErr,
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := execEnv(&tc.svc, tc.fileEnv, tc.fileErr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("エラーを期待したが、%q が返った", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("execEnv が失敗した: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("環境変数が %q、期待値は %q", got, tc.want)
			}
		})
	}
}

// TestExecEnvMessage は、ファイルがなく RuntimeEnv が空でない場合のエラーのメッセージに、サービス名と原因が含まれることを確かめる。
// 利用者が、init の起動前に exec を実行したことをメッセージから判別できるようにするためである。
func TestExecEnvMessage(t *testing.T) {
	svc := spec.Service{Name: "db", RuntimeEnv: []string{"PW"}}
	_, err := execEnv(&svc, nil, fmt.Errorf("read service env: %w", fs.ErrNotExist))
	if err == nil {
		t.Fatal("エラーを期待したが、エラーにならなかった")
	}
	if want := "environment of service db is not prepared by init"; err.Error() != want {
		t.Errorf("メッセージが %q、期待値は %q", err.Error(), want)
	}
}

// TestLoadRunnerUserNotPrepared は、runner.json がない場合のメッセージと終了コードを確かめる。
// init が書く前に run --no-wait を呼んだ場合にあたる。コマンドが見つからない場合の 127 とは区別し、126 で終わる。
func TestLoadRunnerUserNotPrepared(t *testing.T) {
	p := filepath.Join(t.TempDir(), "runner.json")
	_, err := loadRunnerUser(p)
	if err == nil {
		t.Fatal("エラーを期待したが、エラーにならなかった")
	}
	if want := "test command user is not prepared by init (" + p + " not found)"; err.Error() != want {
		t.Errorf("メッセージが %q、期待値は %q", err.Error(), want)
	}
	if got := exitCode(err); got != ExitCannotExecute {
		t.Errorf("終了コードが %d、期待値は %d", got, ExitCannotExecute)
	}
}

// TestLoadRunnerUser は、runner.json があれば、init が書いた値をそのまま返すことを確かめる。
func TestLoadRunnerUser(t *testing.T) {
	p := filepath.Join(t.TempDir(), "runner.json")
	want := spec.RunnerUser{Source: spec.RunnerSourceImage, Spec: "runner", UID: 1000, GID: 1000, Groups: []uint32{999}, Name: "runner", Home: "/home/runner"}
	if err := spec.WriteRunnerUser(p, want); err != nil {
		t.Fatalf("runner.json を書けなかった: %v", err)
	}
	got, err := loadRunnerUser(p)
	if err != nil {
		t.Fatalf("loadRunnerUser が失敗した: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("読んだ値が %#v、期待値は %#v", got, want)
	}
}

// TestIgnoredUserWarning は、OCICOMPOSE_USER が使われないことを警告する条件と文言を確かめる。
func TestIgnoredUserWarning(t *testing.T) {
	fromEnv := spec.RunnerUser{Source: spec.RunnerSourceEnv, Spec: "4242:4343", UID: 4242, GID: 4343}
	fromImage := spec.RunnerUser{Source: spec.RunnerSourceImage, Spec: "runner", UID: 1000, GID: 1000}
	tests := []struct {
		name string
		env  string
		user spec.RunnerUser
		want string
	}{
		// 環境変数がない場合と空文字列の場合は、どちらも空文字列として渡る。
		{name: "環境変数がないか空文字列である", env: "", user: fromEnv},
		// テストコマンドの run は、init が使った値をそのまま受け継ぐ。
		{name: "init が使った値と一致する", env: "4242:4343", user: fromEnv},
		{
			name: "init が使った値と異なる", env: "0", user: fromEnv,
			want: "OCICOMPOSE_USER=0 is ignored: the test command user is decided by init at startup (uid 4242, gid 4343)",
		},
		// 指定の文字列が同じでも、init は環境変数を使っていない。docker exec -e で初めて渡した場合にあたる。
		{
			name: "init がイメージの値を使った", env: "runner", user: fromImage,
			want: "OCICOMPOSE_USER=runner is ignored: the test command user is decided by init at startup (uid 1000, gid 1000)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ignoredUserWarning(tt.env, tt.user); got != tt.want {
				t.Errorf("警告が %q、期待値は %q", got, tt.want)
			}
		})
	}
}
