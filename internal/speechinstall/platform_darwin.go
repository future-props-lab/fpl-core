//go:build darwin

package speechinstall

import (
	"golang.org/x/sys/unix"
	"runtime"
	"strconv"
	"strings"
)

func platformCompatible() bool {
	version, e := unix.Sysctl("kern.osproductversion")
	if e != nil {
		return false
	}
	major, e := strconv.Atoi(strings.Split(version, ".")[0])
	return e == nil && runtime.GOARCH == "arm64" && major >= 15
}
func availableDisk(path string, required int64) error {
	var stat unix.Statfs_t
	if required <= 0 || unix.Statfs(path, &stat) != nil || uint64(required) > uint64(stat.Bavail)*uint64(stat.Bsize) {
		return problem("insufficient_disk")
	}
	return nil
}
