package catalog

import (
	"os"
	"syscall"
)

func legacyFileVersion(a, b os.FileInfo) bool {
	x, ok := a.Sys().(*syscall.Stat_t)
	y, yes := b.Sys().(*syscall.Stat_t)
	return ok && yes && x.Ctimespec == y.Ctimespec
}
