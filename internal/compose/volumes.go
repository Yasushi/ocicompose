package compose

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// Bind は、volumes に書いた bind のうち、焼き込むものである（docs/design.md の「bind の焼き込み」）。
// Parse が ParseOptions.BakeBinds のときだけ作り、Load が HostPath を決める。
type Bind struct {
	// Source は compose ファイルに書いたソースである。--interpolate では展開したあとの値である。
	// ビルドのログや警告にはこの値ではなく HostPath を出す。
	Source string
	// HostPath は、Load が解決したソースのホストの絶対パスである。Parse の結果では空である。
	// ソースがシンボリックリンクでも、リンクを解決する前のパスのままにする。
	HostPath string
	// Target は、compose ファイルに書いたターゲットを path.Clean したものである。/ で始まり、/ そのものではない。
	Target string
	// Line と Column は、volumes の要素（短い書式では文字列、長い書式ではマップ）が compose ファイルの中で始まる位置である。
	// Load のエラーと、build がソースの走査で作る警告の位置に使う。
	Line   int
	Column int
	// KeyPath は、要素のキーの位置（services.<名前>.volumes[<添字>]）である。
	KeyPath string
}

// volumeKind は、volumes の要素の種類である。
type volumeKind int

const (
	// volumeBind は、ホストのファイルやディレクトリを bind するものである。
	volumeBind volumeKind = iota
	// volumeNamed は、短い書式の名前付きボリュームである。
	volumeNamed
	// volumeAnonymous は、短い書式の匿名ボリューム（ソースのないもの）である。
	volumeAnonymous
	// volumeOther は、長い書式の type: bind 以外のもの（volume、tmpfs、npipe、cluster、image、未知の値）である。
	volumeOther
)

// quietVolumeOptions は、短い書式の 3 つ目の区間に書く指定のうち、焼き込みで警告しないものである。
// いずれも mount のふるまいの指定で、焼き込みには意味を持たず、効かないことを知らせる必要がない。
// 伝播と SELinux は compose-go の format.ParseVolume が読む値、整合性は docker compose が黙って捨てる値である。
var quietVolumeOptions = map[string]bool{
	"rw":       true,
	"nocopy":   true,
	"shared":   true,
	"rshared":  true,
	"slave":    true,
	"rslave":   true,
	"private":  true,
	"rprivate": true,
	"z":        true,
	"Z":        true,
	// 整合性の指定（macOS の Docker Desktop の古い機能）である。
	"cached":     true,
	"delegated":  true,
	"consistent": true,
}

// startupMountDirs は、init がサービスの rootfs に起動時に mount するディレクトリである（internal/supervisor の prepareRootfs）。
// これらとその下に焼き込んだものは、mount に隠されて見えない。
var startupMountDirs = []string{"/proc", "/dev", "/sys"}

// startupRewrittenFiles は、init がサービスの rootfs に起動時に作り直すファイルである（internal/supervisor の prepareRootfs）。
var startupRewrittenFiles = []string{"/etc/hosts", "/etc/resolv.conf"}

// whiteoutPrefix は、イメージのレイヤーで、下のレイヤーの項目を消す whiteout の名前の接頭辞である（OCI image-spec の「Whiteouts」）。
// internal/image の whiteoutPrefix と同じ値である。OCI image-spec が決めた変わらない値なので、共有のパッケージを作らずに両方に書く。
const whiteoutPrefix = ".wh."

// bakeIgnoredWarning は、焼き込みで :ro と read_only を無視する警告の後半である。
const bakeIgnoredWarning = " is ignored when baking; the baked files are writable in the container and changes are not written back to the host"

// volumeElem は、volumes の 1 つの要素を読んだ結果である。
type volumeElem struct {
	// node は要素のノード（短い書式では文字列、長い書式ではマップ）であり、p はそのキーの位置である。
	node *yaml.Node
	p    string
	// short は、短い書式で書いたかどうかである。
	short bool
	kind  volumeKind
	// typ は、長い書式の type の値である。短い書式では空である。
	typ string
	// source と target は、書いたとおりのソースとターゲットである。匿名ボリュームの source は空である。
	source string
	target string
	// sourceNode と targetNode は、長い書式の source と target の値のノードである。短い書式では nil である。
	sourceNode *yaml.Node
	targetNode *yaml.Node
	// options は、短い書式の 3 つ目の区間をカンマで分けたものである。書いた順に並ぶ。
	options []string
	// readOnlyKey は、長い書式で read_only: true と書いたときの read_only のキーのノードである。それ以外は nil である。
	readOnlyKey *yaml.Node
}

