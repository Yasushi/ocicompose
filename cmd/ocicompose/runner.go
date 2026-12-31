package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	v1 "github.com/google/go-containerregistry/pkg/v1"

	"github.com/Yasushi/ocicompose/internal/compose"
	"github.com/Yasushi/ocicompose/internal/image"
	"github.com/Yasushi/ocicompose/internal/rootfs"
	"github.com/Yasushi/ocicompose/internal/spec"
)

// reservedPaths は、runner イメージが空のディレクトリ以外の形で持ってはならないパスである。
// 統合イメージが、サービスの rootfs と、イメージ内用バイナリなどの ocicompose 自身のファイルと、イメージ内用バイナリへのシンボリックリンクを置く場所である。
// エラーメッセージには、この順に並べる。
var reservedPaths = []string{spec.SvcDir, spec.Dir, spec.LinkPath}

// checkRunner は、runner イメージ img が docs/design.md の「runner イメージ」の「要件」を満たすかを検査する。
//
// x は compose ファイルの x-ocicompose、cfg は img の設定、user は services.json に書くテストコマンドのユーザーである。
// x.Base が空なら、img には empty.Image を渡す。
//
// 次の順に検査し、エラーになった検査で止める。
//  1. ENTRYPOINT があれば、統合イメージでは使われないことを log に警告する。エラーにはしない。
//  2. reservedPaths のどれかを、空のディレクトリ以外の形で持てばエラーにする。
//  3. user を解決できなければ、usageError で包んだエラーにする。compose ファイルの x-ocicompose.user で直せるためである。
//
// アーキテクチャは、取得のときに image.Fetcher が検査するので、ここでは検査しない。
func checkRunner(x compose.XOcicompose, img v1.Image, cfg *v1.Config, user string, log io.Writer) error {
	if x.Base != "" {
		// 全レイヤーを読むので、大きなイメージでは時間がかかる。止まって見えないように、始める前に書く。
		fmt.Fprintf(log, "checking runner image %s\n", x.Base)
	}
	warnEntrypoint(x.Base, cfg.Entrypoint, log)
	merged, err := image.ReadMergedFS(img)
	if err != nil {
		return fmt.Errorf("read runner image %q: %w", x.Base, err)
	}
	if err := checkReservedPaths(x.Base, merged, cfg.Labels); err != nil {
		return err
	}
	return checkRunnerUser(x, merged, user)
}

// warnEntrypoint は、runner イメージの ENTRYPOINT が空でなければ、統合イメージでは使われないことを log に警告する。
//
// CMD は警告しない。テストコマンドは docker run の引数で渡すものであり、
// 公式イメージの多くが、既定のコマンドとして CMD にシェルや REPL を設定しているためである。
// --strict でもエラーにしない。--strict の対象は compose ファイルの警告であり、
// この警告の原因は runner イメージにあって、compose ファイルでは消せないためである。
// 接頭辞は、compose ファイルの警告と同じ warningPrefix である。
func warnEntrypoint(base string, entrypoint []string, log io.Writer) {
	if len(entrypoint) == 0 {
		return
	}
	// Dockerfile の exec 形式と同じ、JSON の配列で書く。
	// 文字列のスライスの書き出しが失敗するのは、UTF-8 として不正なバイト列を含む場合だけである。
	// AllowInvalidUTF8 でそれを U+FFFD に置き換えさせるので、エラーは起きず、捨ててよい。
	v, _ := json.Marshal(entrypoint, jsontext.AllowInvalidUTF8(true))
	fmt.Fprintf(log, warningPrefix+"runner image %q sets ENTRYPOINT %s, which the integrated image does not run; "+
		"the test command runs without it\n", base, v)
}

