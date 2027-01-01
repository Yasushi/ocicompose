// Package image は、統合イメージを作るためのイメージとレイヤーの処理を提供する。
//   - compose ファイルに書かれた参照のイメージを、ローカルの Docker、docker save 形式の tar、レジストリのどれかから取得する処理（Fetcher.Fetch）
//   - docker compose がビルドしたイメージを、ローカルの Docker だけから読む処理（Fetcher.FetchLocal）
//   - サービスのイメージを統合イメージの 1 枚のレイヤーに平坦化する処理（Flatten）
//   - bind のソースを走査し（ScanBindSource）、平坦化したサービスのレイヤーの上に焼き込むレイヤーを作る処理（BakeLayer）
//   - レイヤーを展開せずに全レイヤーを重ねた最終的なファイルシステムを読む処理（ReadMergedFS と MergedFS）
//   - runner イメージとサービスのレイヤーから統合イメージを組み立てる処理（Assemble）
//
// 一時ファイルは、呼び出し側が渡す作業ディレクトリの下にだけ作る。
// 一時ファイルを作るのは、docker-daemon: と接頭辞なしの参照の取得（Fetcher.Fetch と Fetcher.FetchLocal）、平坦化（Flatten）、焼き込み（BakeLayer）である。
// いずれも返す v1.Image または v1.Layer を読み出すたびに、その一時ファイルを開く。
// そのため、作業ディレクトリは統合イメージを書き出し終えるまで消してはならない。
// 作業ディレクトリの作成と削除は呼び出し側が受け持つ。
//
// このパッケージは標準出力と標準エラー出力に書かない。失敗はすべてエラーとして返す。
// イメージの取得元と、docker CLI が見つからなかったことは Fetched で返し、ログは呼び出し側が書く。
package image

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
)

// 参照の接頭辞である。docs/design.md の「イメージの取得」の表に対応する。
const (
	// DaemonPrefix は、ローカルの Docker から docker save で読み出す参照の接頭辞である。
	DaemonPrefix = "docker-daemon:"
	// ArchivePrefix は、docker save 形式の tar ファイルから読む参照の接頭辞である。
	ArchivePrefix = "docker-archive:"
)

// dockerNotFoundText は、docker CLI が PATH に見つからない場合のエラーメッセージの文言である。
// 取得元によって続く説明が異なるので、文言だけを共有する。
const dockerNotFoundText = "docker command not found in PATH"

// Docker Hub の接続先のホスト名である。
const (
	// hubIndexHost は、go-containerregistry が Docker Hub の参照に使うホスト名である。
	hubIndexHost = "index.docker.io"
	// hubRegistryHost は、docker CLI が Docker Hub のレジストリ API に使うホスト名である。
	hubRegistryHost = "registry-1.docker.io"
)

// Fetcher はイメージの参照を解決して取得する。
type Fetcher struct {
	// Platform は対象のプラットフォームである。OS は linux、Architecture は amd64 か arm64 を想定する。
	Platform v1.Platform
	// WorkDir は一時ファイルを置く作業ディレクトリである。
	// 呼び出し側が作成し、Fetch が返したイメージを使い終えてから削除する。
	WorkDir string
	// BaseDir は docker-archive: の相対パスの起点である。compose ファイルのあるディレクトリを渡す。
	BaseDir string
	// Pull は接頭辞なしの参照の取得元の決め方である。docker-daemon: と docker-archive: の参照と、FetchLocal には効かない。
	Pull PullPolicy
}

