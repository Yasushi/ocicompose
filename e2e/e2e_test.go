//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	// runnerImage は、examples/runner-debian から作る runner イメージのタグである。
	// E2E テストの compose ファイルの x-ocicompose.base が、docker-daemon: の接頭辞を付けてこのタグを指す。
	// e2e/testdata/pull/local/compose.yml だけは、--pull の確認のために接頭辞なしで指す。
	runnerImage = "ocicompose-e2e/runner-debian:latest"

	// commandTimeout は、外部のコマンド 1 回あたりの待ち時間の上限である。
	// 初回は公式のイメージの取得と mysql の初期化に時間がかかるので、長めに取る。
	commandTimeout = 10 * time.Minute
)

// 統合イメージを起動する docker run のオプションである。
var (
	// privilegedRunArgs は、公式イメージを動かすのに必要なオプションである（docs/design.md の「コンテナに必要な権限」）。
	// label=disable は、SELinux が有効なホスト（macOS の podman machine など）で /proc の mount を拒否されないために付ける。
	// SELinux を使わないホストでは何も変わらない。
	privilegedRunArgs = []string{"--cap-add", "SYS_ADMIN", "--security-opt", "apparmor=unconfined", "--security-opt", "label=disable"}
	// fallbackRunArgs は、代替モードの確認に使うオプションである。--cap-add SYS_ADMIN を付けない。
	// MKNOD は代替モードが /dev のデバイスを作るのに使う。Docker は既定で付けるが、podman は付けないので明示する。
	fallbackRunArgs = []string{"--cap-add", "MKNOD"}
)

// officialImages は、E2E テストの compose ファイルが接頭辞なしで指す公式のイメージである。
var officialImages = []string{"mysql:8.4", "redis:7", "busybox"}

var (
	// ocicomposeBin は、make build で作ったホスト用 CLI の絶対パスである。
	ocicomposeBin string
	// repoRoot は、リポジトリのルートの絶対パスである。
	repoRoot string
	// nameSuffix は、作るイメージとコンテナの名前の末尾に付ける文字列である。
	// 同時に複数の make e2e を実行しても、名前が衝突しないようにする。
	nameSuffix = fmt.Sprintf("%d", os.Getpid())
	// containerSeq は、containerName が使う通し番号である。テストは並行に実行しないので、排他制御は要らない。
	containerSeq int
)

