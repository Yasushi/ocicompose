package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Yasushi/ocicompose/internal/version"
)

// TestOSReleaseName は、os-release(5) の書式の解析と、PRETTY_NAME がない場合の代わりの値を確かめる。
func TestOSReleaseName(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{name: "二重引用符", data: "NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.5 LTS\"\n", want: "Ubuntu 24.04.5 LTS"},
		{name: "一重引用符", data: "PRETTY_NAME='Alpine Linux v3.22'\n", want: "Alpine Linux v3.22"},
		{name: "引用符なし", data: "PRETTY_NAME=Example\n", want: "Example"},
		// 二重引用符の中では、特別な意味を持つ 4 つの文字の前のバックスラッシュだけを外す。
		{name: "二重引用符の中のエスケープ", data: `PRETTY_NAME="a \"b\" \$c \\ \` + "`" + `d\` + "`" + ` \e"`, want: "a \"b\" $c \\ `d` \\e"},
		// 一重引用符の中では、バックスラッシュはただの文字である。
		{name: "一重引用符の中のバックスラッシュ", data: `PRETTY_NAME='a\b'`, want: `a\b`},
		{name: "引用符なしのエスケープ", data: `PRETTY_NAME=a\ b`, want: "a b"},
		// コメントの行の代入は読まない。
		{name: "コメントと空行", data: "# PRETTY_NAME=comment\n\nPRETTY_NAME=real\n#PRETTY_NAME=comment\n", want: "real"},
		{name: "PRETTY_NAME がない", data: "NAME=\"Fedora Linux\"\nVERSION_ID=43\n", want: "Fedora Linux 43"},
		// ローリングリリースのディストリビューションには VERSION_ID がない。
		{name: "NAME だけ", data: "NAME=Arch\n", want: "Arch"},
		{name: "PRETTY_NAME が空", data: "PRETTY_NAME=\"\"\nNAME=Arch\n", want: "Arch"},
		// 名前が分からなければ、版があっても Linux とだけ書く。
		{name: "VERSION_ID だけ", data: "VERSION_ID=1\n", want: "Linux"},
		{name: "空のファイル", data: "", want: "Linux"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := osReleaseName(tc.data); got != tc.want {
				t.Errorf("OS の名前が %q、期待値は %q", got, tc.want)
			}
		})
	}
}

// TestIsWSLKernel は、カーネルの版の文字列による WSL の判定を確かめる。
func TestIsWSLKernel(t *testing.T) {
	cases := map[string]bool{
		"6.6.87.2-microsoft-standard-WSL2": true,  // WSL2
		"4.4.0-19041-Microsoft":            true,  // WSL1
		"6.8.0-90-generic":                 false, // Ubuntu
		"6.18.44-fc-v5796":                 false, // クラウドの仮想マシン
	}
	for release, want := range cases {
		if got := isWSLKernel(release); got != want {
			t.Errorf("%q の判定が %t、期待値は %t", release, got, want)
		}
	}
}

// TestDetectRuntime は、ランタイムの判別の規則と、どれにも当てはまらない場合を確かめる。
// 入力の JSON は、Docker Engine 29.10.2 と Podman 4.9.3 の docker CLI の出力から、判別に使うフィールドを抜き出したものである。
func TestDetectRuntime(t *testing.T) {
	const (
		engineServer = `{"Platform":{"Name":"Docker Engine - Community"},"Version":"29.10.2","Components":[{"Name":"Engine"},{"Name":"containerd"}]}`
		podmanServer = `{"Platform":{"Name":"linux/amd64/ubuntu-24.04"},"Version":"4.9.3","Components":[{"Name":"Podman Engine"},{"Name":"Conmon"}]}`
		rootfulInfo  = `{"SecurityOptions":["name=seccomp,profile=builtin"]}`
		rootlessInfo = `{"SecurityOptions":["name=seccomp,profile=builtin","name=rootless"]}`
	)
	cases := []struct {
		name   string
		goos   string
		server string
		info   string
		want   string
	}{
		{name: "Docker Engine", goos: "linux", server: engineServer, info: rootfulInfo, want: "Docker Engine"},
		{name: "rootless の Docker Engine", goos: "linux", server: engineServer, info: rootlessInfo, want: "Docker Engine (rootless)"},
		{name: "Podman", goos: "linux", server: podmanServer, info: rootfulInfo, want: "Podman"},
		// Podman は、macOS でも同じ部品の名前で判別する。
		{name: "macOS の Podman", goos: "darwin", server: podmanServer, info: rootfulInfo, want: "Podman"},
		// macOS の Docker Engine は仮想マシンの中で動くので、Docker Engine とは報告しない。
		{name: "macOS の Docker Engine", goos: "darwin", server: engineServer, info: rootfulInfo, want: "unknown"},
		{name: "未知の server platform", goos: "linux", server: `{"Platform":{"Name":"Something Else"}}`, info: rootfulInfo, want: "unknown"},
		// デーモンに接続できない場合は、サーバーの値がすべて空になる。
		{name: "サーバーの値がない", goos: "linux", server: `null`, info: `{}`, want: "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var server dockerServer
			var info dockerInfo
			unmarshal(t, tc.server, &server)
			unmarshal(t, tc.info, &info)
			if got := detectRuntime(tc.goos, server, info); got != tc.want {
				t.Errorf("判別の結果が %q、期待値は %q", got, tc.want)
			}
		})
	}
}

