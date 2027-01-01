// Package compose は compose ファイルを読み、ocicompose が対応する項目の値を取り出す。
//
// 取り出すのは、compose ファイルに書かれた値と、env_file に書いたファイルの中身だけである。
// Parse は compose ファイルの中身だけを解析し、Load は compose ファイルを読んで Parse に渡したうえで、ほかのファイル（env_file、.env、--env-file、bind のソース）を扱う。
// 両者の分担の詳細は Load と Parse のコメントに書く。
// bind のソースの中身の走査と焼き込みは internal/image が行う。
// イメージの設定（ENTRYPOINT、CMD、ENV、WORKDIR、USER、HEALTHCHECK）との合成と、ヘルスチェックの既定値の適用は、
// イメージを取得したあとでしかできないので、build（cmd/ocicompose）が行う。
//
// 解析が読むマップ（トップレベル、サービス、healthcheck、depends_on の各依存、x-ocicompose）の中で、
// ports や networks のように ocicompose が対応しないキーは読み飛ばし、Project.Warnings に警告を加える。
// x- で始まるキーは、x-ocicompose の中を除いて警告しない。対応しないキーの値の中身は確かめない。
// 警告の対象は docs/design.md の「対応しない項目」のとおりである。
// 対応するかどうかは、解析の各関数の switch が読むキーであるかで判定する。
// 未対応のキーの一覧で判定すると、compose の仕様に項目が増えたときに黙って無視するためである。
package compose

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// Project は compose ファイル全体の解析結果である。
type Project struct {
	// Services はサービスの一覧である。サービス名の昇順に並ぶ。
	Services []Service
	// X はトップレベルの x-ocicompose である。
	X XOcicompose
	// Warnings は、ocicompose が無視する箇所と、変数展開に関わる箇所の警告である。次の順に並ぶ。
	//  1. Load が .env か --env-file のファイルを読んだときの警告（読めない .env、未定義の変数）。読んだ順に並ぶ。
	//  2. compose ファイルの値を展開したときの警告（未定義の変数）。ファイルを先頭からたどった順に並ぶ。
	//  3. 解析が値を読むときの警告。解析が値を読む順に並ぶ。トップレベルのキーと x-ocicompose の警告がファイルに書いた順に先に並び、
	//     サービスの警告がサービス名の昇順に続く。1 つのマップの中の警告は、ファイルに書いた順に並ぶ。
	//     依存先がない required: false の依存の警告は、全サービスを読んだあとに確かめるので、サービスの警告の後ろに並ぶ。
	//  4. Load が env_file のファイルを読んだときの警告（未定義の変数、--interpolate なしの変数の記法）。ファイルを読んだ順に並ぶ。
	// 警告がなければ nil である。
	Warnings []Warning
	// InterpolatedVars は、変数展開に使い、定義されていた変数の名前である。重複を除いて昇順に並ぶ。
	// compose ファイルの値と env_file の値の展開に使った名前を含む。未定義だった変数と、.env や --env-file のファイルの中の展開に使った変数は含まない。
	// DiscardEnvValues で展開しなかった値だけに現れた変数も含まない。
	// 展開しなかった場合と、展開に使った変数がない場合は nil である。build がビルドのログに出す。
	InterpolatedVars []string
	// Name は、イメージ名を補ったサービス（Service.ImageFromBuild）のために決めたプロジェクト名である。
	// 決め方は docs/compose.md の「build だけを書いたサービス」のとおりで、docker compose と同じ規則である。
	// イメージ名を補うサービスがなければ、プロジェクト名を決めないので空である。
	Name string
	// NameSource は、Name をどこから決めたかである。Name が空なら ProjectNameUnset である。
	NameSource ProjectNameSource
}

// ProjectNameSource は、プロジェクト名をどこから決めたかである。
// ローカルの Docker にイメージがない場合のエラーに含め、docker compose とプロジェクト名が食い違った原因を利用者が探せるようにする。
type ProjectNameSource int

const (
	// ProjectNameUnset は、プロジェクト名を決めていないことを表す。
	ProjectNameUnset ProjectNameSource = iota
	// ProjectNameFlag は、build の -p（--project-name）から決めたことを表す。
	ProjectNameFlag
	// ProjectNameEnv は、環境変数 COMPOSE_PROJECT_NAME から決めたことを表す。
	// --interpolate では、.env か --env-file のファイルの値も含む。
	ProjectNameEnv
	// ProjectNameTopLevel は、compose ファイルのトップレベルの name から決めたことを表す。
	ProjectNameTopLevel
	// ProjectNameDir は、compose ファイルのディレクトリの名前から決めたことを表す。
	ProjectNameDir
)

// String は、エラーとログに書く出どころの説明を英語で返す。
func (s ProjectNameSource) String() string {
	switch s {
	case ProjectNameUnset:
		return "unset"
	case ProjectNameFlag:
		return "-p"
	case ProjectNameEnv:
		return "COMPOSE_PROJECT_NAME"
	case ProjectNameTopLevel:
		return `the top-level "name"`
	case ProjectNameDir:
		return "the directory of the compose file"
	default:
		return fmt.Sprintf("ProjectNameSource(%d)", int(s))
	}
}

// XOcicompose はトップレベルの x-ocicompose の値である。書かなかった項目はゼロ値になる。
type XOcicompose struct {
	// Base は、テストコマンドを動かす runner イメージの参照である（x-ocicompose.base）。
	Base string
	// User はテストコマンドを動かすユーザーである（x-ocicompose.user）。
	User string
	// Privileged は、テストコマンドのケーパビリティを落とさないかどうかである（x-ocicompose.privileged）。
	Privileged bool
}

