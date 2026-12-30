//go:build !linux

package runner

import (
	"errors"

	"github.com/Yasushi/ocicompose/internal/spec"
)

// supported は、run と exec がこの OS で動くかどうかを示す。
// Linux 以外では、Run と Exec が runCommand と execInService を呼ぶ前に終了コード 1 で終わる。
const supported = false

// errUnsupported は、Linux 以外で run か exec を実行したことを表す。
var errUnsupported = errors.New("only supported on linux")

// runCommand は、Linux 以外では常に errUnsupported を返す。
func runCommand(spec.RunnerUser, bool, []string) error {
	return errUnsupported
}

// execInService は、Linux 以外では常に errUnsupported を返す。
func execInService(*spec.Service, []string, []string) error {
	return errUnsupported
}