// Fetch は参照 ref からイメージを取得し、そのプラットフォームが f.Platform と一致することを確かめて、取得元と一緒に返す。
//
// ref の書き方は次の 3 種類である。
//   - docker-daemon:<ref>：docker save で WorkDir の下に書き出した tar から読む。
//   - docker-archive:<path>：docker save 形式の tar から読む。相対パスは BaseDir を起点に解決する。
//   - 接頭辞なし：f.Pull に従い、ローカルの Docker かレジストリから取得する。
//     ローカルの Docker からは docker-daemon: と同じ手順で読む。
//     レジストリから取得したイメージは、WorkDir の下の tar に書き出してから読む。
//
// f.Pull が docker-daemon: と docker-archive: の参照に効かないのは、
// 参照ごとに接頭辞で明示した取得元のほうが、ビルド全体に効く指定より具体的だからである。
//
// docker-daemon: と接頭辞なしの参照から取得したイメージは、読み出すたびに WorkDir の下の tar を開く。
// そのため、WorkDir は統合イメージを書き出し終えるまで消してはならない。
//
// プラットフォームは、取得元ごとの処理（dockerSave、fetchArchive、fetchRemote）が checkPlatform で 1 回だけ確かめ、ここでは確かめない。
// レジストリからはレイヤーを取得する前に確かめる必要があり、docker save では API の版が古い場合の説明をエラーに加えるので、
// 確かめる時点とエラーの中身が取得元ごとに異なるためである。
func (f *Fetcher) Fetch(ctx context.Context, ref string) (*Fetched, error) {
	var (
		fetched *Fetched
		err     error
	)
	switch {
	case strings.HasPrefix(ref, DaemonPrefix):
		fetched, err = f.fetchDaemon(ctx, strings.TrimPrefix(ref, DaemonPrefix))
	case strings.HasPrefix(ref, ArchivePrefix):
		fetched, err = f.fetchArchive(strings.TrimPrefix(ref, ArchivePrefix))
	default:
		fetched, err = f.fetchUnprefixed(ctx, ref)
	}
	if err != nil {
		return nil, fmt.Errorf("fetch image %q: %w", ref, err)
	}
	return fetched, nil
}

// fetchDaemon は、docker-daemon: の参照のイメージをローカルの Docker から読む。
func (f *Fetcher) fetchDaemon(ctx context.Context, ref string) (*Fetched, error) {
	if ref == "" {
		return nil, errors.New("empty docker-daemon reference")
	}
	img, err := f.dockerSave(ctx, ref)
	if err != nil {
		return nil, err
	}
	return &Fetched{Image: img, Source: SourceDocker}, nil
}

// dockerSave は docker save でローカルの Docker からイメージを WorkDir の下の tar に書き出し、それを読む。
//
// docker save に参照を 1 つだけ渡すので、tar にはイメージが 1 つだけ入る。
// そのため、タグを指定せずに読む。タグで選ぶと、ダイジェストの参照（mysql@sha256:...）を扱えない。
// 読んだイメージのプラットフォームが f.Platform と一致することも確かめる。一致しなければ、書き出した tar を消してエラーを返す。
func (f *Fetcher) dockerSave(ctx context.Context, ref string) (v1.Image, error) {
	tmpPath, err := f.createTemp("docker-save-*.tar")
	if err != nil {
		return nil, err
	}

	// docker の接続先（DOCKER_HOST と docker context）の解決は docker CLI に任せる。
	args := []string{"save"}
	apiVersion, tooOld := dockerAPITooOldForSavePlatform(ctx)
	if !tooOld {
		// --platform で対象のプラットフォームのイメージだけを書き出させる。
		// containerd image store では、1 つの参照の下に複数のプラットフォームのイメージを持てるためである。
		args = append(args, "--platform", f.Platform.OS+"/"+f.Platform.Architecture)
	}
	// "--" を置き、"-" で始まる参照をオプションとして解釈させない。
	args = append(args, "-o", tmpPath, "--", ref)
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		// 作りかけの tar を消す。削除の失敗は返さない。呼び出し側が知るべきなのは、docker save が失敗した理由のほうだからである。
		_ = os.Remove(tmpPath)
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%s: %w", dockerNotFoundText, err)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, fmt.Errorf("docker save failed: %w", err)
		}
		return nil, fmt.Errorf("docker save failed: %w: %s", err, msg)
	}

	img, err := tarball.ImageFromPath(tmpPath, nil)
	if err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("read output of docker save: %w", err)
	}
	if err = f.checkPlatform(img); err != nil {
		_ = os.Remove(tmpPath)
		if tooOld {
			// 対象のプラットフォームのイメージがローカルにあっても、古い API では選べない。
			// docker pull で取り直しても解決しない場合があるので、API の版が原因でありうることをエラーに加える。
			return nil, fmt.Errorf("%w (docker save cannot select a platform because the Docker API version is %s; "+
				"--platform needs %d.%d or later)", err, apiVersion, savePlatformAPIMajor, savePlatformAPIMinor)
		}
		return nil, err
	}
	return img, nil
}

