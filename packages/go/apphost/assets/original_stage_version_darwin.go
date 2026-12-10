//go:build darwin

package assets

import (
	"os"
	"syscall"
)

func originalChangeTimeEqual(before, after os.FileInfo) bool {
	a, ok := before.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	b, ok := after.Sys().(*syscall.Stat_t)
	return ok && a.Ctimespec == b.Ctimespec
}
