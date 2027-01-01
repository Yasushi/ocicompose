package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"debug/elf"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"github.com/Yasushi/ocicompose/internal/compose"
	"github.com/Yasushi/ocicompose/internal/embedded"
	"github.com/Yasushi/ocicompose/internal/image"
	"github.com/Yasushi/ocicompose/internal/spec"
	"github.com/Yasushi/ocicompose/internal/version"
)

// envInitBinary は、埋め込んだイメージ内用バイナリの代わりに使うファイルを指定する環境変数である。
// 開発者が手元でビルドしたイメージ内用バイナリを試すためのものである（docs/design.md の「ホスト用 CLI」）。
const envInitBinary = "OCICOMPOSE_INIT_BINARY"

// buildSynopsis は build サブコマンドの書式の行である。
// 引数なしの実行で表示する usage と、build の使い方の buildUsage の食い違いを防ぐため、両方がこの定数を使う。
const buildSynopsis = `ocicompose build [-f compose.yml] [-p <project>] -t <tag> (--load | -o <file.tar>) [--platform linux/<arch>] [--pull missing|always|never] [--interpolate] [--env-file <path>]... [--bake-binds] [--no-bake-env] [--strict]`

// buildUsage は build サブコマンドの使い方である。
const buildUsage = `Usage:
  ` + buildSynopsis + `

Options:
  -f <file>             compose file (default "compose.yml")
  -p <project>          project name for the images that docker compose built for services with only "build";
                        also --project-name (default: COMPOSE_PROJECT_NAME, the top-level "name",
                        or the name of the directory of the compose file)
  -t <tag>              tag of the integrated image (required)
  --load                load the integrated image into the local Docker with "docker load"
  -o <file.tar>         write the integrated image as a tar file that "docker load" can read
  --platform <platform> target platform of the integrated image (default "linux/<host arch>")
  --pull <policy>       where to get images without a prefix: missing (the local Docker, then the registry),
                        always (the registry), never (the local Docker only) (default "missing")
  --interpolate         expand variables such as ${VAR} in the compose file and env files;
                        the expanded values are written into the integrated image
  --env-file <path>     read variables for --interpolate from this file instead of the .env next to the compose file;
                        can be repeated, and later files take precedence; requires --interpolate
  --bake-binds          copy the host files and directories of bind mounts into the image
  --no-bake-env         do not bake the values of environment and env_file; take them from the container at startup
  --strict              fail if the compose file has warnings, such as keys that ocicompose does not support

Environment:
  OCICOMPOSE_INIT_BINARY  use this file instead of the embedded init binary
`

// buildOptions は build サブコマンドの引数の解析結果である。
type buildOptions struct {
	// file は compose ファイルのパスである。
	file string
	// projectName は、-p（--project-name）で明示したプロジェクト名である。空なら明示していない。
	// 空でなければ compose.ValidateProjectName を満たす（parseBuildArgs が検査する）。
	projectName string
	// tag は統合イメージのタグである。
	tag name.Tag
	// load が true なら、統合イメージを docker load で読み込む。
	load bool
	// output は統合イメージを書き出す tar ファイルのパスである。空なら書き出さない。
	output string
	// platform は統合イメージのプラットフォームである。
	platform v1.Platform
	// pull は、接頭辞なしの参照の取得元の決め方である。
	pull image.PullPolicy
	// strict が true なら、compose ファイルの警告をエラーにする。
	strict bool
	// interpolate が true なら、compose ファイルと env_file の変数を展開する。
	interpolate bool
	// envFiles は、--env-file で指定したファイルのパスである。指定した順に並ぶ。
	// interpolate が false なら空である（parseBuildArgs が検査する）。
	envFiles []string
	// bakeBinds が true なら、ホストのファイルやディレクトリを bind する volumes を焼き込む。
	bakeBinds bool
	// noBakeEnv が true なら、environment と env_file のすべての変数を値なしとして扱い、値を焼き込まない。
	noBakeEnv bool
}

// errHelp は、-h か --help で使い方の表示を求められたことを示す。
var errHelp = errors.New("help requested")