// Service は 1 つのサービスの解析結果である。
type Service struct {
	// Name はサービス名である。
	Name string
	// Image はサービスのイメージの参照である（例：mysql:8）。空にはならない。
	// build だけを書いて image を書かなかったサービスでは、docker compose と同じ <プロジェクト名>-<サービス名> を補った名前である。
	Image string
	// ImageFromBuild は、Image に docker compose がビルドしたイメージの名前を補ったかどうかである。
	// build を書き、image を書かなかった（空文字列を書いた場合と、展開の結果が空文字列の場合を含む）サービスで true になる。
	// build（cmd/ocicompose）は、true のサービスのイメージを --pull によらずローカルの Docker だけから読む。
	// image と build の両方を書いたサービスは false であり、ほかのサービスと同じく --pull に従う。
	ImageFromBuild bool
	// Entrypoint は entrypoint の値である。文字列で書いた場合は、splitWords で単語に分けたものが入る。
	// nil は書かなかったことを表し、長さ 0 の（nil でない）スライスは entrypoint: "" や entrypoint: [] と書いたことを表す。
	// build（cmd/ocicompose）は、nil ならイメージの ENTRYPOINT を使い、長さ 0 ならイメージの ENTRYPOINT を使わない。
	Entrypoint []string
	// Command は command の値である。nil と長さ 0 の区別は Entrypoint と同じである。
	Command []string
	// Environment は environment に書いた変数である。ファイルに書いた順に並ぶ。
	Environment []EnvVar
	// EnvFiles は env_file に書いたファイルの宣言である。書いた順に並ぶ。env_file を書かなかった場合は nil である。
	EnvFiles []EnvFile
	// EnvFileVars は、Load が EnvFiles のファイルから読んだ変数である。
	// EnvFiles の順に、各ファイルの中では定義の順に並ぶ。同じ名前の変数があっても 1 つにまとめない。
	// 変数展開が「先に読んだ変数」を探すのに、読んだ順の並びが要るためである。
	// LoadOptions.Interpolate が true で DiscardEnvValues が false なら、展開の対象の値は展開済みである（EnvFileVar.Expand のコメントを参照）。
	// Parse はファイルを読まないので、Parse の結果では nil である。
	EnvFileVars []EnvFileVar
	// User は user の値である。空文字列は書かなかったことを表す。
	User string
	// WorkingDir は working_dir の値である。空文字列は書かなかったことを表す。書いた場合は / で始まる絶対パスである。
	WorkingDir string
	// DependsOn は、依存するサービス名から、そのサービスについて待つ条件への対応である。依存がなければ nil である。
	// 次の依存は含まない。
	//   - condition: service_completed_successfully の依存（ocicompose は対応しない）
	//   - required: false で、依存先のサービスがファイルにない依存
	DependsOn map[string]spec.Condition
	// Healthcheck は healthcheck の値である。nil は書かなかったことを表す。
	Healthcheck *Healthcheck
	// Binds は、volumes のうち焼き込む bind である（ParseOptions.BakeBinds が true のときだけ）。
	// 同じターゲットの要素は最後のものだけを残し、警告して無視した bind を除いて、compose ファイルに書いた順に並べる。
	// BakeBinds が false の場合と、焼き込む bind がない場合は nil である。
	// HostPath は Load が決めるので、Parse の結果では空である。
	Binds []Bind
}

// EnvVar は environment に書いた 1 つの変数である。
type EnvVar struct {
	// Name は変数名である。空にはならず、= を含まない。
	Name string
	// Value は変数の値である。
	// nil は、値を書かなかった変数（リストの - NAME、マップの NAME:）を表す。値の空文字列（- NAME=、NAME: ""）とは区別する。
	// 値を書かなかった変数は、統合イメージを起動したときのコンテナの環境変数から値を取る。起動時に定義されていなければ、イメージの ENV の値を残す。
	// この値なしの変数は --interpolate の有無によらず展開しない。env_file の値なしの変数（EnvFileVar.Value が nil）も同じ扱いである
	// （docs/design.md の「起動時の環境変数」）。
	Value *string
}

// Healthcheck は healthcheck の値である。
type Healthcheck struct {
	// Test はヘルスチェックのコマンドである。nil は test を書かなかったことを表し、build（cmd/ocicompose）はイメージの HEALTHCHECK を使う。
	// nil でなければ、先頭は次のどれかである。
	//   - NONE：ヘルスチェックをしない。disable: true もこの形（["NONE"]）になる。
	//   - CMD：2 つ目以降を、シェルを通さずにそのまま実行する。
	//   - CMD-SHELL：2 つ目の文字列をシェルで実行する。test を文字列で書いた場合もこの形になる。
	//     シェルは、build がイメージの SHELL（なければ /bin/sh -c）に決める。
	Test []string
	// Interval は interval の値である。0 は書かなかったことを表す。
	Interval time.Duration
	// Timeout は timeout の値である。0 は書かなかったことを表す。
	Timeout time.Duration
	// StartPeriod は start_period の値である。0 は書かなかったことを表す。
	StartPeriod time.Duration
	// Retries は retries の値である。0 は書かなかったことを表す。
	// retries: 0 も、書かなかったのと同じく 0 になる。Docker Engine も 0 を未指定として扱い、既定値かイメージの値を使う。
	Retries int
}

// Healthcheck.Test の先頭に置く値である。意味は Healthcheck.Test のとおりである。
// イメージの HEALTHCHECK も同じ形で設定ファイルに入るので、build もイメージの値の解釈にこれらを使う。
const (
	// HealthTestNone は、ヘルスチェックをしないことを表す。
	HealthTestNone = "NONE"
	// HealthTestCmd は、2 つ目以降の要素をシェルを通さずに実行することを表す。
	HealthTestCmd = "CMD"
	// HealthTestCmdShell は、2 つ目の要素をシェルで実行することを表す。
	HealthTestCmdShell = "CMD-SHELL"
)

// depends_on の condition のうち、ocicompose が対応しない値である。
// ocicompose はサービスが終了することを異常として扱うので、終了を待つこの条件とは考え方が合わない。
// この条件の依存は Service.DependsOn に含めず、警告を加える。
const conditionCompletedSuccessfully = "service_completed_successfully"

// 未対応のキーの警告に添える案内である。
// キーは未対応の項目の名前、値は ocicompose で同じ目的を果たす方法か、その項目を削除してよいことを述べる文である。
// ここにない項目には案内を添えない。
var (
	// topLevelHints は、トップレベルの未対応のキーへの案内である。
	topLevelHints = map[string]string{
		"version": `the top-level "version" is obsolete in the compose specification and can be removed`,
	}
	// serviceHints は、サービスの未対応のキーへの案内である。
	serviceHints = map[string]string{
		"ports":       `the integrated image inherits EXPOSE from each image, so publish ports with "docker run -P" or "-p"`,
		"networks":    "all services share the network namespace of the container and reach each other by service name",
		"pull_policy": `ocicompose chooses where to get images with "ocicompose build --pull missing|always|never" for all services`,
	}
)