// TestMain は、E2E テストの前提を確かめ、runner イメージと公式のイメージを用意してからテストを実行する。
// 前提が満たされない場合は、テストを飛ばさずに失敗にする。
// make e2e は Docker があることを前提に実行するものであり、成功として飛ばすと確かめていないことに気付けないためである。
func TestMain(m *testing.M) {
	if err := setup(); err != nil {
		fmt.Fprintf(os.Stderr, "E2E テストの準備に失敗した: %v\n", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// setup は、ホスト用 CLI と Docker を確かめ、runner イメージを作り、公式のイメージを取得する。
func setup() error {
	bin := os.Getenv("OCICOMPOSE_BIN")
	if bin == "" {
		return errors.New("環境変数 OCICOMPOSE_BIN にホスト用 CLI のパスを指定していない（make e2e で実行する）")
	}
	abs, err := filepath.Abs(bin)
	if err != nil {
		return fmt.Errorf("OCICOMPOSE_BIN の絶対パスを得られない: %w", err)
	}
	if _, err = os.Stat(abs); err != nil { //nolint:gosec // G703: 開発者が make e2e で指定するホスト用 CLI のパスである。
		return fmt.Errorf("OCICOMPOSE_BIN のホスト用 CLI がない: %w", err)
	}
	ocicomposeBin = abs

	// テストはパッケージのディレクトリ（e2e/）で実行されるので、その親がリポジトリのルートである。
	if repoRoot, err = filepath.Abs(".."); err != nil {
		return fmt.Errorf("リポジトリのルートの絶対パスを得られない: %w", err)
	}

	if _, err = exec.LookPath("docker"); err != nil {
		return fmt.Errorf("docker CLI が見つからない: %w", err)
	}
	if out, err := dockerOutput("info"); err != nil {
		return fmt.Errorf("docker info が失敗した（Docker が起動していない）: %w\n%s", err, out)
	}
	// TestComposeBuild は、docker compose でビルドしたイメージを使うことを確かめるので、docker compose が要る。
	if out, err := dockerOutput("compose", "version"); err != nil {
		return fmt.Errorf("docker compose version が失敗した（docker compose がない）: %w\n%s", err, out)
	}
	// runner イメージは次の実行で再利用するために、テストの終了時に消さない。
	// --load は、ビルドの結果をローカルのイメージとして必ず読み込ませるために付ける。
	// 接続先が podman のときの buildx は docker-container ドライバーを使い、--load がなければ結果をビルドキャッシュにだけ残す。
	if out, err := dockerOutput("build", "--load", "-t", runnerImage, filepath.Join(repoRoot, "examples", "runner-debian")); err != nil {
		return fmt.Errorf("runner イメージ %s を作れない: %w\n%s", runnerImage, err, out)
	}
	// 既定の --pull missing のビルドが、ホストの状態によらずローカルの Docker から読む経路を通るように、公式のイメージを取得しておく。
	// runner イメージと同じく、次の実行で再利用するために消さない。
	for _, image := range officialImages {
		if out, err := dockerOutput("pull", image); err != nil {
			return fmt.Errorf("公式のイメージ %s を取得できない: %w\n%s", image, err, out)
		}
	}
	return nil
}

// result は、外部のコマンドの実行結果である。
type result struct {
	// stdout と stderr は別々に受け取った出力を、前後の空白や改行も含めて加工せずに保持する。
	stdout string
	stderr string
	// code はコマンドが終わったときの終了コードである。シグナルで終わった場合は -1 になる（exec.ExitError.ExitCode の値）。
	code int
}

// String は、失敗したときのログに使うため、終了コードと出力をまとめた文字列を返す。
func (r result) String() string {
	return fmt.Sprintf("終了コード: %d\n--- 標準出力 ---\n%s\n--- 標準エラー出力 ---\n%s", r.code, r.stdout, r.stderr)
}

// command は、外部のコマンドを実行して結果を返す。
// コマンドが 0 以外の終了コードで終わっても失敗にはせず、終了コードを返す。
// コマンドを起動できない場合と、commandTimeout を超えた場合はテストを止める。
func command(t *testing.T, name string, args ...string) result {
	t.Helper()
	return commandEnv(t, nil, name, args...)
}

// commandEnv は、command と同じく外部のコマンドを実行する。
// env は、テストの環境変数に加える KEY=VALUE の並びである。同じ名前の環境変数は env の値で上書きする。
func commandEnv(t *testing.T, env []string, name string, args ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: 実行するのは docker とホスト用 CLI だけで、引数はテストの中で組み立てたものである。
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	r := result{stdout: stdout.String(), stderr: stderr.String()}
	var exitErr *exec.ExitError
	switch {
	case ctx.Err() != nil:
		t.Fatalf("%s %s が %s 以内に終わらなかった\n%s", name, strings.Join(args, " "), commandTimeout, r)
	case errors.As(err, &exitErr):
		r.code = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("%s %s を実行できない: %v", name, strings.Join(args, " "), err)
	}
	return r
}

// buildImage は、compose ファイルから統合イメージを作って手元の Docker に読み込み、そのタグを返す。
// 統合イメージは、テストの終了時に消す。
func buildImage(t *testing.T, composeFile, name string) string {
	t.Helper()
	tag, _ := buildImageWithLog(t, composeFile, name)
	return tag
}

// buildImageWithLog は、buildImage と同じく統合イメージを作り、そのタグと、build の実行結果（ビルドのログは標準エラー出力）を返す。
// extraArgs は、build に加えるオプションである。
func buildImageWithLog(t *testing.T, composeFile, name string, extraArgs ...string) (string, result) {
	t.Helper()
	tag := fmt.Sprintf("ocicompose-e2e/%s:%s", name, nameSuffix)
	args := append([]string{"build", "-f", composeFile, "-t", tag, "--load"}, extraArgs...)
	r := command(t, ocicomposeBin, args...)
	t.Cleanup(func() {
		// テストの成否によらず消す。失敗しても後続のテストには影響しないので、ログに残すだけにする。
		if out, err := dockerOutput("image", "rm", "-f", tag); err != nil {
			t.Logf("統合イメージ %s を消せなかった: %v\n%s", tag, err, out)
		}
	})
	if r.code != 0 {
		t.Fatalf("統合イメージ %s を作れなかった\n%s", tag, r)
	}
	t.Logf("統合イメージ %s を作った", tag)
	return tag, r
}

// runContainer は、統合イメージを docker run --rm で起動し、テストコマンドの終了まで待って結果を返す。
// workDir を空でなくすと、そのディレクトリを /work に bind mount する。
// コンテナは、テストが途中で止まった場合に備えて、テストの終了時に docker rm -f で消す。
func runContainer(t *testing.T, image string, runArgs []string, workDir string, testCommand ...string) result {
	t.Helper()
	container := containerName(t)
	args := []string{"run", "--rm", "--name", container}
	args = append(args, runArgs...)
	if workDir != "" {
		args = append(args, "-v", workDir+":/work")
	}
	args = append(args, image)
	args = append(args, testCommand...)
	return command(t, "docker", args...)
}

// containerName は、テストごとに一意なコンテナの名前を返し、テストの終了時にそのコンテナを消すよう登録する。
func containerName(t *testing.T) string {
	t.Helper()
	// サブテストの名前は日本語や記号を含むので、コンテナの名前には通し番号を使う。
	containerSeq++
	name := fmt.Sprintf("ocicompose-e2e-%s-%d", nameSuffix, containerSeq)
	t.Cleanup(func() {
		// --rm で消えたあとは、存在しないコンテナの削除になり失敗する。これは正常なので、結果を見ない。
		_, _ = dockerOutput("rm", "-f", name)
	})
	return name
}

// dockerOutput は、docker を commandTimeout を上限に実行し、標準出力と標準エラー出力をまとめて返す。
// *testing.T を使えない場面（TestMain の準備と、t.Cleanup の中の後始末）で使う。
// t.Context は、TestMain にはなく、t.Cleanup の呼び出しの前に取り消されるので、取り消されないコンテキストを起点にする。
// 上限はコマンドごとに数える。準備で続けて実行する docker build と docker pull が、前のコマンドの時間を分け合わないようにするためである。
func dockerOutput(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "docker", args...).CombinedOutput() //nolint:gosec // G204: 引数は、テストの中で組み立てたものである。
}

// TestMySQLRedis は、examples/mysql-redis の統合イメージを作って起動し、init と run の動作を確かめる。
func TestMySQLRedis(t *testing.T) {
	composeFile := filepath.Join(repoRoot, "examples", "mysql-redis", "compose.yml")
	image, build := buildImageWithLog(t, composeFile, "mysql-redis")

	// 既定の --pull missing では、setup が取得した公式のイメージをローカルの Docker から読む。
	t.Run("既定の取得元", func(t *testing.T) {
		checkBuildLog(t, build,
			"fetched image mysql:8.4 for service db from the local Docker",
			"fetched image redis:7 for service cache from the local Docker")
	})

	// --pull always では、ローカルの Docker にある公式のイメージも Docker Hub から取得する。
	// Docker Hub への接続先を書き換える処理（internal/image の hubTransport）を通る経路の確認を兼ねる。
	// runner イメージは docker-daemon: で指しているので、--pull always でもローカルの Docker から読む。
	t.Run("--pull always", func(t *testing.T) {
		alwaysImage, alwaysBuild := buildImageWithLog(t, composeFile, "mysql-redis-always", "--pull", "always")
		checkBuildLog(t, alwaysBuild,
			"fetched runner image docker-daemon:"+runnerImage+" from the local Docker",
			"fetched image mysql:8.4 for service db from the registry",
			"fetched image redis:7 for service cache from the registry")
		checkIT(t, alwaysImage)
	})

	// docker-daemon: で取得した runner イメージと、2 つのサービスが統合イメージに入っていることを、ラベルで確かめる。
	// ラベルの値は、サービス名を昇順にカンマでつないだ文字列である。
	t.Run("docker-daemon での取得と --load", func(t *testing.T) {
		r := command(t, "docker", "image", "inspect", "--format", `{{index .Config.Labels "io.ocicompose.services"}}`, image)
		if r.code != 0 {
			t.Fatalf("docker image inspect が失敗した\n%s", r)
		}
		got := strings.Split(strings.TrimSpace(r.stdout), ",")
		for _, want := range []string{"cache", "db"} {
			if !slices.Contains(got, want) {
				t.Errorf("ラベル io.ocicompose.services = %q に、サービス %s が含まれていない", r.stdout, want)
			}
		}
	})

	// runner の rootfs から、サービス名と既定のポートで mysql と redis に接続できることを確かめる。
	t.Run("起動と結合テスト", func(t *testing.T) {
		checkIT(t, image)
	})

	// テストコマンドの終了コードが、そのまま docker run の終了コードになることを確かめる。
	t.Run("テストコマンドの終了コード", func(t *testing.T) {
		r := runContainer(t, image, privilegedRunArgs, "", "sh", "-c", "exit 3")
		if r.code != 3 {
			t.Errorf("終了コードが 3 でない\n%s", r)
		}
	})

	// 公式の mysql と redis も、docker stop で SIGTERM によって止まり、init が SIGKILL を送らない。
	t.Run("公式イメージの停止", func(t *testing.T) {
		r := startAndStop(t, image, privilegedRunArgs, trapCommand...)
		if r.code != sigtermExitCode {
			t.Errorf("コンテナの終了コードが %d でない\n%s", sigtermExitCode, r)
		}
		if strings.Contains(r.logs.stderr, "SIGKILL") {
			t.Errorf("init が SIGKILL を送った\n%s", r)
		}
		for _, name := range []string{"db", "cache"} {
			if lineIndex(r.logs.stderr, name+": stopped") < 0 {
				t.Errorf("init のログに %s: stopped がない\n%s", name, r)
			}
		}
	})

	// x-ocicompose.user を指定しなければ、runner イメージの USER（runner、uid 1000）で実行する。
	t.Run("権限を落とした結果（uid 1000）", func(t *testing.T) {
		checkPrivileges(t, image, "1000")
	})

	// x-ocicompose.user: "0" でも、ケーパビリティがないので mount、書き込み、シグナルが失敗することを確かめる。
	// x-ocicompose.user は compose ファイルの値なので、書き換えた compose ファイルから別の統合イメージを作る。
	t.Run("権限を落とした結果（uid 0）", func(t *testing.T) {
		src, err := os.ReadFile(composeFile) //nolint:gosec // G304: リポジトリの中の決まったファイルを読む。
		if err != nil {
			t.Fatalf("compose ファイルを読めない: %v", err)
		}
		const anchor = "x-ocicompose:\n"
		if !bytes.Contains(src, []byte(anchor)) {
			t.Fatalf("compose ファイルに %q の行がなく、x-ocicompose.user を加えられない", anchor)
		}
		modified := bytes.Replace(src, []byte(anchor), []byte(anchor+"  user: \"0\"\n"), 1)
		rootCompose := filepath.Join(t.TempDir(), "compose.yml")
		if err = os.WriteFile(rootCompose, modified, 0o600); err != nil { //nolint:gosec // G703: rootCompose は t.TempDir() の下のパスである。
			t.Fatalf("書き換えた compose ファイルを書けない: %v", err)
		}
		rootImage := buildImage(t, rootCompose, "mysql-redis-root")
		checkPrivileges(t, rootImage, "0")
	})
}

// checkIT は、examples/mysql-redis の統合イメージで it.sh をテストコマンドとして実行し、成功することを確かめる。
func checkIT(t *testing.T, image string) {
	t.Helper()
	r := runContainer(t, image, privilegedRunArgs, filepath.Join(repoRoot, "examples", "mysql-redis"), "./it.sh")
	if r.code != 0 {
		t.Fatalf("it.sh が終了コード 0 で終わらなかった\n%s", r)
	}
	if !hasLine(r.stdout, "IT OK") {
		t.Errorf("it.sh の出力に IT OK がない\n%s", r)
	}
}

// checkPrivileges は、e2e/testdata/check.sh をテストコマンドとして実行し、権限を落とした結果を確かめる。
// wantUID は、テストコマンドの uid の期待値である。uid によらず、ケーパビリティがないことを確かめる。
func checkPrivileges(t *testing.T, image, wantUID string) {
	t.Helper()
	r := runContainer(t, image, privilegedRunArgs, filepath.Join(repoRoot, "e2e", "testdata"), "./check.sh")
	if r.code != 0 {
		t.Fatalf("check.sh が終了コード 0 で終わらなかった\n%s", r)
	}
	got := parseItems(r.stdout)
	want := []struct {
		key   string
		value string
		// reason は、期待する結果になる理由である。失敗したときのログに出す。
		reason string
	}{
		{"uid", wantUID, "x-ocicompose.user か runner イメージの USER のユーザーで実行する"},
		{"CapEff", "0000000000000000", "有効なケーパビリティをすべて落とす"},
		{"CapBnd", "0000000000000000", "バウンディングセットからもケーパビリティをすべて落とす"},
		{"NoNewPrivs", "1", "no_new_privs を立てる"},
		{"mount", "denied", "CAP_SYS_ADMIN がないので mount できない"},
		{"write", "denied", "CAP_DAC_OVERRIDE がないので、mysqld の所有のファイルに追記できない"},
		{"signal", "denied", "CAP_KILL がなく uid も違うので、mysqld にシグナルを送れない"},
	}
	for _, w := range want {
		t.Run(w.key, func(t *testing.T) {
			v, ok := got[w.key]
			if !ok {
				t.Fatalf("check.sh の出力に %s の行がない\n%s", w.key, r)
			}
			if v != w.value {
				t.Errorf("%s = %q、期待する値は %q（%s）\n%s", w.key, v, w.value, w.reason, r)
			}
		})
	}
}

// parseItems は、check.sh の出力から "<項目>: <値>" の行を取り出す。
// 標準出力にはサービスの出力（"<サービス名>| " で始まる行）も混ざるので、項目の行だけを選ぶ。
func parseItems(stdout string) map[string]string {
	items := map[string]string{}
	for line := range strings.Lines(stdout) {
		line = strings.TrimRight(line, "\n")
		if strings.Contains(line, "| ") {
			continue
		}
		key, value, ok := strings.Cut(line, ": ")
		if !ok || strings.ContainsAny(key, " \t") {
			continue
		}
		items[key] = value
	}
	return items
}

// hasLine は、出力に want とちょうど一致する行があるかを返す。
func hasLine(out, want string) bool {
	for line := range strings.Lines(out) {
		if strings.TrimRight(line, "\n") == want {
			return true
		}
	}
	return false
}

// TestFallback は、--cap-add SYS_ADMIN なしで起動したときに、init が代替モードで続けることを確かめる。
func TestFallback(t *testing.T) {
	image := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "fallback", "compose.yml"), "fallback")

	// mount できなくても終了コード 0 で終わり、代替モードに切り替えた旨と、付けるべきオプションの案内がログに出る。
	t.Run("代替モードのログ", func(t *testing.T) {
		r := runContainer(t, image, fallbackRunArgs, "", "true")
		if r.code != 0 {
			t.Fatalf("終了コード 0 で終わらなかった\n%s", r)
		}
		for _, want := range []string{
			"falling back to device nodes without /proc and /sys",
			"add --cap-add SYS_ADMIN to docker run",
		} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("init のログに %q がない\n%s", want, r)
			}
		}
	})

	// 代替モードで作った /dev に、基本的なデバイスがあることを、サービスの rootfs の中で確かめる。
	t.Run("代替モードの /dev", func(t *testing.T) {
		container := containerName(t)
		args := append([]string{"run", "-d", "--rm", "--name", container}, fallbackRunArgs...)
		args = append(args, image)
		if r := command(t, "docker", args...); r.code != 0 {
			t.Fatalf("コンテナを起動できなかった\n%s", r)
		}
		// サービスの起動を待ってから、サービスの rootfs を見る。box はヘルスチェックがないので、起動すれば準備完了になる。
		if r := command(t, "docker", "exec", container, "/.ocicompose/ocicompose", "wait", "--timeout", "1m"); r.code != 0 {
			t.Fatalf("準備完了にならなかった\n%s", r)
		}
		r := command(t, "docker", "exec", container, "/.ocicompose/ocicompose", "exec", "box", "ls", "/dev")
		if r.code != 0 {
			t.Fatalf("サービスの rootfs で ls /dev が失敗した\n%s", r)
		}
		for _, dev := range []string{"null", "zero", "urandom"} {
			if !hasLine(r.stdout, dev) {
				t.Errorf("/dev に %s がない\n%s", dev, r)
			}
		}
	})
}

