package rootfs

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// 解決に使うファイルの root の中のパスである。エラーメッセージのファイル名にも使う。
const (
	passwdPath = "/etc/passwd"
	groupPath  = "/etc/group"
)

// 照合の対象にする行の、フィールドの最小数である。
// これより少ない行は、形式の誤った行として照合の対象から外す。
const (
	passwdFields = 7
	groupFields  = 3
)

// User は解決したユーザーである。
type User struct {
	UID    uint32
	GID    uint32
	Groups []uint32 // 補助グループの gid。/etc/group の出現順で、重複を除く
	Name   string   // /etc/passwd のエントリーの名前。エントリーがなければ空
	Home   string   // /etc/passwd のエントリーのホームディレクトリ。エントリーがなければ空
}

// LookupUser は、root の /etc/passwd と /etc/group で spec を解決する。
//
// 両ファイルのパスは Resolve で解決するので、シンボリックリンクが root の外を指すことはない。
// ファイルが存在しなければ、内容を空として扱う。/etc/passwd を持たないイメージでも、数値の指定なら解決できるようにするためである。
// 指定の形と解決の規則は ParseUser に従う。
func LookupUser(root, spec string) (User, error) {
	passwd, err := readEtc(root, passwdPath)
	if err != nil {
		return User{}, err
	}
	group, err := readEtc(root, groupPath)
	if err != nil {
		return User{}, err
	}
	u, err := ParseUser(spec, passwd, group)
	if err != nil {
		return User{}, fmt.Errorf("lookup user in %s: %w", root, err)
	}
	return u, nil
}

// readEtc は、root の中のパス p のファイルを読む。ファイルが存在しなければ、nil を返す。
func readEtc(root, p string) ([]byte, error) {
	resolved, err := Resolve(root, p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	// resolved は Resolve が root の中に閉じ込めたパスなので、root の外のファイルを読むことはない。
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(resolved))) //nolint:gosec // root の中に閉じ込めたパスだけを読む
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s in %s: %w", p, root, err)
	}
	return data, nil
}

// ParseUser は、/etc/passwd と /etc/group の内容で spec を解決する。
//
// spec の形は user と user:group である。user と group は、それぞれ名前か 10 進の数値である。
// 空文字列は 0 と同じに扱う。
//
// user に一致する /etc/passwd の最初の行があれば、その行の uid、gid、名前、ホームディレクトリを使う。
// 一致する行がなく、user が数値なら、uid をその数値、gid を 0、名前とホームディレクトリを空にする。これは Docker の --user と同じ結果である。
// 一致する行がなく、user が名前ならエラーを返す。
// group があれば、/etc/group で解決した gid（数値で一致する行がなければその数値）を、/etc/passwd の gid より優先する。
// 補助グループは、group がなく名前が空でなければ、/etc/group のメンバーの一覧にその名前を含む行の gid とする。
// group があれば補助グループを空にする。Docker の --user（runc）と同じく、グループを明示した指定は、
// 主グループだけでなくグループの全体をその指定で決めるものとして扱うためである。
func ParseUser(spec string, passwd, group []byte) (User, error) {
	userPart, groupPart, hasGroup := strings.Cut(spec, ":")
	if spec == "" {
		userPart = "0"
	}
	if strings.Contains(groupPart, ":") || userPart == "" || (hasGroup && groupPart == "") {
		return User{}, fmt.Errorf("invalid user spec %q: want user or user:group", spec)
	}
	userID, userNumeric, err := parseID(userPart)
	if err != nil {
		return User{}, fmt.Errorf("invalid user spec %q: %w", spec, err)
	}

	passwdLines := splitLines(passwd, passwdFields)
	groupLines := splitLines(group, groupFields)

	u, found, err := findPasswd(passwdLines, userPart, userID, userNumeric)
	if err != nil {
		return User{}, err
	}
	if !found {
		if !userNumeric {
			return User{}, fmt.Errorf("user %q not found in %s", userPart, passwdPath)
		}
		// Docker と同じく、/etc/passwd にない数値の uid では gid を 0 にする。
		u = User{UID: userID}
	}

	if hasGroup {
		u.GID, err = resolveGroup(groupLines, groupPart)
		if err != nil {
			return User{}, err
		}
	}

	// グループを明示した指定では、/etc/group のメンバーの一覧から補助グループを集めない。
	if !hasGroup && u.Name != "" {
		u.Groups, err = supplementaryGroups(groupLines, u.Name)
		if err != nil {
			return User{}, err
		}
	}
	return u, nil
}

