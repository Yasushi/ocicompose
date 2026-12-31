package supervisor

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Yasushi/ocicompose/internal/rootfs"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// supported は、init がこの OS で動くかどうかを示す。
const supported = true

// containerHostsPath と containerResolvPath は、コンテナの /etc/hosts と /etc/resolv.conf のパスである。
const (
	containerHostsPath  = "/etc/hosts"
	containerResolvPath = "/etc/resolv.conf"
)

// containerPasswdPath と containerGroupPath は、テストコマンドのユーザーの解決に使う、コンテナの /etc/passwd と /etc/group のパスである。
// runner の rootfs はコンテナの / なので、chroot を考えずにそのまま読む。
const (
	containerPasswdPath = "/etc/passwd"
	containerGroupPath  = "/etc/group"
)

// mountInfoPath は、init の mount 名前空間の mount の一覧である。
const mountInfoPath = "/proc/self/mountinfo"

// maxLineLength は、サービスの出力の 1 行として書く最大のバイト数である。
// これを超える行は、この長さごとに分けて別の行として書く。
const maxLineLength = 64 * 1024

// flushTimeout は、停止の処理の最後に、サービスの出力の残りを書き終えるまで待つ時間の上限である。
// サービスが起動した子孫のプロセスがパイプを開いたまま残ると、EOF にならず読み終わらないので、上限を設ける。
const flushTimeout = time.Second

// procKind は、init が起動したプロセスの種類である。
type procKind int

const (
	// kindService はサービスのプロセスである。
	kindService procKind = iota
	// kindHealth はヘルスチェックのプロセスである。
	kindHealth
	// kindCommand はテストコマンド（run --no-wait）のプロセスである。
	kindCommand
)

// proc は、init が起動したプロセスの登録内容である。
type proc struct {
	kind procKind
	st   *serviceState // kindService と kindHealth のときの対象のサービス。kindCommand では nil
}

// reaped は、回収したプロセスの登録内容と終了ステータスである。
type reaped struct {
	pid    int
	p      *proc
	status syscall.WaitStatus
}

// procTable は、init が起動したプロセスを pid で引く表である。
//
// プロセスの起動と pid の登録を、回収と同じロックの中で行う。
// 起動の直後にプロセスが終わっても、登録より先に wait4 で回収されて終了ステータスを取り逃がすことがないようにするためである。
// os/exec の Cmd.Wait は、wait4(-1) の回収と同じ pid を奪い合うので使わない。
type procTable struct {
	mu    sync.Mutex
	procs map[int]*proc
}

// spawn は、ロックを取ったまま start でプロセスを起動し、返った pid に p を登録する。
func (t *procTable) spawn(p *proc, start func() (int, error)) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	pid, err := start()
	if err != nil {
		return 0, err
	}
	t.procs[pid] = p
	return pid, nil
}

// reap は、終わった子プロセスを wait4(-1, WNOHANG) で返す値がなくなるまで回収する。
// 登録のあるプロセスは登録を消して返し、登録のないプロセスは init に付け替えられた孤児として捨てる。
func (t *procTable) reap() []reaped {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []reaped
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil || pid <= 0 {
			// ECHILD は子プロセスがないこと、0 は終わった子プロセスがないことを示す。
			return out
		}
		if p, ok := t.procs[pid]; ok {
			delete(t.procs, pid)
			out = append(out, reaped{pid: pid, p: p, status: ws})
		}
	}
}

// healthState は、1 つのサービスのヘルスチェックの状態である。
type healthState struct {
	pid        int            // 実行中のヘルスチェックの pid。実行中でなければ 0
	attempts   int            // 実行した回数。起動に失敗した回も数える
	probeStart time.Time      // 最後にヘルスチェックを起動しようとした時刻。起動に失敗した回も含む
	failures   healthFailures // 続けて失敗した回数と、unhealthy とするかどうかの判定
	timedOut   bool           // 実行中のヘルスチェックに Timeout を過ぎて SIGKILL を送ったか
	timer      *time.Timer    // 実行中のヘルスチェックの Timeout のタイマー
	loggedErr  bool           // ヘルスチェックの起動の失敗をログに出したか
}

// serviceState は、1 つのサービスの実行時の状態である。
type serviceState struct {
	svc       *spec.Service
	baseEnv   []string            // services.json の Env に起動時のコンテナの環境変数を適用した結果。HOME は補わない
	cred      *syscall.Credential // サービスとヘルスチェックを動かすユーザー
	env       []string            // サービスとヘルスチェックに渡す環境変数。baseEnv に HOME を補った結果である
	workDir   string              // サービスとヘルスチェックの作業ディレクトリ
	pid       int                 // サービスのプロセスの pid
	startedAt time.Time           // サービスのプロセスを起動した時刻。StartPeriod の起点である
	started   bool
	healthy   bool
	exited    bool
	health    healthState
}

// eventKind は、タイマーからイベントループに送るイベントの種類である。
type eventKind int

const (
	// evHealthRun は、ヘルスチェックを実行する時刻になったことを示す。
	evHealthRun eventKind = iota
	// evHealthTimeout は、pid のヘルスチェックが Timeout を過ぎたことを示す。
	evHealthTimeout
)

// event は、タイマーからイベントループに送るイベントである。
type event struct {
	kind eventKind
	st   *serviceState
	pid  int
}