// TestShortPath は、イメージ内用バイナリを、統合イメージに置いたシンボリックリンク /oc で呼べることを確かめる。
//
// サービスの中身には関係しないので、サービス box だけを持つ e2e/testdata/fallback の compose ファイルを使う。
// 1 つのコンテナをテストコマンドなしで起動し、docker exec で /oc の各サブコマンドを呼ぶ。
// 実体のパス /.ocicompose/ocicompose で呼べることは、ほかのテストが確かめている。
func TestShortPath(t *testing.T) {
	image := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "fallback", "compose.yml"), "short-path")

	container := containerName(t)
	args := append([]string{"run", "-d", "--rm", "--name", container}, privilegedRunArgs...)
	args = append(args, image)
	if r := command(t, "docker", args...); r.code != 0 {
		t.Fatalf("コンテナを起動できなかった\n%s", r)
	}

	// リンク先は、runner イメージの readlink で読む。
	t.Run("リンク先", func(t *testing.T) {
		r := command(t, "docker", "exec", container, "readlink", "/oc")
		if got := strings.TrimSpace(r.stdout); r.code != 0 || got != "/.ocicompose/ocicompose" {
			t.Errorf("/oc のリンク先が %q、期待値は /.ocicompose/ocicompose\n%s", got, r)
		}
	})

	// run と exec より先に wait を呼び、サービスが起動した状態で残りを確かめる。
	if r := command(t, "docker", "exec", container, "/oc", "wait", "--timeout", "1m"); r.code != 0 {
		t.Fatalf("/oc wait が終了コード 0 で終わらなかった\n%s", r)
	}

	t.Run("run", func(t *testing.T) {
		if r := command(t, "docker", "exec", container, "/oc", "run", "--", "true"); r.code != 0 {
			t.Errorf("/oc run が終了コード 0 で終わらなかった\n%s", r)
		}
	})

	t.Run("exec", func(t *testing.T) {
		if r := command(t, "docker", "exec", container, "/oc", "exec", "box", "true"); r.code != 0 {
			t.Errorf("/oc exec が終了コード 0 で終わらなかった\n%s", r)
		}
	})

	// 同じバイナリを呼んでいることを、実体のパスで呼んだ version の出力と比べて確かめる。
	t.Run("version", func(t *testing.T) {
		link := command(t, "docker", "exec", container, "/oc", "version")
		if link.code != 0 {
			t.Fatalf("/oc version が終了コード 0 で終わらなかった\n%s", link)
		}
		bin := command(t, "docker", "exec", container, "/.ocicompose/ocicompose", "version")
		if bin.code != 0 {
			t.Fatalf("/.ocicompose/ocicompose version が終了コード 0 で終わらなかった\n%s", bin)
		}
		if link.stdout != bin.stdout {
			t.Errorf("/oc version の出力が %q、期待値は実体のパスで呼んだときの %q", link.stdout, bin.stdout)
		}
	})
}
