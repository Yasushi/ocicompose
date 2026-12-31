package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// hostItems は、Linux のホストの情報を返す。
func hostItems() []infoItem {
	// os-release(5) の探索順に読む。どちらも読めなければ空の内容として扱い、osReleaseName が Linux を返す。
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		data, _ = os.ReadFile("/usr/lib/os-release")
	}
	items := []infoItem{{"os", osReleaseName(string(data))}}

	var uts unix.Utsname
	if err := unix.Uname(&uts); err != nil {
		reason := unavailable(reasonUnameFailed)
		return append(items, infoItem{"kernel", reason}, infoItem{"wsl", reason})
	}
	release := unix.ByteSliceToString(uts.Release[:])
	return append(items, infoItem{"kernel", release}, infoItem{"wsl", yesNo(isWSLKernel(release))})
}
