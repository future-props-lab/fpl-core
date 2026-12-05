package mediarender

import (
	"os"
	"testing"
)

func TestOriginalVersionHelperBindsFreshFDToInitialBaseline(t *testing.T) {
	s := source(t, []byte("input"))
	first, err := s.File.Stat()
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := os.Open(s.File.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	second, _ := fresh.Stat()
	if !SameOriginalVersion(first, second) || SameOriginalVersion(nil, second) {
		t.Fatal("same opened original rejected")
	}
	if err := os.WriteFile(s.File.Name(), []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(s.File.Name(), first.ModTime(), first.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, _ := fresh.Stat()
	if SameOriginalVersion(first, after) {
		t.Fatal("same-size same-mtime rewritten original accepted")
	}
}
