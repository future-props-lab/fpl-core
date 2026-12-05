package speechinstall

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func cacheFixture(t *testing.T) *DependencyCache {
	t.Helper()
	p := privateRoot(t)
	os.WriteFile(filepath.Join(p, "fixture-wheel"), []byte("synthetic complete frozen wheel cache"), 0600)
	root, _ := os.OpenRoot(p)
	tree, e := inventoryTree(context.Background(), root, p, []string{"."}, maxDependencyCacheBytes, scope())
	root.Close()
	if e != nil {
		t.Fatal(e)
	}
	cache, e := OpenDependencyCache(context.Background(), p, tree.inventory.SHA256, scope())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { cache.Close() })
	return cache
}
func TestCacheActualSHAAndNoSourceMutation(t *testing.T) {
	cache := cacheFixture(t)
	if _, e := OpenDependencyCache(context.Background(), cache.path, sha([]byte("not the inventory")), scope()); e == nil {
		t.Fatal("claimed digest adopted")
	}
	s := store(t)
	op, e := s.Begin(context.Background(), request(), scope())
	if e != nil {
		t.Fatal(e)
	}
	defer op.Close()
	digest, e := op.copyCache(context.Background(), cache, scope())
	if e != nil || digest != cache.tree.inventory.SHA256 {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(op.absolute(), "dependency-cache", "fixture-wheel"), []byte("uv mutation"), 0600)
	if e = cache.check(context.Background(), scope()); e != nil {
		t.Fatal("private uv cache modified source", e)
	}
	os.WriteFile(filepath.Join(cache.path, "unexpected-wheel"), []byte("unknown"), 0600)
	if cache.check(context.Background(), scope()) == nil {
		t.Fatal("unknown cache files adopted")
	}
}
func TestCacheCloseReentrantCheck(t *testing.T) {
	cache := cacheFixture(t)
	s := scope()
	s.Check = func(context.Context) error { return cache.Close() }
	if cache.check(context.Background(), s) == nil {
		t.Fatal("closed cache accepted")
	}
}