// TestDockerServerJSON は、docker version --format '{{json .Server}}' の形の JSON から、dockerServer の各フィールドを読めることを確かめる。
// runJSON が使う encoding/json/v2 は、キーとフィールドの名前を大文字と小文字を区別して対応させる。
// 入力は、docker CLI v29.7.2 の serverVersion 型（cli/command/system/version.go）と、その Components の要素の型の json タグのとおりのキーで書いた。
// info が使わない ApiVersion などのキーも含め、読まずに捨てることも確かめる。
func TestDockerServerJSON(t *testing.T) {
	const input = `{"Platform":{"Name":"Docker Engine - Community"},"Version":"29.10.2","ApiVersion":"1.57","MinAPIVersion":"1.44",` +
		`"Os":"linux","Arch":"amd64","Components":[{"Name":"Engine","Version":"29.10.2","Details":{"ApiVersion":"1.57"}},` +
		`{"Name":"containerd","Version":"v2.2.1","Details":{}}]}`
	var server dockerServer
	unmarshal(t, input, &server)
	if server.Platform.Name != "Docker Engine - Community" {
		t.Errorf("Platform.Name が %q、期待値は %q", server.Platform.Name, "Docker Engine - Community")
	}
	if server.Version != "29.10.2" {
		t.Errorf("Version が %q、期待値は %q", server.Version, "29.10.2")
	}
	var names []string
	for _, c := range server.Components {
		names = append(names, c.Name)
	}
	if want := []string{"Engine", "containerd"}; !slices.Equal(names, want) {
		t.Errorf("Components の名前が %q、期待値は %q", names, want)
	}
}

// TestDockerVersionSkippedAfterTimeout は、先の docker version が打ち切られていれば、
// docker version の節で docker CLI を呼ばずに、その理由を書くことを確かめる。
// docker CLI の打ち切りそのものは、応答しないデーモンを使う E2E テストの TestInfo で確かめる。
// PATH を書き換えるので、並列には実行しない。
func TestDockerVersionSkippedAfterTimeout(t *testing.T) {
	// docker CLI を呼べば、見つからないことが理由になる。理由が打ち切りのものなら、呼ばなかったことが分かる。
	t.Setenv("PATH", t.TempDir())
	cli := &dockerCLI{versionTimedOut: true}
	var b strings.Builder
	writeDockerVersion(&b, cli)
	checkOutput(t, "docker version の節", b.String(), "### docker version\nunavailable (skipped because an earlier docker version timed out)\n")
	if cli.notFound {
		t.Error("docker version を飛ばさずに docker CLI を呼んだ")
	}
	// docker version のほかの呼び出しは飛ばさない。
	if _, reason := cli.run("info"); reason != reasonDockerNotFound {
		t.Errorf("docker info の失敗の理由が %q、期待値は %q", reason, reasonDockerNotFound)
	}
}

// unmarshal は、テストの入力の JSON を、runJSON と同じく encoding/json/v2 で v に読む。
func unmarshal(t *testing.T, data string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(data), v); err != nil {
		t.Fatalf("入力の JSON を読めない: %v", err)
	}
}

