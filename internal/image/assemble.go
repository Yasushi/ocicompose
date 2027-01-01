package image

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// 統合イメージに付けるラベルの名前である。docs/design.md の「統合イメージの構造」に対応する。
const (
	// LabelServices は、サービス名を昇順にカンマでつないだ文字列のラベルである。
	LabelServices = "io.ocicompose.services"
	// LabelVersion は、統合イメージをビルドした ocicompose のバージョンのラベルである。
	LabelVersion = "io.ocicompose.version"
	// LabelRuntimeEnvPrefix は、起動時のコンテナの環境変数から値を取る変数の名前のラベルの接頭辞である。
	// ラベルの名前は LabelRuntimeEnvPrefix<サービス名>、値は変数の名前をカンマでつないだ文字列である。
	LabelRuntimeEnvPrefix = "io.ocicompose.runtime-env."
)

// AssembledService は、統合イメージに入れる 1 つのサービスである。
type AssembledService struct {
	// Name はサービス名である。
	Name string
	// Image はサービスのイメージである。設定の EXPOSE を統合イメージに引き継ぐために使う。
	Image v1.Image
	// Layer は、Image を Flatten で svc/<サービス名> の下に平坦化したレイヤーである。
	Layer v1.Layer
	// Bake は、BakeLayer で作った焼き込みのレイヤーである。nil なら焼き込みのレイヤーはない。
	Bake v1.Layer
	// RuntimeEnv は、起動時のコンテナの環境変数から値を取る変数の名前である（spec.Service の RuntimeEnv と同じ値）。
	// 空でなければ、ラベル LabelRuntimeEnvPrefix<サービス名> を付ける。
	RuntimeEnv []string
}

// Assembly は、統合イメージを組み立てるための入力である。
type Assembly struct {
	// Runner は runner イメージである。x-ocicompose.base を省略した場合は empty.Image を渡す。
	Runner v1.Image
	// Services はサービスの一覧である。この順にレイヤーを重ねるので、呼び出し側でサービス名の昇順に並べておく。
	Services []AssembledService
	// InitBinary はイメージ内用バイナリの中身である。
	InitBinary []byte
	// Spec は services.json の中身である。spec.Marshal の結果を渡す。
	Spec []byte
	// Platform は統合イメージのプラットフォームである。設定ファイルの os、architecture、variant にそのまま入れる。
	Platform v1.Platform
	// Version は、ラベル LabelVersion に入れる ocicompose のバージョンである。
	Version string
}

// Assemble は統合イメージを組み立てる。
//
// レイヤーは、下から runner イメージのレイヤー、サービスごとのレイヤー（a.Services の順）、制御用のレイヤーの順に重ねる。
// サービスごとのレイヤーは、平坦化したレイヤーと、その直後に焼き込みのレイヤー（Bake が nil でなければ）である。
// 焼き込みのレイヤーを平坦化したレイヤーと分けるのは、ホストのファイルを変えても、平坦化したレイヤーのダイジェストが変わらないようにするためである。
// 制御用のレイヤーには、spec.Dir のディレクトリ、イメージ内用バイナリ（spec.BinPath）、起動設定（spec.SpecPath）、
// spec.BinPath へのシンボリックリンク（spec.LinkPath）を置く。
// runner イメージが spec.LinkPath を空のディレクトリとして持つ場合は、制御用のレイヤーのシンボリックリンクがそれを置き換える。
// それ以外の形で持つ runner イメージは、build の検査（cmd/ocicompose の reservedPaths）がエラーにするので、ここには来ない。
//
// イメージの設定は、runner イメージの設定を複製して次のとおりに変える。それ以外の項目（Env、WorkingDir など）は runner イメージのものを残す。
//   - Entrypoint を ["/.ocicompose/ocicompose", "init", "--"]、Cmd を空、User を空にする。init は root で起動する必要があるためである。
//   - ExposedPorts を、runner イメージと全サービスのイメージの和にする。
//   - Healthcheck を空にする。runner イメージの HEALTHCHECK を残すと、Docker が統合イメージのコンテナで runner のヘルスチェックを実行するためである。
//   - StopSignal を空にする。init は SIGTERM と SIGINT で停止の処理に入るので、runner イメージの STOPSIGNAL を残すと docker stop で init が止まらないためである。
//   - ラベル LabelServices と LabelVersion を付ける。runner イメージのラベルは残し、同じ名前のラベルは上書きする。
//   - RuntimeEnv が空でないサービスごとに、ラベル LabelRuntimeEnvPrefix<サービス名> を付ける。
//     起動時に渡すべき変数を、コンテナを起動せずに docker image inspect で確かめられるようにするためである。
//   - runner イメージのラベルのうち、名前が LabelRuntimeEnvPrefix で始まるものは消す。
//     この接頭辞は ocicompose が統合イメージのサービスに使う名前であり、runner イメージのラベルが残ると、
//     統合イメージにないサービスの変数の一覧として読まれるためである。
//   - 設定ファイルの os、architecture、variant を a.Platform にする。
//
// 制御用のレイヤーの項目は、所有者を 0:0、更新時刻を Unix 時刻 0 にする。
// runner イメージの設定に含まれる時刻もそのまま残すので、同じ入力からは同じダイジェストの統合イメージができる。
func Assemble(a *Assembly) (v1.Image, error) {
	if a == nil || a.Runner == nil {
		return nil, errors.New("assemble: runner image must not be nil")
	}
	control, err := controlLayer(a.InitBinary, a.Spec)
	if err != nil {
		return nil, fmt.Errorf("assemble: %w", err)
	}

	layers := make([]v1.Layer, 0, 2*len(a.Services)+1)
	names := make([]string, 0, len(a.Services))
	for _, s := range a.Services {
		layers = append(layers, s.Layer)
		if s.Bake != nil {
			layers = append(layers, s.Bake)
		}
		names = append(names, s.Name)
	}
	layers = append(layers, control)

	img, err := mutate.AppendLayers(a.Runner, layers...)
	if err != nil {
		return nil, fmt.Errorf("assemble: append layers: %w", err)
	}
	// AppendLayers が更新した rootfs と history を含む設定ファイルを複製して変える。
	// runner イメージの設定ファイルを複製すると、追加したレイヤーの diff_ids が入らないためである。
	cf, err := img.ConfigFile()
	if err != nil {
		return nil, fmt.Errorf("assemble: read config: %w", err)
	}
	cf = cf.DeepCopy()

	exposed, err := exposedPorts(cf.Config.ExposedPorts, a.Services)
	if err != nil {
		return nil, fmt.Errorf("assemble: %w", err)
	}
	cf.Config.Entrypoint = []string{spec.BinPath, "init", "--"}
	cf.Config.Cmd = nil
	cf.Config.User = ""
	cf.Config.ExposedPorts = exposed
	cf.Config.Healthcheck = nil
	cf.Config.StopSignal = ""
	if cf.Config.Labels == nil {
		cf.Config.Labels = make(map[string]string, 2+len(a.Services))
	}
	maps.DeleteFunc(cf.Config.Labels, func(k, _ string) bool {
		return strings.HasPrefix(k, LabelRuntimeEnvPrefix)
	})
	cf.Config.Labels[LabelServices] = strings.Join(names, ",")
	cf.Config.Labels[LabelVersion] = a.Version
	for _, s := range a.Services {
		if len(s.RuntimeEnv) > 0 {
			cf.Config.Labels[LabelRuntimeEnvPrefix+s.Name] = strings.Join(s.RuntimeEnv, ",")
		}
	}
	cf.OS = a.Platform.OS
	cf.Architecture = a.Platform.Architecture
	cf.Variant = a.Platform.Variant

	img, err = mutate.ConfigFile(img, cf)
	if err != nil {
		return nil, fmt.Errorf("assemble: replace config: %w", err)
	}
	return img, nil
}

