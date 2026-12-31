package supervisor

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// TestParseArgs は、init の引数から先頭の -- を 1 つだけ取り除いてテストコマンドを取り出すことを確かめる。
func TestParseArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want []string
	}{
		// 引数がなければ、テストコマンドはない。
		{name: "引数なし", args: nil, want: nil},
		// -- だけなら、テストコマンドはない。
		{name: "-- だけ", args: []string{"--"}, want: nil},
		// 先頭の -- を取り除き、残りをテストコマンドとする。
		{name: "-- の後にコマンド", args: []string{"--", "./it.sh", "-v"}, want: []string{"./it.sh", "-v"}},
		// -- がなくても、すべてをテストコマンドとする。init はオプションを受け付けない。
		{name: "-- なし", args: []string{"./it.sh", "-v"}, want: []string{"./it.sh", "-v"}},
		// 取り除く -- は 1 つだけで、2 つ目の -- はテストコマンドの一部である。
		{name: "-- が 2 つ", args: []string{"--", "--", "x"}, want: []string{"--", "x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseArgs(tc.args)
			if !slices.Equal(got, tc.want) {
				t.Errorf("テストコマンドが %q、期待値は %q", got, tc.want)
			}
		})
	}
}

// TestParseReadyTimeout は、OCICOMPOSE_READY_TIMEOUT の値から準備完了を待つ時間を決める規則を確かめる。
func TestParseReadyTimeout(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    time.Duration
		wantErr bool
	}{
		// 未設定は os.Getenv が空文字列を返すので、空文字列と同じく既定の 180 秒になる。
		{name: "空文字列", value: "", want: 180 * time.Second},
		// time.ParseDuration の形式で指定できる。
		{name: "3m", value: "3m", want: 3 * time.Minute},
		{name: "5s", value: "5s", want: 5 * time.Second},
		// 解析できない値は誤りである。単位のない数も time.ParseDuration は受け付けない。
		{name: "解析できない値", value: "soon", wantErr: true},
		{name: "単位のない数", value: "180", wantErr: true},
		// 0 と負の値は、待たずに失敗することになるので誤りである。
		{name: "0s", value: "0s", wantErr: true},
		{name: "負の値", value: "-1s", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseReadyTimeout(tc.value)
			if tc.wantErr {
				if !errors.Is(err, errUsage) {
					t.Fatalf("errUsage を包んだエラーを期待したが、%v が返った", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("予期しないエラー: %v", err)
			}
			if got != tc.want {
				t.Errorf("待ち時間が %s、期待値は %s", got, tc.want)
			}
		})
	}
}

