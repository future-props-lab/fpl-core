//go:build linux

package speechinstall

import "golang.org/x/sys/unix"

func platformCompatible() bool { return false }
func availableDisk(path string, required int64) error {
	var stat unix.Statfs_t
	if required <= 0 || unix.Statfs(path, &stat) != nil || uint64(required) > uint64(stat.Bavail)*uint64(stat.Bsize) {
		return problem("insufficient_disk")
	}
	return nil
}
