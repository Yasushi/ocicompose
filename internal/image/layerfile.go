package image

import (
	"fmt"
	"io"
	"os"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
)

// epoch は、このパッケージが作る tar の項目のうち、入力に更新時刻のない項目に付ける更新時刻（Unix 時刻 0）である。
// 平坦化の接頭辞のディレクトリ、焼き込みの項目、制御用のレイヤーの項目に使う。
// ビルドした時刻によらず、同じ入力からは同じダイジェストのレイヤーができるようにするためである。
var epoch = time.Unix(0, 0)

// writeLayerFile は、write が書いた非圧縮の tar を workDir の下の一時ファイルに置き、そのファイルを読む v1.Layer を返す。
//
// 一時ファイルの名前は、pattern を os.CreateTemp に渡して決める。
// desc は、ファイルの作成、Close、読み込みの失敗のエラーメッセージに入れる、ファイルの呼び名である（"layer file" など）。
// write が返したエラーは、そのまま返す。文脈は write の側か呼び出し側が添える。
//
// 返す v1.Layer は、読み出すたびにその一時ファイルを開く。そのため、workDir は統合イメージを書き出し終えるまで消してはならない。
// 失敗したときは、作りかけたファイルを消す。
// 削除の失敗は返さない。呼び出し側が知るべきなのは、削除の失敗より、レイヤーを作れなかった理由のほうだからである。
func writeLayerFile(workDir, pattern, desc string, write func(w io.Writer) error) (v1.Layer, error) {
	f, err := os.CreateTemp(workDir, pattern)
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", desc, err)
	}
	p := f.Name()
	werr := write(f)
	if cerr := f.Close(); werr == nil && cerr != nil {
		werr = fmt.Errorf("close %s: %w", desc, cerr)
	}
	if werr != nil {
		_ = os.Remove(p)
		return nil, werr
	}
	layer, err := tarball.LayerFromFile(p)
	if err != nil {
		_ = os.Remove(p)
		return nil, fmt.Errorf("open %s: %w", desc, err)
	}
	return layer, nil
}