// TestRunReadyTimeoutError は、OCICOMPOSE_READY_TIMEOUT の誤りで、OS に関係なく終了コード 2 になることを確かめる。
// 誤りは services.json を読む前に検出するので、統合イメージの外でも確かめられる。
func TestRunReadyTimeoutError(t *testing.T) {
	t.Setenv(ReadyTimeoutEnv, "0s")
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--"}, &stdout, &stderr)
	if code != ExitUsage {
		t.Errorf("終了コードが %d、期待値は %d", code, ExitUsage)
	}
	if !strings.HasPrefix(stderr.String(), logPrefix) || !strings.Contains(stderr.String(), ReadyTimeoutEnv) {
		t.Errorf("ログに接頭辞と環境変数の名前が含まれていない: %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("標準出力が空であることを期待したが、%q が出力された", stdout.String())
	}
}

// TestParseStopTimeout は、OCICOMPOSE_STOP_TIMEOUT の値から、SIGKILL に切り替えるまでの待ち時間を決める規則を確かめる。
// 規則は OCICOMPOSE_READY_TIMEOUT と同じで、既定値だけが違う。
func TestParseStopTimeout(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    time.Duration
		wantErr bool
	}{
		// 未設定は os.Getenv が空文字列を返すので、空文字列と同じく既定の 8 秒になる。docker stop の猶予 10 秒より短い。
		{name: "空文字列", value: "", want: 8 * time.Second},
		// time.ParseDuration の形式で指定できる。1 秒未満も指定できる。
		{name: "8s", value: "8s", want: 8 * time.Second},
		{name: "500ms", value: "500ms", want: 500 * time.Millisecond},
		// 解析できない値は誤りである。単位のない数も time.ParseDuration は受け付けない。
		{name: "解析できない値", value: "abc", wantErr: true},
		{name: "単位のない数", value: "8", wantErr: true},
		// 0 と負の値は、SIGTERM の直後に SIGKILL を送ることになるので誤りである。
		{name: "0s", value: "0s", wantErr: true},
		{name: "負の値", value: "-1s", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseStopTimeout(tc.value)
			if tc.wantErr {
				if !errors.Is(err, errUsage) {
					t.Fatalf("errUsage を包んだエラーを期待したが、%v が返った", err)
				}
				if !strings.Contains(err.Error(), StopTimeoutEnv) {
					t.Errorf("エラーに環境変数の名前が含まれていない: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("予期しないエラー: %v", err)
			}
			if got != tc.want {
				t.Errorf("待ち時間が %s、期待値は %s", got, tc.want)
			}
		})
	}
}

// TestRunStopTimeoutError は、OCICOMPOSE_STOP_TIMEOUT の誤りで、OS に関係なく終了コード 2 になることを確かめる。
// 誤りはサービスを起動する前に検出するので、統合イメージの外でも確かめられる。
func TestRunStopTimeoutError(t *testing.T) {
	t.Setenv(ReadyTimeoutEnv, "")
	t.Setenv(StopTimeoutEnv, "soon")
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--"}, &stdout, &stderr)
	if code != ExitUsage {
		t.Errorf("終了コードが %d、期待値は %d", code, ExitUsage)
	}
	if !strings.HasPrefix(stderr.String(), logPrefix) || !strings.Contains(stderr.String(), StopTimeoutEnv) {
		t.Errorf("ログに接頭辞と環境変数の名前が含まれていない: %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("標準出力が空であることを期待したが、%q が出力された", stdout.String())
	}
}

// svc は、名前と依存だけを持つサービスを作る。テストの表を短く書くための補助である。
func svc(name string, deps map[string]spec.Condition) spec.Service {
	return spec.Service{Name: name, DependsOn: deps}
}

// TestCheckDeps は、依存の検査がサービス名の重複、依存先がない依存、循環する依存をエラーにすることを確かめる。
func TestCheckDeps(t *testing.T) {
	cases := []struct {
		name     string
		services []spec.Service
		wantErr  string // 空なら成功を期待する
	}{
		// 依存のないサービスと、正しい依存の連なりは通る。
		{
			name: "正しい依存",
			services: []spec.Service{
				svc("db", nil),
				svc("cache", nil),
				svc("app", map[string]spec.Condition{"db": spec.ConditionHealthy, "cache": spec.ConditionStarted}),
			},
		},
		// サービスがなくても通る。
		{name: "サービスなし", services: nil},
		// 依存先が存在しなければ、依存する側と依存先の名前を含むエラーにする。
		{
			name:     "依存先がない",
			services: []spec.Service{svc("app", map[string]spec.Condition{"db": spec.ConditionHealthy})},
			wantErr:  "service app depends on unknown service db",
		},
		// 自分自身への依存は循環である。
		{
			name:     "自己参照",
			services: []spec.Service{svc("a", map[string]spec.Condition{"a": spec.ConditionStarted})},
			wantErr:  "dependency cycle: a -> a",
		},
		// 3 つのサービスの循環は、services の順に深さ優先でたどった経路で示す。
		{
			name: "3 つのサービスの循環",
			services: []spec.Service{
				svc("a", map[string]spec.Condition{"b": spec.ConditionStarted}),
				svc("b", map[string]spec.Condition{"c": spec.ConditionHealthy}),
				svc("c", map[string]spec.Condition{"a": spec.ConditionStarted}),
			},
			wantErr: "dependency cycle: a -> b -> c -> a",
		},
		// 循環に入る前の経路は、エラーに含めない。
		{
			name: "循環の手前の経路",
			services: []spec.Service{
				svc("app", map[string]spec.Condition{"x": spec.ConditionStarted}),
				svc("x", map[string]spec.Condition{"y": spec.ConditionStarted}),
				svc("y", map[string]spec.Condition{"x": spec.ConditionStarted}),
			},
			wantErr: "dependency cycle: x -> y -> x",
		},
		// 同じ名前のサービスが 2 つあると、状態を名前で引けないので誤りにする。
		{
			name:     "サービス名の重複",
			services: []spec.Service{svc("db", nil), svc("db", nil)},
			wantErr:  "duplicate service name db",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkDeps(tc.services)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("予期しないエラー: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("エラーが %v、期待値は %q", err, tc.wantErr)
			}
		})
	}
}

// set は、名前の並びから集合を作る。
func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// TestStartable は、起動済みと healthy の集合から、起動できるサービスを services の順に選ぶことを確かめる。
func TestStartable(t *testing.T) {
	services := []spec.Service{
		// web は、db の healthy と cache の起動の両方を待つ。複数の依存の例である。
		svc("web", map[string]spec.Condition{"db": spec.ConditionHealthy, "cache": spec.ConditionStarted}),
		// db は依存がない。
		svc("db", nil),
		// worker は cache の起動を待つ。service_started の依存の例である。
		svc("worker", map[string]spec.Condition{"cache": spec.ConditionStarted}),
		// cache は依存がない。
		svc("cache", nil),
		// migrate は db の healthy を待つ。service_healthy の依存の例である。
		svc("migrate", map[string]spec.Condition{"db": spec.ConditionHealthy}),
	}
	// 起動の進み方に沿って、起動済みと healthy の集合を順に変える。
	steps := []struct {
		name    string
		started map[string]bool
		healthy map[string]bool
		want    []string
	}{
		// 最初は依存のないサービスだけを、services の順に選ぶ。
		{name: "初期状態", started: set(), healthy: set(), want: []string{"db", "cache"}},
		// cache を起動すると、service_started で待つ worker を選ぶ。起動済みの db と cache は再び選ばない。
		// web は db の healthy も待つので、まだ選ばない。
		{name: "db と cache を起動", started: set("db", "cache"), healthy: set(), want: []string{"worker"}},
		// cache だけが healthy でも、web と migrate が待つのは db の healthy なので、何も選ばない。
		{name: "cache が healthy", started: set("db", "cache", "worker"), healthy: set("cache", "worker"), want: nil},
		// db が healthy になると、web と migrate を services の順に選ぶ。
		{name: "db が healthy", started: set("db", "cache", "worker"), healthy: set("db", "cache", "worker"), want: []string{"web", "migrate"}},
		// すべて起動済みなら、何も選ばない。
		{name: "すべて起動済み", started: set("web", "db", "worker", "cache", "migrate"), healthy: set("db", "cache"), want: nil},
	}
	for _, tc := range steps {
		t.Run(tc.name, func(t *testing.T) {
			got := startable(services, tc.started, tc.healthy)
			if !slices.Equal(got, tc.want) {
				t.Errorf("選んだサービスが %q、期待値は %q", got, tc.want)
			}
		})
	}
}

// TestStoppable は、動いているサービスの集合から、依存されていないサービスを services の順に選ぶことを確かめる。
// 停止の処理は、選んだサービスに SIGTERM を送り、サービスが終わるたびに選び直す。
func TestStoppable(t *testing.T) {
	cases := []struct {
		name     string
		services []spec.Service
		running  map[string]bool
		want     []string
	}{
		// 依存がなければ、動いているサービスをすべて services の順に選ぶ。
		{
			name:     "依存なし",
			services: []spec.Service{svc("db", nil), svc("cache", nil)},
			running:  set("db", "cache"),
			want:     []string{"db", "cache"},
		},
		// a が b に、b が c に依存するなら、依存の末端の a だけを選ぶ。
		{
			name: "一直線の依存",
			services: []spec.Service{
				svc("c", nil),
				svc("b", map[string]spec.Condition{"c": spec.ConditionStarted}),
				svc("a", map[string]spec.Condition{"b": spec.ConditionHealthy}),
			},
			running: set("a", "b", "c"),
			want:    []string{"a"},
		},
		// a が止まると、a に依存されていた b を選ぶ。c は b に依存されているので、まだ選ばない。
		{
			name: "依存する側が止まった",
			services: []spec.Service{
				svc("c", nil),
				svc("b", map[string]spec.Condition{"c": spec.ConditionStarted}),
				svc("a", map[string]spec.Condition{"b": spec.ConditionHealthy}),
			},
			running: set("b", "c"),
			want:    []string{"b"},
		},
		// 菱形の依存では、top が止まるまで left と right を、left と right が両方止まるまで bottom を選ばない。
		{
			name: "菱形の依存",
			services: []spec.Service{
				svc("bottom", nil),
				svc("left", map[string]spec.Condition{"bottom": spec.ConditionStarted}),
				svc("right", map[string]spec.Condition{"bottom": spec.ConditionHealthy}),
				svc("top", map[string]spec.Condition{"left": spec.ConditionStarted, "right": spec.ConditionStarted}),
			},
			running: set("bottom", "left", "right", "top"),
			want:    []string{"top"},
		},
		// top が止まると、left と right を services の順に選ぶ。bottom は両方に依存されているので、まだ選ばない。
		{
			name: "菱形の依存で頂点が止まった",
			services: []spec.Service{
				svc("bottom", nil),
				svc("left", map[string]spec.Condition{"bottom": spec.ConditionStarted}),
				svc("right", map[string]spec.Condition{"bottom": spec.ConditionHealthy}),
				svc("top", map[string]spec.Condition{"left": spec.ConditionStarted, "right": spec.ConditionStarted}),
			},
			running: set("bottom", "left", "right"),
			want:    []string{"left", "right"},
		},
		// right だけが残っていても、left が止まっていれば bottom は right にだけ依存されているので、まだ選ばない。
		{
			name: "菱形の依存で片方が残っている",
			services: []spec.Service{
				svc("bottom", nil),
				svc("left", map[string]spec.Condition{"bottom": spec.ConditionStarted}),
				svc("right", map[string]spec.Condition{"bottom": spec.ConditionHealthy}),
				svc("top", map[string]spec.Condition{"left": spec.ConditionStarted, "right": spec.ConditionStarted}),
			},
			running: set("bottom", "right"),
			want:    []string{"right"},
		},
		// 依存する側が起動していなければ（running に含まれなければ）、依存される側を止めるのを待たない。
		{
			name: "依存する側が起動していない",
			services: []spec.Service{
				svc("db", nil),
				svc("web", map[string]spec.Condition{"db": spec.ConditionHealthy}),
			},
			running: set("db"),
			want:    []string{"db"},
		},
		// 動いているサービスがなければ、何も選ばない。
		{
			name:     "running が空",
			services: []spec.Service{svc("db", nil), svc("web", map[string]spec.Condition{"db": spec.ConditionStarted})},
			running:  set(),
			want:     nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stoppable(tc.services, tc.running)
			if !slices.Equal(got, tc.want) {
				t.Errorf("選んだサービスが %q、期待値は %q", got, tc.want)
			}
		})
	}
}

