package main

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	"github.com/Yasushi/ocicompose/internal/compose"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// ヘルスチェックの時間と回数の既定値である。
// compose の値もイメージの HEALTHCHECK の値も 0 のときに使う。
// 時間は Docker の既定値（30 秒）より短くし、準備完了までの時間を縮める。
// 回数は Docker の既定値（3）と異なり 0（上限なし）にする。
// start_period を書いていない compose ファイルで、初期化に時間のかかるサービス（公式の mysql など）が、準備完了の前に unhealthy と判定されるのを避けるためである。
const (
	defaultHealthInterval    = 2 * time.Second
	defaultHealthTimeout     = 5 * time.Second
	defaultHealthStartPeriod = 0
	defaultHealthRetries     = 0
)

// serviceSpec は、サービスのイメージの設定 cfg と compose の値 svc から、services.json の 1 サービス分の起動設定を作る。
//
// noBakeEnv が true（--no-bake-env）なら、env_file と environment のすべての変数を、空文字列の値も含めて値なしとして扱う。
// 値は Env に入らず、変数の名前がすべて RuntimeEnv に入る。Env はイメージの ENV だけになる。svc は書き換えない。
//
// 返すエラーのうち、Argv が空になるものは usageError で包む。compose ファイルで command か entrypoint を指定すれば直せるためである。
// イメージの HEALTHCHECK が不正なものは包まない。compose ファイルではなく入力のイメージの誤りだからである。
func serviceSpec(svc *compose.Service, cfg *v1.Config, noBakeEnv bool) (spec.Service, error) {
	argv := serviceArgv(svc, cfg)
	if len(argv) == 0 {
		return spec.Service{}, usageError{fmt.Errorf("service %s: nothing to run: "+
			"the image has neither ENTRYPOINT nor CMD, and the compose file sets neither entrypoint nor command", svc.Name)}
	}
	health, err := serviceHealth(svc.Healthcheck, cfg.Healthcheck, cfg.Shell)
	if err != nil {
		return spec.Service{}, fmt.Errorf("service %s: %w", svc.Name, err)
	}
	envFile, environment := svc.EnvFileVars, svc.Environment
	if noBakeEnv {
		// svc は呼び出し側のものなので、写しの値を捨てる。
		envFile, environment = slices.Clone(envFile), slices.Clone(environment)
		for i := range envFile {
			envFile[i].Value = nil
		}
		for i := range environment {
			environment[i].Value = nil
		}
	}
	env, runtimeEnv := serviceEnv(cfg.Env, envFile, environment)
	return spec.Service{
		Name:       svc.Name,
		Root:       spec.ServiceRoot(svc.Name),
		Argv:       argv,
		Env:        env,
		RuntimeEnv: runtimeEnv,
		WorkDir:    cmp.Or(svc.WorkingDir, cfg.WorkingDir),
		User:       cmp.Or(svc.User, cfg.User),
		DependsOn:  svc.DependsOn,
		Health:     health,
	}, nil
}

// serviceArgv は、イメージの ENTRYPOINT と CMD を compose の entrypoint と command で上書きし、つないだ結果を返す。
//
// entrypoint を指定したら（空の指定を含む）、ENTRYPOINT をその値にし、CMD を捨てる。
// command を指定したら（空の指定を含む）、CMD をその値にする。
// どちらも Docker と同じ扱いである。compose.Service では、nil が指定なし、長さ 0 が空の指定を表す。
func serviceArgv(svc *compose.Service, cfg *v1.Config) []string {
	entrypoint, cmd := cfg.Entrypoint, cfg.Cmd
	if svc.Entrypoint != nil {
		entrypoint, cmd = svc.Entrypoint, nil
	}
	if svc.Command != nil {
		cmd = svc.Command
	}
	return slices.Concat(entrypoint, cmd)
}