// parseBuildArgs は build サブコマンドの引数を解析する。
// 引数の誤りは usageError で包んで返す。-h と --help は errHelp を返す。
func parseBuildArgs(args []string) (*buildOptions, error) {
	flags := flag.NewFlagSet("build", flag.ContinueOnError)
	// flag パッケージが書く使い方とエラーは捨て、呼び出し側が書く。
	// 使い方は -h では標準出力に、引数の誤りでは標準エラー出力に書くためである。
	flags.SetOutput(io.Discard)
	file := flags.String("f", "compose.yml", "")
	// -p と --project-name は同じ値を指す。docker compose と同じ 2 つの書き方を受け付けるためである。
	projectName := flags.String("p", "", "")
	flags.StringVar(projectName, "project-name", "", "")
	tag := flags.String("t", "", "")
	load := flags.Bool("load", false, "")
	output := flags.String("o", "", "")
	platform := flags.String("platform", "linux/"+runtime.GOARCH, "")
	pull := flags.String("pull", image.PullMissing.String(), "")
	strict := flags.Bool("strict", false, "")
	interpolate := flags.Bool("interpolate", false, "")
	bakeBinds := flags.Bool("bake-binds", false, "")
	noBakeEnv := flags.Bool("no-bake-env", false, "")
	// --env-file は複数回指定でき、指定した順に読む。
	var envFiles []string
	flags.Func("env-file", "", func(v string) error {
		if v == "" {
			return errors.New("path must not be empty")
		}
		envFiles = append(envFiles, v)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, errHelp
		}
		return nil, usageError{err}
	}
	if flags.NArg() > 0 {
		return nil, usageError{fmt.Errorf("unexpected arguments: %q", flags.Args())}
	}
	if *tag == "" {
		return nil, usageError{errors.New("-t is required")}
	}
	// name.NewTag は、ダイジェストの参照（name@sha256:...）を、タグに使えない文字を含むとしてエラーにする。
	t, err := name.NewTag(*tag)
	if err != nil {
		return nil, usageError{fmt.Errorf("invalid tag %q: %w", *tag, err)}
	}
	if !*load && *output == "" {
		return nil, usageError{errors.New("either --load or -o is required")}
	}
	p, err := parsePlatform(*platform)
	if err != nil {
		return nil, usageError{err}
	}
	pullPolicy, err := image.ParsePullPolicy(*pull)
	if err != nil {
		return nil, usageError{fmt.Errorf("invalid --pull value %q: %w", *pull, err)}
	}
	// --interpolate なしの --env-file は、指定したファイルの変数を使う場面がないので、指定の誤りとみなす。
	if len(envFiles) > 0 && !*interpolate {
		return nil, usageError{errors.New("--env-file requires --interpolate")}
	}
	// -p は利用者が明示した値なので、イメージ名を補うサービスがない compose ファイルでも検査する。
	// docker compose（compose-go）と同じく、明示した名前は正規化せずに使うので、正規化した結果と一致しなければ誤りにする。
	// 空の値は、compose-go と同じく指定しなかったものとして扱う。
	if err := compose.ValidateProjectName(*projectName); err != nil {
		return nil, usageError{fmt.Errorf("invalid -p value: %w", err)}
	}
	return &buildOptions{
		file: *file, projectName: *projectName, tag: t, load: *load, output: *output, platform: p, pull: pullPolicy, strict: *strict,
		interpolate: *interpolate, envFiles: envFiles, bakeBinds: *bakeBinds, noBakeEnv: *noBakeEnv,
	}, nil
}

// warningPrefix は、build がビルドを続ける警告の行の接頭辞である。
// compose ファイルの警告（reportWarnings）と、runner イメージの ENTRYPOINT の警告（warnEntrypoint）で同じものを使う。
const warningPrefix = "build: warning: "

// reportWarnings は、compose ファイルの警告 warnings を 1 行ずつ log に書く。
//
// strict が false なら、各警告を build: warning: <警告> の形で書き、nil を返す。
// strict が true で警告が 1 つでもあれば、すべての警告を build: <警告> の形で書き、警告の数を示すエラーを返す。
// 最初の 1 つで止めずにすべてを書くのは、利用者が 1 回の実行で直すべき箇所をすべて把握できるようにするためである。
func reportWarnings(warnings []compose.Warning, strict bool, log io.Writer) error {
	prefix := warningPrefix
	if strict {
		prefix = "build: "
	}
	for _, w := range warnings {
		fmt.Fprintf(log, "%s%s\n", prefix, w)
	}
	if strict && len(warnings) > 0 {
		return fmt.Errorf("the compose file has %d warning(s), which are errors with --strict", len(warnings))
	}
	return nil
}

// parsePlatform は --platform の値を解析する。
// 受け付けるのは linux/<arch>（<arch> は embedded.SupportedArchs のどれか）と、linux/arm64/v8 だけである。
// variant を v8 以外にすると、arm64 の統合イメージとして扱われないプラットフォームになるので受け付けない。
func parsePlatform(s string) (v1.Platform, error) {
	parts := strings.Split(s, "/")
	if (len(parts) != 2 && len(parts) != 3) || parts[0] != "linux" {
		return v1.Platform{}, fmt.Errorf("invalid platform %q: must be linux/<arch>", s)
	}
	p := v1.Platform{OS: parts[0], Architecture: parts[1]}
	if !slices.Contains(embedded.SupportedArchs, p.Architecture) {
		return v1.Platform{}, fmt.Errorf("unsupported platform %q: arch must be one of %s",
			s, strings.Join(embedded.SupportedArchs, ", "))
	}
	if len(parts) == 3 {
		if p.Architecture != "arm64" || parts[2] != "v8" {
			return v1.Platform{}, fmt.Errorf("unsupported platform %q: the only variant accepted is linux/arm64/v8", s)
		}
		p.Variant = parts[2]
	}
	return p, nil
}

