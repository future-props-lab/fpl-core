//go:build !darwin && !linux

package resources

import (
	"fmt"
	"os"
)

// Platforms without a stable change-time stamp keep full digest validation.
func fileRevisionOf(os.FileInfo) (fileRevision, bool) { return fileRevision{}, false }
func openImmutableFile(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("资源必须是普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) {
		file.Close()
		return nil, fmt.Errorf("资源文件在打开时已变化")
	}
	return file, nil
}