// serviceNamePattern は、サービス名として受け付ける文字列である。
// サービス名は、統合イメージの中のパス /svc/<サービス名> と、/etc/hosts のホスト名に使う。
// / を含む名前や、. や .. の名前を受け付けると、/svc の外を指すパスになりうる。
// そのため、先頭を英数字に限り、2 文字目以降も英数字、_、.、- に限る。
var serviceNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// LoadOptions は Load のオプションである。ゼロ値は、変数を展開せず、bind を焼き込まず、環境変数の値を捨てないことを表す。
type LoadOptions struct {
	// Interpolate は、変数を展開するかどうかである（build の --interpolate）。
	Interpolate bool
	// Environ は、シェルの環境変数（KEY=VALUE の並び）である。build は os.Environ() を渡す。
	// テストが t.Setenv を使わずに値を渡せるように、Load は os.Environ を直接読まない。
	// 同じ名前が複数あれば、最初のものを使う。= を含まない要素は無視する。
	// Interpolate が true なら変数展開に使う。Interpolate によらず、プロジェクト名を決めるために COMPOSE_PROJECT_NAME を探すのにも使う。
	Environ []string
	// ProjectName は、利用者が明示したプロジェクト名である（build の -p）。空なら明示していない。
	// 空でなければ ValidateProjectName を満たさなければならない。build が先に検査する。
	ProjectName string
	// EnvFiles は、変数を読むファイルのパスである（build の --env-file）。指定順に読み、同じ名前ならあとのファイルの値が優先する。
	// 空でなければ、compose ファイルと同じディレクトリの .env は読まない。相対パスは作業ディレクトリを起点に解決する。
	// Interpolate が false なら空でなければならない。build が先に検査する。
	EnvFiles []string
	// BakeBinds は、ホストのファイルやディレクトリを bind する volumes を焼き込むかどうかである（build の --bake-binds）。
	// Parse に渡し、true なら Load が各 Bind のソースのパスを解決する。
	BakeBinds bool
	// DiscardEnvValues は、呼び出し側が environment と env_file の値を捨てるかどうかである（build の --no-bake-env）。
	// true でも、Project の Environment と EnvFileVars には書かれた値を入れる。値を捨てるのは build である。
	// true なら、結果に影響しない値を展開せず、変数の記法も警告しない。
	// environment の扱いは ParseOptions.DiscardEnvValues のコメントを参照。env_file の値は、どれも展開も警告もしない。
	DiscardEnvValues bool
}

// ParseOptions は Parse のオプションである。
// ゼロ値は、変数を展開しないこと（変数の記法を含む値を警告すること）、bind を焼き込まないこと、環境変数の値を捨てないことを表す。
type ParseOptions struct {
	// Vars は、compose ファイルの値の展開に使う変数である。
	Vars Variables
	// ProjectName は、明示したプロジェクト名である。Load は、-p か、空でない環境変数 COMPOSE_PROJECT_NAME の値を入れる。
	// 空なら明示していないので、トップレベルの name か DirName から決める。
	// 明示した名前は正規化せずに使い、正規化した結果と一致しなければエラーにする。
	// プロジェクト名はイメージ名を補うサービスがあるときだけ決めるので、ほかの場合は検査もしない。
	ProjectName string
	// ProjectNameSource は、ProjectName の出どころである。ProjectName が空でなければ、ProjectNameFlag か ProjectNameEnv である。
	ProjectNameSource ProjectNameSource
	// DirName は、プロジェクト名の最後の候補にする、compose ファイルのディレクトリの名前である（正規化する前のもの）。
	// Load は、compose ファイルのディレクトリの絶対パスの最後の要素を入れる。
	DirName string
	// BakeBinds は、ホストのファイルやディレクトリを bind する volumes を焼き込むかどうかである。
	// true なら、焼き込む bind を Service.Binds に入れ、焼き込みに固有の検査と警告を行う。
	// false なら、bind を警告して無視する（volumes のコメントを参照）。
	BakeBinds bool
	// DiscardEnvValues は、呼び出し側が environment の値を捨てるかどうかである。
	// true なら、サービスの environment の値を展開せず、値の中の変数の記法を警告しない。${VAR:?message} のエラーも出さない。
	// リスト形式の要素の名前の部分に変数を書いた場合は、展開しないと名前が docker compose と一致しないので、
	// Vars.Interpolate が true ならエラーにし、false なら警告する（environment のコメントを参照）。
	DiscardEnvValues bool
}

