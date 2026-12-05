//go:build !darwin && !linux

package assets

import "os"

func originalChangeTimeEqual(os.FileInfo, os.FileInfo) bool { return false }