// key は、同じターゲットの要素を見分ける鍵である。
// / で始まるターゲットは path.Clean してから比べる（/data と /data/ は同じ）。docker compose と同じ扱いである。
func (v *volumeElem) key() string {
	if strings.HasPrefix(v.target, "/") {
		return path.Clean(v.target)
	}
	return v.target
}

// volumes は、サービスの volumes を読み、焼き込む bind を書いた順に返す。p は volumes のキーの位置である。
//
// 要素は 2 回読む。
// 1 回目は quietly の中で全要素の書き方を確かめ、誤りがあれば、捨てる要素の誤りも含めて、ファイルに書いた順で最初の誤りを返す。
// 1 回目は警告を出さず、checkSyntax が確かめたノードも記録しない。
// そのあと、同じターゲットの要素のうち最後のものだけを残すと決める。docker compose（compose-go の override.EnforceUnicity）と同じである。
// 2 回目は残す要素だけを読み直し、警告と焼き込みに固有の検査を行う。
// 捨てる要素については、未対応のキーの警告を含めて警告を出さない。docker compose は警告せずに捨てるので、捨てる要素の書き方を利用者に直させる理由がないためである。
// 2 回読むのは、アンカーで共有したノードの変数の記法の警告が、捨てる要素に吸われないようにするためでもある。
//
// 焼き込みに固有の検査（ターゲットが絶対パスである、/ ではない、ソースが Windows のパスではない、ターゲットに .wh. で始まる名前がない）は、
// d.bakeBinds のときに、残す bind についてだけ行う。焼き込まない要素をこれらの理由でエラーにしないためである。
func (d *decoder) volumes(n *yaml.Node, p string) ([]Bind, error) {
	items, err := d.sequence(n, p)
	if err != nil || len(items) == 0 {
		return nil, err
	}

	elems := make([]volumeElem, 0, len(items))
	if err := d.quietly(func() error {
		for i, c := range items {
			v, verr := d.volume(c, joinIndex(p, i))
			if verr != nil {
				return verr
			}
			elems = append(elems, v)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	// last は、ターゲットの鍵から、その鍵を持つ最後の要素の添字への対応である。
	last := make(map[string]int, len(elems))
	for i := range elems {
		last[elems[i].key()] = i
	}
	var binds []Bind
	for i, c := range items {
		if last[elems[i].key()] != i {
			continue
		}
		v, err := d.volume(c, joinIndex(p, i))
		if err != nil {
			return nil, err
		}
		b, err := d.classifyVolume(&v)
		if err != nil {
			return nil, err
		}
		if b != nil {
			binds = append(binds, *b)
		}
	}
	return binds, nil
}

// volume は、volumes の要素 c を読む。p は c のキーの位置である。
// 書き方の誤りはエラーにし、長い書式の未対応のキーは unsupportedKey で警告する。分類による警告は classifyVolume が出す。
func (d *decoder) volume(c *yaml.Node, p string) (volumeElem, error) {
	v := volumeElem{node: c, p: p}
	if isNull(c) {
		return v, d.errorf(c, p, "must be a string or a mapping")
	}
	switch resolve(c).Kind {
	case yaml.ScalarNode:
		s, err := d.requiredString(c, p)
		if err != nil {
			return v, err
		}
		if s == "" {
			return v, d.errorf(c, p, "volume must not be empty")
		}
		v.short = true
		var reason string
		v.source, v.target, v.options, reason = splitVolume(s)
		if reason != "" {
			return v, d.errorf(c, p, "invalid volume %q: %s", s, reason)
		}
		switch {
		case v.source == "":
			v.kind = volumeAnonymous
		case isFilePath(v.source):
			v.kind = volumeBind
		default:
			v.kind = volumeNamed
		}
		return v, nil
	case yaml.MappingNode:
		return v, d.longVolume(c, p, &v)
	default:
		return v, d.errorf(c, p, "must be a string or a mapping")
	}
}

// longVolume は、volumes の要素のうち長い書式（マップ）で書いたもの c を読み、v に入れる。p は c のキーの位置である。
//
// type と target は必須である。type: bind では source も必須である。docker compose もこれらをエラーにする。
// read_only は healthcheck.disable と同じく interpolatedBool で読む。compose-go の loader も、展開した read_only を真偽値に変換する。
// 変数の記法を含まない "true" のような文字列はエラーにする。
// consistency と、type: bind の bind のマップ（propagation、create_host_path、selinux、recursive）は、
// mount のふるまいの指定で焼き込みには意味を持たないので、書き方を確かめて捨てる。
// type: bind の volume、tmpfs、image のマップは bind では意味がないので、unsupportedKey で警告する。
// type: bind 以外では、bind、volume、tmpfs、image を読まない。要素ごと無視して警告するためである。
// そのほかのキーは unsupportedKey で警告する。x- で始まるキーは警告しない。
func (d *decoder) longVolume(c *yaml.Node, p string, v *volumeElem) error {
	es, err := d.mapping(c, p)
	if err != nil {
		return err
	}
	// type で読むキーが変わるので、type を先に読む。
	var typeSet bool
	for _, e := range es {
		if e.key == "type" {
			if v.typ, typeSet, err = d.optionalString(e.value, joinKey(p, e.key)); err != nil {
				return err
			}
		}
	}
	if !typeSet {
		return d.errorf(c, joinKey(p, "type"), "type is required")
	}
	isBind := v.typ == "bind"
	v.kind = volumeOther
	if isBind {
		v.kind = volumeBind
	}

	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "type":
			// type は 1 つ目のループで読み済みである。
		case "source":
			if v.source, _, err = d.optionalString(e.value, kp); err != nil {
				return err
			}
			v.sourceNode = e.value
		case "target":
			if v.target, _, err = d.optionalString(e.value, kp); err != nil {
				return err
			}
			v.targetNode = e.value
		case "read_only":
			var ro bool
			if ro, err = d.interpolatedBool(e.value, kp); err != nil {
				return err
			}
			if ro {
				v.readOnlyKey = e.keyNode
			}
		case "consistency":
			if _, _, err = d.optionalString(e.value, kp); err != nil {
				return err
			}
		case "bind":
			if isBind {
				if err = d.bindOptions(e.value, kp); err != nil {
					return err
				}
			}
		case "volume", "tmpfs", "image":
			if isBind {
				d.unsupportedKey(e, kp, nil)
			}
		default:
			d.unsupportedKey(e, kp, nil)
		}
	}
	if v.target == "" {
		at := c
		if v.targetNode != nil {
			at = v.targetNode
		}
		return d.errorf(at, joinKey(p, "target"), "target is required")
	}
	if isBind && v.source == "" {
		at := c
		if v.sourceNode != nil {
			at = v.sourceNode
		}
		return d.errorf(at, joinKey(p, "source"), "source is required for a bind mount")
	}
	return nil
}

// bindOptions は、長い書式の type: bind の bind のマップ n を読む。p は n のキーの位置である。
// propagation、selinux、recursive は文字列、create_host_path は真偽値として書き方を確かめ、値は捨てる。
// create_host_path は optionalBool で読み、変数の記法で書くと展開しても真偽値の誤りになる。compose-go の loader の変換の対象外だからである。
// create_host_path が true でも、焼き込みではソースがなければエラーにする（docs/design.md の「bind の焼き込み」）。
// そのほかのキーは unsupportedKey で警告する。
func (d *decoder) bindOptions(n *yaml.Node, p string) error {
	es, err := d.mapping(n, p)
	if err != nil {
		return err
	}
	for _, e := range es {
		kp := joinKey(p, e.key)
		switch e.key {
		case "propagation", "selinux", "recursive":
			_, _, err = d.optionalString(e.value, kp)
		case "create_host_path":
			_, err = d.optionalBool(e.value, kp)
		default:
			d.unsupportedKey(e, kp, nil)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// classifyVolume は、残すと決めた要素 v を分類して警告し、焼き込む bind なら Bind を返す。焼き込まないなら nil を返す。
//
// 名前付きボリューム、匿名ボリューム、type: bind 以外の長い書式は、警告して無視する。
// bind は、d.bakeBinds でなければ、--bake-binds を案内して無視する。
// d.bakeBinds なら、焼き込みに固有の検査をしてから、次の bind を警告して無視する。
//   - ターゲットが、init が起動時に mount する /proc、/dev、/sys か、その下にある。
//   - ターゲットが、init が起動時に作り直す /etc/hosts か /etc/resolv.conf である。
//
// 無視しない bind のターゲットの要素に .wh. で始まるものがあれば、エラーにする。
// 判定は、compose ファイルに書いたターゲットを path.Clean したもので行う。イメージの中でシンボリックリンクを解決した結果では判定しない。
// 焼き込む bind の :ro と read_only: true、短い書式の未知の指定は警告する。無視する bind については、これらを警告しない。
// bind ごと無視することをすでに警告しており、指定が効かないことを重ねて知らせる必要がないためである。
func (d *decoder) classifyVolume(v *volumeElem) (*Bind, error) {
	switch v.kind {
	case volumeNamed:
		d.warnf(v.node, v.p, "named volume %q at %q is not supported by ocicompose and is ignored", v.source, v.target)
		return nil, nil
	case volumeAnonymous:
		d.warnf(v.node, v.p, "anonymous volume at %q is not supported by ocicompose and is ignored", v.target)
		return nil, nil
	case volumeOther:
		d.warnf(v.node, v.p, "volume of type %q at %q is not supported by ocicompose and is ignored", v.typ, v.target)
		return nil, nil
	}
	if !d.bakeBinds {
		d.warnf(v.node, v.p, "bind mount of %q at %q is ignored; use --bake-binds to copy it into the image at build time", v.source, v.target)
		return nil, nil
	}

	// 長い書式ではエラーの位置を値のノードにし、短い書式では要素の文字列にする。
	targetAt, targetPath := v.node, v.p
	sourceAt, sourcePath := v.node, v.p
	if !v.short {
		targetAt, targetPath = v.targetNode, joinKey(v.p, "target")
		sourceAt, sourcePath = v.sourceNode, joinKey(v.p, "source")
	}
	// ターゲットはサービスの rootfs の中のパスなので、ホストの OS によらず path で扱う。
	if !strings.HasPrefix(v.target, "/") {
		return nil, d.errorf(targetAt, targetPath, "bind target must be an absolute path: %q", v.target)
	}
	target := path.Clean(v.target)
	if target == "/" {
		return nil, d.errorf(targetAt, targetPath, `bind target must not be "/"`)
	}
	// ocicompose のホストは macOS と Linux だけなので、Windows のパスは解決できない。
	if isWindowsPath(v.source) {
		return nil, d.errorf(sourceAt, sourcePath, "Windows paths are not supported as a bind source: %q", v.source)
	}

	for _, dir := range startupMountDirs {
		if target == dir || strings.HasPrefix(target, dir+"/") {
			d.warnf(v.node, v.p, "bind target %q is under %q, which ocicompose mounts at startup, so the bind is ignored", target, dir)
			return nil, nil
		}
	}
	if slices.Contains(startupRewrittenFiles, target) {
		d.warnf(v.node, v.p, "bind target %q is rewritten by ocicompose at startup, so the bind is ignored", target)
		return nil, nil
	}
	// 無視する bind を、焼き込めないという理由でエラーにしないように、上の判定のあとで確かめる。
	for _, name := range strings.Split(target, "/") {
		if strings.HasPrefix(name, whiteoutPrefix) {
			return nil, d.errorf(targetAt, targetPath,
				"bind target must not contain a name starting with %q, which is reserved for whiteouts in image layers: %q", whiteoutPrefix, target)
		}
	}

	for _, o := range v.options {
		switch {
		case o == "ro":
			d.warnf(v.node, v.p, "%q%s", ":ro", bakeIgnoredWarning)
		case !quietVolumeOptions[o]:
			d.warnf(v.node, v.p, "unknown volume option %q is ignored", o)
		}
	}
	if v.readOnlyKey != nil {
		d.warnf(v.readOnlyKey, joinKey(v.p, "read_only"), "%q%s", "read_only", bakeIgnoredWarning)
	}
	return &Bind{Source: v.source, Target: target, Line: v.node.Line, Column: v.node.Column, KeyPath: v.p}, nil
}

// splitVolume は、短い書式の volumes の値 spec を、ソース、ターゲット、指定に分ける。spec は空でない。
// 分けられなければ、理由を reason に入れて返す。
//
// 規則は compose-go v2.17.0 の format.ParseVolume と同じである。
// ocicompose が使う compose-go の template パッケージと異なり、format パッケージは types パッケージを通じて
// go.mod にない多くのモジュール（distribution/reference、go-connections、mapstructure など）に依存するので、同じ規則をここに実装する。
//   - 長さ（バイト数）が 1 か 2 の値は、そのまま匿名ボリュームのターゲットにする。
//   - : で区切る。ただし、${...} の中の : と、1 文字の英字（unicode.IsLetter）だけの区間に続く :（Windows のドライブ文字）では区切らない。
//   - 区間が 1 つなら、匿名ボリュームのターゲットにする（source は空）。2 つならソースとターゲット、3 つ目は指定である。
//   - 空の区間は empty section between colons、指定のあとの区間は too many colons とする。
//   - 閉じていない ${ は unclosed "${" とする。この規則だけは format.ParseVolume と異なる。
//     format.ParseVolume は最後の区間を黙って捨てるので、/x${A のようなターゲットが失われ、ソースをターゲットと取り違える。
//   - 指定はカンマで分ける。format.ParseVolume は ro、rw、nocopy、伝播、SELinux を読み、それ以外を黙って捨てるが、
//     ここでは分けた結果をすべて返し、警告するかは classifyVolume が決める。
func splitVolume(spec string) (source, target string, options []string, reason string) {
	if len(spec) <= 2 {
		return "", spec, nil, ""
	}
	// sections は、区切った区間である。
	var sections []string
	var buf []rune
	// inVar は、${ の入れ子の深さである。format.ParseVolume と同じく、${ で増やし、} で減らす。
	inVar := 0
	// end は、format.ParseVolume が spec の末尾に足す終端の印である。
	const end = rune(0)
	for i, ch := range spec + string(end) {
		// format.ParseVolume と同じく、i はバイトの位置であり、次の 1 バイトが { かを見る。
		if ch == '$' && i+1 < len(spec) && spec[i+1] == '{' {
			inVar++
		}
		if ch == '}' && inVar > 0 {
			inVar--
		}
		switch {
		case ch == ':' && len(buf) == 1 && unicode.IsLetter(buf[0]):
			buf = append(buf, ch)
		case (ch == ':' || ch == end) && inVar == 0:
			if len(buf) == 0 {
				return "", "", nil, "empty section between colons"
			}
			if len(sections) == 2 && ch == ':' {
				return "", "", nil, "too many colons"
			}
			sections = append(sections, string(buf))
			buf = buf[:0]
		default:
			buf = append(buf, ch)
		}
	}
	// ${ が閉じないまま終わると、終端の印でも区切らないので、最後の区間が sections に入っていない。
	// 書いた値の一部を失ったまま続けないように、ここで止める。これより先では sections は 1 つ以上ある。
	if inVar > 0 {
		return "", "", nil, `unclosed "${"`
	}
	switch len(sections) {
	case 1:
		return "", sections[0], nil, ""
	case 2:
		return sections[0], sections[1], nil, ""
	default:
		return sections[0], sections[1], strings.Split(sections[2], ","), ""
	}
}

// isFilePath は、短い書式のソース source が bind のソースかどうかを返す。
// compose-go v2.17.0 の format パッケージの isFilePath と同じく、先頭が .、/、~ のもの、\\ で始まるもの（Windows の名前付きパイプ）、
// Windows のドライブ文字で始まるものを bind とする。
func isFilePath(source string) bool {
	if source == "" {
		return false
	}
	switch source[0] {
	case '.', '/', '~':
		return true
	}
	return isWindowsPath(source)
}

// hasWindowsDrive は、s が Windows のドライブ文字（1 文字の英字と :）で始まるかを返す。
// 英字の判定は compose-go と同じく unicode.IsLetter で行う。
func hasWindowsDrive(s string) bool {
	r, size := utf8.DecodeRuneInString(s)
	return r != utf8.RuneError && unicode.IsLetter(r) && len(s) > size && s[size] == ':'
}

// isWindowsPath は、s が Windows のパス（\\ で始まる UNC パスか名前付きパイプ、またはドライブ文字で始まるパス）かを返す。
func isWindowsPath(s string) bool {
	return strings.HasPrefix(s, `\\`) || hasWindowsDrive(s)
}

// resolveHostPath は、compose ファイルに書いたホストのパス p を、compose ファイルのあるディレクトリ base を起点に解決する。
// env_file のファイルのパスと、bind のソースに使う。
//
// パスは次の順に決める。
//  1. ~ だけか ~/ で始まれば、os.UserHomeDir() に残りをつなぐ（~/x は <ホーム>/x になる）。
//     compose-go の paths.ExpandUser と同じく、~foo/x のようなパスは展開せず、2 で相対パスとして扱う（<base>/~foo/x になる）。
//     ホームディレクトリが分からなければ、os.UserHomeDir のエラーを返す。
//     compose-go の paths.ExpandUser はこの場合に警告して ~ のまま残すが、そのまま進めると compose ファイルのディレクトリの下の ~ というディレクトリを探すことになり、
//     利用者の意図と異なるためである。
//  2. 絶対パスでなければ、base とつなぐ。
//
// 絶対パスにはしない（filepath.Abs を呼ばない）。base が相対パスなら、結果も相対パスである。絶対パスにするかは呼び出し側が決める。
func resolveHostPath(p, base string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return p, nil
}

// resolveBindSources は、p の各サービスの Binds のソースのホストの絶対パスを決めて HostPath に入れる。
// composePath は Load に渡した compose ファイルのパスであり、相対パスの起点とエラーの File に使う。
// interpolate は、変数を展開したかどうかである。存在しないソースのエラーに案内を添えるかを決める。
//
// サービスは p.Services の並び（サービス名の昇順）に、各サービスの中では Binds の順に処理する。同じファイルからは、いつも同じエラーが出るようにするためである。
//
// パスは、resolveHostPath で ~ を展開して compose ファイルのあるディレクトリを起点に解決したあと、filepath.Abs で絶対パスにする。
// ホームディレクトリが分からなければエラーにする。
// env_file と異なり絶対パスにするのは、ビルドのログに、焼き込んだソースを作業ディレクトリによらずに特定できる形で出すためである。
//
// 決めたパスは os.Stat（シンボリックリンクをたどる）で調べ、存在しなければエラーにする。
// docker compose は存在しないソースにディレクトリを作るが、焼き込みでは空のディレクトリを作っても意味がなく、パスの書き間違いである可能性が高いためである。
// ソースが、存在しない先を指すシンボリックリンクの場合も同じである。
// ソースの種類（ファイル、ディレクトリ、それ以外）は、ここでは判定しない。build がソースを走査して判定する。
//
// エラーは、File を composePath、位置を要素の位置、Path を要素の KeyPath とする *Error である。
func resolveBindSources(p *Project, composePath string, interpolate bool) error {
	base := filepath.Dir(composePath)
	for i := range p.Services {
		s := &p.Services[i]
		for j := range s.Binds {
			b := &s.Binds[j]
			// bindErr は、この bind のエラーを作る。cause は原因になった下位のエラーであり、Error.Err に入れる。
			// 呼び出し側が errors.Is(err, fs.ErrNotExist) のように原因を確かめられるようにするためである。
			bindErr := func(cause error, format string, args ...any) error {
				return &Error{File: composePath, Line: b.Line, Column: b.Column, Path: b.KeyPath, Reason: fmt.Sprintf(format, args...), Err: cause}
			}
			src, err := resolveHostPath(b.Source, base)
			if err != nil {
				return bindErr(err, "cannot expand %q in bind source %q: %v", "~", b.Source, err)
			}
			abs, err := filepath.Abs(src)
			if err != nil {
				return bindErr(err, "cannot resolve bind source %s: %v", src, err)
			}
			if _, err := os.Stat(abs); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					reason := fmt.Sprintf("bind source %s does not exist", abs)
					// --interpolate なしの ${PWD} のような値は、相対パスとして解決されて存在しないソースになる。
					// 原因が変数を展開していないことにあると気付けるように、案内を添える。
					if !interpolate && strings.Contains(b.Source, "$") {
						reason += `; the source contains "$" but --interpolate is not set`
					}
					return bindErr(err, "%s", reason)
				}
				return bindErr(err, "cannot access bind source %s: %s", abs, pathErrorReason(err))
			}
			b.HostPath = abs
		}
	}
	return nil
}
