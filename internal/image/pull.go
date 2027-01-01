package image

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
)

// PullPolicy は、接頭辞なしの参照の取得元の決め方である（docs/design.md の「イメージの取得」）。
// ゼロ値は、既定の PullMissing である。
type PullPolicy int

const (
	// PullMissing は、ローカルの Docker にあればそれを使い、なければレジストリから取得する。
	PullMissing PullPolicy = iota
	// PullAlways は、常にレジストリから取得する。docker CLI は起動しない。
	PullAlways
	// PullNever は、ローカルの Docker だけを探し、なければエラーにする。
	PullNever
)

// ParsePullPolicy は、build の --pull の値を解析する。大文字と小文字を区別する。
func ParsePullPolicy(s string) (PullPolicy, error) {
	for _, p := range []PullPolicy{PullMissing, PullAlways, PullNever} {
		if s == p.String() {
			return p, nil
		}
	}
	return PullMissing, errors.New("must be one of missing, always, never")
}

// String は、p に対応する --pull の値を返す。ParsePullPolicy の逆である。
func (p PullPolicy) String() string {
	switch p {
	case PullMissing:
		return "missing"
	case PullAlways:
		return "always"
	case PullNever:
		return "never"
	default:
		return fmt.Sprintf("PullPolicy(%d)", int(p))
	}
}

// Source は、Fetch がイメージを読んだ取得元である。
type Source int

const (
	// SourceRegistry は、レジストリから取得したことを表す。
	SourceRegistry Source = iota
	// SourceDocker は、ローカルの Docker から docker save で読んだことを表す。
	SourceDocker
	// SourceArchive は、docker save 形式の tar ファイルから読んだことを表す。
	SourceArchive
)

// String は、ビルドのログの "from" に続ける句を返す。
func (s Source) String() string {
	switch s {
	case SourceRegistry:
		return "the registry"
	case SourceDocker:
		return "the local Docker"
	case SourceArchive:
		return "a docker save archive"
	default:
		return fmt.Sprintf("Source(%d)", int(s))
	}
}

// Fetched は Fetch の結果である。
type Fetched struct {
	// Image は取得したイメージである。
	Image v1.Image
	// Source は Image を読んだ取得元である。
	Source Source
	// DockerNotFound は、PullMissing の接頭辞なしの参照で docker CLI が見つからず、
	// ローカルの Docker を探さずにレジストリから取得したときに true になる。
	DockerNotFound bool
}

// noSuchImage は、ローカルの Docker にイメージがないときに、docker image inspect の標準エラー出力に含まれる文言である。
//
// docker image inspect は、イメージがない場合もデーモンに接続できない場合も終了コード 1 で終わるので、文言で区別する。
// 文言はデーモンが返す。
// Docker は、classic と containerd のどちらの image store でも「No such image: <参照>」を返す
// （moby の daemon/images/image.go の ErrImageDoesNotExist と、daemon/containerd/image.go の resolveImage）。
// podman は「failed to find image <参照>: <正規化した参照>: No such image」を返す。
// 両方に一致するように、コロンを含めない。
// Docker の文言が変わった場合は、E2E テストの TestPull の「ローカルにない参照」が失敗する。
const noSuchImage = "No such image"

// isNoSuchImage は、失敗した docker image inspect の標準エラー出力 stderr が、イメージがないことを表すかを返す。
func isNoSuchImage(stderr string) bool {
	return strings.Contains(stderr, noSuchImage)
}

