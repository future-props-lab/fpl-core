//go:build linux

package localspeech

import "syscall"

func platformCompatible() bool                 { return false }
func sameChangeTime(a, b *syscall.Stat_t) bool { return a.Ctim == b.Ctim }
