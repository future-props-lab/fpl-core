//go:build !darwin && !linux

package mediarender

import "os"

func sameChangeTime(a, b os.FileInfo) bool { return false }