// supervisor は init の実行時の状態である。
//
// 次のフィールドは、イベントループ以外のゴルーチンからも使う。
//   - procs は spawn と reap が内部のロックで排他する。
//   - out と outMu はサービスの出力を読むゴルーチンが使う。outMu で 1 行ずつ排他して out に書く。
//   - readers はサービスの出力を読むゴルーチンの数を数える。
//   - events と done は after が作るタイマーのゴルーチンが使う。events にイベントを送り、done が閉じたら送るのをやめる。
//   - sigs には os/signal のゴルーチンがシグナルを送る。
//
// それ以外のフィールドは、イベントループのゴルーチンだけが読み書きする。
type supervisor struct {
	log   *logger
	out   io.Writer  // サービスの出力の書き込み先
	outMu sync.Mutex // out への 1 行の書き込みを排他する
	cmd   []string   // テストコマンド。なければ nil
	// cmdPID はテストコマンドの pid である。テストコマンドのプロセスグループの ID でもある。
	// run は syscall.Exec でテストコマンドに置き換わるので、run --no-wait の pid がテストコマンドの pid になる。
	cmdPID int
	// cmdRunning は、テストコマンドを起動し、まだ回収していないことを示す。
	cmdRunning bool
	// stopTimeout は、停止の処理を始めてから SIGKILL に切り替えるまでの待ち時間である（OCICOMPOSE_STOP_TIMEOUT）。
	stopTimeout time.Duration
	services    []spec.Service
	states      []*serviceState
	procs       procTable
	devNull     *os.File
	sigs        chan os.Signal
	events      chan event
	done        chan struct{} // 停止の処理に入ったら閉じる。タイマーがイベントを送るのをやめる
	readers     sync.WaitGroup
	ready       bool
}

// run は init の本体である。
// readyTimeout は準備完了を待つ時間、stopTimeout は停止の処理を始めてから SIGKILL に切り替えるまでの待ち時間である。
func run(cmd []string, readyTimeout, stopTimeout time.Duration, stdout io.Writer, log *logger) int {
	// 前回の実行のファイルは、ほかの処理より先に消す。
	// 残っている間は、run が前回のユーザーでコマンドを実行し、exec が前回の起動時の環境変数でコマンドを実行しうるためである。
	if err := removeStale(spec.RunnerUserPath, spec.ReadyPath, spec.EnvDir); err != nil {
		log.Printf("%v", err)
		return ExitFailure
	}
	s, err := spec.Load(spec.SpecPath)
	if err != nil {
		log.Printf("%v", err)
		return ExitFailure
	}
	if err = checkDeps(s.Services); err != nil {
		log.Printf("%v", err)
		return ExitFailure
	}
	// テストコマンドのユーザーの誤りは、サービスを起動する前に知らせる。
	// テストコマンドを指定しない起動でも決める。docker exec で run を使う場合に備えるためである。
	user, err := decideRunnerUser(s.Runner, log)
	if err != nil {
		msg, code := runnerUserFailure(err)
		log.Printf("%s", msg)
		return code
	}
	// コンテナの環境変数は 1 回だけ読み、すべてのサービスで同じ値を使う。
	envs := runtimeEnvs(s.Services, os.Environ(), log)

	// シグナルの受信は、プロセスを起動する前に始める。起動の直後に終わったプロセスの SIGCHLD を取り逃がさないためである。
	sigs := make(chan os.Signal, 64)
	signal.Notify(sigs, syscall.SIGCHLD, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigs)

	if err = prepare(s.Services, envs, user, log); err != nil {
		log.Printf("prepare: %v", err)
		return ExitFailure
	}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		log.Printf("%v", err)
		return ExitFailure
	}
	defer func() { _ = devNull.Close() }()

	sv := &supervisor{
		log:         log,
		out:         stdout,
		cmd:         cmd,
		stopTimeout: stopTimeout,
		services:    s.Services,
		procs:       procTable{procs: make(map[int]*proc)},
		devNull:     devNull,
		sigs:        sigs,
		events:      make(chan event),
		done:        make(chan struct{}),
	}
	for i := range s.Services {
		sv.states = append(sv.states, &serviceState{svc: &s.Services[i], baseEnv: envs[i]})
	}
	return sv.loop(readyTimeout)
}

// runtimeEnvs は、各サービスの services.json の Env に、起動時のコンテナの環境変数 container を applyRuntimeEnv で適用した結果を、
// services と同じ順に返す。
// 定義されていた変数と定義されていなかった変数の名前を log に書く。値はパスワードを含みうるので書かない。
func runtimeEnvs(services []spec.Service, container []string, log *logger) [][]string {
	envs := make([][]string, len(services))
	for i := range services {
		svc := &services[i]
		env, set, unset := applyRuntimeEnv(svc.Env, svc.RuntimeEnv, container)
		envs[i] = env
		if len(set) > 0 {
			log.Printf("%s: environment variables from the container: %s", svc.Name, strings.Join(set, ", "))
		}
		for _, name := range unset {
			log.Printf("%s: %s is not set in the container environment", svc.Name, name)
		}
	}
	return envs
}

// runnerUserState は、決めたテストコマンドのユーザーと、prepare でその準備をするのに使う情報である。
type runnerUserState struct {
	user      spec.RunnerUser
	needEntry bool   // /etc/passwd のエントリーとホームディレクトリを用意する必要があるか
	passwd    []byte // ユーザーを決めたときの /etc/passwd の内容
}