// TestDockerInfoItems は、docker info から決めたフィールドだけを取り出し、利用者を特定しうる値を捨てることを確かめる。
func TestDockerInfoItems(t *testing.T) {
	// 出力に書いてはいけない値には、目印の SECRET を入れる。最後のフィールドは、将来の docker が加えるフィールドの代わりである。
	const input = `{
		"Name": "SECRET-host", "ID": "SECRET-id",
		"HttpProxy": "http://SECRET", "HttpsProxy": "http://SECRET", "NoProxy": "SECRET.example.com",
		"DockerRootDir": "/home/SECRET/docker",
		"RegistryConfig": {"Mirrors": ["https://SECRET/"]}, "IndexServerAddress": "https://SECRET/",
		"Labels": ["owner=SECRET"], "Swarm": {"NodeAddr": "SECRET"}, "Containerd": {"Address": "/run/SECRET.sock"},
		"OperatingSystem": "Ubuntu 24.04.5 LTS", "OSType": "linux", "KernelVersion": "6.8.0-90-generic", "Architecture": "x86_64",
		"Driver": "overlayfs",
		"DriverStatus": [["Backing Filesystem", "SECRET"], ["driver-type", "io.containerd.snapshotter.v1"], ["Root Dir", "/SECRET"]],
		"CgroupVersion": "2", "CgroupDriver": "systemd",
		"SecurityOptions": ["name=apparmor", "name=seccomp,profile=builtin"],
		"FutureField": "SECRET"
	}`
	var info dockerInfo
	unmarshal(t, input, &info)

	var b strings.Builder
	writeSection(&b, "Container runtime", dockerInfoItems(info, ""))
	// 出力の全体を比べる。目印が含まれないことも、これで確かめられる。
	const want = `### Container runtime
- operating system: Ubuntu 24.04.5 LTS
- os type: linux
- kernel: 6.8.0-90-generic
- architecture: x86_64
- storage driver: overlayfs (driver-type: io.containerd.snapshotter.v1)
- cgroup: 2 (systemd)
- security options: name=apparmor, name=seccomp,profile=builtin

`
	if b.String() != want {
		t.Errorf("出力が期待値と異なる\n--- 出力 ---\n%s--- 期待値 ---\n%s", b.String(), want)
	}

	// docker info は成功したが値がない場合は、空の値ではなく、docker が返さなかったことを書く。
	for _, it := range dockerInfoItems(dockerInfo{}, "") {
		if it.value != "unavailable (not reported by docker)" {
			t.Errorf("値のない項目 %s が %q になった", it.name, it.value)
		}
	}
}

// TestHideHome は、ホームディレクトリのパスの置き換えと、置き換えない場合を確かめる。
// HOME を書き換えるので、並列には実行しない。
func TestHideHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, want := hideHome("a "+home+"/.colima/docker.sock b"), "a ~/.colima/docker.sock b"; got != want {
		t.Errorf("置き換えた結果が %q、期待値は %q", got, want)
	}
	// HOME の末尾に / があっても、パスを置き換える。
	t.Setenv("HOME", home+"/")
	if got, want := hideHome(home+"/x"), "~/x"; got != want {
		t.Errorf("HOME の末尾に / がある場合の結果が %q、期待値は %q", got, want)
	}
	// ホームディレクトリと同じ文字列が、別のパスの一部に現れる場合は置き換えない。
	t.Setenv("HOME", "/root")
	if got, want := hideHome("/tmp/rootlesskit1 /tmp/root /rootfs unix:///root/d.sock /root /root"), "/tmp/rootlesskit1 /tmp/root /rootfs unix://~/d.sock ~ ~"; got != want {
		t.Errorf("別のパスの一部を含む場合の結果が %q、期待値は %q", got, want)
	}
	// / を置き換えると、すべてのパスの区切りが ~ になってしまう。空の HOME では、ホームディレクトリが分からない。
	for _, h := range []string{"/", ""} {
		t.Setenv("HOME", h)
		if got, want := hideHome("linux/amd64"), "linux/amd64"; got != want {
			t.Errorf("HOME が %q の場合の結果が %q、期待値は %q", h, got, want)
		}
	}
}