// TestHosts は、コンテナの /etc/hosts に追記する内容と、サービスの rootfs の /etc/hosts の内容を確かめる。
func TestHosts(t *testing.T) {
	// 行に並べるサービス名は、services.json の順である。
	names := serviceNames([]spec.Service{svc("db", nil), svc("cache", nil)})
	if !slices.Equal(names, []string{"db", "cache"}) {
		t.Fatalf("サービス名の並びが %q", names)
	}
	line := containerHostsLine(names)
	if line != "127.0.0.1\tdb cache" {
		t.Errorf("コンテナの /etc/hosts に追記する行が %q", line)
	}
	if got := containerHostsLine(nil); got != "" {
		t.Errorf("サービスがないときの行が %q、空文字列を期待した", got)
	}

	cases := []struct {
		name    string
		current string
		want    string
	}{
		// Docker が書いた /etc/hosts の末尾に、1 行を追記する。
		{name: "追記する", current: "127.0.0.1\tlocalhost\n172.17.0.2\tabc\n", want: "127.0.0.1\tdb cache\n"},
		// 末尾に改行がなければ、先に改行を書く。
		{name: "末尾に改行がない", current: "127.0.0.1\tlocalhost", want: "\n127.0.0.1\tdb cache\n"},
		// 空のファイルには、その行だけを書く。
		{name: "空のファイル", current: "", want: "127.0.0.1\tdb cache\n"},
		// 同じ行がすでにあれば、追記しない。docker restart で init が再び動いた場合である。
		{name: "同じ行がある", current: "127.0.0.1\tlocalhost\n127.0.0.1\tdb cache\n", want: ""},
		// 最後の行が改行なしで同じ行でも、追記しない。
		{name: "改行のない同じ行がある", current: "127.0.0.1\tlocalhost\n127.0.0.1\tdb cache", want: ""},
		// サービス名の一部だけが一致する行は、同じ行ではない。
		{name: "一部だけ一致する行", current: "127.0.0.1\tdb\n", want: "127.0.0.1\tdb cache\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hostsAppendix([]byte(tc.current), line); got != tc.want {
				t.Errorf("追記する内容が %q、期待値は %q", got, tc.want)
			}
		})
	}

	want := "127.0.0.1\tlocalhost db cache\n::1\tlocalhost ip6-localhost ip6-loopback\n"
	if got := serviceHosts(names); got != want {
		t.Errorf("サービスの /etc/hosts が %q、期待値は %q", got, want)
	}
}

