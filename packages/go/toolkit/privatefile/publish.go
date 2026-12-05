package privatefile

import (
	"fmt"
	"os"
	"path/filepath"
)

// PublishDirectory atomically publishes a newly prepared private directory.
// An existing destination, including an empty directory, is never replaced.
// Callers retain the unpublished source on failure and own its cleanup.
func PublishDirectory(source, target string) error {
	canonical, err := CheckRoot(source)
	if err != nil {
		return err
	}
	absolute, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	if filepath.Dir(canonical) != filepath.Dir(absolute) || canonical == absolute {
		return fmt.Errorf("待发布目录必须与新目标位于同一明确父目录")
	}
	if err = renameDirectoryExclusive(canonical, absolute); err != nil {
		return fmt.Errorf("目标已存在或目录发布失败，没有替换现有目录: %w", err)
	}
	parent, err := os.Open(filepath.Dir(absolute))
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
