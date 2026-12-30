package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// TestParseBuildArgsNoBakeEnv は、--no-bake-env の解析と、使い方の表示を確かめる。
func TestParseBuildArgsNoBakeEnv(t *testing.T) {
	base := []string{"-t", "example/it:1", "--load"}
	for _, want := range []bool{false, true} {
		args := slices.Clone(base)
		if want {
			args = append(args, "--no-bake-env")
		}
		opts, err := parseBuildArgs(args)
		if err != nil {
			t.Fatalf("引数の解析に失敗した: %v", err)
		}
		if opts.noBakeEnv != want {
			t.Errorf("%q の noBakeEnv が %v、期待値は %v", args, opts.noBakeEnv, want)
		}
	}
	// 書式の行と、オプションの説明の行の両方に書く。
	for _, want := range []string{"[--bake-binds] [--no-bake-env] [--strict]", "\n  --no-bake-env  "} {
		if !strings.Contains(buildUsage, want) {
			t.Errorf("使い方に %q がない", want)
		}
	}
}

// setupNoBakeEnv は、サービスのイメージ、env_file のファイル a.env、compose ファイルを用意し、compose ファイルのパスを返す。
func setupNoBakeEnv(t *testing.T, e *buildEnv, envFile, composeBody string) string {
	t.Helper()
	writeTestImage(t, e.src, "svc.tar", linuxAmd64, v1.Config{Cmd: []string{"/bin/svc"}, Env: []string{"PATH=/usr/bin:/bin", "IMG=image"}},
		testLayer(t, testFile("bin/svc", "svc")))
	if err := os.WriteFile(filepath.Join(e.src, "a.env"), []byte(envFile), 0o600); err != nil {
		t.Fatalf("env_file のファイルを書き出せなかった: %v", err)
	}
	return writeCompose(t, e.src, composeBody)
}

// checkNoBakedValues は、services.json と統合イメージの設定ファイルのどちらにも、secrets の値がないことを確かめる。
// tar のバイト列を調べないのは、レイヤーが圧縮されていて、値があっても見つからないためである。
func checkNoBakedValues(t *testing.T, img v1.Image, s *spec.Spec, secrets ...string) {
	t.Helper()
	specJSON, err := spec.Marshal(s)
	if err != nil {
		t.Fatalf("services.json を書き出せなかった: %v", err)
	}
	config, err := img.RawConfigFile()
	if err != nil {
		t.Fatalf("統合イメージの設定ファイルを読めなかった: %v", err)
	}
	for _, secret := range secrets {
		if strings.Contains(string(specJSON), secret) {
			t.Errorf("services.json に値 %q が入っている\n%s", secret, specJSON)
		}
		if strings.Contains(string(config), secret) {
			t.Errorf("統合イメージの設定ファイルに値 %q が入っている\n%s", secret, config)
		}
	}
}

// TestBuildNoBakeEnv は、--no-bake-env で environment と env_file の値が統合イメージに入らず、
// 変数の名前が services.json、ラベル、ビルドのログに出ることを確かめる。
func TestBuildNoBakeEnv(t *testing.T) {
	const missing = "      - path: missing.env\n        required: "
	const composeBody = `services:
  only:
    image: docker-archive:svc.tar
    environment:
      OVR: secret-from-environment
      NEW: secret-new
      IMG: secret-img
      EMPTY: ""
    env_file:
      - a.env
`
	const envFile = "A=secret-from-env-file\nOVR=secret-overridden\nINH\n"

	t.Run("値を焼き込まない", func(t *testing.T) {
		e := newBuildEnv(t)
		// required: false のファイルは、存在しなくても読み飛ばす。
		composePath := setupNoBakeEnv(t, e, envFile, composeBody+missing+"false\n")
		out := filepath.Join(e.out, "image.tar")
		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64", "--no-bake-env")

		img, cf, _, s := loadOutput(t, out)
		// Env はイメージの ENV だけであり、compose と同じ名前の IMG にもイメージの値が残る。
		if want := []string{"PATH=/usr/bin:/bin", "IMG=image"}; !slices.Equal(s.Services[0].Env, want) {
			t.Errorf("services.json の Env が %q、期待値は %q", s.Services[0].Env, want)
		}
		// 名前は、env_file、environment の順に、最初に現れた位置に並ぶ。
		names := []string{"A", "OVR", "INH", "NEW", "IMG", "EMPTY"}
		if !slices.Equal(s.Services[0].RuntimeEnv, names) {
			t.Errorf("services.json の RuntimeEnv が %q、期待値は %q", s.Services[0].RuntimeEnv, names)
		}
		if got, want := cf.Config.Labels["io.ocicompose.runtime-env.only"], strings.Join(names, ","); got != want {
			t.Errorf("一覧のラベルが %q、期待値は %q", got, want)
		}
		if want := "service only: environment variables taken from the container at startup: " + strings.Join(names, ", ") + "\n"; !strings.Contains(log, want) {
			t.Errorf("ビルドのログに %q がない\n%s", want, log)
		}
		checkNoBakedValues(t, img, s, "secret-")
	})

	t.Run("required: true のファイルがない", func(t *testing.T) {
		e := newBuildEnv(t)
		composePath := setupNoBakeEnv(t, e, envFile, composeBody+missing+"true\n")
		code, _, stderr := e.runBuildCmd(t, "-f", composePath, "-t", "example/it:1", "-o", filepath.Join(e.out, "image.tar"),
			"--platform", "linux/amd64", "--no-bake-env")
		if code != exitUsage || !strings.Contains(stderr, "cannot read env file") {
			t.Errorf("終了コード %d で env_file のエラーを期待したが、終了コード %d\n%s", exitUsage, code, stderr)
		}
	})
}

