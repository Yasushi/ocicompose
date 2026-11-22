//go:build !linux

package supervisor

import (
	"io"
	"time"
)

// supported は、init がこの OS で動くかどうかを示す。
// Linux 以外では、Run が run を呼ぶ前に終了コード 1 で終わる。
const supported = false

// run は、Linux 以外では呼ばれない。呼ばれた場合は ExitFailure を返す。
func run([]string, time.Duration, time.Duration, io.Writer, *logger) int {
	return ExitFailure
}