// fetchUnprefixed は、接頭辞なしの参照 ref を f.Pull に従って取得する。
//
// 参照は、docker CLI を起動する前に解析する。解析できない参照を、f.Pull の値によらず同じエラーにするためである。
// docker CLI には、正規化した参照ではなく ref をそのまま渡す。
// 参照の正規化は docker と go-containerregistry で同じ結果になるので、レジストリから取得する場合と同じイメージを指す。
//
// ローカルの Docker を調べられない場合と、ローカルのイメージに対象のプラットフォームがない場合は、
// PullMissing でもレジストリに切り替えない。利用者がローカルで用意したものとは別のイメージが混ざるのを避けるためである。
func (f *Fetcher) fetchUnprefixed(ctx context.Context, ref string) (*Fetched, error) {
	r, err := name.ParseReference(ref)
	if err != nil {
		return nil, fmt.Errorf("parse reference: %w", err)
	}
	if f.Pull == PullAlways {
		img, rerr := f.fetchRemote(ctx, r)
		if rerr != nil {
			return nil, rerr
		}
		return &Fetched{Image: img, Source: SourceRegistry}, nil
	}

	// --pull never を指定した利用者には、レジストリからの取得を勧めない。
	found, err := f.findLocal(ctx, ref, f.Pull == PullMissing)
	// ローカルの Docker は使えるがイメージがない場合と、docker CLI がない場合だけ、次の取得元を考える。
	dockerNotFound := errors.Is(err, exec.ErrNotFound)
	perr, isPlatform := errors.AsType[*localPlatformError](err)
	switch {
	case dockerNotFound && f.Pull == PullNever:
		return nil, fmt.Errorf("%s: %w; --pull never needs the local Docker", dockerNotFoundText, err)
	case isPlatform:
		advice := fmt.Sprintf("pull it for the target platform with `docker pull --platform %s %s`", perr.target, ref)
		if f.Pull == PullMissing {
			advice += ", or use --pull always to pull it from the registry"
		}
		return nil, errors.New(perr.message(advice))
	case err != nil && !dockerNotFound:
		return nil, err
	case found:
		img, serr := f.dockerSave(ctx, ref)
		if serr != nil {
			return nil, serr
		}
		return &Fetched{Image: img, Source: SourceDocker}, nil
	case f.Pull == PullNever:
		return nil, errors.New("not found in the local Docker, and --pull never does not pull from the registry; " +
			"build or pull the image into the local Docker, or use --pull missing")
	}

	img, err := f.fetchRemote(ctx, r)
	if err != nil {
		// ローカルの Docker を探したかどうかをエラーに含める。
		// ローカルにしかないイメージを指定した利用者が、参照の書き損じか、docker CLI が見つからないことかを区別できるようにするためである。
		if dockerNotFound {
			return nil, fmt.Errorf("%s, so the local Docker was not searched; %w", dockerNotFoundText, err)
		}
		return nil, fmt.Errorf("not found in the local Docker; %w", err)
	}
	return &Fetched{Image: img, Source: SourceRegistry, DockerNotFound: dockerNotFound}, nil
}

// ErrNotInLocalDocker は、FetchLocal の参照のイメージがローカルの Docker にないことを表す。errors.Is で見分ける。
// 利用者への案内（どうすればイメージを用意できるか）は、参照の出どころを知る呼び出し側が付ける。
var ErrNotInLocalDocker = errors.New("not found in the local Docker")

// ErrPlatformNotInLocalDocker は、FetchLocal の参照のイメージがローカルの Docker にあるが、
// 対象のプラットフォームのものがないことを表す。errors.Is で見分ける。案内は ErrNotInLocalDocker と同じく呼び出し側が付ける。
var ErrPlatformNotInLocalDocker = errors.New("the local Docker does not have the image for the target platform")

// localPlatformError は、findLocal が、ローカルの Docker のイメージに対象のプラットフォームのものがないことを返すエラーである。
// 呼び出し側ごとに案内が異なるので、案内を差し込める形で情報を持つ（message）。
type localPlatformError struct {
	// local は、ローカルのイメージのプラットフォーム（<os>/<architecture>）である。分からなければ unknown である。
	local string
	// target は、対象のプラットフォーム（<os>/<architecture>）である。
	target string
	// stderr は、--platform を付けた docker image inspect の標準エラー出力である。空なら出力がなかった。
	stderr string
}

// message は、案内 advice を差し込んだエラーメッセージを返す。advice が空なら案内を付けない。
// docker の標準エラー出力は案内のあとに括弧で添え、利用者が失敗の理由（API の版が古いことなど）を読み取れるようにする。
func (e *localPlatformError) message(advice string) string {
	msg := fmt.Sprintf("the local Docker has the image for %s but not for the target platform %s", e.local, e.target)
	if advice != "" {
		msg += "; " + advice
	}
	if e.stderr != "" {
		msg += fmt.Sprintf(" (docker image inspect --platform %s: %s)", e.target, e.stderr)
	}
	return msg
}

// Error は、案内を付けないメッセージを返す。
func (e *localPlatformError) Error() string {
	return e.message("")
}

// Is は、ErrPlatformNotInLocalDocker に対して true を返す。FetchLocal の呼び出し側が errors.Is で見分けられるようにするためである。
func (e *localPlatformError) Is(target error) bool {
	return target == ErrPlatformNotInLocalDocker
}

// FetchLocal は、参照 ref のイメージを f.Pull によらずローカルの Docker だけから読み、プラットフォームを確かめて返す。
// docker compose がビルドしてローカルの Docker に置いたイメージ（compose.Service.ImageFromBuild）を読むのに使う。
// 接頭辞は解釈しないので、ref は接頭辞なしの参照である。
//
// レジストリから取得しないのは、次の 2 つのためである。
//   - docker compose も、image のないサービスのイメージをレジストリから取得しない。
//   - 補った名前は Docker Hub の docker.io/library/<名前> と解釈され、利用者が用意したものとは無関係のイメージを取得しうる。
//
// ローカルにない場合は ErrNotInLocalDocker を、対象のプラットフォームがない場合は ErrPlatformNotInLocalDocker を包んだエラーを返す。
// どちらも、--pull never の文言と --pull always の案内を含めない。ほかのエラーも、--pull always を勧めない。
func (f *Fetcher) FetchLocal(ctx context.Context, ref string) (*Fetched, error) {
	fetched, err := f.fetchLocal(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("fetch image %q: %w", ref, err)
	}
	return fetched, nil
}