// decideRunnerUser は、テストコマンドのユーザーを決めてログに書く。
// 決められなければエラーを返す。ログに書く文言と終了コードは、呼び出し側が runnerUserFailure で決める。
// ここでは何も書き換えない。/etc/passwd の書き換えなどは prepareRunnerUser で行う。
func decideRunnerUser(r spec.Runner, log *logger) (runnerUserState, error) {
	passwd, err := readOptional(containerPasswdPath)
	if err != nil {
		return runnerUserState{}, err
	}
	group, err := readOptional(containerGroupPath)
	if err != nil {
		return runnerUserState{}, err
	}
	source, userSpec := selectRunnerUser(os.Getenv(spec.RunnerUserEnv), r.User)
	u, needEntry, err := resolveRunnerUser(source, userSpec, passwd, group)
	if err != nil {
		return runnerUserState{}, err
	}
	logRunnerUser(u, r.Privileged, log)
	return runnerUserState{user: u, needEntry: needEntry, passwd: passwd}, nil
}

// prepareRunnerUser は、/etc/passwd のエントリー、ホームディレクトリ、spec.RunnerUserPath の順に用意する。
// spec.RunnerUserPath は起動のたびに書き直す。前回の実行のファイルは、run の先頭で消してある。
func prepareRunnerUser(s runnerUserState, log *logger) error {
	updatePasswd(containerPasswdPath, s.passwd, &s.user, s.needEntry, log)
	if s.needEntry {
		if err := prepareRunnerHome(spec.RunnerHomePath, s.user.UID, s.user.GID, log); err != nil {
			return err
		}
	}
	return spec.WriteRunnerUser(spec.RunnerUserPath, s.user)
}

// prepareRunnerHome は、テストコマンドのユーザーのホームディレクトリ home を用意する。
//
// なければ、umask に関係なく 0700 で作る。すでにあれば中身を消さず、chownHome で所有者を変える。
// 所有者を変えられなければ、警告をログに書いて続ける。
// 利用者が読み込み専用のディレクトリなどを mount した場合であり、テストコマンドは動かせるためである。
// ディレクトリ以外（シンボリックリンクを含む）があれば、エラーを返す。
func prepareRunnerHome(home string, uid, gid uint32, log *logger) error {
	fi, err := os.Lstat(home)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err = mkdir(home, 0o700); err != nil {
			return err
		}
	case err != nil:
		return err
	case !fi.IsDir():
		return fmt.Errorf("%s: not a directory", home)
	}
	mountinfo, err := os.ReadFile(mountInfoPath)
	if err != nil {
		return err
	}
	if err = chownHome(home, uid, gid, mountPoints(mountinfo)); err != nil {
		log.Printf("runner user: cannot change the owner of files in %s to %d:%d: %v; the test command may not be able to write there", home, uid, gid, err)
	}
	return nil
}

// prepare は、サービスを起動する前の準備（docs/design.md の「サービスの起動」の 2 と 3）を行う。
// envs は、services と同じ順に並べた、各サービスの環境変数のファイルに書く値である。
// user は、decideRunnerUser で決めたテストコマンドのユーザーである。
func prepare(services []spec.Service, envs [][]string, user runnerUserState, log *logger) error {
	if err := os.MkdirAll(spec.RunDir, 0o755); err != nil { //nolint:gosec // G301: 準備完了のファイルは runner のユーザーも読めなければならない
		return err
	}
	if err := prepareRunnerUser(user, log); err != nil {
		return fmt.Errorf("runner user: %w", err)
	}
	if err := writeServiceEnvs(services, envs); err != nil {
		return err
	}
	names := serviceNames(services)
	if err := appendContainerHosts(names); err != nil {
		return err
	}
	hosts := []byte(serviceHosts(names))
	// コンテナの /etc/resolv.conf がなければ、各サービスの rootfs の /etc/resolv.conf をイメージのまま残す。
	// ない以外の理由で読めない場合も、同じく残して続ける。ただし、サービスの名前の解決が runner と食い違いうるので、ログに出す。
	resolv, err := os.ReadFile(containerResolvPath)
	resolvOK := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("cannot read %s: %v; services use the resolv.conf of their images", containerResolvPath, err)
	}
	for i := range services {
		if err := prepareRootfs(&services[i], hosts, resolv, resolvOK, log); err != nil {
			return fmt.Errorf("%s: %w", services[i].Name, err)
		}
	}
	return nil
}

// writeServiceEnvs は、spec.EnvDir を作り、すべてのサービスの環境変数のファイルを書く。
//
// 前回の実行のディレクトリは、run の先頭の removeStale で中のファイルごと消してある。
// docker commit で焼き込んだイメージに残ったファイルを使わないためである。
// ディレクトリは 0700、ファイルは 0600 にする。値にパスワードを含みうるためである。init は root で動くので、所有者は root になる。
// 値なしの変数がないサービスのファイルも書く。exec は、ファイルがあればその値を使うので、どのサービスでも同じ経路になる。
// すべてのファイルを、どのサービスも起動する前に書く。
func writeServiceEnvs(services []spec.Service, envs [][]string) error {
	if err := mkdir(spec.EnvDir, 0o700); err != nil {
		return err
	}
	for i := range services {
		if err := spec.WriteServiceEnv(spec.ServiceEnvPath(services[i].Name), envs[i]); err != nil {
			return fmt.Errorf("%s: %w", services[i].Name, err)
		}
	}
	return nil
}