// TestStatusExitCode は、プロセスの終了ステータスから終了コードへの変換を確かめる。
// WaitStatus の値は、Linux と macOS で共通の表現（終了コードは 8 ビット左にずらした値、シグナルは下位 7 ビット）で作る。
func TestStatusExitCode(t *testing.T) {
	cases := []struct {
		name string
		ws   syscall.WaitStatus
		want int
	}{
		// 通常の終了は、その終了コードを返す。
		{name: "終了コード 0", ws: syscall.WaitStatus(0), want: 0},
		{name: "終了コード 3", ws: syscall.WaitStatus(3 << 8), want: 3},
		{name: "終了コード 255", ws: syscall.WaitStatus(255 << 8), want: 255},
		// シグナルによる終了は、128 + シグナル番号を返す。
		{name: "SIGTERM", ws: syscall.WaitStatus(syscall.SIGTERM), want: 143},
		{name: "SIGKILL", ws: syscall.WaitStatus(syscall.SIGKILL), want: 137},
		// コアダンプのビットが立っていても、シグナル番号だけを使う。
		{name: "SIGSEGV でコアダンプ", ws: syscall.WaitStatus(0x80 | syscall.SIGSEGV), want: 128 + int(syscall.SIGSEGV)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statusExitCode(tc.ws); got != tc.want {
				t.Errorf("終了コードが %d、期待値は %d", got, tc.want)
			}
		})
	}
}

// TestStopExitCode は、SIGTERM か SIGINT で停止したときの終了コードを確かめる。
// テストコマンドを指定したかどうかだけで決まり、準備完了の前か、テストコマンドの実行中かには依らない。
func TestStopExitCode(t *testing.T) {
	cases := []struct {
		name       string
		hasCommand bool
		sig        syscall.Signal
		want       int
	}{
		// テストコマンドを指定していれば、準備完了の前でもテストコマンドの実行中でも、128 + シグナル番号を返す。
		// テストが終わっていないのに docker run が 0 で終わらないようにするためである。
		{name: "テストコマンドあり SIGTERM", hasCommand: true, sig: syscall.SIGTERM, want: 143},
		{name: "テストコマンドあり SIGINT", hasCommand: true, sig: syscall.SIGINT, want: 130},
		// テストコマンドを指定していなければ、docker stop は通常の終わり方なので 0 を返す。
		{name: "テストコマンドなし SIGTERM", hasCommand: false, sig: syscall.SIGTERM, want: 0},
		{name: "テストコマンドなし SIGINT", hasCommand: false, sig: syscall.SIGINT, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stopExitCode(tc.hasCommand, tc.sig); got != tc.want {
				t.Errorf("終了コードが %d、期待値は %d", got, tc.want)
			}
		})
	}
}

// TestSignalName は、停止のログに出すシグナルの名前を確かめる。
func TestSignalName(t *testing.T) {
	cases := map[syscall.Signal]string{
		syscall.SIGTERM: "SIGTERM",
		syscall.SIGINT:  "SIGINT",
		syscall.SIGHUP:  "signal 1", // 停止に使わないシグナルは番号で示す
	}
	for sig, want := range cases {
		if got := signalName(sig); got != want {
			t.Errorf("シグナル %d の名前が %q、期待値は %q", int(sig), got, want)
		}
	}
}

// TestOutputPrefix は、サービス名を 8 文字に左詰めした接頭辞を確かめる。
func TestOutputPrefix(t *testing.T) {
	cases := map[string]string{
		"db":         "db      | ",
		"12345678":   "12345678| ",
		"longername": "longername| ", // 8 文字より長い名前は切り詰めない
	}
	for name, want := range cases {
		if got := outputPrefix(name); got != want {
			t.Errorf("%s の接頭辞が %q、期待値は %q", name, got, want)
		}
	}
}

// recordingWriter は、Write の呼び出しごとに書かれた内容を記録する。
// 1 行が 1 回の Write で書かれることを確かめるために使う。
type recordingWriter struct {
	writes []string
}