// Load は、path にある compose ファイルを読んで解析し、各サービスの env_file のファイルを読む。
// compose ファイルの誤りのエラーの File には path を入れる。
//
// opts.Interpolate が true なら、先に loadProjectEnv でプロジェクトの環境（シェルの環境変数と、.env か --env-file のファイル）を作り、
// その探索関数を Parse に渡して compose ファイルの値を展開する。env_file の値も、loadEnvFiles が読んだあとに展開する。
// opts.DiscardEnvValues なら、environment と env_file の値は展開しない。
//
// env_file のファイルは、Parse が成功したあとに、サービス名の昇順、各サービスの中では宣言の順に読み、Service.EnvFileVars に入れる。
// パスは resolveHostPath で解決する。~ で始まるパスはホームディレクトリの下、相対パスは filepath.Dir(path) を起点とし、絶対パスはそのまま使う。
// env_file のファイルを読めない場合のエラーの File は path であり、位置はその宣言である。
// env_file のファイルの中身の誤りと展開のエラーの File は解決した env_file のパスであり、Line はその定義が始まる行、Column は 0 である。
//
// Parse には、projectNameCandidates で決めたプロジェクト名の候補を渡す。
// 明示した名前は opts.ProjectName（-p）か環境変数 COMPOSE_PROJECT_NAME である。
// COMPOSE_PROJECT_NAME は、opts.Interpolate なら loadProjectEnv のプロジェクトの環境（シェルの環境変数と .env か --env-file のファイル）から、
// そうでなければ opts.Environ だけから探す。.env と --env-file のファイルを --interpolate のときだけ読むためである。
//
// opts.BakeBinds なら、env_file のファイルを読んだあとに、resolveBindSources で各サービスの Binds のソースのパスを解決する。
// ソースが存在しない場合などのエラーの File は path であり、位置は volumes の要素である。
//
// 返すエラーは、opts の組み合わせのプログラムの誤りを除き、ファイルを読めない場合も含めてすべて *Error である。
// *Error は利用者が指定した compose ファイルか引数の誤りなので、呼び出し側は終了コード 2 で終える（docs/design.md の「終了コード」）。
func Load(path string, opts LoadOptions) (*Project, error) {
	// build が先に --env-file と --interpolate の組み合わせを検査するので、ここに来るのはプログラムの誤りである。
	// 利用者の誤り（終了コード 2）と区別できるように、*Error ではない error を返す。
	if !opts.Interpolate && len(opts.EnvFiles) > 0 {
		return nil, errors.New("compose: LoadOptions.EnvFiles is set, but LoadOptions.Interpolate is false")
	}
	// -p の値も build が先に検査するので、同じくプログラムの誤りとして扱う。
	if opts.ProjectName != "" {
		if err := ValidateProjectName(opts.ProjectName); err != nil {
			return nil, fmt.Errorf("compose: LoadOptions.ProjectName: %w", err)
		}
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: 利用者が指定した compose ファイルを読むため。
	if err != nil {
		return nil, &Error{File: path, Reason: "cannot read file: " + pathErrorReason(err), Err: err}
	}
	var penv *projectEnv
	var envWarnings []Warning
	popts := ParseOptions{BakeBinds: opts.BakeBinds, DiscardEnvValues: opts.DiscardEnvValues}
	// lookupEnv は、COMPOSE_PROJECT_NAME を探す関数である。
	// .env と --env-file のファイルは --interpolate のときだけ読むので（docs/design.md の「変数展開」）、
	// --interpolate なしではシェルの環境変数だけから探す。
	lookupEnv := environLookup(opts.Environ)
	if opts.Interpolate {
		if penv, envWarnings, err = loadProjectEnv(path, opts); err != nil {
			return nil, err
		}
		popts.Vars = Variables{Interpolate: true, Lookup: penv.lookup}
		lookupEnv = penv.lookup
	}
	if popts.ProjectName, popts.ProjectNameSource, popts.DirName, err = projectNameCandidates(path, opts.ProjectName, lookupEnv); err != nil {
		return nil, err
	}
	p, err := Parse(data, path, popts)
	if err != nil {
		return nil, err
	}
	if len(envWarnings) > 0 {
		p.Warnings = append(envWarnings, p.Warnings...)
	}
	if err := loadEnvFiles(p, path, penv, opts.DiscardEnvValues); err != nil {
		return nil, err
	}
	if err := resolveBindSources(p, path, opts.Interpolate); err != nil {
		return nil, err
	}
	return p, nil
}

// Parse は、data を compose ファイルの中身として解析する。filename は、エラーの File に入れる名前である。
// 誤りがあれば、最初に見つけた 1 つを *Error として返す。
//
// Parse は compose ファイルの中身だけを扱い、ほかのファイルを読まない。
// env_file は、書き方を確かめて宣言を Service.EnvFiles に記録するだけで、ファイルを読まない（Service.EnvFileVars は nil である）。
// .env と --env-file のファイルも読まず、opts.Vars の探索関数で変数を探す。
//
// build を書き、image を書かなかったサービスには、fillBuiltImages が opts のプロジェクト名の候補とトップレベルの name から
// プロジェクト名を決めて、docker compose と同じ <プロジェクト名>-<サービス名> を Service.Image に補う。
// そのため、Parse が返すサービスの Image は空にならない。
//
// opts.Vars.Interpolate が true なら、decoder が値を読む前に、interpolate でファイル全体の値を展開する。
// opts.DiscardEnvValues なら、サービスの environment だけは展開しない。
// false なら展開せず、decoder が読む値に変数の記法があれば checkSyntax で警告する。
func Parse(data []byte, filename string, opts ParseOptions) (*Project, error) {
	d := newDecoder(filename, opts.Vars)
	d.bakeBinds = opts.BakeBinds
	d.discardEnvValues = opts.DiscardEnvValues
	d.projectName = opts.ProjectName
	d.projectNameSource = opts.ProjectNameSource
	d.dirName = opts.DirName
	root, err := d.loadDocument(data)
	if err != nil {
		return nil, err
	}
	if resolve(root).Kind != yaml.MappingNode {
		return nil, d.errorf(root, "", "top level must be a mapping")
	}
	if err = d.checkDuplicateKeys(root, ""); err != nil {
		return nil, err
	}
	if opts.Vars.Interpolate {
		if err = d.interpolate(root, "", posRoot); err != nil {
			return nil, err
		}
	}
	p, err := d.project(root)
	if err != nil {
		return nil, err
	}
	p.Warnings = d.warnings
	p.InterpolatedVars = sortedNames(d.used)
	return p, nil
}

// unsupportedKey は、キーと値の組 e に警告を加える。e のキーは ocicompose が対応しないキーであり、p はそのキーの位置である。
// hints に e のキーがあれば、その案内を警告に添える。
// x- で始まるキーは、compose の仕様の拡張なので警告しない。
func (d *decoder) unsupportedKey(e entry, p string, hints map[string]string) {
	if strings.HasPrefix(e.key, "x-") {
		return
	}
	if hint, ok := hints[e.key]; ok {
		d.warnf(e.keyNode, p, "%q is not supported by ocicompose and is ignored; %s", e.key, hint)
		return
	}
	d.warnf(e.keyNode, p, "%q is not supported by ocicompose and is ignored", e.key)
}

// project は、トップレベルのマップから services、name、x-ocicompose を読む。それ以外のキーは読み飛ばし、unsupportedKey で警告する。
// name は、イメージ名を補うサービスがあるときだけプロジェクト名に使う（fillBuiltImages）。
func (d *decoder) project(root *yaml.Node) (*Project, error) {
	top, err := d.mapping(root, "")
	if err != nil {
		return nil, err
	}
	p := &Project{}
	var servicesNode *yaml.Node
	// nameNode と topName は、トップレベルの name の値のノードと文字列である。イメージ名を補うサービスのプロジェクト名に使う。
	var nameNode *yaml.Node
	var topName string
	for _, e := range top {
		switch e.key {
		case "services":
			servicesNode = e.value
		case "name":
			// --interpolate なしでは、ほかの値と同じく変数の記法を警告し、書いたまま使う。
			if topName, _, err = d.optionalString(e.value, e.key); err != nil {
				return nil, err
			}
			nameNode = e.value
		case "x-ocicompose":
			if p.X, err = d.xOcicompose(e.value); err != nil {
				return nil, err
			}
		default:
			d.unsupportedKey(e, e.key, topLevelHints)
		}
	}
	if servicesNode == nil {
		return nil, d.errorf(root, "", "services is required")
	}
	if p.Services, err = d.services(servicesNode); err != nil {
		return nil, err
	}
	if err = d.fillBuiltImages(p, nameNode, topName); err != nil {
		return nil, err
	}
	return p, nil
}

// services は、トップレベルの services を読み、サービスをサービス名の昇順に並べて返す。
// 全サービスを読んだあとに、resolveDependencies で依存を確かめる。
func (d *decoder) services(n *yaml.Node) ([]Service, error) {
	const p = "services"
	es, err := d.mapping(n, p)
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		return nil, d.errorf(n, p, "at least one service is required")
	}
	slices.SortFunc(es, func(a, b entry) int { return cmp.Compare(a.key, b.key) })

	svcs := make([]Service, 0, len(es))
	// deps は、サービス名から、そのサービスの depends_on に書いた依存への対応である。resolveDependencies に渡す。
	deps := map[string][]dependency{}
	for _, e := range es {
		if !serviceNamePattern.MatchString(e.key) {
			return nil, d.errorf(e.keyNode, joinKey(p, e.key), "invalid service name %q: must match %s", e.key, serviceNamePattern)
		}
		s, sdeps, err := d.service(e.key, e.value, joinKey(p, e.key))
		if err != nil {
			return nil, err
		}
		svcs = append(svcs, s)
		deps[s.Name] = sdeps
	}
	if err := d.resolveDependencies(svcs, deps); err != nil {
		return nil, err
	}
	return svcs, nil
}

