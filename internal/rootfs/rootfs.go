// Package rootfs は、chroot 先の rootfs を起点にパスとユーザーを解決する処理を、chroot する前のプロセスに提供する。
//
// サービスは統合イメージの /svc/<サービス名> に chroot して動き、テストコマンドは runner の rootfs（統合イメージの /）で動く。
// コマンドの PATH 探索と、ユーザーの指定からの uid と gid の決定は、chroot する前の init が行う。
// このパッケージは、rootfs のパスを起点に、rootfs の中のファイルだけを読んで解決する。
// ホストの（統合イメージの）/etc/passwd や PATH で解決すると、サービスのイメージにあるユーザーとコマンドを引けないためである。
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

// ErrNotFound は、PATH の探索でコマンドが見つからなかったことを表す。
var ErrNotFound = errors.New("executable file not found in PATH")

// maxSymlinks は、1 回の解決でたどるシンボリックリンクの最大数である。
// Linux の MAXSYMLINKS と同じ値にする。
const maxSymlinks = 40

// defaultPath は、PATH が空のときに探索に使うディレクトリの並びである。
// Docker がコンテナに設定する既定の PATH と同じ値にする。
const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// Resolve は、root を / とみなして p のシンボリックリンクをすべて解決し、root の中の絶対パスを返す。
//
// p は root の中のパスであり、/ で始まらない場合も root の / を起点とする。
// 絶対パスのリンク先は root の / から、相対パスのリンク先はリンクのあるディレクトリからたどり直す。
// .. は root の / より上へ出ない。root の / で .. をたどった結果は / である。
// シンボリックリンクを maxSymlinks 回より多くたどった場合と、途中または最後の要素が存在しない場合はエラーを返す。
// 返すパスは / で始まる。ホストのパスは filepath.Join(root, 返り値) で得る。
func Resolve(root, p string) (string, error) {
	// cur は、ここまでに解決した root の中のパスである。シンボリックリンクを含まない。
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
			// path.Dir("/") は "/" なので、root の / より上へは出ない。
			cur = path.Dir(cur)
			continue
		}
		next := path.Join(cur, name)
		host := filepath.Join(root, filepath.FromSlash(next))
		fi, err := os.Lstat(host)
		if err != nil {
			return "", fmt.Errorf("resolve %q in %s: %w", p, root, err)
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			cur = next
			continue
		}
		links++
		if links > maxSymlinks {
			return "", fmt.Errorf("resolve %q in %s: too many levels of symbolic links", p, root)
		}
		target, err := os.Readlink(host)
		if err != nil {
			return "", fmt.Errorf("resolve %q in %s: %w", p, root, err)
		}
		if path.IsAbs(target) {
			// 絶対パスのリンク先は、ホストの / ではなく root の / からたどる。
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