// Write は、p を 1 回分の書き込みとして記録する。
func (w *recordingWriter) Write(p []byte) (int, error) {
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

// TestCopyLines は、サービスの出力の各行に接頭辞を付けて、1 行ずつ書くことを確かめる。
func TestCopyLines(t *testing.T) {
	const maxLen = 16 // bufio.Reader の最小の大きさ
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		// 複数行は、行ごとに接頭辞を付けて 1 回ずつ書く。
		{name: "複数行", input: "a\nbb\n", want: []string{"p| a\n", "p| bb\n"}},
		// 最後の行に改行がなければ、改行を補う。
		{name: "最後の行に改行がない", input: "a\nlast", want: []string{"p| a\n", "p| last\n"}},
		// 空の行も 1 行として書く。
		{name: "空の行", input: "\n", want: []string{"p| \n"}},
		// 入力が空なら、何も書かない。
		{name: "空の入力", input: "", want: nil},
		// maxLen バイトを超える行は、maxLen バイトごとに分けて別の行として書く。
		{
			name:  "長い行",
			input: strings.Repeat("x", 40) + "\n",
			want:  []string{"p| " + strings.Repeat("x", 16) + "\n", "p| " + strings.Repeat("x", 16) + "\n", "p| " + strings.Repeat("x", 8) + "\n"},
		},
		// 改行を含めて maxLen バイトの行は、分けずに書く。
		{
			name:  "改行を含めて maxLen バイトの行",
			input: strings.Repeat("y", 15) + "\n",
			want:  []string{"p| " + strings.Repeat("y", 15) + "\n"},
		},
		// 改行を除いて maxLen バイトの行は、maxLen バイトで分けた後に、残りの改行だけの空の行を書かない。
		{
			name:  "改行を除いて maxLen バイトの行",
			input: strings.Repeat("z", 16) + "\nnext\n",
			want:  []string{"p| " + strings.Repeat("z", 16) + "\n", "p| next\n"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var w recordingWriter
			var mu sync.Mutex
			if err := copyLines(&w, &mu, "p| ", strings.NewReader(tc.input), maxLen); err != nil {
				t.Fatalf("予期しないエラー: %v", err)
			}
			if !slices.Equal(w.writes, tc.want) {
				t.Errorf("書き込みが %q、期待値は %q", w.writes, tc.want)
			}
		})
	}
}

// TestWithHome は、サービスの環境変数に HOME がないときだけ、ユーザーのホームディレクトリを加えることを確かめる。
func TestWithHome(t *testing.T) {
	cases := []struct {
		name string
		env  []string
		home string
		want []string
	}{
		// HOME がなければ、末尾に加える。
		{name: "HOME がない", env: []string{"PATH=/bin"}, home: "/var/lib/mysql", want: []string{"PATH=/bin", "HOME=/var/lib/mysql"}},
		// HOME があれば、イメージか compose の値を優先して変えない。
		{name: "HOME がある", env: []string{"HOME=/data"}, home: "/root", want: []string{"HOME=/data"}},
		// ホームディレクトリが空なら、加えない。
		{name: "ホームディレクトリが空", env: []string{"PATH=/bin"}, home: "", want: []string{"PATH=/bin"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := withHome(tc.env, tc.home); !slices.Equal(got, tc.want) {
				t.Errorf("環境変数が %q、期待値は %q", got, tc.want)
			}
		})
	}
}

// TestApplyRuntimeEnv は、サービスの環境変数に、起動時のコンテナの環境変数のうち値なしの変数（runtimeEnv）を適用する規則を確かめる。
// 規則は docs/design.md の「起動時の環境変数」に従う。
func TestApplyRuntimeEnv(t *testing.T) {
	cases := []struct {
		name       string
		env        []string
		runtimeEnv []string
		container  []string
		want       []string
		wantSet    []string
		wantUnset  []string
	}{
		{
			// 値なしの変数がなければ、コンテナの環境変数を何も加えない。
			// runner イメージの PATH などをまとめてサービスに渡さないためである。
			name:      "値なしの変数がない",
			env:       []string{"PATH=/usr/bin"},
			container: []string{"PATH=/runner/bin", "PW=secret"},
			want:      []string{"PATH=/usr/bin"},
		},
		{
			// 定義されている変数は、env にない名前なら末尾に加える。名前が runtimeEnv にない変数（PATH）は加えない。
			name:       "定義されている変数を末尾に加える",
			env:        []string{"PATH=/usr/bin"},
			runtimeEnv: []string{"PW"},
			container:  []string{"PATH=/runner/bin", "PW=secret"},
			want:       []string{"PATH=/usr/bin", "PW=secret"},
			wantSet:    []string{"PW"},
		},
		{
			// 空文字列の値も定義されている変数として扱う。docker run -e PW= で空文字列を渡せるようにするためである。
			name:       "空文字列で定義されている変数",
			env:        []string{"PW=image"},
			runtimeEnv: []string{"PW"},
			container:  []string{"PW="},
			want:       []string{"PW="},
			wantSet:    []string{"PW"},
		},
		{
			// 定義されていない変数は加えず、env（イメージの ENV）の値を残す。
			name:       "定義されていない変数",
			env:        []string{"PATH=/usr/bin", "PW=image"},
			runtimeEnv: []string{"PW", "TOKEN"},
			container:  []string{"PATH=/runner/bin"},
			want:       []string{"PATH=/usr/bin", "PW=image"},
			wantUnset:  []string{"PW", "TOKEN"},
		},
		{
			// env に同じ名前があれば、その位置で値を置き換える。同じ名前が複数あれば、最後のものを置き換える。
			// build がイメージの ENV に compose の変数を重ねるときと同じ規則である。
			name:       "env の値の置き換え",
			env:        []string{"A=1", "PW=first", "B=2", "PW=last"},
			runtimeEnv: []string{"PW"},
			container:  []string{"PW=secret"},
			want:       []string{"A=1", "PW=first", "B=2", "PW=secret"},
			wantSet:    []string{"PW"},
		},
		{
			// コンテナの環境変数に同じ名前が複数あれば、spec.LookupEnv と同じく最初のものを使う。
			name:       "コンテナの環境変数の名前の重複",
			runtimeEnv: []string{"PW"},
			container:  []string{"PW=first", "PW=second"},
			want:       []string{"PW=first"},
			wantSet:    []string{"PW"},
		},
		{
			// set と unset は runtimeEnv の順に並ぶ。値は = を含んでいてもそのまま渡す。
			name:       "定義されている変数と定義されていない変数の混在",
			env:        []string{"B=image"},
			runtimeEnv: []string{"C", "B", "A"},
			container:  []string{"A=x=y", "B=b"},
			want:       []string{"B=b", "A=x=y"},
			wantSet:    []string{"B", "A"},
			wantUnset:  []string{"C"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := slices.Clone(tc.env)
			got, set, unset := applyRuntimeEnv(tc.env, tc.runtimeEnv, tc.container)
			if !slices.Equal(got, tc.want) {
				t.Errorf("環境変数が %q、期待値は %q", got, tc.want)
			}
			if !slices.Equal(set, tc.wantSet) {
				t.Errorf("定義されていた変数の名前が %q、期待値は %q", set, tc.wantSet)
			}
			if !slices.Equal(unset, tc.wantUnset) {
				t.Errorf("定義されていなかった変数の名前が %q、期待値は %q", unset, tc.wantUnset)
			}
			// services.json から読んだ Env は、ほかのサービスやファイルの書き出しと共有しうるので、書き換えない。
			if !slices.Equal(tc.env, orig) {
				t.Errorf("引数の env が %q に書き換えられた、元の値は %q", tc.env, orig)
			}
		})
	}
}