// TestBuildNoBakeEnvInterpolate は、--no-bake-env と --interpolate を同時に付けたときの動作を確かめる。
func TestBuildNoBakeEnvInterpolate(t *testing.T) {
	// 未定義の変数を必須にしているので、展開すればエラーになる。変数名は、テストを実行する環境の変数と重ならないようにする。
	const envFile = "FROM_FILE=${OCICOMPOSE_TEST_REQUIRED:?required}\n"

	t.Run("値を展開しない", func(t *testing.T) {
		e := newBuildEnv(t)
		t.Setenv("OCICOMPOSE_TEST_ARCHIVE", "svc.tar")
		t.Setenv("OCICOMPOSE_TEST_SECRET", "shell-secret-value")
		composePath := setupNoBakeEnv(t, e, envFile, `services:
  only:
    image: docker-archive:${OCICOMPOSE_TEST_ARCHIVE}
    env_file: a.env
    environment:
      PW: ${OCICOMPOSE_TEST_REQUIRED:?required}
      SECRET: ${OCICOMPOSE_TEST_SECRET}
`)
		out := filepath.Join(e.out, "image.tar")
		// 警告が 1 つもないことを、--strict で成功することで確かめる。
		log := e.mustBuild(t, "-f", composePath, "-t", "example/it:1", "-o", out, "--platform", "linux/amd64",
			"--no-bake-env", "--interpolate", "--strict")
		img, _, _, s := loadOutput(t, out)
		if want := []string{"FROM_FILE", "PW", "SECRET"}; !slices.Equal(s.Services[0].RuntimeEnv, want) {
			t.Errorf("services.json の RuntimeEnv が %q、期待値は %q", s.Services[0].RuntimeEnv, want)
		}
		// image は展開する。捨てた値だけに現れた変数は、ログの行に出さない。
		if want := "interpolated variables: OCICOMPOSE_TEST_ARCHIVE\n"; !strings.Contains(log, want) {
			t.Errorf("ビルドのログに %q がない\n%s", want, log)
		}
		checkNoBakedValues(t, img, s, "shell-secret-value", "OCICOMPOSE_TEST_REQUIRED")
	})

	t.Run("リストの名前の変数", func(t *testing.T) {
		e := newBuildEnv(t)
		composePath := setupNoBakeEnv(t, e, "", "services:\n  only:\n    image: docker-archive:svc.tar\n    environment:\n      - ${P}_HOST=x\n")
		args := []string{"-f", composePath, "-t", "example/it:1", "-o", filepath.Join(e.out, "image.tar"), "--platform", "linux/amd64", "--no-bake-env"}
		// --interpolate を付ければ、終了コード 2 のエラーにする。
		code, _, stderr := e.runBuildCmd(t, append(slices.Clone(args), "--interpolate")...)
		if want := `variable name "${P}_HOST" contains "$"`; code != exitUsage || !strings.Contains(stderr, want) {
			t.Errorf("終了コード %d と %q を期待したが、終了コード %d\n%s", exitUsage, want, code, stderr)
		}
		// 付けなければ、警告して続ける。
		if log := e.mustBuild(t, args...); !strings.Contains(log, `build: warning: `) || !strings.Contains(log, `contains variable syntax "${P}"`) {
			t.Errorf("ビルドのログに変数の記法の警告がない\n%s", log)
		}
	})
}
