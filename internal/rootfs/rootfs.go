// Package rootfs は chroot 先の rootfs を起点に、シンボリックリンクの解決、PATH の探索、ユーザーの解決を行う。
//
// サービスは統合イメージの /svc/<サービス名> に chroot して動き、テストコマンドは runner の rootfs（統合イメージの /）で動く。
// コマンドの PATH 探索と、ユーザーの指定からの uid と gid の決定は、chroot する前の init が行う。
// Resolve、LookPath、LookupUser は rootfs のパスを起点に、rootfs の中のファイルだけを読んで解決する。
// ホストの（統合イメージの）/etc/passwd や PATH で解決すると、サービスのイメージにあるユーザーとコマンドを引けないためである。
//
// シンボリックリンクの解決の規則は ResolveFunc に、/etc/passwd と /etc/group の内容からのユーザーの解決は ParseUser に切り出してある。
// どちらもファイルシステムを直接読まないので、ホスト用 CLI の build も展開していないイメージの中で使う。
// 用途は、bind の焼き込みのターゲットの解決（internal/image）と runner イメージのユーザーの検査（cmd/ocicompose）である。
//
// このパッケージは Linux 固有の型とビルドタグを使わず、macOS でもビルドとテストができる。
package rootfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// このパッケージが返すエラーである。呼び出し側は errors.Is で判別する。
var (
	// ErrNotFound は、PATH の探索でコマンドが見つからなかったことを表す。
	ErrNotFound = errors.New("executable file not found in PATH")
	// ErrTooManyLinks は、解決の途中でたどったシンボリックリンクが maxSymlinks 個を超えたことを表す。
	// Linux の ELOOP に当たる。
	ErrTooManyLinks = errors.New("too many levels of symbolic links")
)