// service は、サービス name の設定のマップ n を読む。p は n のキーの位置（services.<name>）である。
// 2 つ目の戻り値は、depends_on に書いた依存のすべてである（Service.DependsOn に含めないものも含む）。
// 依存先は全サービスを読むまで確かめられないので、Service.DependsOn はここでは作らず、resolveDependencies が作る。
func (d *decoder) service(name string, n *yaml.Node, p string) (Service, []dependency, error) {
	s := Service{Name: name}
	es, err := d.mapping(n, p)
	if err != nil {
		return s, nil, err
	}
	var deps []dependency
	var imageSet bool
	// buildKey は、null でない build のキーのノードである。書かなかったなら nil である。
	var buildKey *yaml.Node
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "image":
			s.Image, imageSet, err = d.optionalString(e.value, kp)
		case "build":
			// ocicompose はビルドせず、docker compose がビルドしたイメージだけを使うので、build の値は文字列とマップのどちらでもよく、中身を読まない。
			// null は、compose-go と同じく書かなかったものとして扱う。
			if !isNull(e.value) {
				buildKey = e.keyNode
			}
		case "entrypoint":
			s.Entrypoint, err = d.argv(e.value, kp)
		case "command":
			s.Command, err = d.argv(e.value, kp)
		case "environment":
			s.Environment, err = d.environment(e.value, kp)
		case "env_file":
			s.EnvFiles, err = d.envFiles(e.value, kp)
		case "user":
			s.User, _, err = d.optionalString(e.value, kp)
		case "working_dir":
			s.WorkingDir, err = d.workingDir(e.value, kp)
		case "depends_on":
			deps, err = d.dependsOn(e.value, kp)
		case "healthcheck":
			s.Healthcheck, err = d.healthcheck(e.value, kp)
		case "volumes":
			s.Binds, err = d.volumes(e.value, kp)
		default:
			d.unsupportedKey(e, kp, serviceHints)
		}
		if err != nil {
			return s, nil, err
		}
	}
	// 空文字列の image（展開の結果を含む）は、書かなかったものとして扱う。
	// docker compose の api.GetImageNameOrDefault と mustPull が、空の image を書かなかった場合と区別しないためである。
	if !imageSet || s.Image == "" {
		if buildKey == nil {
			return s, nil, d.errorf(n, joinKey(p, "image"), "image or build is required")
		}
		// 名前はプロジェクト名が決まってから fillBuiltImages が入れる。
		s.Image = ""
		s.ImageFromBuild = true
		d.buildKeys[name] = buildKey
	}
	return s, deps, nil
}

// argv は entrypoint と command を読む。
// 文字列なら splitWords で単語に分け、リストなら要素をそのまま使う。
// null なら nil（書かなかった）を返す。空文字列と空のリストなら、長さ 0 の（nil でない）スライスを返す。
func (d *decoder) argv(n *yaml.Node, p string) ([]string, error) {
	if isNull(n) {
		return nil, nil
	}
	r := resolve(n)
	switch r.Kind {
	case yaml.ScalarNode:
		d.checkSyntax(n, p)
		words, err := splitWords(r.Value)
		if err != nil {
			return nil, d.errorf(n, p, "%v", err)
		}
		return words, nil
	case yaml.SequenceNode:
		return d.stringSequence(n, p)
	default:
		return nil, d.errorf(n, p, "must be a string or a sequence of strings")
	}
}

// workingDir は working_dir を読む。書いた場合は、/ で始まる絶対パスでなければエラーにする。
// サービスのコンテナの中のパスなので、ホストの OS によらず path.IsAbs で判定する。
func (d *decoder) workingDir(n *yaml.Node, p string) (string, error) {
	s, ok, err := d.optionalString(n, p)
	if err != nil || !ok {
		return "", err
	}
	if !path.IsAbs(s) {
		return "", d.errorf(n, p, "must be an absolute path: %q", s)
	}
	return s, nil
}

// environment は environment を読む。リストとマップの両方の書き方を受け付ける。
//
// リストでは、各要素を最初の = で名前と値に分ける（- A=b=c は名前 A、値 b=c）。= のない要素（- A）は値なしにする。
// マップでは、値が null の変数（A:）を値なしにする。空文字列（A: ""）は、空文字列の値である。
//
// 次の場合はエラーにする。
//   - 名前が空である（- =v）。
//   - 名前に = を含む（マップの "C=D": v）。
//   - 同じ名前を 2 回書いた。マップでの重複は checkDuplicateKeys がエラーにするので、リストでも同じ扱いにする。
//
// d.discardEnvValues なら、値は呼び出し側が捨てるので、値の中の変数の記法を警告しない。
// リストの要素の名前の部分に書いた変数だけを、checkEnvName で確かめる。
func (d *decoder) environment(n *yaml.Node, p string) ([]EnvVar, error) {
	if isNull(n) {
		return nil, nil
	}
	var vars []EnvVar
	// seen は、読んだ変数名である。同じ名前を 2 回書いたことを見つけるために使う。
	seen := map[string]bool{}
	add := func(v EnvVar, at *yaml.Node, ap string) error {
		if v.Name == "" {
			return d.errorf(at, ap, "variable name must not be empty")
		}
		// 変数は NAME=VALUE の形でプロセスに渡すので、名前に = を含むと、最初の = までが名前として読まれてしまう。
		// （"C=D": "2" は、変数 C の値 D=2 に見える。）
		// リストは最初の = で分けるので、名前に = を含むのはマップのキーだけである。
		if strings.Contains(v.Name, "=") {
			return d.errorf(at, ap, "variable name must not contain \"=\": %q", v.Name)
		}
		if seen[v.Name] {
			return d.errorf(at, ap, "duplicate variable %q", v.Name)
		}
		seen[v.Name] = true
		vars = append(vars, v)
		return nil
	}

	switch resolve(n).Kind {
	case yaml.SequenceNode:
		items, err := d.sequence(n, p)
		if err != nil {
			return nil, err
		}
		for i, c := range items {
			ip := joinIndex(p, i)
			s, ok, err := d.environmentString(c, ip)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, d.errorf(c, ip, "must be a string")
			}
			if d.discardEnvValues {
				if err := d.checkEnvName(c, ip); err != nil {
					return nil, err
				}
			}
			v := EnvVar{Name: s}
			if name, value, found := strings.Cut(s, "="); found {
				v = EnvVar{Name: name, Value: &value}
			}
			if err := add(v, c, ip); err != nil {
				return nil, err
			}
		}
	case yaml.MappingNode:
		es, err := d.mapping(n, p)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			kp := joinKey(p, e.key)
			value, ok, err := d.environmentString(e.value, kp)
			if err != nil {
				return nil, err
			}
			v := EnvVar{Name: e.key}
			if ok {
				v.Value = &value
			}
			if err := add(v, e.keyNode, kp); err != nil {
				return nil, err
			}
		}
	default:
		return nil, d.errorf(n, p, "must be a sequence or a mapping")
	}
	return vars, nil
}

