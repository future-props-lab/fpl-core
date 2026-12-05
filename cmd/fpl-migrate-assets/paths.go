package main

import (
	"os"
	"path/filepath"
	"strings"
)

func absolute(path string) error {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\\\x00") {
		return fail("path_invalid")
	}
	return nil
}
func existingPath(path string) error {
	if e := absolute(path); e != nil {
		return e
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return fail("path_invalid")
	}
	return nil
}
func existingDirectory(path string, private bool) error {
	if e := existingPath(path); e != nil {
		return e
	}
	info, e := os.Lstat(path)
	if e != nil || !info.IsDir() {
		return fail("path_invalid")
	}
	if private && info.Mode().Perm() != 0700 {
		return fail("private_directory_required")
	}
	return nil
}
func inside(parent, path string) bool {
	relative, e := filepath.Rel(parent, path)
	return e == nil && !filepath.IsAbs(relative) && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
func overlap(a, b string) bool { return inside(a, b) || inside(b, a) }
func targetPath(e evidence, evidencePath, target string, newTarget bool) error {
	if x := absolute(target); x != nil {
		return x
	}
	if overlap(e.Read.SnapshotRoot, target) || overlap(e.Read.TempDir, target) {
		return fail("path_overlap")
	}
	for _, file := range []string{evidencePath, e.Read.Manifest.Path, e.Read.Identity.Path, e.Read.Assets.Path} {
		if inside(target, file) {
			return fail("path_overlap")
		}
	}
	if x := existingDirectory(filepath.Dir(target), true); x != nil {
		return x
	}
	if newTarget {
		if _, x := os.Lstat(target); !os.IsNotExist(x) {
			return fail("target_exists")
		}
		return nil
	}
	return existingDirectory(target, true)
}
