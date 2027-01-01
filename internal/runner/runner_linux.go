package runner

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Yasushi/ocicompose/internal/rootfs"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// supported は、run と exec がこの OS で動くかどうかを示す。
const supported = true

// capLastCapPath は、カーネルが知るケーパビリティの最大の番号を読むファイルである。
const capLastCapPath = "/proc/sys/kernel/cap_last_cap"

// fallbackLastCap は、capLastCapPath を読めないときに使うケーパビリティの最大の番号である。
// カーネルが知らない番号の PR_CAPBSET_DROP は EINVAL になり、dropBoundingSet はそれを無視するので、カーネルの実際の最大の番号より大きくてもよい。
const fallbackLastCap = 63

// runCommand は、権限を落とし、init が決めたユーザー u に切り替えて、cmd を exec する。
// privileged が true なら、ケーパビリティを落とさず no_new_privs も立てない。
// exec に成功すればプロセスが置き換わるので、返るのは失敗したときだけである。
func runCommand(u spec.RunnerUser, privileged bool, cmd []string) error {
	// ケーパビリティと no_new_privs は呼び出したスレッドにだけ効き、そのスレッドから exec する必要がある。
	// exec に成功すればプロセスが置き換わり、失敗すればプロセスが終わるので、固定を解かない。
	runtime.LockOSThread()

	if !privileged {
		if err := dropBoundingSet(); err != nil {
			return err
		}
		if err := clearAmbientSet(); err != nil {
			return err
		}
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			return fmt.Errorf("set no_new_privs: %w", err)
		}
	}
	if err := switchUser(u); err != nil {
		return err
	}
	if !privileged {
		// uid 0 のユーザーでもケーパビリティを持たない状態にするため、effective、permitted、inheritable を空にする。
		if err := clearCapabilities(); err != nil {
			return err
		}
	}

	env := replaceHome(os.Environ(), u.UID, u.Home)
	pathEnv, _ := spec.LookupEnv(env, "PATH")
	path, err := rootfs.LookPath("/", cmd[0], pathEnv)
	if err != nil {
		return err
	}
	// 作業ディレクトリは run の作業ディレクトリのままにする。
	if err = syscall.Exec(path, cmd, env); err != nil { //nolint:gosec // 利用者が指定したコマンドを実行するのがこの関数の役割である
		return &ExecError{Path: path, Err: err}
	}
	return nil
}

// execInService は、サービスの rootfs に chroot し、/ に移って、環境変数 env だけで cmd を exec する。
// env は execEnv で決めたサービスの環境変数である。
// ユーザーは切り替えず、ケーパビリティも落とさない。
// exec に成功すればプロセスが置き換わるので、返るのは失敗したときだけである。
func execInService(svc *spec.Service, env, cmd []string) error {
	// chroot の前に探索する。rootfs.LookPath は、chroot する前のプロセスから rootfs のパスを起点に探すためである。
	pathEnv, _ := spec.LookupEnv(env, "PATH")
	path, err := rootfs.LookPath(svc.Root, cmd[0], pathEnv)
	if err != nil {
		return err
	}
	if err := syscall.Chroot(svc.Root); err != nil {
		return fmt.Errorf("chroot %s: %w", svc.Root, err)
	}
	if err := os.Chdir("/"); err != nil {
		return fmt.Errorf("chdir /: %w", err)
	}
	if err := syscall.Exec(path, cmd, env); err != nil { //nolint:gosec // 利用者が指定したコマンドを実行するのがこの関数の役割である
		return &ExecError{Path: path, Err: err}
	}
	return nil
}

// lastCap は、path（通常は capLastCapPath）から、カーネルが知るケーパビリティの最大の番号を読んで返す。
// 読めない場合、前後の空白を除いた内容が 10 進の整数でない場合、負の数の場合は fallbackLastCap を返す。
// /proc を mount していないコンテナでも、権限を落とす処理を止めないためである。
func lastCap(path string) int {
	data, err := os.ReadFile(path) //nolint:gosec // G304: 読むのは、呼び出し側が渡す capLastCapPath かテストのファイルである
	if err != nil {
		return fallbackLastCap
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || n < 0 {
		return fallbackLastCap
	}
	return n
}

// dropBoundingSet は、bounding set から 0 から lastCap までのケーパビリティを落とす。
// カーネルが知らない番号の EINVAL は無視する。
func dropBoundingSet() error {
	last := lastCap(capLastCapPath)
	for c := 0; c <= last; c++ {
		err := unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(c), 0, 0, 0)
		if err != nil && !errors.Is(err, unix.EINVAL) {
			return fmt.Errorf("drop capability %d from bounding set: %w", c, err)
		}
	}
	return nil
}

// clearAmbientSet は、ambient set を空にする。
// ambient set を持たないカーネル（Linux 4.3 より前）の EINVAL は無視する。
func clearAmbientSet() error {
	err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0)
	if err != nil && !errors.Is(err, unix.EINVAL) {
		return fmt.Errorf("clear ambient capabilities: %w", err)
	}
	return nil
}

// switchUser は、補助グループ、gid、uid の順に u へ切り替える。
// uid が 0 でも、補助グループと gid は u の値に切り替える。
// syscall の Setgroups、Setgid、Setuid は、プロセスのすべてのスレッドに適用される。
func switchUser(u spec.RunnerUser) error {
	groups := make([]int, len(u.Groups))
	for i, g := range u.Groups {
		groups[i] = int(g)
	}
	if err := syscall.Setgroups(groups); err != nil {
		return fmt.Errorf("set supplementary groups %v: %w", u.Groups, err)
	}
	if err := syscall.Setgid(int(u.GID)); err != nil {
		return fmt.Errorf("set gid %d: %w", u.GID, err)
	}
	if err := syscall.Setuid(int(u.UID)); err != nil {
		return fmt.Errorf("set uid %d: %w", u.UID, err)
	}
	return nil
}

// clearCapabilities は、呼び出したスレッドの effective、permitted、inheritable を空にする。
func clearCapabilities() error {
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	// バージョン 3 では、64 個のケーパビリティを 32 ビットずつ 2 つの要素で表す。
	var data [2]unix.CapUserData
	if err := unix.Capset(&hdr, &data[0]); err != nil {
		return fmt.Errorf("clear capabilities: %w", err)
	}
	return nil
}