// environmentString は、environment の値かリストの要素 n を optionalString と同じく文字列として読む。
// d.discardEnvValues なら、値の中の変数の記法が結果に影響しないので、警告しない。
func (d *decoder) environmentString(n *yaml.Node, p string) (string, bool, error) {
	if d.discardEnvValues {
		return d.scalarString(n, p)
	}
	return d.optionalString(n, p)
}

// checkEnvName は、environment の値を捨てるときに、リストの要素 n の名前の部分（最初の = より前、= がなければ要素の全体）に書いた変数を確かめる。
// p は n の位置である。
//
// docker compose は、要素を展開してから名前と値に分けるので（- ${P}_HOST=x は DB_HOST になりうる）、展開しないと名前が一致しない。
//   - 展開するとき（d.vars.Interpolate が true）は、名前の部分が $ を含めばエラーにする。
//     ただし、ほかの位置と共有していて interpolate が展開した要素は、名前も展開済みなので、そのまま受け付ける。
//   - 展開しないときは、名前の部分から始まる変数の記法を、checkSyntax と同じ形で警告する。
//     = をまたぐ記法（${P:-a=b}）も、名前の部分に含まれるので警告する。共有した要素の警告は、checkSyntax と合わせて 1 回だけにする。
func (d *decoder) checkEnvName(n *yaml.Node, p string) error {
	r := resolve(n)
	name, _, _ := strings.Cut(r.Value, "=")
	if d.vars.Interpolate {
		if !d.interpolated[r] && strings.Contains(name, "$") {
			return d.errorf(n, p, `variable name %q contains "$", but environment is not interpolated with --no-bake-env`, name)
		}
		return nil
	}
	// firstSyntax は値の先頭に最も近い記法を返すので、それが名前の部分から始まらなければ、名前の部分に記法はない。
	if s := firstSyntax(r.Value); s != "" && strings.Index(r.Value, s) < len(name) {
		d.checkSyntax(n, p)
	}
	return nil
}

// dependency は、depends_on に書いた 1 つの依存である。
type dependency struct {
	// name は依存するサービス名である。
	name string
	// cond は、依存先のサービスについて待つ条件である。skipped が true なら使わない。
	cond spec.Condition
	// skipped は、condition に service_completed_successfully を書いたことを表す。この依存は Service.DependsOn に含めない。
	// それでも、依存先のサービスがファイルにあることは確かめる。サービス名の書き損じを見逃さないためである。
	skipped bool
	// optional は、required: false を書いたことを表す。
	// 依存先のサービスがファイルになければ、エラーにせず Service.DependsOn から外し、警告を加える。あれば、ほかの依存と同じく含める。
	// compose の仕様が、required: false の依存先がないことを警告にとどめているためである。
	optional bool
	// node は、依存先のサービス名を書いたノードである。依存先がない、循環しているといったエラーの位置に使う。
	node *yaml.Node
}

// dependsOn は depends_on を読み、依存をファイルに書いた順に返す。リストとマップの両方の書き方を受け付ける。
//
// リスト（depends_on: [db]）では、各要素を condition: service_started の依存にする。
// リストに同じサービスを 2 回書いた場合はエラーにする。
// マップでは、各キーの値から dependencyEntry で condition と required を読む。
//
// 依存先のサービスがあるか、依存が循環していないかは、全サービスを読んだあとに resolveDependencies で確かめる。
func (d *decoder) dependsOn(n *yaml.Node, p string) ([]dependency, error) {
	if isNull(n) {
		return nil, nil
	}
	var deps []dependency
	switch resolve(n).Kind {
	case yaml.SequenceNode:
		items, err := d.sequence(n, p)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for i, c := range items {
			ip := joinIndex(p, i)
			name, err := d.requiredString(c, ip)
			if err != nil {
				return nil, err
			}
			// compose の仕様は、depends_on のリストに同じ値を 2 回書くことを許さない（JSON Schema の uniqueItems）。
			if seen[name] {
				return nil, d.errorf(c, ip, "duplicate dependency %q", name)
			}
			seen[name] = true
			deps = append(deps, dependency{name: name, cond: spec.ConditionStarted, node: c})
		}
	case yaml.MappingNode:
		es, err := d.mapping(n, p)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			dep, err := d.dependencyEntry(e.value, joinKey(p, e.key))
			if err != nil {
				return nil, err
			}
			dep.name, dep.node = e.key, e.keyNode
			deps = append(deps, dep)
		}
	default:
		return nil, d.errorf(n, p, "must be a sequence or a mapping")
	}
	return deps, nil
}