// docker save --platform に要る Docker API の版（Docker Engine 28.0）である。
// docker CLI は、デーモンの API の版がこれより古いと、デーモンに要求を送らずにエラーにする。
const (
	savePlatformAPIMajor = 1
	savePlatformAPIMinor = 48
)

// dockerAPITooOldForSavePlatform は、Docker API の版が docker save --platform に要る版より古いかを調べ、調べた版とともに返す。
// podman の Docker 互換 API と、Docker Engine 27 以前がこれにあたる。
//
// 版には、docker CLI がデーモンに合わせて下げたあとの値を使う。
// docker CLI が --platform を拒むかどうかを決める値と同じであり、環境変数 DOCKER_API_VERSION も反映するためである。
//
// 版を調べられない場合は、古くないとみなす。
// docker CLI がない場合もデーモンに接続できない場合も、続く docker save が同じ理由で失敗し、利用者にはその理由が伝わる。
func dockerAPITooOldForSavePlatform(ctx context.Context) (version string, tooOld bool) {
	out, err := exec.CommandContext(ctx, "docker", "version", "--format", "{{.Client.APIVersion}}").Output()
	if err != nil {
		return "", false
	}
	version = strings.TrimSpace(string(out))
	return version, apiVersionBefore(version, savePlatformAPIMajor, savePlatformAPIMinor)
}

// apiVersionBefore は、<major>.<minor> の形の Docker API の版 version が major.minor より古いかを返す。
// 1.100 を 1.48 より古いと判定しないように、数値として比べる。解析できない版は、古くないとみなす。
func apiVersionBefore(version string, major, minor int) bool {
	majorText, minorText, ok := strings.Cut(version, ".")
	if !ok {
		return false
	}
	gotMajor, err := strconv.Atoi(majorText)
	if err != nil {
		return false
	}
	gotMinor, err := strconv.Atoi(minorText)
	if err != nil {
		return false
	}
	return gotMajor < major || (gotMajor == major && gotMinor < minor)
}

// createTemp は WorkDir の下に空の一時ファイルを作り、そのパスを返す。
// ファイルは閉じて返すので、呼び出し側は別のプロセスやライブラリにパスを渡して書き込ませる。
func (f *Fetcher) createTemp(pattern string) (string, error) {
	tmp, err := os.CreateTemp(f.WorkDir, pattern)
	if err != nil {
		return "", fmt.Errorf("create temporary file: %w", err)
	}
	p := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(p)
		return "", fmt.Errorf("close temporary file: %w", err)
	}
	return p, nil
}

// fetchArchive は docker save 形式の tar ファイルからイメージを読む。
//
// 相対パスは BaseDir を起点に解決する。
// docs/design.md の -f の説明にある、compose ファイルに書いた相対パスの起点に揃えるためである。
// tar に複数のイメージが入っている場合は、tarball.ImageFromPath がエラーを返す。
// 読んだイメージのプラットフォームが f.Platform と一致することも確かめる。
func (f *Fetcher) fetchArchive(p string) (*Fetched, error) {
	if p == "" {
		return nil, errors.New("empty docker-archive path")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(f.BaseDir, p)
	}
	img, err := tarball.ImageFromPath(p, nil)
	if err != nil {
		return nil, fmt.Errorf("read docker archive %s: %w", p, err)
	}
	if err = f.checkPlatform(img); err != nil {
		return nil, err
	}
	return &Fetched{Image: img, Source: SourceArchive}, nil
}