// TestMountHint は、mount の失敗の errno から、docker run に付けるオプションの案内を決めることを確かめる。
func TestMountHint(t *testing.T) {
	// EPERM はケーパビリティの不足なので、セキュリティモジュール向けのオプションは案内しない。
	eperm := mountHint(syscall.EPERM)
	if !strings.Contains(eperm, "--cap-add SYS_ADMIN") {
		t.Errorf("EPERM の案内が %q、--cap-add SYS_ADMIN を含むことを期待した", eperm)
	}
	// EACCES は AppArmor と SELinux のどちらの拒否でも返るので、両方のオプションを案内する。
	eacces := mountHint(syscall.EACCES)
	for _, opt := range []string{"--security-opt apparmor=unconfined", "--security-opt label=disable"} {
		if !strings.Contains(eacces, opt) {
			t.Errorf("EACCES の案内が %q、%s を含むことを期待した", eacces, opt)
		}
		if strings.Contains(eperm, opt) {
			t.Errorf("EPERM の案内が %q、%s を含まないことを期待した", eperm, opt)
		}
	}
	// そのほかの errno には、案内できるオプションがない。
	if got := mountHint(syscall.ENOENT); got != "" {
		t.Errorf("ENOENT の案内が %q、空文字列を期待した", got)
	}
}

// TestEnsureDir は、rootfs の中のディレクトリを、シンボリックリンクで rootfs の外に出ずに用意することを確かめる。
// 場面ごとに新しい rootfs を使い、ほかの場面で作ったものに影響されないようにする。
func TestEnsureDir(t *testing.T) {
	t.Run("存在しないディレクトリを作る", func(t *testing.T) {
		root := t.TempDir()
		// umask に関係なく指定の権限にする。
		host, err := ensureDir(root, "/tmp", fs.ModeSticky|0o777)
		if err != nil {
			t.Fatalf("ディレクトリの用意に失敗した: %v", err)
		}
		if host != filepath.Join(root, "tmp") {
			t.Errorf("返したパスが %s、期待値は %s", host, filepath.Join(root, "tmp"))
		}
		fi, err := os.Stat(host)
		if err != nil {
			t.Fatalf("作ったディレクトリの情報を取れなかった: %v", err)
		}
		if fi.Mode()&(fs.ModeSticky|fs.ModePerm) != fs.ModeSticky|0o777 {
			t.Errorf("権限が %s、1777 を期待した", fi.Mode())
		}
	})

	t.Run("既存のディレクトリをそのまま使う", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "tmp"), 0o750); err != nil {
			t.Fatalf("既存のディレクトリの作成に失敗した: %v", err)
		}
		host, err := ensureDir(root, "/tmp", 0o755)
		if err != nil {
			t.Fatalf("既存のディレクトリでエラーになった: %v", err)
		}
		if host != filepath.Join(root, "tmp") {
			t.Errorf("返したパスが %s、期待値は %s", host, filepath.Join(root, "tmp"))
		}
	})

	t.Run("親のシンボリックリンクを rootfs の中で解決する", func(t *testing.T) {
		root := t.TempDir()
		// 親のディレクトリが絶対パスのシンボリックリンクである。ホストの側でたどると、rootfs の外の /real に作ってしまう。
		if err := os.Mkdir(filepath.Join(root, "real"), 0o750); err != nil {
			t.Fatalf("リンク先のディレクトリの作成に失敗した: %v", err)
		}
		if err := os.Symlink("/real", filepath.Join(root, "link")); err != nil {
			t.Fatalf("シンボリックリンクの作成に失敗した: %v", err)
		}
		host, err := ensureDir(root, "/link/sub", 0o755)
		if err != nil {
			t.Fatalf("ディレクトリの用意に失敗した: %v", err)
		}
		if host != filepath.Join(root, "real", "sub") {
			t.Errorf("返したパスが %s、親のシンボリックリンクを rootfs の中で解決した %s を期待した", host, filepath.Join(root, "real", "sub"))
		}
	})

	t.Run("最後の要素のシンボリックリンクの先を使う", func(t *testing.T) {
		root := t.TempDir()
		// 最後の要素が、rootfs の中のディレクトリを指すシンボリックリンクである。
		if err := os.Mkdir(filepath.Join(root, "real"), 0o750); err != nil {
			t.Fatalf("リンク先のディレクトリの作成に失敗した: %v", err)
		}
		if err := os.Symlink("/real", filepath.Join(root, "dev")); err != nil {
			t.Fatalf("シンボリックリンクの作成に失敗した: %v", err)
		}
		host, err := ensureDir(root, "/dev", 0o755)
		if err != nil {
			t.Fatalf("ディレクトリの用意に失敗した: %v", err)
		}
		if host != filepath.Join(root, "real") {
			t.Errorf("返したパスが %s、最後の要素のシンボリックリンクを rootfs の中で解決した %s を期待した", host, filepath.Join(root, "real"))
		}
	})

	t.Run("循環するシンボリックリンクをディレクトリに置き換える", func(t *testing.T) {
		root := t.TempDir()
		// 最後の要素が自分自身を指すシンボリックリンク（/proc が /proc を指す）である。ホストの側でたどると、コンテナの /proc に mount してしまう。
		if err := os.Symlink("/proc", filepath.Join(root, "proc")); err != nil {
			t.Fatalf("シンボリックリンクの作成に失敗した: %v", err)
		}
		host, err := ensureDir(root, "/proc", 0o755)
		if err != nil {
			t.Fatalf("ディレクトリの用意に失敗した: %v", err)
		}
		if host != filepath.Join(root, "proc") {
			t.Errorf("返したパスが %s、期待値は %s", host, filepath.Join(root, "proc"))
		}
		fi, err := os.Lstat(host)
		if err != nil {
			t.Fatalf("置き換えたディレクトリの情報を取れなかった: %v", err)
		}
		if !fi.IsDir() {
			t.Errorf("種類が %s、ディレクトリを期待した", fi.Mode())
		}
	})

	t.Run("存在しない先を指すシンボリックリンクをディレクトリに置き換える", func(t *testing.T) {
		outside := t.TempDir()
		root := t.TempDir()
		if err := os.Symlink(filepath.Join(outside, "sys"), filepath.Join(root, "sys")); err != nil {
			t.Fatalf("シンボリックリンクの作成に失敗した: %v", err)
		}
		host, err := ensureDir(root, "/sys", 0o755)
		if err != nil {
			t.Fatalf("ディレクトリの用意に失敗した: %v", err)
		}
		fi, err := os.Lstat(host)
		if err != nil {
			t.Fatalf("置き換えたディレクトリの情報を取れなかった: %v", err)
		}
		if host != filepath.Join(root, "sys") || !fi.IsDir() {
			t.Errorf("返したパスが %s（種類 %s）、ディレクトリの %s を期待した", host, fi.Mode(), filepath.Join(root, "sys"))
		}
		// rootfs の外には何も作らない。
		if _, err = os.Lstat(filepath.Join(outside, "sys")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("rootfs の外にディレクトリを作った: %v", err)
		}
	})

	t.Run("ディレクトリでないファイルはエラーにする", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "file"), nil, 0o600); err != nil {
			t.Fatalf("ファイルの作成に失敗した: %v", err)
		}
		if _, err := ensureDir(root, "/file", 0o755); err == nil {
			t.Error("ディレクトリでないファイルでエラーにならなかった")
		}
	})
}

