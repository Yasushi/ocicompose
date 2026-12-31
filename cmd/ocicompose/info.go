package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Yasushi/ocicompose/internal/version"
)

const (
	// dockerTimeout は、docker CLI の呼び出し 1 回あたりの待ち時間の上限である。
	// 起動中の Docker Desktop のようにデーモンが応答しない場合に、info が止まったままにならないようにする。
	dockerTimeout = 10 * time.Second

	// dockerWaitDelay は、docker CLI を打ち切ったあとに、出力が閉じるのを待つ時間の上限である。
	// docker CLI はプラグインを子プロセスとして起動する。残った子プロセスが出力を開いたままにしても、待ち続けないようにする。
	dockerWaitDelay = time.Second
)

// 項目を集められなかった理由である。
// docker CLI の標準エラー出力やエラーの文字列にはパスやホスト名が入りうるので、固定の文言だけを使う。
const (
	reasonDockerNotFound    = "docker command not found in PATH"
	reasonDockerNotRunnable = "docker command could not be run"
	reasonDockerUnparsable  = "docker command printed unexpected output"
	reasonNotReported       = "not reported by docker"
	// reasonDockerVersionSkipped は、先の docker version が打ち切られたので、docker version を再び呼ばなかったことを表す。
	reasonDockerVersionSkipped = "skipped because an earlier docker version timed out"
	// reasonUnameFailed と reasonSysctlFailed は、Linux と macOS のホストの情報を読むシステムコールの失敗を表す。
	reasonUnameFailed  = "uname failed"
	reasonSysctlFailed = "sysctl failed"
)

// infoItem は、出力の 1 つの項目（"- 名前: 値" の行）である。
type infoItem struct {
	name  string
	value string
}

// unavailable は、集められなかった項目の値を返す。
func unavailable(reason string) string {
	return "unavailable (" + reason + ")"
}

// runInfo は info サブコマンドを実行し、終了コードを返す。
//
// 不具合の報告に貼る情報を、Markdown で標準出力に書く。
// 集められない項目があっても exitOK を返し、その項目には理由を書く。
// 報告したい不具合の状況（docker CLI がない、デーモンが止まっているなど）で、報告の材料を集めるコマンドが失敗しないようにするためである。
func runInfo(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "info: unexpected arguments: %q\n", args)
		return exitUsage
	}

	var b strings.Builder
	writeSection(&b, "ocicompose", []infoItem{
		{"version", version.String()},
		// ホストではなくバイナリのアーキテクチャを書く。build の --platform の既定値が、これから決まるためである。
		{"binary", runtime.GOOS + "/" + runtime.GOARCH},
	})
	writeSection(&b, "Host", hostItems())
	cli := &dockerCLI{}
	writeSection(&b, "Container runtime", runtimeItems(cli))
	writeDockerVersion(&b, cli)

	fmt.Fprint(stdout, hideHome(b.String()))
	return exitOK
}

// writeSection は、見出しと項目の並びを書く。最後に、次の節との間の空行を置く。
func writeSection(b *strings.Builder, title string, items []infoItem) {
	fmt.Fprintf(b, "### %s\n", title)
	for _, it := range items {
		// 値に改行が入っても項目の並びが崩れないように、連続する空白を 1 つの空白にする。
		fmt.Fprintf(b, "- %s: %s\n", it.name, strings.Join(strings.Fields(it.value), " "))
	}
	b.WriteString("\n")
}

// writeDockerVersion は docker version の標準出力を載せる節を書く。
// 標準出力は、hideDirs が隠す値と、runInfo が出力全体にかける hideHome が置き換えるホームディレクトリのほかは変えない。
//
// デーモンに接続できない場合も、docker version は Client の節を標準出力に書く。
// クライアントの版と docker context は報告に役立つので、標準出力があれば載せ、その下に失敗の理由を書く。
func writeDockerVersion(b *strings.Builder, cli *dockerCLI) {
	out, reason := cli.run("version")
	b.WriteString("### docker version\n")
	if out = strings.TrimSpace(hideDirs(out)); out != "" {
		fmt.Fprintf(b, "```text\n%s\n```\n", out)
	}
	if reason != "" {
		if out != "" {
			b.WriteString("\n")
		}
		b.WriteString(unavailable(reason) + "\n")
	}
}