// 解決と探索に使う既定の値である。
const (
	// maxSymlinks は、1 回の解決でたどるシンボリックリンクの最大数である。
	// Linux の MAXSYMLINKS と同じ値にする。
	maxSymlinks = 40
	// defaultPath は、PATH が空のときに探索に使うディレクトリの並びである。
	// Docker がコンテナに設定する既定の PATH と同じ値にする。
	defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

// Resolve は、root を / とみなして p のシンボリックリンクをすべて解決し、root の中の絶対パスを返す。
//
// p は root の中のパスであり、/ で始まらない場合も root の / を起点とする。
// 絶対パスのリンク先は root の / から、相対パスのリンク先はリンクのあるディレクトリからたどり直す。
// .. は root の / より上へ出ない。root の / で .. をたどった結果は / である。
// シンボリックリンクを maxSymlinks 回より多くたどった場合と、途中または最後の要素が存在しない場合はエラーを返す。
// 返すパスは / で始まる。ホストのパスは filepath.Join(root, 返り値) で得る。
//
// 解決の規則は ResolveFunc にあり、Resolve はホストのファイルシステムを os.Lstat で調べる探索関数を渡す。
func Resolve(root, p string) (string, error) {
	lookup := func(q string) (string, bool, error) {
		host := filepath.Join(root, filepath.FromSlash(q))
		fi, err := os.Lstat(host)
		if err != nil {
			return "", false, err
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			return "", false, nil
		}
		target, err := os.Readlink(host)
		if err != nil {
			return "", false, err
		}
		return target, true, nil
	}
	resolved, err := ResolveFunc(p, lookup, false)
	if err != nil {
		return "", fmt.Errorf("resolve %q in %s: %w", p, root, err)
	}
	return resolved, nil
}

// ResolveFunc は、lookup が表すファイルシステムの / を起点に p のシンボリックリンクをすべて解決し、/ で始まる絶対パスを返す。
// 解決の規則は Resolve と同じである。
//
// lookup は、シンボリックリンクを含まない / で始まるパス q について、q がシンボリックリンクならそのリンク先と true を、
// シンボリックリンクでなければ false を返す。q が存在しなければ、fs.ErrNotExist を包んだエラーを返す。
//
// allowMissing が false なら、lookup のエラーをそのまま返す。
// true なら、存在しない要素（lookup が fs.ErrNotExist を包んだエラーを返した要素）をシンボリックリンクではないものとして続ける。
// 呼び出し側が、存在しない要素を作るディレクトリとして扱えるようにするためである（bind の焼き込みのターゲットの解決）。
// lookup が返すそれ以外のエラーは、allowMissing によらずそのまま返す。
// シンボリックリンクを maxSymlinks 回より多くたどった場合は ErrTooManyLinks を返す。
func ResolveFunc(p string, lookup func(q string) (link string, isLink bool, err error), allowMissing bool) (string, error) {
	// cur は、ここまでに解決したパスである。シンボリックリンクを含まない。
	cur := "/"
	// rest は、まだたどっていない残りのパスである。
	rest := p
	links := 0
	for {
		rest = strings.TrimLeft(rest, "/")
		if rest == "" {
			return cur, nil
		}
		var name string
		name, rest, _ = strings.Cut(rest, "/")
		switch name {
		case ".":
			continue
		case "..":
			// cur はシンボリックリンクを含まないので、親ディレクトリは文字列の操作で求まる。
			// path.Dir("/") は "/" なので、/ より上へは出ない。
			cur = path.Dir(cur)
			continue
		}
		next := path.Join(cur, name)
		target, isLink, err := lookup(next)
		if err != nil {
			if allowMissing && errors.Is(err, fs.ErrNotExist) {
				cur = next
				continue
			}
			return "", err
		}
		if !isLink {
			cur = next
			continue
		}
		links++
		if links > maxSymlinks {
			return "", ErrTooManyLinks
		}
		if path.IsAbs(target) {
			// 絶対パスのリンク先は、/ からたどり直す。
			cur = "/"
		}
		// 相対パスのリンク先は、リンクのあるディレクトリ（cur）からたどる。
		// リンク先の後ろに、まだたどっていない残りのパスをつなぐ。
		rest = target + "/" + rest
	}
}

// LookPath は、root の中で pathEnv に従って file を探し、root の中の絶対パスを返す。
//
// file が / を含めば、探索せずにそのまま返す。存在の確認は呼び出し側に任せる。
// pathEnv が空なら defaultPath を使う。pathEnv の空の要素と、/ で始まらない要素は飛ばす。
// chroot 先の作業ディレクトリが呼び出し側の作業ディレクトリと一致する保証がなく、相対パスを解決する基準が決まらないためである。
// 返すのは、ディレクトリと file をつないだ、シンボリックリンクを解決する前のパスである。
// 見つからなければ、ErrNotFound を包んだエラーを返す。
func LookPath(root, file, pathEnv string) (string, error) {
	if file == "" {
		return "", errors.New("empty command name")
	}
	if strings.Contains(file, "/") {
		return file, nil
	}
	if pathEnv == "" {
		pathEnv = defaultPath
	}
	for dir := range strings.SplitSeq(pathEnv, ":") {
		if !strings.HasPrefix(dir, "/") {
			// 空の要素も / で始まらないので、ここで飛ばす。
			continue
		}
		candidate := path.Join(dir, file)
		if isExecutable(root, candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%q in %s: %w", file, root, ErrNotFound)
}

// isExecutable は、root の中のパス p が、シンボリックリンクを解決した先で通常のファイルであり、
// 実行ビット（所有者、グループ、その他のどれか）が立っているかを返す。
// 解決と stat の失敗は、実行できないものとして扱う。LookPath が、その候補を飛ばして次の候補へ進めるようにするためである。
func isExecutable(root, p string) bool {
	resolved, err := Resolve(root, p)
	if err != nil {
		return false
	}
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(resolved)))
	if err != nil {
		return false
	}
	return fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}
