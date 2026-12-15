package accountmerge

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"os"
	"path/filepath"
	"testing"
)

func TestAllSelectedMustStop(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, d := range []string{a, b} {
		if err = os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := lifecycle.Acquire(b)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, e := acquire(map[string]string{"one": a, "two": b}, []Provider{{Service: "one"}, {Service: "two"}}); e == nil {
		t.Fatal("busy accepted")
	}
	first, e := lifecycle.Acquire(a)
	if e != nil {
		t.Fatal(e)
	}
	first.Close()
}

func TestNestedRootsSeparatedBySibling(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	_, err := acquire(map[string]string{"one": a, "two": a + "-other", "three": filepath.Join(a, "child")}, []Provider{{Service: "one"}, {Service: "two"}, {Service: "three"}})
	if err == nil || err.Error() != "数据目录不可嵌套" {
		t.Fatalf("unexpected preflight: %v", err)
	}
}

func TestSnapshotSwitchAndRecovery(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "live"), filepath.Join(dir, "stage")
	for _, path := range []string{a, b} {
		if e := os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(path, "data"), []byte(path), 0600); e != nil {
			t.Fatal(e)
		}
	}
	j := job{root: a, stage: b}
	j.before, _ = fingerprint(a)
	j.after, _ = fingerprint(b)
	if e := j.unchanged(); e != nil {
		t.Fatal(e)
	}
	if e := exchange(b, a); e != nil {
		t.Fatal(e)
	}
	if h, e := fingerprint(b); e != nil || h != j.before {
		t.Fatal("backup mismatch")
	}
	if e := exchange(b, a); e != nil {
		t.Fatal(e)
	}
	if e := j.unchanged(); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(a, "data"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if j.unchanged() == nil {
		t.Fatal("stale preview accepted")
	}
}