// serviceEnv は、イメージの ENV に、compose の env_file と environment を合成した変数を重ねた結果 env と、
// 合成した結果のうち値なしの変数の名前 runtimeEnv を返す。
//
// 優先順位は、低い順に、イメージの ENV、env_file（envFile）、environment である。合成は次の 2 段で行う。
//  1. env_file の変数を読んだ順に並べ、environment の変数を書いた順に重ねる。
//     同じ名前の変数は最初に現れた位置で値を置き換える。値なしの変数（Value が nil）も、値のある変数と同じく置き換える。
//     environment に値なしで書いた変数が env_file の値を焼き込まないのは、この置き換えによる。
//     docker compose の resolveEnvironment が、値なしを含む environment で env_file の値を上書きする挙動に合わせる。
//  2. 1 の結果をイメージの ENV に重ねる。同じ名前の変数はイメージの ENV の位置で値を置き換え、新しい名前の変数は末尾に加える。
//     値なしの変数は加えず、イメージの ENV に同じ名前の変数があればその値を残す。
//     docs/design.md の「起動時の環境変数」が、起動時に定義されていない値なしの変数について、イメージの ENV の値が残ると定めているためである。
//
// runtimeEnv は、1 の結果のうち値なしの変数の名前を、1 の結果の順（最初に現れた順）に並べたものである。
// イメージの ENV に同じ名前の変数があっても含める。init が起動時のコンテナの環境変数から値を補い、定義されていればイメージの値を置き換えるためである。
// 値なしの変数がなければ nil を返す。
//
// env_file の値は、compose.Load が返した値をそのまま使う。--interpolate なら compose.Load が展開済みであり、なしなら書いたとおりの値である。
// 値なしの変数は、--interpolate の有無によらず runtimeEnv に入れる（docs/design.md の「起動時の環境変数」）。
// イメージの ENV のうち = を含まない要素は、要素全体を変数名とみなす。
func serviceEnv(imageEnv []string, envFile []compose.EnvFileVar, environment []compose.EnvVar) (env, runtimeEnv []string) {
	composed := make([]compose.EnvVar, 0, len(envFile)+len(environment))
	for _, v := range envFile {
		composed = append(composed, compose.EnvVar{Name: v.Name, Value: v.Value})
	}
	composed = append(composed, environment...)
	// merged は、1 段目の結果である。名前は最初に現れた順に並び、値は最後に現れたものである。
	merged := make([]compose.EnvVar, 0, len(composed))
	// at は、変数名から merged の中の位置への対応である。
	at := make(map[string]int, len(composed))
	for _, v := range composed {
		if i, ok := at[v.Name]; ok {
			merged[i].Value = v.Value
			continue
		}
		at[v.Name] = len(merged)
		merged = append(merged, v)
	}

	out := slices.Clone(imageEnv)
	// index は、変数名から out の中の位置への対応である。
	// イメージの ENV に同じ名前が複数ある場合は、最後のものを置き換える。Docker が最後の値を使うためである。
	index := make(map[string]int, len(out)+len(merged))
	for i, kv := range out {
		name, _, _ := strings.Cut(kv, "=")
		index[name] = i
	}
	for _, v := range merged {
		if v.Value == nil {
			runtimeEnv = append(runtimeEnv, v.Name)
			continue
		}
		kv := v.Name + "=" + *v.Value
		if i, ok := index[v.Name]; ok {
			out[i] = kv
			continue
		}
		index[v.Name] = len(out)
		out = append(out, kv)
	}
	return out, runtimeEnv
}