// fetchRemote はレジストリから参照 r のイメージを取得し、WorkDir の下の tar に書き出してから読む。
//
// マルチプラットフォームのイメージからは f.Platform に該当するものを選ぶ。
// 単一プラットフォームのイメージは、f.Platform と一致しなくてもそのまま返る。
// そのため、レイヤーを取得する前にプラットフォームを確かめ、一致しないイメージのレイヤーを取得しない。
// tar から読み直したイメージは、確かめたイメージと同じ設定ファイルを持つので、確かめ直さない。
//
// tar に書き出すのは、次の 2 つのためである。
//   - レイヤーの取得を 1 回にする。remote.Image が返すイメージは、レイヤーを読み出すたびにレジストリから取得し直す。
//     平坦化はレイヤーを 2 回読むので、書き出さなければ転送量と Docker Hub の pull の回数が 2 倍になる。
//   - レイヤーのダイジェストを確かめる。go-containerregistry は、レイヤーを最後まで読んだときにだけダイジェストを比べる。
//     tar への書き出しはレイヤーを最後まで読むので、manifest と異なる中身のレイヤーをここでエラーにできる。
func (f *Fetcher) fetchRemote(ctx context.Context, r name.Reference) (v1.Image, error) {
	img, err := remote.Image(r,
		remote.WithContext(ctx),
		remote.WithAuthFromKeychain(authn.DefaultKeychain),
		remote.WithPlatform(f.Platform),
		remote.WithTransport(&hubTransport{base: remote.DefaultTransport}),
	)
	if err != nil {
		return nil, fmt.Errorf("pull from registry: %w", err)
	}
	if err = f.checkPlatform(img); err != nil {
		return nil, err
	}

	tmpPath, err := f.createTemp("registry-*.tar")
	if err != nil {
		return nil, err
	}
	if err = tarball.WriteToFile(tmpPath, r, img); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("pull from registry: %w", err)
	}
	local, err := tarball.ImageFromPath(tmpPath, nil)
	if err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("read pulled image: %w", err)
	}
	return local, nil
}

// checkPlatform は、img の設定ファイルの os と architecture が f.Platform と一致することを確かめる。
//
// os か architecture が空のイメージはエラーにする。
// OCI の image-spec は os と architecture を必須にしており、空を一致とみなすと、別のプラットフォームのイメージを通しうるためである。
// variant は比べない。
// 対象は linux/amd64 と linux/arm64 だけであり、arm64 の variant（v8）は省略されることが多いためである。
func (f *Fetcher) checkPlatform(img v1.Image) error {
	cfg, err := img.ConfigFile()
	if err != nil {
		return fmt.Errorf("read image config: %w", err)
	}
	want := f.Platform.OS + "/" + f.Platform.Architecture
	if cfg.OS == "" || cfg.Architecture == "" {
		return fmt.Errorf("image config has no os or architecture (os=%q, architecture=%q), but the target platform is %s; "+
			"pull the image for the target platform with `docker pull --platform %s`", cfg.OS, cfg.Architecture, want, want)
	}
	if cfg.OS != f.Platform.OS || cfg.Architecture != f.Platform.Architecture {
		return fmt.Errorf("image platform is %s/%s, but the target platform is %s; "+
			"pull the image for the target platform with `docker pull --platform %s`", cfg.OS, cfg.Architecture, want, want)
	}
	return nil
}

// hubTransport は、Docker Hub への接続先を index.docker.io から registry-1.docker.io に書き換える http.RoundTripper である。
//
// docker CLI と同じ接続先を使えば、docker 向けに書いた送信先の許可リストがそのまま通るためである（docs/design.md の「イメージの取得」）。
type hubTransport struct {
	base http.RoundTripper
}

// RoundTrip は、接続先が index.docker.io の要求を registry-1.docker.io に送る。
// 呼び出し側の要求は変更せず、複製を書き換えて送る。
func (t *hubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == hubIndexHost {
		req = req.Clone(req.Context())
		req.URL.Host = hubRegistryHost
		// Host を空にし、書き換えた URL のホストを Host ヘッダーに使わせる。
		req.Host = ""
	}
	return t.base.RoundTrip(req)
}
