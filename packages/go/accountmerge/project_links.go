package accountmerge

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func projectLinkTarget(root, path string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !strings.HasPrefix(rel, "production-projects"+string(filepath.Separator)) {
		return "", fmt.Errorf("unrecognized project link")
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	targetRel, err := filepath.Rel(base, target)
	if err != nil || !strings.HasPrefix(targetRel, "production-projects"+string(filepath.Separator)) {
		return "", fmt.Errorf("project link leaves its owned tree")
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("project link is not a regular file")
	}
	return targetRel, nil
}

// RebaseRestoredProjectLinks converts an original absolute project link into
// a relative link within a restored copy. It never changes either file's bytes.
func RebaseRestoredProjectLinks(replica, original string) error {
	return filepath.WalkDir(filepath.Join(replica, "production-projects"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		rel, err := filepath.Rel(replica, path)
		if err != nil {
			return err
		}
		targetRel, err := projectLinkTarget(original, filepath.Join(original, rel))
		if err != nil {
			return err
		}
		copyTarget := filepath.Join(replica, targetRel)
		info, err := os.Stat(copyTarget)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("restored project target unavailable")
		}
		target, err := filepath.Rel(filepath.Dir(path), copyTarget)
		if err != nil {
			return err
		}
		temp := path + ".account-transfer-link"
		if err = os.Symlink(target, temp); err != nil {
			return err
		}
		if err = os.Rename(temp, path); err != nil {
			os.Remove(temp)
			return err
		}
		return nil
	})
}