// parseID は、s が 10 進の数字だけからなれば、その値と true を返す。そうでなければ、0 と false を返す。
// 数字だけからなるが uint32 の範囲を超える場合と、4294967295 の場合は、エラーを返す。
// 4294967295 は、カーネルでは「変更しない」か無効な id を表す -1 と同じ値であり、setuid と setgid が失敗するためである。
func parseID(s string) (uint32, bool, error) {
	if s == "" || strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		return 0, false, nil
	}
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil || v == math.MaxUint32 {
		return 0, false, fmt.Errorf("id %q out of range", s)
	}
	return uint32(v), true, nil
}

// line は、/etc/passwd か /etc/group の 1 行を : で分割したものである。
type line struct {
	fields []string
	number int // ファイルの中の行番号（1 始まり）
}

// splitLines は、data を行に分け、照合の対象にする行を返す。
// 空行、# で始まる行、フィールドが minFields より少ない行は返さない。
func splitLines(data []byte, minFields int) []line {
	var lines []line
	for i, s := range strings.Split(string(data), "\n") {
		s = strings.TrimSuffix(s, "\r")
		if strings.TrimSpace(s) == "" || strings.HasPrefix(s, "#") {
			continue
		}
		fields := strings.Split(s, ":")
		if len(fields) < minFields {
			continue
		}
		lines = append(lines, line{fields: fields, number: i + 1})
	}
	return lines
}

// field は、照合に使った行の i 番目のフィールドを 10 進の数値として読む。
// 数値でなければ、ファイル名と行番号を含めたエラーを返す。
func (l line) field(file string, i int, what string) (uint32, error) {
	v, numeric, err := parseID(l.fields[i])
	if err != nil || !numeric {
		return 0, fmt.Errorf("%s:%d: invalid %s %q", file, l.number, what, l.fields[i])
	}
	return v, nil
}

// matches は、行の名前のフィールドか id のフィールドが、指定と一致するかを返す。
// numeric のときは id のフィールド（idField 番目）を数値として比べる。
// 数値として読めない id のフィールドは、指定の数値と一致しないものとして扱う。
func (l line) matches(name string, id uint32, numeric bool, idField int) bool {
	if !numeric {
		return l.fields[0] == name
	}
	v, ok, err := parseID(l.fields[idField])
	return err == nil && ok && v == id
}

// findPasswd は、/etc/passwd の行から指定に一致する最初の行を探し、その行の値を返す。
// 一致する行がなければ、found に false を返す。
func findPasswd(lines []line, name string, id uint32, numeric bool) (u User, found bool, err error) {
	for _, l := range lines {
		if !l.matches(name, id, numeric, 2) {
			continue
		}
		uid, err := l.field(passwdPath, 2, "uid")
		if err != nil {
			return User{}, false, err
		}
		gid, err := l.field(passwdPath, 3, "gid")
		if err != nil {
			return User{}, false, err
		}
		return User{UID: uid, GID: gid, Name: l.fields[0], Home: l.fields[5]}, true, nil
	}
	return User{}, false, nil
}

// resolveGroup は、グループの指定 spec を /etc/group の行で gid に解決する。
// 一致する行がなければ、spec が数値ならその数値を返し、名前ならエラーを返す。
func resolveGroup(lines []line, spec string) (uint32, error) {
	id, numeric, err := parseID(spec)
	if err != nil {
		return 0, fmt.Errorf("invalid group %q: %w", spec, err)
	}
	for _, l := range lines {
		if l.matches(spec, id, numeric, 2) {
			return l.field(groupPath, 2, "gid")
		}
	}
	if numeric {
		return id, nil
	}
	return 0, fmt.Errorf("group %q not found in %s", spec, groupPath)
}

// supplementaryGroups は、/etc/group のメンバーの一覧（4 番目のフィールド）に name を含む行の gid を、
// 出現順に重複を除いて返す。4 番目のフィールドがない行は、メンバーなしとして扱う。
func supplementaryGroups(lines []line, name string) ([]uint32, error) {
	var groups []uint32
	for _, l := range lines {
		if len(l.fields) < 4 || !slices.Contains(strings.Split(l.fields[3], ","), name) {
			continue
		}
		gid, err := l.field(groupPath, 2, "gid")
		if err != nil {
			return nil, err
		}
		if !slices.Contains(groups, gid) {
			groups = append(groups, gid)
		}
	}
	return groups, nil
}