// dependencyEntry は、depends_on をマップで書いたときの 1 つの依存の値（db: {condition: ...} の {condition: ...}）を読む。
// 戻り値の cond、skipped、optional を決める。name と node は、キーを知っている呼び出し側が入れる。
//
// condition は次のとおりに扱う。
//   - 書かなかった場合と null：service_started にする。
//   - service_started と service_healthy：そのまま使う。
//   - service_completed_successfully：skipped を true にし、condition の値の位置に警告を加える。
//   - それ以外：エラーにする。
//
// required は真偽値として読み、false なら optional を true にする。
// condition と required 以外のキー（restart など）は読み飛ばし、unsupportedKey で警告する。
func (d *decoder) dependencyEntry(n *yaml.Node, p string) (dependency, error) {
	dep := dependency{cond: spec.ConditionStarted}
	es, err := d.mapping(n, p)
	if err != nil {
		return dep, err
	}
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "condition":
			s, ok, err := d.optionalString(e.value, kp)
			if err != nil {
				return dep, err
			}
			if !ok {
				continue
			}
			switch c := spec.Condition(s); c {
			case spec.ConditionStarted, spec.ConditionHealthy:
				dep.cond = c
			case conditionCompletedSuccessfully:
				dep.skipped = true
				d.warnf(e.value, kp, "condition %q is not supported by ocicompose and the dependency is ignored; "+
					"ocicompose treats an exited service as a failure, so it cannot wait for a service to complete", s)
			default:
				return dep, d.errorf(e.value, kp, "unknown condition %q: must be %q or %q",
					s, spec.ConditionStarted, spec.ConditionHealthy)
			}
		case "required":
			// 書かなかった場合と null は、compose の仕様の既定値の true と同じに扱う。
			// 展開した値は、compose-go と同じく文字列から真偽値に変換する（interpolatedBool のコメントを参照）。
			required, err := d.trueByDefault(e.value, kp, d.interpolatedBool)
			if err != nil {
				return dep, err
			}
			dep.optional = !required
		default:
			d.unsupportedKey(e, kp, nil)
		}
	}
	return dep, nil
}

