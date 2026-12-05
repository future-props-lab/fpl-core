package sourceimport

import (
	"os"
	"syscall"
)

func settingsArchiveSameVersion(a, b os.FileInfo) bool {
	x, ok := a.Sys().(*syscall.Stat_t)
	y, other := b.Sys().(*syscall.Stat_t)
	return ok && other && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime() == b.ModTime() && x.Ctimespec == y.Ctimespec
}
