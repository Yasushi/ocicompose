//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// unreachableDocker は、docker CLI の接続先を、存在しないソケットにする環境変数である。
// DOCKER_HOST は docker context と DOCKER_CONTEXT より優先するので、開発者の設定によらず接続に失敗する。
const unreachableDocker = "DOCKER_HOST=unix:///nonexistent/docker.sock"

// TestPull は、接頭辞なしの参照の取得元が --pull の値で決まることを確かめる（docs/design.md の「イメージの取得」）。
//
// docker CLI とデーモンを使う経路は単体テストで確かめられないので、ここで確かめる。
// 公式のイメージでの既定の動作と --pull always は、TestMySQLRedis でも確かめる。
func TestPull(t *testing.T) {
	testdata := filepath.Join(repoRoot, "e2e", "testdata", "pull")

	// ローカルの Docker にだけあるタグを、runner イメージとサービスの両方で使う。
	t.Run("ローカルにだけあるイメージ", func(t *testing.T) {
		composeFile := filepath.Join(testdata, "local", "compose.yml")
		wantLog := []string{
			"fetched runner image " + runnerImage + " from the local Docker",
			"fetched image " + runnerImage + " for service app from the local Docker",
		}

		t.Run("missing", func(t *testing.T) {
			image, build := buildImageWithLog(t, composeFile, "pull-local", "--pull", "missing")
			checkBuildLog(t, build, wantLog...)
			if r := runContainer(t, image, privilegedRunArgs, "", "true"); r.code != 0 {
				t.Errorf("統合イメージの起動が終了コード 0 で終わらなかった\n%s", r)
			}
		})

		t.Run("never", func(t *testing.T) {
			checkBuildLog(t, succeedBuild(t, nil, composeFile, "--pull", "never"), wantLog...)
		})

		// デーモンに接続できないときは、missing でもレジストリに切り替えない。
		t.Run("missing でデーモンに接続できない", func(t *testing.T) {
			r := failBuild(t, []string{unreachableDocker}, composeFile, "--pull", "missing")
			checkBuildError(t, r, "look up the image in the local Docker", "--pull always")
		})
		t.Run("never でデーモンに接続できない", func(t *testing.T) {
			r := failBuild(t, []string{unreachableDocker}, composeFile, "--pull", "never")
			checkBuildError(t, r, "look up the image in the local Docker")
			// --pull never を指定した利用者には、レジストリからの取得を勧めない。
			checkNotInStderr(t, r, "--pull always")
		})
	})

	t.Run("レジストリからの取得", func(t *testing.T) {
		composeFile := filepath.Join(testdata, "registry", "compose.yml")
		const wantLog = "fetched image busybox for service box from the registry"

		// デーモンに接続できなくても成功することで、always がローカルの Docker を調べないことを確かめる。
		t.Run("always はデーモンに接続しない", func(t *testing.T) {
			checkBuildLog(t, succeedBuild(t, []string{unreachableDocker}, composeFile, "--pull", "always"), wantLog)
		})

		// ホスト用 CLI は絶対パスで起動するので、PATH を空のディレクトリにしても起動できる。
		// DOCKER_CONFIG も空のディレクトリにして、credential helper を使わせない。
		// Docker Desktop は ~/.docker/config.json に credsStore を設定する。PATH が空だと docker-credential-* も見つからず、
		// 公開のイメージでも認証情報の取得のエラーで失敗するためである。
		t.Run("missing で docker CLI がない", func(t *testing.T) {
			empty := t.TempDir()
			r := succeedBuild(t, []string{"PATH=" + empty, "DOCKER_CONFIG=" + empty}, composeFile, "--pull", "missing")
			checkBuildLog(t, r, wantLog)
			const notice = "docker command not found in PATH; pulling images without a prefix from the registry"
			if got := strings.Count(r.stderr, notice); got != 1 {
				t.Errorf("ビルドのログに %q が %d 回ある。1 回だけを期待した\n%s", notice, got, r)
			}
		})
	})

	// docker image inspect の文言（No such image）で、イメージがないことを判定できることを確かめる。
	// Docker Hub にもこのリポジトリはないので、missing のレジストリからの取得も失敗する。
	t.Run("ローカルにない参照", func(t *testing.T) {
		composeFile := writeServiceCompose(t, "ocicompose-e2e/absent:"+nameSuffix)

		t.Run("never", func(t *testing.T) {
			r := failBuild(t, nil, composeFile, "--pull", "never")
			checkBuildError(t, r, "not found in the local Docker, and --pull never")
		})
		t.Run("missing", func(t *testing.T) {
			r := failBuild(t, nil, composeFile, "--pull", "missing")
			checkBuildError(t, r, "not found in the local Docker; pull from registry")
		})
	})

	hostPlatform, otherPlatform := hostLinuxPlatform(), otherLinuxPlatform()

	t.Run("ほかのプラットフォームのイメージ", func(t *testing.T) {
		tag := buildArchImage(t, "pull-arch", otherPlatform)
		composeFile := writeServiceCompose(t, tag)
		// --platform を省くと、対象はホストのプラットフォームになる。
		wantError := []string{
			"not for the target platform " + hostPlatform,
			"docker pull --platform " + hostPlatform + " " + tag,
		}

		t.Run("missing での不一致", func(t *testing.T) {
			r := failBuild(t, nil, composeFile, "--pull", "missing")
			checkBuildError(t, r, append(wantError, "--pull always")...)
		})
		t.Run("never での不一致", func(t *testing.T) {
			r := failBuild(t, nil, composeFile, "--pull", "never")
			checkBuildError(t, r, wantError...)
			checkNotInStderr(t, r, "--pull always")
		})
		// ローカルのイメージのプラットフォームと --platform が一致するので、ホストと異なっていても読める。
		t.Run("--platform との一致", func(t *testing.T) {
			r := succeedBuild(t, nil, composeFile, "--platform", otherPlatform)
			checkBuildLog(t, r, "fetched image "+tag+" for service app from the local Docker")
		})
	})

	// プラットフォームを指定しない docker image inspect は、ホストのプラットフォームを返す。
	// ホストと異なるプラットフォームを対象にし、--platform を付けて調べ直す経路を確かめる。
	t.Run("複数のプラットフォームを持つイメージ", func(t *testing.T) {
		info := command(t, "docker", "info", "--format", "{{json .DriverStatus}}")
		if info.code != 0 {
			t.Fatalf("docker info が失敗した\n%s", info)
		}
		if !strings.Contains(info.stdout, "io.containerd.snapshotter") {
			t.Skip("classic の image store は、複数のプラットフォームのイメージを 1 つの参照に持てない")
		}
		tag := buildArchImage(t, "pull-multi", "linux/amd64,linux/arm64")
		r := succeedBuild(t, nil, writeServiceCompose(t, tag), "--platform", otherPlatform)
		checkBuildLog(t, r, "fetched image "+tag+" for service app from the local Docker")
	})
}