// runBuild は build サブコマンドを実行し、終了コードを返す。
func runBuild(args []string, stdout, stderr io.Writer) int {
	opts, err := parseBuildArgs(args)
	if errors.Is(err, errHelp) {
		fmt.Fprint(stdout, buildUsage)
		return exitOK
	}
	if err != nil {
		fmt.Fprintf(stderr, "build: %v\n", err)
		fmt.Fprint(stderr, buildUsage)
		return exitUsage
	}

	// SIGINT と SIGTERM で ctx をキャンセルし、取得と docker コマンドの実行を止める。
	// 最初のシグナルで ctx をキャンセルしたら、シグナルの受信をやめて既定の動作に戻す。
	// 平坦化は ctx を受け取らずサービスの切れ目でしか中断しないので、
	// 受信を続けると、その間に送った 2 回目以降のシグナルが無視され、利用者がプロセスを止められなくなるためである。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)

	if err := build(ctx, opts, stderr); err != nil {
		if ctx.Err() != nil {
			fmt.Fprintf(stderr, "build: interrupted: %v\n", err)
			return exitFailure
		}
		fmt.Fprintf(stderr, "build: %v\n", err)
		if isUsageError(err) {
			return exitUsage
		}
		return exitFailure
	}
	return exitOK
}

// build は compose ファイルから統合イメージを組み立てて書き出す。進行状況は log に英語で書く。
//
// compose ファイルの誤りと、--pull always と build だけを書いたサービスの組み合わせと、Argv が空になるサービスと、
// runner イメージで解決できないテストコマンドのユーザーは、usageError で包んで返す。
// compose ファイルの警告は reportWarnings で log に書く。--strict で警告があれば、reportWarnings が返すエラーを usageError で包んで返す。
// --interpolate では、展開に使った変数の名前を、警告のあとに interpolated variables: の 1 行で log に書く。値は書かない。
// 作業ディレクトリは、成功、失敗、中断のどの場合も、戻る前に消す。
func build(ctx context.Context, opts *buildOptions, log io.Writer) (err error) {
	// シェルの環境変数は、--interpolate によらず渡す。
	// --interpolate では変数展開に使い、イメージ名を補うサービスのプロジェクト名を決めるために COMPOSE_PROJECT_NAME も探すためである。
	loadOpts := compose.LoadOptions{
		Interpolate: opts.interpolate, Environ: os.Environ(), EnvFiles: opts.envFiles, ProjectName: opts.projectName,
		BakeBinds: opts.bakeBinds, DiscardEnvValues: opts.noBakeEnv,
	}
	project, err := compose.Load(opts.file, loadOpts)
	if err != nil {
		return usageError{err}
	}
	// bind のソースは、警告を処理する前に走査する。走査で見つけたソケットなどの警告も、--strict でイメージの取得の前に止めるためである。
	bakes, bakeWarnings, err := scanBinds(project, opts.file)
	if err != nil {
		return err
	}
	// 警告は、イメージ内用バイナリを読む前とイメージを取得する前に処理する。
	// --strict で止める場合に、取得と平坦化の時間を無駄にしないためである。
	if err = reportWarnings(append(slices.Clone(project.Warnings), bakeWarnings...), opts.strict, log); err != nil {
		return usageError{err}
	}
	// 展開した値は統合イメージに平文で残るので、何を焼き込んだかを利用者が確かめられるように、変数の名前を出す。
	// 未定義だった変数は、警告で別に出るので含めない（Project.InterpolatedVars のコメントを参照）。
	if len(project.InterpolatedVars) > 0 {
		fmt.Fprintf(log, "interpolated variables: %s\n", strings.Join(project.InterpolatedVars, ", "))
	}
	// docker compose がビルドしたイメージを --pull always で取得できないことは、イメージ内用バイナリを読む前に確かめる。
	// イメージと無関係に判定でき、compose ファイルと引数の組み合わせの誤りだからである。
	if err = checkPullAlways(project, opts.pull); err != nil {
		return usageError{err}
	}
	// イメージ内用バイナリは、イメージを取得する前に読む。
	// その誤りは入力のイメージと無関係に判定できるので、取得と平坦化を終えてから失敗すると、それまでの時間が無駄になるためである。
	initBinary, err := loadInitBinary(opts.platform.Architecture)
	if err != nil {
		return err
	}
	// --load で使う docker CLI も、同じ理由でイメージを取得する前に探す。
	// エラーは、探さずに docker load を起動した場合と同じ docker load: <原因> の形にする。
	if opts.load {
		if _, err = exec.LookPath("docker"); err != nil {
			return fmt.Errorf("docker load: %w", err)
		}
	}

	// 作業ディレクトリは統合イメージを書き出し終えるまで消さない。
	// 平坦化したレイヤーと、docker-daemon: と接頭辞なしの参照から取得したイメージは、読み出すたびにその下のファイルを開くためである。
	workDir, err := os.MkdirTemp("", "ocicompose-build-*")
	if err != nil {
		return fmt.Errorf("create work directory: %w", err)
	}
	defer func() {
		if rerr := os.RemoveAll(workDir); rerr != nil && err == nil {
			err = fmt.Errorf("remove work directory: %w", rerr)
		}
	}()

	fetcher := &image.Fetcher{
		Platform: opts.platform,
		WorkDir:  workDir,
		BaseDir:  filepath.Dir(opts.file),
		Pull:     opts.pull,
	}
	fetched, err := fetchImages(ctx, project, fetcher, log)
	if err != nil {
		return err
	}

	s, assembled, err := servicesOf(ctx, serviceInputs{
		project: project, images: fetched.services, bakes: bakes, noBakeEnv: opts.noBakeEnv, workDir: workDir,
	}, log)
	if err != nil {
		return err
	}
	reportRuntimeEnv(s.Services, log)
	s.Runner = spec.Runner{
		User:       fetched.runnerUser,
		Privileged: project.X.Privileged,
	}
	specJSON, err := spec.Marshal(s)
	if err != nil {
		return err
	}

	img, err := image.Assemble(&image.Assembly{
		Runner:     fetched.runner,
		Services:   assembled,
		InitBinary: initBinary,
		Spec:       specJSON,
		Platform:   opts.platform,
		Version:    version.String(),
	})
	if err != nil {
		return err
	}
	return writeImage(ctx, opts, img, log)
}

