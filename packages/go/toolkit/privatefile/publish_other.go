//go:build !darwin && !linux

package privatefile

import "fmt"

func renameDirectoryExclusive(source, target string) error {
	return fmt.Errorf("此平台未提供无替换目录发布能力")
}

func renameChildExclusive(fd int, source, target string) error {
	return fmt.Errorf("此平台未提供无替换目录发布能力")
}