// hideDirs は、docker version の標準出力 s のうち、ディレクトリのパスを書く項目の値を隠す。
//
// 対象は次の 2 つである。どちらも rootless では XDG_RUNTIME_DIR の下のパスになる。
//   - StateDir：rootless の Docker Engine の、rootlesskit の節にある。
//   - rundir：Podman の OCI ランタイムが crun の場合に、版の文字列の中にある。
func hideDirs(s string) string {
	var b strings.Builder
	for line := range strings.Lines(s) {
		for _, key := range []string{"StateDir:", "rundir:"} {
			if before, value, ok := strings.Cut(line, key); ok && strings.TrimSpace(before) == "" {
				// 値の桁を揃える空白は残す。
				indent := value[:len(value)-len(strings.TrimLeft(value, " "))]
				line = before + key + indent + "(omitted)\n"
			}
		}
		b.WriteString(line)
	}
	return b.String()
}

// hideHome は、s に含まれるホームディレクトリのパスを ~ に置き換える。
//
// ホームディレクトリと同じ文字列が、別のパスの一部に現れる場合は置き換えない。
// たとえば /root は、/tmp/rootlesskit や /rootfs の中では置き換えない。
// 集める値にパスは入らない見込みだが、docker の版によって値の形が変わった場合に備える。
// ホームディレクトリが取れない場合と / の場合は、置き換えない。
func hideHome(s string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return s
	}
	home = filepath.Clean(home)
	if !filepath.IsAbs(home) || home == filepath.Dir(home) {
		return s
	}

	var b strings.Builder
	for {
		i := strings.Index(s, home)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		end := i + len(home)
		before, _ := utf8.DecodeLastRuneInString(s[:i])
		after, _ := utf8.DecodeRuneInString(s[end:])
		b.WriteString(s[:i])
		if isNameRune(before) || isNameRune(after) {
			b.WriteString(home)
		} else {
			b.WriteString("~")
		}
		s = s[end:]
	}
}