// fetchLocal は FetchLocal の本体である。エラーに参照を含めるのは FetchLocal である。
func (f *Fetcher) fetchLocal(ctx context.Context, ref string) (*Fetched, error) {
	// 解析できない参照を、docker CLI を起動する前に fetchUnprefixed と同じエラーにする。
	if _, err := name.ParseReference(ref); err != nil {
		return nil, fmt.Errorf("parse reference: %w", err)
	}
	found, err := f.findLocal(ctx, ref, false)
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return nil, fmt.Errorf("%s: %w; reading an image built by docker compose needs the docker CLI", dockerNotFoundText, err)
	case err != nil:
		return nil, err
	case !found:
		return nil, ErrNotInLocalDocker
	}
	img, err := f.dockerSave(ctx, ref)
	if err != nil {
		return nil, err
	}
	return &Fetched{Image: img, Source: SourceDocker}, nil
}

// findLocal は、ローカルの Docker に、参照 ref の対象のプラットフォームのイメージがあるかを調べる。
//
// ref のイメージがなければ false を返す。docker CLI が見つからなければ、exec.ErrNotFound を包んだエラーを返す。
// イメージはあるが対象のプラットフォームのものがない場合は、*localPlatformError を返す。
// ローカルの Docker を調べられない場合もエラーを返す。registryAdvice が true なら、そのエラーに --pull always の案内を添える。
//
// 初めにプラットフォームを指定せずに調べるのは、次の 2 つのためである。
//   - イメージがない場合と、対象のプラットフォームのものだけがない場合を区別する。
//   - ホストのプラットフォームを対象にする多くのビルドで、Docker Engine 28.1（API 1.49）以降を要する
//     docker image inspect --platform を使わずに済ませる。
//
// 対象と異なるプラットフォームが返ったときだけ、--platform を付けて調べ直す。
// containerd image store は 1 つの参照に複数のプラットフォームのイメージを持て、
// プラットフォームを指定しなければホストのものを優先して返すためである。
func (f *Fetcher) findLocal(ctx context.Context, ref string, registryAdvice bool) (bool, error) {
	local, stderr, err := inspectPlatform(ctx, ref)
	switch {
	case err == nil:
	case errors.Is(err, exec.ErrNotFound):
		return false, err
	case ctx.Err() != nil:
		// 中断で docker CLI が止まった場合に、Docker の起動や接続先の確認を案内しない。
		return false, fmt.Errorf("look up the image in the local Docker: %w", ctx.Err())
	case isNoSuchImage(stderr):
		return false, nil
	default:
		advice := "start Docker or check the docker context"
		if registryAdvice {
			advice += ", or use --pull always to pull images from the registry"
		}
		if stderr != "" {
			stderr = ": " + stderr
		}
		return false, fmt.Errorf("look up the image in the local Docker: docker image inspect failed: %w%s; %s", err, stderr, advice)
	}

	// variant は比べない（checkPlatform と同じ）。
	target := f.Platform.OS + "/" + f.Platform.Architecture
	if local == target {
		return true, nil
	}
	_, stderr, err = inspectPlatform(ctx, ref, "--platform", target)
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, fmt.Errorf("look up the image in the local Docker: %w", ctx.Err())
	}

	// イメージがあることは分かっているので、失敗の理由は、対象のプラットフォームがないことか、デーモンの API が古いことである。
	// どちらかは区別せず、docker の標準エラー出力を添えて利用者が読み取れるようにする。
	if osName, arch, _ := strings.Cut(local, "/"); osName == "" || arch == "" {
		local = "unknown"
	}
	return false, &localPlatformError{local: local, target: target, stderr: stderr}
}

// inspectPlatform は、docker image inspect でローカルのイメージ ref のプラットフォームを <os>/<architecture> の形で返す。
// options は、docker image inspect に加えるオプションである。
// stderr は、前後の空白を除いた標準エラー出力である。失敗の理由の判定とエラーメッセージに使う。
// 接続先（DOCKER_HOST と docker context）の解決は、dockerSave と同じく docker CLI に任せる。
func inspectPlatform(ctx context.Context, ref string, options ...string) (platform, stderr string, err error) {
	args := append([]string{"image", "inspect", "--format", "{{.Os}}/{{.Architecture}}"}, options...)
	// "--" を置き、"-" で始まる参照をオプションとして解釈させない。
	args = append(args, "--", ref)
	var so, se bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // G204: 引数は exec に配列で渡し、シェルを経由しない。ref は "--" の後に置く。
	cmd.Stdout = &so
	cmd.Stderr = &se
	err = cmd.Run()
	return strings.TrimSpace(so.String()), strings.TrimSpace(se.String()), err
}