// checkPullAlways は、--pull always と、イメージ名を補ったサービス（compose.Service.ImageFromBuild）の組み合わせをエラーにする。
//
// 補った名前のイメージは docker compose がビルドしてローカルの Docker に置いたものなので、レジストリにはない。
// --pull always の「docker CLI を起動しない」動作を例外なく保つために、ローカルから読むこともせず、イメージを取得する前にエラーにする。
// エラーには、イメージ名を補ったすべてのサービスの名前と補った名前を、サービス名の昇順で含める。
func checkPullAlways(project *compose.Project, pull image.PullPolicy) error {
	if pull != image.PullAlways {
		return nil
	}
	var names []string
	for _, svc := range project.Services {
		if svc.ImageFromBuild {
			names = append(names, fmt.Sprintf("%s (%s)", svc.Name, svc.Image))
		}
	}
	if len(names) == 0 {
		return nil
	}
	return fmt.Errorf("the images of services with only \"build\" are built by docker compose and exist only in the local Docker, "+
		"so --pull always cannot get them: %s; use --pull missing or --pull never", strings.Join(names, ", "))
}

// fetchedImages は、fetchImages が取得したイメージである。
type fetchedImages struct {
	// runner は runner イメージである。x-ocicompose.base がなければ empty.Image である。
	runner v1.Image
	// runnerUser は、services.json に書くテストコマンドのユーザーである。
	// x-ocicompose.user があればその値、なければ runner イメージの USER である。
	runnerUser string
	// services は、project.Services と同じ順（サービス名の昇順）に並べたサービスのイメージである。
	services []v1.Image
}

