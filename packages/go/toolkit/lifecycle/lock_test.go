package lifecycle_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
)

func TestExclusiveOwnership(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	first, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := lifecycle.Acquire(root); err == nil {
		second.Close()
		t.Fatal("two owners acquired the same data")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := lifecycle.Acquire(root)
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
	if _, err := lifecycle.Acquire(filepath.Join(root, "missing")); err == nil {
		t.Fatal("missing data created")
	}
}