// TestReplaceFile は、rootfs の中のファイルを消してから作り直し、シンボリックリンクの先に書き込まないことを確かめる。
func TestReplaceFile(t *testing.T) {
	outside := t.TempDir()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "etc"), 0o750); err != nil {
		t.Fatalf("/etc の作成に失敗した: %v", err)
	}
	// /etc/hosts が rootfs の外を指すシンボリックリンクでも、リンクを消して rootfs の中に作る。
	target := filepath.Join(outside, "hosts")
	if err := os.WriteFile(target, []byte("outside\n"), 0o600); err != nil {
		t.Fatalf("rootfs の外のファイルの作成に失敗した: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(root, "etc", "hosts")); err != nil {
		t.Fatalf("シンボリックリンクの作成に失敗した: %v", err)
	}
	if err := replaceFile(root, "/etc/hosts", []byte("inside\n"), 0o644); err != nil {
		t.Fatalf("予期しないエラー: %v", err)
	}
	fi, err := os.Lstat(filepath.Join(root, "etc", "hosts"))
	if err != nil {
		t.Fatalf("作ったファイルの情報を取れなかった: %v", err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o644 {
		t.Errorf("作ったファイルの種類と権限が %s、0644 の通常のファイルを期待した", fi.Mode())
	}
	data, err := os.ReadFile(filepath.Join(root, "etc", "hosts")) //nolint:gosec // G304: root は t.TempDir() で作ったディレクトリである。
	if err != nil || string(data) != "inside\n" {
		t.Errorf("作ったファイルの内容が %q (%v)", data, err)
	}
	data, _ = os.ReadFile(target) //nolint:gosec // G304: target は t.TempDir() の下のパスである。
	if string(data) != "outside\n" {
		t.Errorf("rootfs の外のファイルが書き換わった: %q", data)
	}
}

// TestWriteAndClose は、書き込みと後続の操作が成功すれば閉じたときの結果を返し、失敗すれば残りの操作をせずに閉じることを確かめる。
func TestWriteAndClose(t *testing.T) {
	errStep := errors.New("後続の操作の失敗")
	cases := []struct {
		name string
		// fail は、2 つの後続の操作のうち、失敗させるものの番号（1 始まり）である。0 ならどれも失敗させない。
		fail int
		// wantSteps は、行われるはずの後続の操作の数である。
		wantSteps int
		wantErr   error
	}{
		{name: "すべて成功", fail: 0, wantSteps: 2},
		{name: "1 つ目の操作が失敗", fail: 1, wantSteps: 1, wantErr: errStep},
		{name: "2 つ目の操作が失敗", fail: 2, wantSteps: 2, wantErr: errStep},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "file")
			f, err := os.Create(p) //nolint:gosec // G304: p は t.TempDir() の下のパスである。
			if err != nil {
				t.Fatalf("ファイルの作成に失敗した: %v", err)
			}
			steps := 0
			step := func(n int) func() error {
				return func() error {
					steps++
					if n == tc.fail {
						return errStep
					}
					return nil
				}
			}
			if err = writeAndClose(f, []byte("data"), step(1), step(2)); !errors.Is(err, tc.wantErr) {
				t.Errorf("エラーが %v、期待値は %v", err, tc.wantErr)
			}
			if steps != tc.wantSteps {
				t.Errorf("行った後続の操作が %d 個、期待値は %d 個", steps, tc.wantSteps)
			}
			// 失敗した場合も含め、f は閉じている。
			if err = f.Close(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("もう一度閉じたときのエラーが %v、os.ErrClosed を期待した", err)
			}
			data, err := os.ReadFile(p) //nolint:gosec // G304: p は t.TempDir() の下のパスである。
			if err != nil || string(data) != "data" {
				t.Errorf("書いた内容が %q（%v）、期待値は %q", data, err, "data")
			}
		})
	}
}