// oldDockerAPI は、docker CLI に、docker save --platform を使えない古い API でデーモンと通信させる環境変数である。
// 1.44 は、podman 5.8 以降の Docker 互換 API の版であり、Docker Engine 29 が受け付ける最も古い版でもある。
const oldDockerAPI = "DOCKER_API_VERSION=1.44"

// TestOldDockerAPI は、API の版が古いデーモン（podman と Docker Engine 27 以前）でも、ローカルのイメージを読めることを確かめる。
// busybox は、テストの準備でホストのプラットフォームのものを取得してある。
func TestOldDockerAPI(t *testing.T) {
	// 前提の確認である。docker CLI が 1.44 で --platform を拒まなくなると、以下のテストは古い API の経路を確かめない。
	r := commandEnv(t, []string{oldDockerAPI}, "docker", "save", "--platform", hostLinuxPlatform(), "-o", filepath.Join(t.TempDir(), "image.tar"), "busybox")
	if r.code == 0 || !strings.Contains(r.stderr, "requires API version") {
		t.Fatalf("古い API で docker save --platform が拒まれない\n%s", r)
	}

	// どちらの参照も docker save で読む。
	for _, ref := range []string{"docker-daemon:busybox", "busybox"} {
		t.Run(ref, func(t *testing.T) {
			r := succeedBuild(t, []string{oldDockerAPI}, writeServiceCompose(t, ref))
			checkBuildLog(t, r, "fetched image "+ref+" for service app from the local Docker")
		})
	}

	// プラットフォームを選べないので、ホストのプラットフォームのイメージが返る。それを使わずにエラーにする。
	// デーモンの API が 1.44 より古ければ docker CLI がさらに版を下げるので、メッセージの版の値は確かめない。
	t.Run("ほかのプラットフォーム", func(t *testing.T) {
		otherPlatform := otherLinuxPlatform()
		r := failBuild(t, []string{oldDockerAPI}, writeServiceCompose(t, "docker-daemon:busybox"), "--platform", otherPlatform)
		checkBuildError(t, r, "but the target platform is "+otherPlatform, "docker save cannot select a platform because the Docker API version is ")
	})
}

// hostLinuxPlatform は、ホストのアーキテクチャの linux のプラットフォーム（linux/amd64 など）を返す。
func hostLinuxPlatform() string {
	return "linux/" + runtime.GOARCH
}

