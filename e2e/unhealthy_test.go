//go:build e2e

package e2e

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestUnhealthy は、ヘルスチェックが healthcheck.retries 回続けて失敗したサービスがあると、
// init が準備完了を待たずに終了コード 1 で終わることを確かめる。
//
// e2e/testdata/unhealthy のサービスは、必ず失敗するヘルスチェックを 200ms ごとに実行し、retries は 3、start_period は 1s である。
// start_period の間の失敗は数えないので、init がサービスを unhealthy と判定するのは、サービスの起動からおよそ 1.6 秒後の見込みである。
// 準備完了を待つ時間（OCICOMPOSE_READY_TIMEOUT）は 10 分にし、待つ時間を過ぎたことによる終了と区別する。
func TestUnhealthy(t *testing.T) {
	image := buildImage(t, filepath.Join(repoRoot, "e2e", "testdata", "unhealthy", "compose.yml"), "unhealthy")

	runArgs := append([]string{"-e", "OCICOMPOSE_READY_TIMEOUT=10m"}, privilegedRunArgs...)
	start := time.Now()
	r := runContainer(t, image, runArgs, "", "true")
	elapsed := time.Since(start)

	// unhealthy のサービスがあれば、テストコマンドを実行せずに終了コード 1 で終わる。
	if r.code != 1 {
		t.Fatalf("終了コード 1 で終わらなかった\n%s", r)
	}
	// init のログに、unhealthy と判定したサービスと、続けて失敗した回数が出る。
	if want := "sick: unhealthy after 3 consecutive failures"; !strings.Contains(r.stderr, want) {
		t.Errorf("init のログに %q がない\n%s", want, r)
	}
	// 準備完了を待つ時間を過ぎたことによる終了ではない。
	if strings.Contains(r.stderr, "not healthy after") {
		t.Errorf("準備完了を待つ時間を過ぎたことによる終了になった\n%s", r)
	}
	// 待つ時間（10 分）よりはるかに早く終わる。コンテナの起動と停止の時間を見込んで、上限を 1 分にする。
	if elapsed >= time.Minute {
		t.Errorf("終わるまでに %s かかった。準備完了を待つ時間より早く終わっていない\n%s", elapsed, r)
	}
}