// isNameRune は、r がパスの要素の名前の一部とみなす文字かどうかを返す。
// "." は含めない。文の終わりの "." の前にあるホームディレクトリも置き換えるためである。
func isNameRune(r rune) bool {
	return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// dockerCLI は、docker CLI を呼び出す。
type dockerCLI struct {
	// notFound は、docker CLI が見つからなかったことを表す。true になったあとは docker CLI を呼ばない。
	notFound bool
	// versionTimedOut は、docker version が打ち切られたことを表す。true になったあとは docker version を呼ばない。
	// info は、Container runtime の節と docker version の節で、docker version を 2 回呼ぶ。
	// デーモンが応答しない場合に、同じ問い合わせで打ち切りの時間を 2 回待たないようにする。
	versionTimedOut bool
}

// run は docker CLI を実行し、標準出力と、失敗した理由を返す。成功した場合、理由は空である。
//
// 失敗した場合も、それまでに書かれた標準出力を返す。
// 標準エラー出力は、ソケットのパス（colima ではホームディレクトリの下）やホスト名を含みうるので捨てる。
func (c *dockerCLI) run(args ...string) (stdout, reason string) {
	if c.notFound {
		return "", reasonDockerNotFound
	}
	isVersion := len(args) > 0 && args[0] == "version"
	if isVersion && c.versionTimedOut {
		return "", reasonDockerVersionSkipped
	}
	ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // G204: 引数はこのファイルに書いた固定の値だけである。
	cmd.Stdout = &out
	cmd.WaitDelay = dockerWaitDelay
	err := cmd.Run()

	exitErr, exited := errors.AsType[*exec.ExitError](err)
	switch {
	case err == nil:
	case errors.Is(err, exec.ErrNotFound):
		c.notFound = true
		reason = reasonDockerNotFound
	case ctx.Err() != nil:
		c.versionTimedOut = c.versionTimedOut || isVersion
		reason = fmt.Sprintf("docker command timed out after %s", dockerTimeout)
	case exited:
		reason = fmt.Sprintf("docker command exited with status %d; "+
			"its error output is omitted because it may contain paths or host names", exitErr.ExitCode())
	default:
		reason = reasonDockerNotRunnable
	}
	return out.String(), reason
}

// runJSON は docker CLI を実行し、標準出力の JSON を v に読む。失敗した場合はその理由を、成功した場合は空を返す。
//
// encoding/json/v2 は、encoding/json と異なり、JSON のキーとフィールドの名前を大文字と小文字を区別して対応させる。
// docker CLI は、書き出す JSON のキーを自身の構造体の json タグで決めており、dockerServer と dockerInfo のフィールドの名前はそのキーと一致する。
// UTF-8 として不正なバイト列と重複したキーも encoding/json/v2 はエラーにするが、
// docker CLI は encoding/json で書き出すので、どちらも出力に現れない。
func (c *dockerCLI) runJSON(v any, args ...string) string {
	out, reason := c.run(args...)
	if reason != "" {
		return reason
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		return reasonDockerUnparsable
	}
	return ""
}

// dockerServer は、docker version の Server のうち、info が使うフィールドである。
type dockerServer struct {
	Platform struct {
		Name string
	}
	Version string
	// Components は、サーバーを構成する部品である。Podman の判別にだけ使い、出力には書かない。
	Components []struct {
		Name string
	}
}

// dockerInfo は、docker info のうち、info が出力に書くフィールドである。
//
// docker info は、ホスト名、プロキシやレジストリの設定、パスなど、利用者を特定しうる値も返す。
// 書くフィールドだけをここに列挙し、ほかは読まずに捨てる。
// docker の版が上がってフィールドが増えても、新しいフィールドが出力に入らないようにするためである。
type dockerInfo struct {
	OperatingSystem string
	OSType          string
	KernelVersion   string
	Architecture    string
	Driver          string
	// DriverStatus は、名前と値の組の並びである。値はパスを含みうるので、driver-type だけを出力に書く。
	DriverStatus    [][]string
	CgroupVersion   string
	CgroupDriver    string
	SecurityOptions []string
}

// runtimeItems は、コンテナランタイムの節の項目を集める。
func runtimeItems(cli *dockerCLI) []infoItem {
	dockerContext, contextReason := cli.run("context", "show")
	dockerContext = strings.TrimSpace(dockerContext)

	var server dockerServer
	serverReason := cli.runJSON(&server, "version", "--format", "{{json .Server}}")
	var info dockerInfo
	infoReason := cli.runJSON(&info, "info", "--format", "{{json .}}")

	detected := detectRuntime(runtime.GOOS, server, info)
	if cli.notFound {
		detected = unavailable(reasonDockerNotFound)
	}
	// DOCKER_HOST は docker context より優先するので、設定されていることだけを知らせる。
	// 値は tcp:// のホスト名やソケットのパスを含みうるので書かない。
	dockerHost := "not set"
	if os.Getenv("DOCKER_HOST") != "" {
		dockerHost = "set"
	}
	items := []infoItem{
		{"detected", detected},
		{"docker context", valueOr(dockerContext, contextReason)},
		{"DOCKER_HOST", dockerHost},
		{"server platform", valueOr(server.Platform.Name, serverReason)},
		{"server version", valueOr(server.Version, serverReason)},
	}
	return append(items, dockerInfoItems(info, infoReason)...)
}

// valueOr は、集められた値 v か、集められなかった理由を返す。
// reason は docker CLI の失敗の理由である。docker CLI は成功したが値が空の場合は、docker が値を返さなかったことを書く。
func valueOr(v, reason string) string {
	switch {
	case reason != "":
		return unavailable(reason)
	case v == "":
		return unavailable(reasonNotReported)
	default:
		return v
	}
}

// dockerInfoItems は、docker info から取る項目を返す。reason は、docker info が失敗した理由である。
func dockerInfoItems(info dockerInfo, reason string) []infoItem {
	driver := info.Driver
	for _, kv := range info.DriverStatus {
		if driver != "" && len(kv) == 2 && kv[0] == "driver-type" {
			// containerd の image store を使っているかどうかが分かる。
			driver += " (driver-type: " + kv[1] + ")"
		}
	}
	cgroup := info.CgroupVersion
	if cgroup != "" && info.CgroupDriver != "" {
		cgroup += " (" + info.CgroupDriver + ")"
	}
	return []infoItem{
		{"operating system", valueOr(info.OperatingSystem, reason)},
		{"os type", valueOr(info.OSType, reason)},
		{"kernel", valueOr(info.KernelVersion, reason)},
		{"architecture", valueOr(info.Architecture, reason)},
		{"storage driver", valueOr(driver, reason)},
		{"cgroup", valueOr(cgroup, reason)},
		{"security options", valueOr(strings.Join(info.SecurityOptions, ", "), reason)},
	}
}

// detectRuntime は、docker CLI から得た値でコンテナランタイムの種類を判別する。判別できなければ unknown を返す。
//
// 実際のランタイムで値を確かめた規則だけを置く。
// Docker Desktop、colima、OrbStack、Rancher Desktop の値は確かめていないので、unknown になる。
// 判別に使った値は出力にも書くので、unknown でも、報告を受けた側が値から判断できる。
//
// Docker Engine の規則は、ホスト goos が Linux のときだけ当てはめる。
// macOS の Docker Engine は、必ず colima などの仮想マシンの中で動いている。
// server platform だけで判別すると、それらを Docker Engine と誤って報告するおそれがある。
func detectRuntime(goos string, server dockerServer, info dockerInfo) string {
	// Podman の互換 API は、server platform に "linux/amd64/ubuntu-24.04" のような値を返し、Podman の名前を含めない。
	for _, c := range server.Components {
		if c.Name == "Podman Engine" {
			return "Podman"
		}
	}
	if goos != "linux" || !strings.HasPrefix(server.Platform.Name, "Docker Engine") {
		return "unknown"
	}
	if slices.Contains(info.SecurityOptions, "name=rootless") {
		return "Docker Engine (rootless)"
	}
	return "Docker Engine"
}

// osReleaseName は、os-release(5) の書式の data から、Linux ディストリビューションの名前と版を返す。
//
// PRETTY_NAME を使い、なければ NAME と VERSION_ID をつなぐ。どちらもなければ Linux を返す。
func osReleaseName(data string) string {
	vars := map[string]string{}
	for line := range strings.Lines(data) {
		line = strings.TrimSpace(line)
		// コメントの行は、"#" で始まる名前の代入として読んでも使われないが、書式のとおりに飛ばす。
		if strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			// 同じ名前が 2 回あれば、シェルの代入と同じく、あとのものが優先する。
			vars[k] = unquoteShell(v)
		}
	}
	if v := vars["PRETTY_NAME"]; v != "" {
		return v
	}
	if v := vars["NAME"]; v != "" {
		return strings.TrimSpace(v + " " + vars["VERSION_ID"])
	}
	return "Linux"
}

// unquoteShell は、シェルの代入の右辺 s から引用符を外し、バックスラッシュのエスケープを解く。変数は展開しない。
func unquoteShell(s string) string {
	var b strings.Builder
	var quote byte // 開いている引用符。0 は引用符の外を表す。
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case quote != 0 && c == quote:
			quote = 0
		case c == '\\' && quote != '\'' && i+1 < len(s):
			// 二重引用符の中では、特別な意味を持つ文字の前のバックスラッシュだけがエスケープになる。
			if quote == '"' && !strings.ContainsRune("\"\\$`", rune(s[i+1])) {
				b.WriteByte(c)
				continue
			}
			i++
			b.WriteByte(s[i])
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// isWSLKernel は、Linux のカーネルの版の文字列 release が WSL のものかどうかを返す。
// WSL2 の版は "-microsoft-standard-WSL2"、WSL1 の版は "-Microsoft" で終わる。
func isWSLKernel(release string) bool {
	return strings.Contains(strings.ToLower(release), "microsoft")
}

// yesNo は、真偽値を出力に書く語にする。
func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
