package privatefile

import (
	"fmt"
	"path/filepath"
	"strings"
)

// DirectoryExists checks one explicitly rooted directory without following any
// relative symlink component. A missing descendant is absent; a missing root,
// unsafe path or non-directory never becomes an empty replacement.
func DirectoryExists(root, relative string) (bool, error) {
	root, parts, err := directoryArguments(root, relative)
	if err != nil {
		return false, err
	}
	return directoryExists(root, parts)
}

// RemoveDirectory removes only this rooted directory and its children. Relative
// symlinks on the way to the target are rejected; links within it are unlinked,
// never traversed. Missing descendants make repeated cleanup idempotent.
func RemoveDirectory(root, relative string) error {
	root, parts, err := directoryArguments(root, relative)
	if err != nil {
		return err
	}
	return removeDirectory(root, parts)
}
func directoryArguments(root, relative string) (string, []string, error) {
	canonical, err := CheckRoot(root)
	if err != nil {
		return "", nil, err
	}
	if relative == "" || filepath.IsAbs(relative) || strings.ContainsAny(relative, "\\\x00") {
		return "", nil, fmt.Errorf("需要明确的相对目录")
	}
	parts := strings.Split(relative, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", nil, fmt.Errorf("相对目录不能为空或越界")
		}
	}
	return canonical, parts, nil
}
