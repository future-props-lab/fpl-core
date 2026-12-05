//go:build linux

package mediarender

import (
	"os"
	"syscall"
)

func sameChangeTime(a, b os.FileInfo) bool {
	x, ok := a.Sys().(*syscall.Stat_t)
	y, yes := b.Sys().(*syscall.Stat_t)
	return ok && yes && x.Ctim == y.Ctim
}
