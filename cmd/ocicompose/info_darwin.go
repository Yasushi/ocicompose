package main

import (
	"errors"

	"golang.org/x/sys/unix"
)

// hostItems は、macOS のホストの情報を返す。外部のコマンド（sw_vers、uname）は使わず、sysctl で読む。
func hostItems() []infoItem {
	return []infoItem{
		{"os", sysctlValue("macOS ", "kern.osproductversion")},
		{"kernel", sysctlValue("Darwin ", "kern.osrelease")},
		{"rosetta", rosetta()},
	}
}

// sysctlValue は、sysctl の文字列の値に prefix を付けて返す。
func sysctlValue(prefix, name string) string {
	v, err := unix.Sysctl(name)
	if err != nil {
		return unavailable(reasonSysctlFailed)
	}
	return prefix + v
}

// rosetta は、このプロセスが Rosetta で変換されて動いているかどうかを返す。
//
// Apple Silicon の Mac で amd64 のバイナリを動かすと、build の --platform の既定値が linux/amd64 になり、
// 統合イメージがエミュレーションで動く。その状況を報告から読み取れるようにする。
func rosetta() string {
	v, err := unix.SysctlUint32("sysctl.proc_translated")
	switch {
	case errors.Is(err, unix.ENOENT):
		// Intel の Mac には、この sysctl がない。
		return yesNo(false)
	case err != nil:
		return unavailable(reasonSysctlFailed)
	default:
		return yesNo(v == 1)
	}
}