// resolveDependencies は、全サービスの依存 deps を確かめて、各サービスの Service.DependsOn を作る。
// deps は、サービス名から、そのサービスの depends_on に書いた依存への対応である。
//
// 次の場合はエラーにする。
//   - 依存先のサービスがファイルにない。skipped の依存も確かめる。optional の依存なら、エラーにせず Service.DependsOn から外し、警告を加える。
//   - 依存が循環している（自分自身への依存を含む）。メッセージには a -> b -> a のように、循環をなすサービス名を並べる。
//     循環は、Service.DependsOn に含める依存だけで探す。
//
// サービスはサービス名の昇順に、依存先もサービス名の昇順に調べる。同じファイルからは、いつも同じエラーが出るようにするためである。
func (d *decoder) resolveDependencies(svcs []Service, deps map[string][]dependency) error {
	// defined は、ファイルにあるサービスの名前の集合である。依存先のサービスがあるかの判定に使う。
	defined := make(map[string]bool, len(svcs))
	for _, s := range svcs {
		defined[s.Name] = true
	}
	// edges は、サービス名から、Service.DependsOn に含める依存をサービス名の昇順に並べたものへの対応である。循環の探索に使う。
	edges := make(map[string][]dependency, len(svcs))
	for i := range svcs {
		s := &svcs[i]
		sorted := slices.SortedFunc(slices.Values(deps[s.Name]), func(a, b dependency) int { return cmp.Compare(a.name, b.name) })
		for _, dep := range sorted {
			if !defined[dep.name] {
				if dep.optional {
					d.warnf(dep.node, joinKey("services."+s.Name+".depends_on", dep.name),
						"optional dependency on undefined service %q is ignored", dep.name)
					continue
				}
				return d.errorf(dep.node, joinKey("services."+s.Name+".depends_on", dep.name),
					"depends on undefined service %q", dep.name)
			}
			if dep.skipped {
				continue
			}
			edges[s.Name] = append(edges[s.Name], dep)
			if s.DependsOn == nil {
				s.DependsOn = map[string]spec.Condition{}
			}
			s.DependsOn[dep.name] = dep.cond
		}
	}

	// 依存を深さ優先で辿り、辿っている途中のサービスに戻ってきたら循環とする。
	// state はサービスごとの状態である。
	//   - unvisited：まだ辿っていない。
	//   - visiting：辿っている途中である。stack に積まれている。
	//   - done：そこから先に循環がないと確かめ終えた。
	// stack は、いま辿っている依存の道筋である（stack[0] が辿り始めたサービス）。
	const (
		unvisited = iota
		visiting
		done
	)
	state := map[string]int{}
	var stack []string
	var visit func(name string) error
	visit = func(name string) error {
		state[name] = visiting
		stack = append(stack, name)
		for _, dep := range edges[name] {
			switch state[dep.name] {
			case visiting:
				// stack の中で dep.name 以降に積んだサービスと、dep.name に戻る依存が、循環をなす。
				start := slices.Index(stack, dep.name)
				cycle := append(slices.Clone(stack[start:]), dep.name)
				return d.errorf(dep.node, joinKey("services."+name+".depends_on", dep.name),
					"dependency cycle: %s", strings.Join(cycle, " -> "))
			case unvisited:
				if err := visit(dep.name); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = done
		return nil
	}
	for _, s := range svcs {
		if state[s.Name] == unvisited {
			if err := visit(s.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// healthcheck は healthcheck を読む。null なら nil（書かなかった）を返す。
// test、disable、interval、timeout、start_period、retries 以外のキー（start_interval など）は読み飛ばし、unsupportedKey で警告する。
// disable: true は Test を ["NONE"] にする。disable: true と test を両方書いた場合は、どちらに従うか決められないのでエラーにする。
func (d *decoder) healthcheck(n *yaml.Node, p string) (*Healthcheck, error) {
	if isNull(n) {
		return nil, nil
	}
	es, err := d.mapping(n, p)
	if err != nil {
		return nil, err
	}
	h := &Healthcheck{}
	var disable bool
	var testNode *yaml.Node
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "test":
			h.Test, err = d.healthTest(e.value, kp)
			if h.Test != nil {
				testNode = e.value
			}
		case "disable":
			disable, err = d.interpolatedBool(e.value, kp)
		case "interval":
			h.Interval, err = d.duration(e.value, kp)
		case "timeout":
			h.Timeout, err = d.duration(e.value, kp)
		case "start_period":
			h.StartPeriod, err = d.duration(e.value, kp)
		case "retries":
			h.Retries, err = d.retries(e.value, kp)
		default:
			d.unsupportedKey(e, kp, nil)
		}
		if err != nil {
			return nil, err
		}
	}
	if disable {
		if testNode != nil {
			return nil, d.errorf(testNode, joinKey(p, "test"), "test must not be set when disable is true")
		}
		h.Test = []string{HealthTestNone}
	}
	return h, nil
}

// healthTest は healthcheck.test を読む。null なら nil（書かなかった）を返す。
//
// 文字列なら ["CMD-SHELL", <文字列>] にする。リストなら、次のどれかでなければエラーにする。
//   - [NONE]
//   - [CMD, <コマンド名>, <引数>...]。コマンド名は空文字列であってはならない。
//   - [CMD-SHELL, <コマンド>]。要素はちょうど 2 つである。
//
// CMD-SHELL のコマンドが空白だけの場合も、文字列で書いた場合を含めてエラーにする。
func (d *decoder) healthTest(n *yaml.Node, p string) ([]string, error) {
	if isNull(n) {
		return nil, nil
	}
	r := resolve(n)
	switch r.Kind {
	case yaml.ScalarNode:
		d.checkSyntax(n, p)
		if strings.TrimSpace(r.Value) == "" {
			return nil, d.errorf(n, p, "%s command must not be empty", HealthTestCmdShell)
		}
		return []string{HealthTestCmdShell, r.Value}, nil
	case yaml.SequenceNode:
	default:
		return nil, d.errorf(n, p, "must be a string or a sequence of strings")
	}
	test, err := d.stringSequence(n, p)
	if err != nil {
		return nil, err
	}
	if len(test) == 0 {
		return nil, d.errorf(n, p, "must not be empty")
	}
	switch test[0] {
	case HealthTestNone:
		if len(test) != 1 {
			return nil, d.errorf(n, p, "%s must not be followed by arguments", HealthTestNone)
		}
	case HealthTestCmd:
		if len(test) < 2 {
			return nil, d.errorf(n, p, "%s must be followed by a command", HealthTestCmd)
		}
		// 名前が空のコマンドは実行できないので、ヘルスチェックが必ず失敗する。
		if test[1] == "" {
			return nil, d.errorf(r.Content[1], joinIndex(p, 1), "%s command must not be empty", HealthTestCmd)
		}
	case HealthTestCmdShell:
		if len(test) != 2 {
			return nil, d.errorf(n, p, "%s must be followed by exactly one command string", HealthTestCmdShell)
		}
		// 空白だけのコマンドをシェルに渡すと、何もせずに成功する。
		// するとヘルスチェックが必ず成功し、service_healthy で待つサービスが、依存先の準備が整う前に起動してしまう。
		if strings.TrimSpace(test[1]) == "" {
			return nil, d.errorf(r.Content[1], joinIndex(p, 1), "%s command must not be empty", HealthTestCmdShell)
		}
	default:
		return nil, d.errorf(r.Content[0], joinIndex(p, 0), "must be %q, %q or %q, got %q",
			HealthTestNone, HealthTestCmd, HealthTestCmdShell, test[0])
	}
	return test, nil
}

// duration は、healthcheck の interval、timeout、start_period を、time.ParseDuration の形式（例：1m30s）で読む。
// null と 0s は 0（書かなかった）を返す。単位のない 10 のように解析できない値と、負の値はエラーにする。
func (d *decoder) duration(n *yaml.Node, p string) (time.Duration, error) {
	s, ok, err := d.optionalString(n, p)
	if err != nil || !ok {
		return 0, err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return 0, d.errorf(n, p, "invalid duration %q", s)
	}
	if v < 0 {
		return 0, d.errorf(n, p, "duration must not be negative: %q", s)
	}
	return v, nil
}

// decimalPattern は、retries として受け付ける文字列である。符号のない 10 進数の整数に限る。0 そのものを除き、先頭が 0 の数は受け付けない。
// 010 のように先頭が 0 の数は、10 進数の 10 と読む YAML のライブラリと、8 進数の 8 と読むライブラリがある。
// 受け付けると ocicompose と Docker Compose で回数が一致しなくなりうるので、受け付けない。
var decimalPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// retries は healthcheck.retries を、0 以上の 10 進数の整数として読む。null なら 0（書かなかった）を返す。
//
// YAML の整数（!!int）のうち、decimalPattern に一致するものだけを受け付ける。
// 0x10、0o10、+3 のような表記は、何回を表すのかが読み手に分かりにくいので、エラーにする。010 をエラーにする理由は decimalPattern のコメントに書いた。
// 負の値、整数でない値（3.5、three、引用符で囲んだ "3"）、リストやマップ、int に収まらない値もエラーにする。
//
// 展開した値（展開する前に $ を含んでいた文字列）だけは、compose-go の loader と同じく strconv.Atoi で整数に変換する。
// 展開した文字列には、!!int だけを受け付ける理由（010 のような表記の解釈が YAML のライブラリで異なること。decimalPattern のコメントを参照）が当てはまらないためである。
// 変換できない値はエラーにし、負の値は展開しない場合と同じくエラーにする。
func (d *decoder) retries(n *yaml.Node, p string) (int, error) {
	if isNull(n) {
		return 0, nil
	}
	r := resolve(n)
	if r.Kind == yaml.ScalarNode && r.Tag == tagStr && d.interpolated[r] {
		v, err := strconv.Atoi(r.Value)
		if err != nil {
			return 0, d.errorf(n, p, "must be an integer: the interpolated value is %q", r.Value)
		}
		if v < 0 {
			return 0, d.errorf(n, p, "must not be negative: %s", r.Value)
		}
		return v, nil
	}
	if r.Kind != yaml.ScalarNode || r.Tag != tagInt {
		return 0, d.errorf(n, p, "must be a non-negative integer")
	}
	if strings.HasPrefix(r.Value, "-") {
		return 0, d.errorf(n, p, "must not be negative: %s", r.Value)
	}
	if !decimalPattern.MatchString(r.Value) {
		return 0, d.errorf(n, p, "must be a decimal integer: %s", r.Value)
	}
	// 64 ビットの整数に収まらない値には、YAML のライブラリが !!int のタグを付けない。そのため、このエラーは int が 32 ビットの環境でだけ起きる。
	v, err := strconv.Atoi(r.Value)
	if err != nil {
		return 0, d.errorf(n, p, "integer is too large: %s", r.Value)
	}
	return v, nil
}

// xOcicompose は、トップレベルの x-ocicompose を読む。
// base と user は文字列、privileged は真偽値として読む。
// それ以外のキーは読み飛ばして警告する。x-ocicompose は ocicompose 自身の設定なので、未知のキーは書き損じとみなし、x- で始まるキーも警告する。
func (d *decoder) xOcicompose(n *yaml.Node) (XOcicompose, error) {
	const p = "x-ocicompose"
	var x XOcicompose
	es, err := d.mapping(n, p)
	if err != nil {
		return x, err
	}
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "base":
			x.Base, _, err = d.optionalString(e.value, kp)
		case "user":
			x.User, _, err = d.optionalString(e.value, kp)
		case "privileged":
			x.Privileged, err = d.optionalBool(e.value, kp)
		default:
			d.warnf(e.keyNode, kp, "unknown key %q in x-ocicompose is ignored", e.key)
		}
		if err != nil {
			return x, err
		}
	}
	return x, nil
}