// fetchImages は、runner イメージを取得して検査し、各サービスのイメージを取得する。取得の開始と取得元を log に書く。
//
// runner イメージは、サービスのイメージを取得する前に検査する。
// 使えない runner イメージのために、サービスのイメージの取得と平坦化の時間を無駄にしないためである。
func fetchImages(ctx context.Context, project *compose.Project, fetcher *image.Fetcher, log io.Writer) (*fetchedImages, error) {
	// fetch は、参照 ref のイメージを取得し、取得の開始と取得元を log に書く。what は、ログに書くイメージの説明である。
	// レジストリからの取得は時間がかかるので、取得元が決まる前に、取得を始めたことを書く。
	// docker CLI が見つからずにローカルの Docker を探さなかったことは、すべての参照に共通するので、初めの 1 回だけ書く。
	dockerNotFoundLogged := false
	fetch := func(what, ref string) (v1.Image, error) {
		fmt.Fprintf(log, "fetching %s\n", what)
		fetched, err := fetcher.Fetch(ctx, ref)
		if err != nil {
			return nil, err
		}
		if fetched.DockerNotFound && !dockerNotFoundLogged {
			fmt.Fprintln(log, "docker command not found in PATH; pulling images without a prefix from the registry")
			dockerNotFoundLogged = true
		}
		fmt.Fprintf(log, "fetched %s from %s\n", what, fetched.Source)
		return fetched.Image, nil
	}

	// 取得するのは runner イメージと、サービス名の昇順の各サービスのイメージである。
	// compose.Load は Services をサービス名の昇順に並べて返す。
	out := &fetchedImages{runner: empty.Image}
	if project.X.Base != "" {
		runner, err := fetch("runner image "+project.X.Base, project.X.Base)
		if err != nil {
			return nil, err
		}
		out.runner = runner
	}
	runnerCfg, err := out.runner.ConfigFile()
	if err != nil {
		return nil, fmt.Errorf("read runner image config: %w", err)
	}
	out.runnerUser = cmp.Or(project.X.User, runnerCfg.Config.User)
	if err = checkRunner(project.X, out.runner, &runnerCfg.Config, out.runnerUser, log); err != nil {
		return nil, err
	}
	// checkRunner は ctx を受け取らないので、ここで中断を確かめる。
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	out.services = make([]v1.Image, len(project.Services))
	for i := range project.Services {
		svc := &project.Services[i]
		if svc.ImageFromBuild {
			if out.services[i], err = fetchBuilt(ctx, project, svc, fetcher, log); err != nil {
				return nil, fmt.Errorf("service %s: %w", svc.Name, err)
			}
			continue
		}
		if out.services[i], err = fetch("image "+svc.Image+" for service "+svc.Name, svc.Image); err != nil {
			return nil, fmt.Errorf("service %s: %w", svc.Name, err)
		}
	}
	return out, nil
}

// fetchBuilt は、イメージ名を補ったサービス svc（compose.Service.ImageFromBuild）のイメージを、--pull によらずローカルの Docker だけから読む。
// 取得の開始と取得元を、補った名前であることが分かる形で log に書く。
//
// ローカルにない場合と対象のプラットフォームがない場合は、エラーに docker compose でビルドし直す方法を添える。
// ローカルにない場合は、プロジェクト名をどこから決めたかも添える。
// プロジェクト名が docker compose と食い違ったときに、利用者が原因を探せるようにするためである。
func fetchBuilt(ctx context.Context, project *compose.Project, svc *compose.Service, fetcher *image.Fetcher, log io.Writer) (v1.Image, error) {
	what := fmt.Sprintf("image %s for service %s (built by docker compose for project %s)", svc.Image, svc.Name, project.Name)
	fmt.Fprintf(log, "fetching %s\n", what)
	fetched, err := fetcher.FetchLocal(ctx, svc.Image)
	switch {
	case errors.Is(err, image.ErrNotInLocalDocker):
		return nil, fmt.Errorf("%w; the image name is filled in for a service with only \"build\" from the project name %q, "+
			"which comes from %s; build the image with `docker compose build %s`, "+
			"or set the same project name as docker compose with -p or COMPOSE_PROJECT_NAME",
			err, project.Name, project.NameSource, svc.Name)
	case errors.Is(err, image.ErrPlatformNotInLocalDocker):
		target := fetcher.Platform.OS + "/" + fetcher.Platform.Architecture
		return nil, fmt.Errorf("%w; build the image for the target platform with `docker compose build %s`, "+
			"setting \"platform: %s\" for the service in the compose file or the DOCKER_DEFAULT_PLATFORM environment variable",
			err, svc.Name, target)
	case err != nil:
		return nil, err
	}
	fmt.Fprintf(log, "fetched %s from %s\n", what, fetched.Source)
	return fetched.Image, nil
}

// writeImage は、統合イメージ img を、-o の指定があれば tar ファイルに書き出し、--load の指定があれば docker load で読み込む。
// 両方を指定した場合は、この順に行う。それぞれ、終えたら 1 行を log に書く。
func writeImage(ctx context.Context, opts *buildOptions, img v1.Image, log io.Writer) error {
	if opts.output != "" {
		if err := writeOutput(ctx, opts.output, opts.tag, img); err != nil {
			return err
		}
		fmt.Fprintf(log, "wrote %s\n", opts.output)
	}
	if opts.load {
		if err := dockerLoad(ctx, opts.tag, img, log); err != nil {
			return err
		}
		fmt.Fprintf(log, "loaded %s\n", opts.tag.String())
	}
	return nil
}