// appendContainerHosts は、コンテナの /etc/hosts の末尾に、全サービス名を 127.0.0.1 とする行を追記する。
// Docker はコンテナの /etc/hosts を bind mount で置くので、ファイルを置き換えずに追記する。
func appendContainerHosts(names []string) error {
	cur, err := os.ReadFile(containerHostsPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	app := hostsAppendix(cur, containerHostsLine(names))
	if app == "" {
		return nil
	}
	f, err := os.OpenFile(containerHostsPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644) //nolint:gosec // G302: /etc/hosts はすべてのユーザーが読めなければならない
	if err != nil {
		return err
	}
	return writeAndClose(f, []byte(app))
}

// mountSpec は、サービスの rootfs に行う 1 つの mount である。
type mountSpec struct {
	source string
	target string
	fstype string
	flags  uintptr
}

// rootfsDirs は、prepareRootfs がサービスの rootfs に用意したディレクトリのうち、後で使うもののホストのパスである。
// シンボリックリンクを rootfs の中で解決した先のパスなので、rootfs の中の / からのパスとは一致しないことがある。
type rootfsDirs struct {
	proc string // /proc。proc を mount する
	dev  string // /dev。コンテナの /dev を bind mount するか、代替モードでデバイスを作る
	sys  string // /sys。コンテナの /sys を bind mount する
	tmp  string // /tmp。すべてのユーザーが書けるように権限を設定する
}

// prepareRootfs は、サービス svc の rootfs に、ディレクトリ、/etc/hosts、/etc/resolv.conf、/proc、/dev、/sys を用意する。
// mount のどれかが失敗したら、そのサービスで mount したものを外し、代替モードで /dev を用意する。
func prepareRootfs(svc *spec.Service, hosts, resolv []byte, resolvOK bool, log *logger) error {
	root := svc.Root
	var dirs rootfsDirs
	for _, d := range []struct {
		path string
		host *string // 用意したディレクトリのホストのパスを書く先。後で使わないディレクトリは nil
	}{
		{path: "/proc", host: &dirs.proc},
		{path: "/dev", host: &dirs.dev},
		{path: "/sys", host: &dirs.sys},
		{path: "/tmp", host: &dirs.tmp},
		// /etc は /etc/hosts と /etc/resolv.conf を置くために、/run はサービスが使うために用意するだけで、パスは使わない。
		{path: "/etc"},
		{path: "/run"},
	} {
		host, err := ensureDir(root, d.path, 0o755)
		if err != nil {
			return err
		}
		if d.host != nil {
			*d.host = host
		}
	}
	if err := os.Chmod(dirs.tmp, fs.ModeSticky|0o777); err != nil { //nolint:gosec // G302: /tmp はすべてのユーザーが書けなければならない
		return err
	}
	if err := replaceFile(root, "/etc/hosts", hosts, 0o644); err != nil {
		return err
	}
	if resolvOK {
		if err := replaceFile(root, "/etc/resolv.conf", resolv, 0o644); err != nil {
			return err
		}
	}

	mounts := []mountSpec{
		{source: "proc", target: dirs.proc, fstype: "proc", flags: unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC},
		{source: "/dev", target: dirs.dev, flags: unix.MS_BIND | unix.MS_REC},
		{source: "/sys", target: dirs.sys, flags: unix.MS_BIND | unix.MS_REC},
	}
	var mounted []string
	for _, m := range mounts {
		err := unix.Mount(m.source, m.target, m.fstype, m.flags, "")
		if err == nil {
			mounted = append(mounted, m.target)
			continue
		}
		// devMounted は、コンテナの /dev の bind mount を外せず、dirs.dev がまだコンテナの /dev を指しているかどうかである。
		devMounted := false
		for i := len(mounted) - 1; i >= 0; i-- {
			if uerr := unix.Unmount(mounted[i], unix.MNT_DETACH); uerr != nil {
				log.Printf("%s: unmount %s: %v", svc.Name, mounted[i], uerr)
				devMounted = devMounted || mounted[i] == dirs.dev
			}
		}
		msg := fmt.Sprintf("%s: mount %s on %s: %v; falling back to device nodes without /proc and /sys", svc.Name, m.source, m.target, err)
		if hint := mountHint(err); hint != "" {
			msg += " (" + hint + ")"
		}
		log.Printf("%s", msg)
		if err = fallbackDev(svc, dirs.dev, !devMounted, log); err != nil {
			return err
		}
		log.Printf("%s: rootfs prepared in fallback mode", svc.Name)
		return nil
	}
	log.Printf("%s: rootfs prepared with mounts", svc.Name)
	return nil
}

// device は、代替モードで作る文字デバイスである。
type device struct {
	name         string
	major, minor uint32
}

// fallbackDevices は、代替モードで作る文字デバイスの一覧である。
var fallbackDevices = []device{
	{name: "null", major: 1, minor: 3},
	{name: "zero", major: 1, minor: 5},
	{name: "full", major: 1, minor: 7},
	{name: "random", major: 1, minor: 8},
	{name: "urandom", major: 1, minor: 9},
	{name: "tty", major: 5, minor: 0},
}

// fallbackDev は、代替モードで、ホストのパス dev のディレクトリに基本的なデバイスを用意する。
// dev は、prepareRootfs が ensureDir でサービスの rootfs の中に解決した /dev である。
//
// 同じ名前の文字デバイスがすでにあれば、そのまま使う。
// 文字デバイス以外（通常のファイル、シンボリックリンク、空のディレクトリ）があれば、replace が true のときに消してから作る。
// サービスのイメージが /dev/null を通常のファイルなどで持っていると、そのままでは mknod が EEXIST で失敗し、デバイスを用意できないためである。
// シンボリックリンクは、リンク自身を消し、リンク先は変えない。中身のあるディレクトリは消さない。
// replace が false なのは、コンテナの /dev の bind mount を外せず、dev がコンテナの /dev を指している場合である。
// この場合は、コンテナの /dev のものを消さないように、消さずにログに出す。
// 消すことと mknod の失敗は、デバイス名と errno をログに出して続ける。
func fallbackDev(svc *spec.Service, dev string, replace bool, log *logger) error {
	for _, d := range fallbackDevices {
		p := filepath.Join(dev, d.name)
		if fi, err := os.Lstat(p); err == nil {
			if fi.Mode()&fs.ModeCharDevice != 0 {
				continue
			}
			if !replace {
				log.Printf("%s: /dev/%s exists and is not a character device; not replaced because /dev of the container is still mounted", svc.Name, d.name)
				continue
			}
			if err = os.Remove(p); err != nil {
				log.Printf("%s: remove /dev/%s: %v", svc.Name, d.name, err)
				continue
			}
		}
		if err := unix.Mknod(p, unix.S_IFCHR|0o666, int(unix.Mkdev(d.major, d.minor))); err != nil { //nolint:gosec // G115: デバイス番号は 0 から 9 の定数で、int に収まる
			log.Printf("%s: mknod /dev/%s: %v", svc.Name, d.name, err)
			continue
		}
		// 作った後に権限を設定し直し、umask で権限が狭まらないようにする。
		if err := os.Chmod(p, 0o666); err != nil { //nolint:gosec // G302: 基本的なデバイスは、すべてのユーザーが読み書きできなければならない
			log.Printf("%s: chmod /dev/%s: %v", svc.Name, d.name, err)
		}
	}
	for _, d := range []string{"/dev/shm", "/dev/pts"} {
		if _, err := ensureDir(svc.Root, d, fs.ModeSticky|0o777); err != nil {
			return err
		}
	}
	// /dev/fd は、ないときだけ作る。あれば、イメージのものをそのまま使う。
	fd := filepath.Join(dev, "fd")
	switch _, err := os.Lstat(fd); {
	case errors.Is(err, fs.ErrNotExist):
		if err = os.Symlink("/proc/self/fd", fd); err != nil {
			return err
		}
	case err != nil:
		log.Printf("%s: stat /dev/fd: %v", svc.Name, err)
	}
	return nil
}

// loop は、サービスの起動から停止までのイベントループである。終了コードを返す。
func (sv *supervisor) loop(timeout time.Duration) int {
	// 準備完了の待ち時間は、最初のサービスを起動する前から数える。
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	if code, stop := sv.advance(); stop {
		return sv.shutdown(code)
	}
	for {
		select {
		case sig := <-sv.sigs:
			s, _ := sig.(syscall.Signal)
			if s == syscall.SIGCHLD {
				if code, stop := sv.handleExits(sv.procs.reap()); stop {
					return sv.shutdown(code)
				}
				if code, stop := sv.advance(); stop {
					return sv.shutdown(code)
				}
				continue
			}
			sv.log.Printf("received %s, stopping", signalName(s))
			return sv.shutdown(stopExitCode(len(sv.cmd) > 0, s))
		case ev := <-sv.events:
			if code, stop := sv.handleEvent(ev); stop {
				return sv.shutdown(code)
			}
		case <-deadline.C:
			if sv.ready {
				continue
			}
			for _, st := range sv.states {
				if !st.healthy {
					sv.log.Printf("%s: not healthy after %s", st.svc.Name, timeout)
				}
			}
			return sv.shutdown(ExitFailure)
		}
	}
}

// advance は、起動できるサービスをすべて起動し、全サービスが healthy なら準備完了にしてテストコマンドを起動する。
// 停止の処理に入るべきなら、終了コードと true を返す。
func (sv *supervisor) advance() (int, bool) {
	for {
		started := make(map[string]bool, len(sv.states))
		healthy := make(map[string]bool, len(sv.states))
		for _, st := range sv.states {
			started[st.svc.Name] = st.started
			healthy[st.svc.Name] = st.healthy
		}
		names := startable(sv.services, started, healthy)
		if len(names) == 0 {
			break
		}
		// ヘルスチェックのないサービスは起動した時点で healthy になり、それを待つサービスが起動できるようになるので、選び直す。
		for _, name := range names {
			st := sv.state(name)
			if err := sv.startService(st); err != nil {
				sv.log.Printf("%s: start: %v", name, err)
				return ExitFailure, true
			}
		}
	}
	if sv.ready {
		return 0, false
	}
	for _, st := range sv.states {
		if !st.healthy {
			return 0, false
		}
	}
	sv.ready = true
	data := []byte(time.Now().Format(time.RFC3339) + "\n")
	if err := os.WriteFile(spec.ReadyPath, data, 0o644); err != nil { //nolint:gosec // G306: run と wait は runner のユーザーで準備完了のファイルを確かめる
		sv.log.Printf("%v", err)
		return ExitFailure, true
	}
	sv.log.Printf("READY (%s)", strings.Join(serviceNames(sv.services), ","))
	if len(sv.cmd) > 0 {
		if err := sv.startCommand(); err != nil {
			sv.log.Printf("command: start: %v", err)
			return ExitFailure, true
		}
	}
	return 0, false
}

// state は、名前が name のサービスの状態を返す。checkDeps で名前の一意性を確かめているので、必ず見つかる。
func (sv *supervisor) state(name string) *serviceState {
	for _, st := range sv.states {
		if st.svc.Name == name {
			return st
		}
	}
	panic("unknown service " + name)
}

// handleExits は、1 回の reap でまとめて回収したプロセスの終了を、回収した順に処理する。
// 停止の処理に入るべき終了があれば、最初のものの終了コードと true を返す。
// その後ろに残った終了は、markStopped で状態だけを反映する。
// reap が回収したプロセスは表から消えている。状態に反映しないと、停止の処理は終わったサービスを動いているとみなし、
// 期限まで待ったうえで回収済みの pgid（別のプロセスが再利用しうる）にシグナルを送る。
func (sv *supervisor) handleExits(rs []reaped) (int, bool) {
	for i, r := range rs {
		if code, stop := sv.handleExit(r); stop {
			sv.markStopped(rs[i+1:])
			return code, true
		}
	}
	return 0, false
}

// handleExit は、回収したプロセスの終了を処理する。停止の処理に入るべきなら、終了コードと true を返す。
func (sv *supervisor) handleExit(r reaped) (int, bool) {
	switch r.p.kind {
	case kindService:
		r.p.st.exited = true
		sv.log.Printf("%s: exited unexpectedly (%d)", r.p.st.svc.Name, statusExitCode(r.status))
		return ExitFailure, true
	case kindHealth:
		return sv.healthDone(r.p.st, r.status)
	default:
		sv.cmdRunning = false
		code := statusExitCode(r.status)
		sv.log.Printf("command exited with %d", code)
		return code, true
	}
}

// handleEvent は、タイマーから届いたイベントを処理する。
// ヘルスチェックを起動できずにサービスが unhealthy になり、停止の処理に入る場合は、終了コードと true を返す。
func (sv *supervisor) handleEvent(ev event) (int, bool) {
	st := ev.st
	switch ev.kind {
	case evHealthRun:
		if !st.healthy && !st.exited {
			return sv.runHealth(st)
		}
	case evHealthTimeout:
		h := &st.health
		if h.pid != 0 && h.pid == ev.pid {
			h.timedOut = true
			_ = syscall.Kill(-h.pid, syscall.SIGKILL)
		}
	}
	return 0, false
}

// after は、d の後に ev をイベントループに送るタイマーを作る。
// 停止の処理に入った後は送らない。
func (sv *supervisor) after(d time.Duration, ev event) *time.Timer {
	return time.AfterFunc(d, func() {
		select {
		case sv.events <- ev:
		case <-sv.done:
		}
	})
}

// startService は、サービスのプロセスを起動する。
// ヘルスチェックがなければ、起動した時点で healthy とする。あれば、Interval の後に 1 回目を実行する。
func (sv *supervisor) startService(st *serviceState) error {
	svc := st.svc
	u, err := rootfs.LookupUser(svc.Root, svc.User)
	if err != nil {
		return err
	}
	st.cred = &syscall.Credential{Uid: u.UID, Gid: u.GID, Groups: u.Groups}
	st.env = withHome(st.baseEnv, u.Home)
	st.workDir = svc.WorkDir
	if st.workDir == "" {
		st.workDir = "/"
	}

	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	pid, err := sv.spawnInService(&proc{kind: kindService, st: st}, svc.Argv, []uintptr{sv.devNull.Fd(), w.Fd(), w.Fd()})
	// 書き込み側はサービスのプロセスだけが持つ。init が閉じないと、サービスが終わっても読み取りが EOF にならない。
	_ = w.Close()
	if err != nil {
		_ = r.Close()
		return err
	}
	st.pid = pid
	st.startedAt = time.Now()
	st.started = true
	sv.readers.Go(func() {
		defer func() { _ = r.Close() }()
		if err := copyLines(sv.out, &sv.outMu, outputPrefix(svc.Name), r, maxLineLength); err != nil {
			sv.log.Printf("%s: read output: %v", svc.Name, err)
		}
	})
	sv.log.Printf("%s: started pid %d: %s", svc.Name, pid, strings.Join(svc.Argv, " "))
	if svc.Health == nil {
		st.healthy = true
	} else {
		st.health.failures = newHealthFailures(svc.Health)
		sv.after(time.Duration(svc.Health.Interval), event{kind: evHealthRun, st: st})
	}
	return nil
}

// runHealth は、サービスのヘルスチェックを 1 回起動し、Timeout のタイマーを掛ける。
// 起動に失敗したら、1 回目だけ理由をログに出し、失敗として healthFailed で処理する。
// サービスが unhealthy になり、停止の処理に入る場合は、終了コードと true を返す。
func (sv *supervisor) runHealth(st *serviceState) (int, bool) {
	h := &st.health
	hc := st.svc.Health
	h.attempts++
	h.probeStart = time.Now()
	pid, err := sv.startHealth(st)
	if err != nil {
		if !h.loggedErr {
			sv.log.Printf("%s: healthcheck: start: %v", st.svc.Name, err)
			h.loggedErr = true
		}
		return sv.healthFailed(st)
	}
	h.pid = pid
	h.timedOut = false
	h.timer = sv.after(time.Duration(hc.Timeout), event{kind: evHealthTimeout, st: st, pid: pid})
	return 0, false
}

// startHealth は、ヘルスチェックのコマンドを、サービスと同じ rootfs、ユーザー、作業ディレクトリ、環境変数で起動する。
// ヘルスチェックの成否は終了コードだけで決め、出力は使わないので、標準入出力はすべて /dev/null にする。
func (sv *supervisor) startHealth(st *serviceState) (int, error) {
	null := sv.devNull.Fd()
	return sv.spawnInService(&proc{kind: kindHealth, st: st}, st.svc.Health.Test, []uintptr{null, null, null})
}

// spawnInService は、p.st のサービスの rootfs に chroot し、サービスのユーザー、作業ディレクトリ、環境変数で argv を起動して、p を登録する。
// サービスとヘルスチェックの起動に使う。p.st の cred、env、workDir は、startService でサービスを起動するときに決めてある。
// files は、起動するプロセスの標準入力、標準出力、標準エラー出力にするファイル記述子である。
//
// argv[0] の探索には、起動するプロセスに渡す環境変数 env の PATH を使う。
// Docker も、コンテナのプロセスに渡す環境変数（イメージの ENV と compose の environment から決まる）の PATH でコマンドを探すためである。
// env は baseEnv に HOME を補っただけなので、どちらの PATH も同じ値になる。
//
// プロセスには自分のプロセスグループを持たせる。停止の処理とヘルスチェックの Timeout で、子孫のプロセスごとシグナルを送るためである。
func (sv *supervisor) spawnInService(p *proc, argv []string, files []uintptr) (int, error) {
	st := p.st
	if len(argv) == 0 {
		return 0, errors.New("empty command")
	}
	pathEnv, _ := spec.LookupEnv(st.env, "PATH")
	path, err := rootfs.LookPath(st.svc.Root, argv[0], pathEnv)
	if err != nil {
		return 0, err
	}
	attr := &syscall.ProcAttr{
		Dir:   st.workDir,
		Env:   st.env,
		Files: files,
		Sys:   &syscall.SysProcAttr{Chroot: st.svc.Root, Credential: st.cred, Setpgid: true},
	}
	return sv.procs.spawn(p, func() (int, error) {
		return syscall.ForkExec(path, argv, attr) //nolint:gosec // G204: compose ファイルに書かれたサービスとヘルスチェックのコマンドを起動するのがこの関数の役割である。
	})
}

// healthDone は、ヘルスチェックの終了を処理する。
// Timeout を過ぎずに終了コード 0 で終われば healthy とし、それ以外は失敗として healthFailed で処理する。
// StartPeriod の中で成功した場合も healthy とする。
// サービスが unhealthy になり、停止の処理に入る場合は、終了コードと true を返す。
func (sv *supervisor) healthDone(st *serviceState, ws syscall.WaitStatus) (int, bool) {
	h := &st.health
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	h.pid = 0
	if !h.timedOut && ws.Exited() && ws.ExitStatus() == 0 {
		st.healthy = true
		sv.log.Printf("%s: healthy (attempt %d)", st.svc.Name, h.attempts)
		return 0, false
	}
	if st.exited {
		return 0, false
	}
	return sv.healthFailed(st)
}

// healthFailed は、サービス st のヘルスチェックの失敗を記録する。
// 失敗とは、ヘルスチェックの起動の失敗、Timeout の超過、0 以外の終了コードのどれかである。
// 続けて失敗した回数が Retries に達したら、サービスが unhealthy になったことをログに出し、ExitFailure と true を返す。
// 達していなければ、Interval の後に次のヘルスチェックを実行する。
func (sv *supervisor) healthFailed(st *serviceState) (int, bool) {
	h := &st.health
	if h.failures.fail(st.startedAt, h.probeStart) {
		sv.log.Printf("%s: unhealthy after %d consecutive failures", st.svc.Name, h.failures.streak)
		return ExitFailure, true
	}
	sv.after(time.Duration(st.svc.Health.Interval), event{kind: evHealthRun, st: st})
	return 0, false
}

// startCommand は、テストコマンドを run --no-wait 経由で起動する。
// chroot はせず、init の作業ディレクトリ、環境変数、標準入出力をそのまま渡す。
// init の標準入力が端末なら、テストコマンドのプロセスグループを端末の前面にする。
// docker run -it で対話的なシェルを動かしたときに、背面のプロセスグループからの読み取りで SIGTTIN を受けて止まるのを避けるためである。
func (sv *supervisor) startCommand() error {
	argv := append([]string{spec.BinPath, "run", "--no-wait", "--"}, sv.cmd...)
	sys := &syscall.SysProcAttr{Setpgid: true}
	if _, err := unix.IoctlGetTermios(0, unix.TCGETS); err == nil {
		sys.Foreground = true
		sys.Ctty = 0
	}
	attr := &syscall.ProcAttr{
		Env:   os.Environ(),
		Files: []uintptr{0, 1, 2},
		Sys:   sys,
	}
	pid, err := sv.procs.spawn(&proc{kind: kindCommand}, func() (int, error) {
		return syscall.ForkExec(spec.BinPath, argv, attr) //nolint:gosec // G204: 利用者が指定したテストコマンドを run 経由で起動するのがこの関数の役割である。
	})
	if err != nil {
		return err
	}
	sv.cmdPID = pid
	sv.cmdRunning = true
	return nil
}

// shutdown は停止の処理を行い、code を返す。手順は docs/design.md の「停止」に従う。
//
//  1. 実行中のヘルスチェックのプロセスグループに SIGKILL を送る。
//  2. テストコマンドが動いていれば、そのプロセスグループに SIGTERM を送り、終わるまで待つ。
//  3. 動いているサービスのうち、動いているほかのサービスから依存されていないもの（stoppable）のプロセスグループに SIGTERM を送る。
//     サービスが終わるたびに選び直し、依存する側から順に止める。
//  4. stopTimeout 以内に 2 と 3 が終わらなければ、動いているテストコマンドとサービスのすべてのプロセスグループに SIGKILL を送る。
//     SIGTERM をまだ送っていないサービスにも送る。
//
// 待ち時間は手順全体で stopTimeout の 1 つだけである。手順ごとに待ち時間を設けると、その合計が docker stop の猶予を超えるためである。
// テストコマンドが SIGTERM を無視すると、2 で期限まで待つので、サービスは SIGTERM を受け取らずに 4 の SIGKILL で止まる。
// 停止の処理の中で終わったテストコマンドの終了コードは使わず、code をそのまま返す。
// init が終わると、カーネルが名前空間に残るプロセスをすべて終了させる。
func (sv *supervisor) shutdown(code int) int {
	close(sv.done)
	for _, st := range sv.states {
		h := &st.health
		if h.timer != nil {
			h.timer.Stop()
		}
		if h.pid != 0 {
			_ = syscall.Kill(-h.pid, syscall.SIGKILL)
		}
	}

	// 期限は、停止の処理に入った時点から数える。
	deadline := time.NewTimer(sv.stopTimeout)
	defer deadline.Stop()

	if sv.cmdRunning {
		_ = syscall.Kill(-sv.cmdPID, syscall.SIGTERM)
		sv.log.Printf("command: SIGTERM")
	}
	terminated := make(map[*serviceState]bool, len(sv.states))
stop:
	for {
		running := sv.runningServices()
		// テストコマンドが終わるまでは、サービスに SIGTERM を送らない。
		if !sv.cmdRunning {
			for _, name := range stoppable(sv.services, running) {
				st := sv.state(name)
				if terminated[st] {
					continue
				}
				terminated[st] = true
				_ = syscall.Kill(-st.pid, syscall.SIGTERM)
				sv.log.Printf("%s: SIGTERM", name)
			}
		}
		if !sv.cmdRunning && len(running) == 0 {
			break
		}
		select {
		case sig := <-sv.sigs:
			// 停止の処理に入った後に受け取った SIGTERM と SIGINT は無視する。すでに停止の処理を進めているためである。
			if s, _ := sig.(syscall.Signal); s == syscall.SIGCHLD {
				sv.reapStopped()
			}
		case <-deadline.C:
			sv.killRemaining()
			break stop
		}
	}

	flushed := make(chan struct{})
	go func() {
		sv.readers.Wait()
		close(flushed)
	}()
	select {
	case <-flushed:
	case <-time.After(flushTimeout):
	}
	return code
}

// runningServices は、起動していて、まだ終わっていないサービスの名前の集合を返す。
func (sv *supervisor) runningServices() map[string]bool {
	running := make(map[string]bool, len(sv.states))
	for _, st := range sv.states {
		if st.started && !st.exited {
			running[st.svc.Name] = true
		}
	}
	return running
}

// reapStopped は、停止の処理の中で終わったプロセスを回収し、markStopped で反映する。
func (sv *supervisor) reapStopped() {
	sv.markStopped(sv.procs.reap())
}

// markStopped は、停止の処理の中で扱う終了を反映し、テストコマンドとサービスの終了をログに出す。
// ヘルスチェックは回収済みであることだけを記録する。停止の処理は最初に、回収していないヘルスチェックへ SIGKILL を送るためである。
func (sv *supervisor) markStopped(rs []reaped) {
	for _, r := range rs {
		switch r.p.kind {
		case kindService:
			r.p.st.exited = true
			sv.log.Printf("%s: stopped (%d)", r.p.st.svc.Name, statusExitCode(r.status))
		case kindCommand:
			sv.cmdRunning = false
			sv.log.Printf("command: stopped (%d)", statusExitCode(r.status))
		case kindHealth:
			r.p.st.health.pid = 0
		}
	}
}

// killRemaining は、停止の処理の期限を過ぎたときに、動いているテストコマンドとサービスのプロセスグループに SIGKILL を送る。
// SIGTERM をまだ送っていないサービスにも送る。
func (sv *supervisor) killRemaining() {
	sv.log.Printf("stop timeout %s exceeded", sv.stopTimeout)
	if sv.cmdRunning {
		_ = syscall.Kill(-sv.cmdPID, syscall.SIGKILL)
		sv.log.Printf("command: SIGKILL")
	}
	for _, st := range sv.states {
		if st.started && !st.exited {
			_ = syscall.Kill(-st.pid, syscall.SIGKILL)
			sv.log.Printf("%s: SIGKILL", st.svc.Name)
		}
	}
}
