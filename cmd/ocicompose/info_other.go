//go:build !darwin && !linux

package main

import "runtime"

// hostItems は、配布の対象ではない OS で、OS の名前だけを返す。
// 配布の対象ではない OS でも、go build と go vet が通るようにするために置く。
func hostItems() []infoItem {
	return []infoItem{{"os", runtime.GOOS}}
}