// serviceInputs は、servicesOf の入力のうち、ctx と log を除いたものである。
type serviceInputs struct {
	// project は読み込んだ compose ファイルである。
	project *compose.Project
	// images は、project.Services と同じ順に並べたサービスのイメージである。
	images []v1.Image
	// bakes は、サービス名から、そのサービスに焼き込む bind への対応である（scanBinds の結果）。
	bakes map[string][]bakeBind
	// noBakeEnv は --no-bake-env の指定である。
	noBakeEnv bool
	// workDir は、平坦化したレイヤーと焼き込みのレイヤーを置く作業ディレクトリである。
	workDir string
}

// servicesOf は、in の各サービスのイメージを平坦化し、起動設定と統合イメージに入れるサービスの一覧を作る。
// 焼き込む bind があるサービスは、平坦化したレイヤーの上に焼き込みのレイヤーを作り、焼き込んだ bind ごとに 1 行を log に書く。
// 返す Spec の Runner は設定しないので、呼び出し側が設定する。
func servicesOf(ctx context.Context, in serviceInputs, log io.Writer) (*spec.Spec, []image.AssembledService, error) {
	project := in.project
	s := &spec.Spec{SchemaVersion: spec.SchemaVersion, Services: make([]spec.Service, 0, len(project.Services))}
	assembled := make([]image.AssembledService, 0, len(project.Services))
	for i := range project.Services {
		svc := &project.Services[i]
		img := in.images[i]
		cf, err := img.ConfigFile()
		if err != nil {
			return nil, nil, fmt.Errorf("service %s: read image config: %w", svc.Name, err)
		}
		ss, err := serviceSpec(svc, &cf.Config, in.noBakeEnv)
		if err != nil {
			return nil, nil, err
		}
		// Flatten と BakeLayer は ctx を受け取らないので、サービスごとに中断を確かめる。
		if err = ctx.Err(); err != nil {
			return nil, nil, err
		}
		prefix := strings.TrimPrefix(ss.Root, "/")
		layer, err := image.Flatten(img, prefix, in.workDir)
		if err != nil {
			return nil, nil, fmt.Errorf("service %s: %w", svc.Name, err)
		}
		as := image.AssembledService{Name: svc.Name, Image: img, Layer: layer, RuntimeEnv: ss.RuntimeEnv}
		if bs := in.bakes[svc.Name]; len(bs) > 0 {
			bakeIn := make([]image.Bake, 0, len(bs))
			for _, b := range bs {
				bakeIn = append(bakeIn, image.Bake{Target: b.bind.Target, Source: b.source})
			}
			var resolved []string
			if as.Bake, resolved, err = image.BakeLayer(layer, prefix, bakeIn, in.workDir); err != nil {
				return nil, nil, fmt.Errorf("service %s: %w", svc.Name, err)
			}
			// reportBaked は resolved を bs と同じ添字で読む。
			// image.BakeLayer は渡した bind ごとに 1 つを返すが、その前提が崩れたときに範囲外の参照で panic しないように確かめる。
			if len(resolved) != len(bs) {
				return nil, nil, fmt.Errorf("service %s: baking returned %d resolved targets for %d binds", svc.Name, len(resolved), len(bs))
			}
			reportBaked(svc.Name, bs, resolved, log)
		}
		s.Services = append(s.Services, ss)
		assembled = append(assembled, as)
	}
	return s, assembled, nil
}

// bakeBind は、焼き込む 1 つの bind と、そのソースを走査した結果である。
type bakeBind struct {
	bind   compose.Bind
	source *image.BindSource
}

// bindSpecialHint は、イメージに複製できない種類の項目の警告に添える理由である。
const bindSpecialHint = "sockets, named pipes and devices cannot be copied into an image"

// bindWhiteoutHint は、名前が .wh. で始まる項目の警告に添える理由と対処である。
const bindWhiteoutHint = `names starting with ".wh." are reserved for whiteouts in image layers, so rename it to bake it`