// exposedPorts は、runner イメージの ExposedPorts と全サービスのイメージの ExposedPorts の和を返す。
// 和が空なら nil を返す。runner イメージに EXPOSE がなく、サービスにもない場合に、空のマップを書き出さないためである。
func exposedPorts(runner map[string]struct{}, services []AssembledService) (map[string]struct{}, error) {
	out := maps.Clone(runner)
	for _, s := range services {
		cf, err := s.Image.ConfigFile()
		if err != nil {
			return nil, fmt.Errorf("read config of service %s: %w", s.Name, err)
		}
		for p := range cf.Config.ExposedPorts {
			if out == nil {
				out = make(map[string]struct{})
			}
			out[p] = struct{}{}
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// controlLayer は、イメージ内用バイナリ、services.json、イメージ内用バイナリへのシンボリックリンクを収めた制御用のレイヤーを返す。
//
// 項目は spec.Dir（0755）、spec.BinPath（0755）、spec.SpecPath（0644）、spec.LinkPath（シンボリックリンク、0777）の順に置く。
// spec.LinkPath のリンク先は、ENTRYPOINT や文書と同じ書き方になるように、絶対パスの spec.BinPath にする。
// 所有者は 0:0、更新時刻は Unix 時刻 0 にして、同じ入力からは同じ tar ができるようにする。
// tar はメモリの上に作る。作業ディレクトリに置かないので、呼び出し側は削除を気にしなくてよい。
func controlLayer(initBinary, specJSON []byte) (v1.Layer, error) {
	epoch := time.Unix(0, 0)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	dir := &tar.Header{
		Typeflag: tar.TypeDir,
		Name:     strings.TrimPrefix(spec.Dir, "/") + "/",
		Mode:     0o755,
		ModTime:  epoch,
	}
	if err := tw.WriteHeader(dir); err != nil {
		return nil, fmt.Errorf("write control layer: %w", err)
	}
	files := []struct {
		path string
		mode int64
		body []byte
	}{
		{path: spec.BinPath, mode: 0o755, body: initBinary},
		{path: spec.SpecPath, mode: 0o644, body: specJSON},
	}
	for _, f := range files {
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     strings.TrimPrefix(f.path, "/"),
			Mode:     f.mode,
			Size:     int64(len(f.body)),
			ModTime:  epoch,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("write control layer: %w", err)
		}
		if _, err := tw.Write(f.body); err != nil {
			return nil, fmt.Errorf("write control layer: %w", err)
		}
	}
	link := &tar.Header{
		Typeflag: tar.TypeSymlink,
		Name:     strings.TrimPrefix(spec.LinkPath, "/"),
		Linkname: spec.BinPath,
		Mode:     0o777,
		ModTime:  epoch,
	}
	if err := tw.WriteHeader(link); err != nil {
		return nil, fmt.Errorf("write control layer: %w", err)
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("write control layer: %w", err)
	}
	b := buf.Bytes()
	layer, err := tarball.LayerFromOpener(func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(b)), nil
	})
	if err != nil {
		return nil, fmt.Errorf("open control layer: %w", err)
	}
	return layer, nil
}