// TestHideDirs は、docker version の出力から、StateDir と rundir のパスだけを隠すことを確かめる。
func TestHideDirs(t *testing.T) {
	// 入力は、rootless の Docker Engine 29.10.2 と、Podman 6.2.1（crun）の docker version の出力の一部をつないだものである。
	// rundir は、rootless の Podman の形のパスに変えてある。
	const input = ` rootlesskit:
  Version:          3.4.0+dev
  StateDir:         /run/user/1000/dockerd-rootless
 slirp4netns:
  Version:          1.3.8
 OCI Runtime (crun):
  Version:          crun version 1.29.1
rundir: /run/user/1000/crun
spec: 1.0.0
`
	want := strings.NewReplacer("/run/user/1000/dockerd-rootless", "(omitted)", "/run/user/1000/crun", "(omitted)").Replace(input)
	if got := hideDirs(input); got != want {
		t.Errorf("パスを隠した結果が期待値と異なる\n--- 結果 ---\n%s--- 期待値 ---\n%s", got, want)
	}
}

// TestInfoWithoutDocker は、docker CLI が見つからない場合も、集められた情報を書いて終了コード 0 で終わることを確かめる。
// docker CLI がある場合の動作は、E2E テストの TestInfo で確かめる。
// PATH を書き換えるので、並列には実行しない。
func TestInfoWithoutDocker(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("DOCKER_HOST", "tcp://secret.example.com:2376")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"info"}, &stdout, &stderr); code != exitOK {
		t.Errorf("終了コードが %d、期待値は %d", code, exitOK)
	}
	checkOutput(t, "標準エラー出力", stderr.String(), "")

	out := stdout.String()
	for _, want := range []string{
		"### ocicompose\n- version: " + version.String() + "\n- binary: " + runtime.GOOS + "/" + runtime.GOARCH + "\n\n### Host\n- os: ",
		// DOCKER_HOST は環境変数から分かるので、docker CLI がなくても書く。
		"- DOCKER_HOST: set\n",
		"### docker version\nunavailable (docker command not found in PATH)\n",
	} {
		checkOutput(t, "標準出力", out, want)
	}
	// docker CLI から取る項目は、どれも同じ理由になる。
	for _, name := range []string{
		"detected", "docker context", "server platform", "server version", "operating system", "os type",
		"architecture", "storage driver", "cgroup", "security options",
	} {
		checkOutput(t, "標準出力", out, "- "+name+": unavailable (docker command not found in PATH)\n")
	}
	// kernel は Host の節にもあるので、Container runtime の節だけを見る。
	_, runtimeSection, _ := strings.Cut(out, "### Container runtime\n")
	checkOutput(t, "Container runtime の節", runtimeSection, "- kernel: unavailable (docker command not found in PATH)\n")
	// DOCKER_HOST の値は書かない。
	if strings.Contains(out, "secret") {
		t.Errorf("DOCKER_HOST の値が出力に含まれている:\n%s", out)
	}
}

// TestHostItems は、実行した環境のホストの情報が取れることを確かめる。
func TestHostItems(t *testing.T) {
	got := map[string]string{}
	for _, it := range hostItems() {
		got[it.name] = it.value
	}
	switch runtime.GOOS {
	case "linux":
		// シェルに os-release を読ませた結果と比べ、解析の誤りを検出する。
		if _, err := os.Stat("/etc/os-release"); err != nil {
			t.Skipf("/etc/os-release がないので、os の値を確かめられない: %v", err)
		}
		out, err := exec.Command("sh", "-c", `. /etc/os-release && printf %s "$PRETTY_NAME"`).Output()
		if err != nil {
			t.Fatalf("シェルで /etc/os-release を読めない: %v", err)
		}
		if want := string(out); want != "" && got["os"] != want {
			t.Errorf("os が %q、期待値は %q", got["os"], want)
		}
		if got["kernel"] == "" || strings.HasPrefix(got["kernel"], "unavailable") {
			t.Errorf("kernel が取れない: %q", got["kernel"])
		}
	case "darwin":
		for name, prefix := range map[string]string{"os": "macOS ", "kernel": "Darwin "} {
			if !strings.HasPrefix(got[name], prefix) {
				t.Errorf("%s が %q で始まらない: %q", name, prefix, got[name])
			}
		}
		if got["rosetta"] != "yes" && got["rosetta"] != "no" {
			t.Errorf("rosetta が yes でも no でもない: %q", got["rosetta"])
		}
	default:
		if got["os"] != runtime.GOOS {
			t.Errorf("os が %q、期待値は %q", got["os"], runtime.GOOS)
		}
	}
}