// checkReservedPaths は、runner イメージが reservedPaths を空のディレクトリ以外の形で持てばエラーを返す。
//
// /svc と /.ocicompose にファイルかシンボリックリンクがあると、統合イメージの展開で、サービスのレイヤーなどを書けないか別の場所に書く。
// 中身のあるディレクトリでは、サービスの rootfs やイメージ内用バイナリと中身が混ざる。
// /oc は、制御用のレイヤーのシンボリックリンクが runner イメージのものを置き換えるので、runner イメージの /oc が黙って使えなくなる。
// 空のディレクトリは、上に重ねるレイヤーの項目で置き換わっても失うものがないので許す。
//
// labels は runner イメージのラベルである。
// ocicompose が統合イメージに付けるラベルがあれば、統合イメージを指定した可能性をエラーに加える。
// ラベルだけではエラーにしない。FROM で継承されるので、統合イメージから該当のパスを消したイメージにも残るためである。
func checkReservedPaths(base string, merged *image.MergedFS, labels map[string]string) error {
	var found []string
	for _, p := range reservedPaths {
		if merged.Occupied(strings.TrimPrefix(p, "/")) {
			found = append(found, p)
		}
	}
	if len(found) == 0 {
		return nil
	}
	hint := ""
	if _, ok := labels[image.LabelVersion]; ok {
		hint = "; the runner image looks like an integrated image built by ocicompose, which cannot be used as a runner image"
	}
	return fmt.Errorf("runner image %q contains %s, which ocicompose reserves for the service root filesystems and its own files; "+
		"use a runner image without them%s", base, joinPaths(found), hint)
}

// joinPaths は、1 つ以上のパスを "a"、"a and b"、"a, b and c" の形につなぐ。
func joinPaths(paths []string) string {
	last := len(paths) - 1
	if last == 0 {
		return paths[0]
	}
	return strings.Join(paths[:last], ", ") + " and " + paths[last]
}

// checkRunnerUser は、テストコマンドのユーザー user を、runner イメージの /etc/passwd と /etc/group で解決できるかを検査する。
//
// 統合イメージの init が、サービスを起動する前に同じ解決をする。
// ビルドで止めないと、統合イメージを起動するまで誤りが分からない。
// 数値の uid が /etc/passwd にないことは、init と同じくエラーにしない。
// 起動時に OCICOMPOSE_USER で上書きできるが、省略した場合は user を使うので、上書きの予定によらず検査する。
//
// user が空なら検査しない。init は空を uid 0 として扱い、root の行が壊れていない限り失敗しないためである。
func checkRunnerUser(x compose.XOcicompose, merged *image.MergedFS, user string) error {
	if user == "" {
		return nil
	}
	passwd, err := readRunnerFile(x.Base, merged, "/etc/passwd")
	if err != nil {
		return err
	}
	group, err := readRunnerFile(x.Base, merged, "/etc/group")
	if err != nil {
		return err
	}
	_, err = rootfs.ParseUser(user, passwd, group)
	switch {
	case err == nil:
		return nil
	case x.Base == "":
		return usageError{fmt.Errorf("x-ocicompose.user %q cannot be resolved because x-ocicompose.base is not set "+
			"and the runner root filesystem is empty: %w", user, err)}
	case x.User != "":
		return usageError{fmt.Errorf("x-ocicompose.user %q cannot be resolved in runner image %q: %w", user, x.Base, err)}
	default:
		// x-ocicompose.user がないので、user は runner イメージの USER である。
		return usageError{fmt.Errorf("USER %q of runner image %q cannot be resolved: %w; "+
			"set x-ocicompose.user to a user of the runner image", user, x.Base, err)}
	}
}

// readRunnerFile は、runner イメージのパス p のファイルを、シンボリックリンクを解決して読む。
// ファイルが存在しなければ nil を返す。
// シンボリックリンクの解決の規則は、コンテナの / を起点にした場合と同じである。
// 存在しない場合の扱いは、起動時に同じファイルを読む init に合わせる。
// 食い違うと、ビルド時と起動時で結果が変わるためである。
func readRunnerFile(base string, merged *image.MergedFS, p string) ([]byte, error) {
	resolved, err := rootfs.ResolveFunc(p, merged.Readlink, false)
	var data []byte
	if err == nil {
		data, err = merged.ReadFile(resolved)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s of runner image %q: %w", p, base, err)
	}
	return data, nil
}