// serviceHealth は、compose の healthcheck の値 c とイメージの HEALTHCHECK の値 img から、ヘルスチェックの設定を作る。
// ヘルスチェックをしない場合は nil を返す。
//
// Test は c の値、なければ img の値を使う。
// 結果が空か先頭が NONE ならヘルスチェックをしない。
// 先頭が CMD なら残りの要素を、CMD-SHELL なら <シェル> と <残りの要素を空白でつないだ文字列> をつないだものを実行する引数にする。
// <シェル> は、イメージの SHELL（shell）が空でなければそれを、空なら ["/bin/sh", "-c"] を使う。
// Docker Engine も CMD-SHELL のヘルスチェックをコンテナの SHELL で実行する（moby の daemon/health.go の getShell）。
// SHELL で pipefail などを指定したイメージや、/bin/sh を持たないイメージで、ヘルスチェックの結果が Docker と変わらないようにするためである。
// 先頭がそれ以外か、CMD と CMD-SHELL のあとに要素がなければエラーにする。
// compose の値は compose パッケージで検査済みなので、このエラーはイメージの HEALTHCHECK が不正な場合だけに起きる。
//
// Interval、Timeout、StartPeriod、Retries は、項目ごとに c の値、img の値、既定値の順に見て、最初の正の値を使う。
// Docker Engine の合成（moby の daemon/commit.go の merge）と同じく、項目ごとにイメージの値を引き継ぐ。
// イメージの作者が interval や start_period と合わせて決めた retries を、そのまま使うためである。
func serviceHealth(c *compose.Healthcheck, img *v1.HealthConfig, shell []string) (*spec.Health, error) {
	var (
		test                           []string
		interval, timeout, startPeriod time.Duration
		retries                        int
	)
	if img != nil {
		test = img.Test
		interval, timeout, startPeriod = img.Interval, img.Timeout, img.StartPeriod
		retries = img.Retries
	}
	if c != nil {
		if c.Test != nil {
			test = c.Test
		}
		interval = firstPositive(c.Interval, interval)
		timeout = firstPositive(c.Timeout, timeout)
		startPeriod = firstPositive(c.StartPeriod, startPeriod)
		retries = firstPositive(c.Retries, retries)
	}
	if len(test) == 0 || test[0] == compose.HealthTestNone {
		return nil, nil
	}

	var argv []string
	switch test[0] {
	case compose.HealthTestCmd:
		argv = slices.Clone(test[1:])
	case compose.HealthTestCmdShell:
		if len(test) > 1 {
			argv = slices.Concat(shellOf(shell), []string{strings.Join(test[1:], " ")})
		}
	default:
		return nil, fmt.Errorf("invalid healthcheck test %q: the first element must be %s, %s, or %s",
			test, compose.HealthTestNone, compose.HealthTestCmd, compose.HealthTestCmdShell)
	}
	if len(argv) == 0 {
		return nil, fmt.Errorf("invalid healthcheck test %q: no command after %s", test, test[0])
	}
	return &spec.Health{
		Test:        argv,
		Interval:    spec.Duration(firstPositive(interval, defaultHealthInterval)),
		Timeout:     spec.Duration(firstPositive(timeout, defaultHealthTimeout)),
		StartPeriod: spec.Duration(firstPositive(startPeriod, defaultHealthStartPeriod)),
		Retries:     firstPositive(retries, defaultHealthRetries),
	}, nil
}

// shellOf は、CMD-SHELL のヘルスチェックを実行するシェルを返す。
// イメージの SHELL が空でなければそれを、空なら Docker の Linux での既定値 ["/bin/sh", "-c"] を返す。
func shellOf(shell []string) []string {
	if len(shell) > 0 {
		return shell
	}
	return []string{"/bin/sh", "-c"}
}

// firstPositive は、a が正なら a を、そうでなければ b を返す。
// イメージの HEALTHCHECK に負の時間や負の回数が入っていても、0 と同じく未指定として扱う。
// 負の値をそのまま使うと spec.Marshal がエラーにする。既定値を使うほうが、利用者がエラーの原因を調べずに済むためである。
func firstPositive[T time.Duration | int](a, b T) T {
	if a > 0 {
		return a
	}
	return b
}

// usageError は、compose ファイルか引数の誤りを示すエラーである。build は終了コード 2 で終える。
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// isUsageError は、err が usageError を含むかどうかを返す。
func isUsageError(err error) bool {
	_, ok := errors.AsType[usageError](err)
	return ok
}