// TestWriteAndCloseWriteError は、書き込みが失敗したら後続の操作をせずに閉じ、書き込みのエラーを返すことを確かめる。
// 読み込み専用で開いたファイルへの書き込みは失敗する。
func TestWriteAndCloseWriteError(t *testing.T) {
	p := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatalf("ファイルの作成に失敗した: %v", err)
	}
	f, err := os.Open(p) //nolint:gosec // G304: p は t.TempDir() の下のパスである。
	if err != nil {
		t.Fatalf("ファイルを開けなかった: %v", err)
	}
	called := false
	if err = writeAndClose(f, []byte("data"), func() error { called = true; return nil }); err == nil {
		t.Error("読み込み専用のファイルへの書き込みがエラーにならなかった")
	}
	if called {
		t.Error("書き込みが失敗したのに、後続の操作を行った")
	}
	if err = f.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("もう一度閉じたときのエラーが %v、os.ErrClosed を期待した", err)
	}
}

// TestHealthFailures は、ヘルスチェックの失敗の数え方と、unhealthy に達したかどうかの判定を確かめる。
// 各ケースでは、ヘルスチェックを起動した時刻をサービスの起動からの経過時間で与え、どのヘルスチェックも失敗したものとして fail を順に呼ぶ。
func TestHealthFailures(t *testing.T) {
	cases := []struct {
		name        string
		startPeriod time.Duration
		retries     int
		// probes は、各ヘルスチェックを起動した時刻を、サービスを起動してからの経過時間で表したものである。
		probes []time.Duration
		// want は、各 fail の戻り値の期待値である。
		want []bool
		// wantStreak は、すべての fail を呼んだ後の、数えた失敗の回数の期待値である。
		wantStreak int
	}{
		{
			// startPeriod がなければ、1 回目の失敗から数え、retries 回目で unhealthy になる。
			name:        "startPeriod なしで retries 回の失敗",
			startPeriod: 0,
			retries:     3,
			probes:      []time.Duration{1 * time.Second, 2 * time.Second, 3 * time.Second},
			want:        []bool{false, false, true},
			wantStreak:  3,
		},
		{
			// retries - 1 回の失敗では unhealthy にならない。
			name:        "retries - 1 回の失敗",
			startPeriod: 0,
			retries:     3,
			probes:      []time.Duration{1 * time.Second, 2 * time.Second},
			want:        []bool{false, false},
			wantStreak:  2,
		},
		{
			// retries が 1 なら、最初に数えた失敗で unhealthy になる。
			name:        "retries が 1",
			startPeriod: 0,
			retries:     1,
			probes:      []time.Duration{1 * time.Second},
			want:        []bool{true},
			wantStreak:  1,
		},
		{
			// startPeriod の中で起動したヘルスチェックの失敗は数えない。
			// 期間を過ぎてから起動したヘルスチェックの失敗だけを数え、その回数が retries に達したら unhealthy になる。
			name:        "startPeriod の中の失敗は数えない",
			startPeriod: 10 * time.Second,
			retries:     2,
			probes:      []time.Duration{2 * time.Second, 4 * time.Second, 9 * time.Second, 11 * time.Second, 13 * time.Second},
			want:        []bool{false, false, false, false, true},
			wantStreak:  2,
		},
		{
			// startPeriod が経つ 1 ナノ秒前に起動したヘルスチェックの失敗は数えず、ちょうど startPeriod が経った時刻に起動したものの失敗は数える。
			// Docker Engine の handleProbeResult と同じく、経過時間が startPeriod 未満の場合だけを期間の中とする。
			name:        "startPeriod の境界",
			startPeriod: 10 * time.Second,
			retries:     1,
			probes:      []time.Duration{10*time.Second - 1, 10 * time.Second},
			want:        []bool{false, true},
			wantStreak:  1,
		},
		{
			// retries が 0 なら、何回失敗しても unhealthy にならない。失敗の回数は数える。
			name:        "retries が 0",
			startPeriod: 0,
			retries:     0,
			probes:      []time.Duration{1 * time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second, 5 * time.Second},
			want:        []bool{false, false, false, false, false},
			wantStreak:  5,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newHealthFailures(&spec.Health{StartPeriod: spec.Duration(tc.startPeriod), Retries: tc.retries})
			serviceStart := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
			for i, p := range tc.probes {
				if got := f.fail(serviceStart, serviceStart.Add(p)); got != tc.want[i] {
					t.Errorf("%d 回目（起動から %s）の fail の戻り値が %t、期待値は %t", i+1, p, got, tc.want[i])
				}
			}
			if f.streak != tc.wantStreak {
				t.Errorf("数えた失敗の回数が %d、期待値は %d", f.streak, tc.wantStreak)
			}
		})
	}
}
