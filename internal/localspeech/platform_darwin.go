//go:build darwin

package localspeech

import (
	"golang.org/x/sys/unix"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func platformCompatible() bool {
	v, e := unix.Sysctl("kern.osproductversion")
	if e != nil {
		return false
	}
	parts := strings.Split(v, ".")
	major, e := strconv.Atoi(parts[0])
	return e == nil && runtime.GOARCH == "arm64" && major >= 15
}
func sameChangeTime(a, b *syscall.Stat_t) bool { return a.Ctimespec == b.Ctimespec }