// scanBinds は、project の各サービスの Binds のソースを image.ScanBindSource で走査し、サービス名から焼き込む bind への対応を返す。
// composePath は compose ファイルのパスであり、警告の File に使う。
//
// 次の項目は焼き込まずに警告する。警告は compose.Warning として、サービス名の昇順、Binds の順、走査の順に並べて返す。
//   - ソースそのものが、通常のファイルでもディレクトリでもない（/var/run/docker.sock など）。その bind を焼き込まない。
//   - ディレクトリのソースの中の、通常のファイル、ディレクトリ、シンボリックリンクのどれでもない項目。
//   - ディレクトリのソースの中の、名前が .wh. で始まる項目。ディレクトリなら、その下の項目も焼き込まず、警告はそのディレクトリについて 1 つだけ出す。
//
// 走査の失敗は、service <名前>: read bind source: <原因> のエラーにする。<原因> は、失敗したパスを含む（image.ScanBindSource を参照）。
// ソースのパスは compose.Load で確かめ終えており、失敗の原因はホストのファイルの状態にあるので、usageError で包まない（終了コード 1）。
func scanBinds(project *compose.Project, composePath string) (map[string][]bakeBind, []compose.Warning, error) {
	bakes := map[string][]bakeBind{}
	var warnings []compose.Warning
	for i := range project.Services {
		svc := &project.Services[i]
		for _, b := range svc.Binds {
			src, err := image.ScanBindSource(b.HostPath)
			if err != nil {
				return nil, nil, fmt.Errorf("service %s: read bind source: %w", svc.Name, err)
			}
			warn := func(format string, args ...any) {
				warnings = append(warnings, compose.Warning{
					File: composePath, Line: b.Line, Column: b.Column, Path: b.KeyPath, Reason: fmt.Sprintf(format, args...),
				})
			}
			if src.Special != "" {
				warn("bind source %s is a %s and the bind is ignored; %s", b.HostPath, src.Special, bindSpecialHint)
				continue
			}
			for _, e := range src.Skipped {
				if e.Kind == image.BindWhiteout {
					warn("%s in bind source %s is not baked; %s", e.Path, b.HostPath, bindWhiteoutHint)
					continue
				}
				warn("%s in bind source %s is a %s and is not baked; %s", e.Path, b.HostPath, e.Special, bindSpecialHint)
			}
			bakes[svc.Name] = append(bakes[svc.Name], bakeBind{bind: b, source: src})
		}
	}
	return bakes, warnings, nil
}

// reportBaked は、サービス svcName に焼き込んだ bind ごとに 1 行を log に書く。
// ホストの認証情報なども焼き込まれうるので、何を焼き込んだかを利用者が確かめられるようにするためである（docs/design.md の「bind の焼き込み」）。
//
// ターゲットは compose ファイルに書いたもの（path.Clean したもの）であり、シンボリックリンクを解決したパスが異なる場合だけ -> <解決したパス> を添える。
// ディレクトリの項目の数（ソースのディレクトリそのものを除く）と大きさの合計は、走査した結果から、焼き込まない項目を除いて数える。
// あとの bind に一部を置き換えられた場合も、ソースの値のまま書く。
// resolved は bs と同じ順に並べた解決したターゲットである。
func reportBaked(svcName string, bs []bakeBind, resolved []string, log io.Writer) {
	for i, b := range bs {
		target := b.bind.Target
		if resolved[i] != target {
			target += " -> " + resolved[i]
		}
		if b.source.Dir {
			fmt.Fprintf(log, "service %s: baked directory %s into %s (%s, %s)\n",
				svcName, b.bind.HostPath, target, plural(len(b.source.Entries), "entry", "entries"), plural(b.source.Size, "byte", "bytes"))
			continue
		}
		fmt.Fprintf(log, "service %s: baked file %s into %s (%s)\n", svcName, b.bind.HostPath, target, plural(b.source.Size, "byte", "bytes"))
	}
}

// plural は、n と、n が 1 なら one を、それ以外なら many をつないだ文字列を返す。
// 項目の数（int）と大きさの合計（int64）の両方に使うので、型引数で受ける。
func plural[T int | int64](n T, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// reportRuntimeEnv は、値なしの変数を持つサービスごとに、起動時のコンテナの環境変数から値を取る変数の名前を log に 1 行で書く。
// どの変数を起動時に変えられるかを、利用者がビルドのログから確かめられるようにするためである（docs/design.md の「起動時の環境変数」）。
func reportRuntimeEnv(services []spec.Service, log io.Writer) {
	for _, svc := range services {
		if len(svc.RuntimeEnv) == 0 {
			continue
		}
		fmt.Fprintf(log, "service %s: environment variables taken from the container at startup: %s\n",
			svc.Name, strings.Join(svc.RuntimeEnv, ", "))
	}
}

// loadInitBinary は、統合イメージに入れるイメージ内用バイナリを返す。
//
// 環境変数 OCICOMPOSE_INIT_BINARY が空でなければそのファイルを、空なら埋め込んだバイナリを使う。
// OCICOMPOSE_INIT_BINARY のファイルは、ELF であり、マシンの種類が arch と一致することを確かめる。
// 別のアーキテクチャのバイナリを入れると、統合イメージの起動時に exec format error で失敗し、原因を追いにくいためである。
func loadInitBinary(arch string) ([]byte, error) {
	p := os.Getenv(envInitBinary)
	if p == "" {
		b, err := embedded.InitBinary(arch)
		if errors.Is(err, embedded.ErrNotEmbedded) {
			return nil, fmt.Errorf("%w; build ocicompose with `make build`, or set %s to an init binary for linux/%s",
				err, envInitBinary, arch)
		}
		return b, err
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: 利用者が環境変数で指定したイメージ内用バイナリを読むため。
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", envInitBinary, err)
	}
	f, err := elf.NewFile(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("%s=%s is not an ELF binary: %w", envInitBinary, p, err)
	}
	want, err := embedded.ELFMachine(arch)
	if err != nil {
		return nil, err
	}
	if f.Machine != want {
		return nil, fmt.Errorf("%s=%s is built for %s, but the target is linux/%s (%s)",
			envInitBinary, p, f.Machine, arch, want)
	}
	return b, nil
}

// ctxWriter は、ctx がキャンセルされたら書き込みをエラーにする io.Writer である。
// tarball.Write は ctx を受け取らないので、書き込みのたびに中断を確かめる。
type ctxWriter struct {
	ctx context.Context
	w   io.Writer
}

func (c *ctxWriter) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.w.Write(p)
}