// otherLinuxPlatform は、ホストと異なるアーキテクチャの linux のプラットフォームを返す。
// ホストのアーキテクチャは amd64 か arm64 である（internal/embedded の SupportedArchs）ので、もう一方を返す。
// プラットフォームの不一致を起こすイメージを作るのに使う。RUN のない Dockerfile から作るので、エミュレーションは要らない。
func otherLinuxPlatform() string {
	if runtime.GOARCH == "arm64" {
		return "linux/amd64"
	}
	return "linux/arm64"
}

// buildArchImage は、e2e/testdata/pull/arch から platforms（カンマ区切り）のイメージを作り、そのタグを返す。
// --load を付ける理由は setup と同じである。イメージは、テストの終了時に消す。
func buildArchImage(t *testing.T, name, platforms string) string {
	t.Helper()
	tag := fmt.Sprintf("ocicompose-e2e/%s:%s", name, nameSuffix)
	r := command(t, "docker", "build", "--load", "--platform", platforms, "-t", tag, filepath.Join(repoRoot, "e2e", "testdata", "pull", "arch"))
	if r.code != 0 {
		t.Fatalf("%s のイメージ %s を作れなかった\n%s", platforms, tag, r)
	}
	t.Cleanup(func() {
		if out, err := dockerOutput("image", "rm", "-f", tag); err != nil {
			t.Logf("イメージ %s を消せなかった: %v\n%s", tag, err, out)
		}
	})
	return tag
}

// writeServiceCompose は、イメージ image を接頭辞なしで使うサービス app だけの compose ファイルを書き、そのパスを返す。
// タグがテストの実行ごとに変わるイメージを指すために使う。
func writeServiceCompose(t *testing.T, image string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "compose.yml")
	if err := os.WriteFile(p, []byte("services:\n  app:\n    image: "+image+"\n"), 0o600); err != nil {
		t.Fatalf("compose ファイルを書けない: %v", err)
	}
	return p
}

// runTarBuild は、環境変数 env を加え、-o で統合イメージを tar に書き出す build を実行し、実行結果と -o の書き出し先を返す。
// 終了コードは確かめない。成功を確かめるなら succeedBuild、失敗を確かめるなら failBuild を使う。
func runTarBuild(t *testing.T, env []string, composeFile string, extraArgs ...string) (r result, out string) {
	t.Helper()
	out = filepath.Join(t.TempDir(), "image.tar")
	args := append([]string{"build", "-f", composeFile, "-t", "ocicompose-e2e/pull:" + nameSuffix, "-o", out}, extraArgs...)
	return commandEnv(t, env, ocicomposeBin, args...), out
}

// succeedBuild は、runTarBuild の build が成功し、統合イメージを書き出したことを確かめ、実行結果を返す。
func succeedBuild(t *testing.T, env []string, composeFile string, extraArgs ...string) result {
	t.Helper()
	r, out := runTarBuild(t, env, composeFile, extraArgs...)
	if r.code != 0 {
		t.Fatalf("ビルドが終了コード 0 で終わらなかった\n%s", r)
	}
	if _, err := os.Stat(out); err != nil {
		t.Errorf("統合イメージが書き出されていない: %v\n%s", err, r)
	}
	return r
}

// failBuild は、runTarBuild の build が終了コード 1 で失敗したことを確かめ、実行結果を返す。
func failBuild(t *testing.T, env []string, composeFile string, extraArgs ...string) result {
	t.Helper()
	r, _ := runTarBuild(t, env, composeFile, extraArgs...)
	if r.code != 1 {
		t.Fatalf("ビルドが終了コード 1 で終わらなかった\n%s", r)
	}
	return r
}

// checkBuildLog は、ビルドのログに want とちょうど一致する行がそれぞれあることを確かめる。
func checkBuildLog(t *testing.T, build result, want ...string) {
	t.Helper()
	for _, w := range want {
		if !hasLine(build.stderr, w) {
			t.Errorf("ビルドのログに %q の行がない\n%s", w, build)
		}
	}
}

// checkBuildError は、失敗したビルドの標準エラー出力に want がそれぞれ含まれることを確かめる。
func checkBuildError(t *testing.T, build result, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(build.stderr, w) {
			t.Errorf("エラーメッセージに %q が含まれない\n%s", w, build)
		}
	}
}

// checkNotInStderr は、ビルドの標準エラー出力に unwanted が含まれないことを確かめる。
func checkNotInStderr(t *testing.T, build result, unwanted string) {
	t.Helper()
	if strings.Contains(build.stderr, unwanted) {
		t.Errorf("標準エラー出力に %q が含まれる\n%s", unwanted, build)
	}
}