// writeOutput は img を docker load で読める tar として path に書き出す。
//
// path と同じディレクトリに一時ファイルを作って書き、書き終えてから path へ os.Rename する。
// 失敗したら一時ファイルを消す。path に途中までの tar を残さないためである。
// 一時ファイルは os.CreateTemp ではなく、パーミッション 0666 を指定して作る。
// os.CreateTemp は 0600 で作るので、rename したあとの path が、通常のファイルと違って umask に従わないパーミッションになるためである。
func writeOutput(ctx context.Context, path string, tag name.Tag, img v1.Image) (err error) {
	f, err := createSibling(path)
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			// 削除の失敗は返さない。利用者が知るべきなのは、書き出しに失敗した理由のほうだからである。
			_ = os.Remove(tmp)
		}
	}()
	werr := tarball.Write(tag, img, &ctxWriter{ctx: ctx, w: f})
	// rename の前に中身をディスクに書き込む。
	// 書き込まずに rename すると、直後の電源断で rename だけがディスクに残り、path が途中までの tar になりうるためである。
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil && cerr != nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write %s: %w", path, werr)
	}
	if err := os.Rename(tmp, path); err != nil { //nolint:gosec // G703: 利用者が -o で指定した書き出し先に書くため。
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// createSiblingAttempts は、createSibling が一時ファイルの名前を選び直す回数の上限である。
// 乱数は 8 バイトなので、重なりが続くのは、同じ名前のファイルを作り続ける別のプロセスがある場合くらいである。
// その場合に止まらなくならないように、上限を置く。
const createSiblingAttempts = 10

// createSibling は、path と同じディレクトリに、.<path のファイル名>.<乱数>.tmp という名前の空のファイルを作って開く。
// パーミッションは 0666 を指定し、umask に従わせる。
// 名前が既存のファイルと重なった場合は、乱数を変えて作り直す。
func createSibling(path string) (*os.File, error) {
	dir, base := filepath.Split(path)
	for range createSiblingAttempts {
		var r [8]byte
		if _, err := rand.Read(r[:]); err != nil {
			return nil, fmt.Errorf("create temporary file next to %s: generate random name: %w", path, err)
		}
		p := filepath.Join(dir, "."+base+"."+hex.EncodeToString(r[:])+".tmp")
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666) //nolint:gosec // G302,G304: 利用者が -o で指定した書き出し先の隣に、docker load で読む tar を作るため。
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, fmt.Errorf("create temporary file next to %s: too many name collisions", path)
}

// dockerLoad は docker load を起動し、標準入力に img の tar を流して読み込ませる。
// docker load の標準出力と標準エラー出力は log に流す。
func dockerLoad(ctx context.Context, tag name.Tag, img v1.Image, log io.Writer) error {
	cmd := exec.CommandContext(ctx, "docker", "load")
	cmd.Stdout = log
	cmd.Stderr = log
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("docker load: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("docker load: %w", err)
	}
	werr := tarball.Write(tag, img, &ctxWriter{ctx: ctx, w: stdin})
	// 標準入力を閉じて docker load に終端を伝える。書き込みに失敗した場合も、閉じないと docker load が終わらない。
	cerr := stdin.Close()
	waitErr := cmd.Wait()
	switch {
	case waitErr != nil:
		return fmt.Errorf("docker load: %w", waitErr)
	case werr != nil:
		return fmt.Errorf("docker load: write image: %w", werr)
	case cerr != nil:
		return fmt.Errorf("docker load: %w", cerr)
	}
	return nil
}
