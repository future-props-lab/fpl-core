package videoresult

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRequireEmptyOnlyOwnMarkerAndDoesNotConsumeDirectory(t *testing.T) {
	s, _, _ := fixture(t)
	for range 3 {
		if e := s.RequireEmpty(context.Background()); e != nil {
			t.Fatal(e)
		}
	}
	names, e := os.ReadDir(s.path)
	if e != nil || len(names) != 1 || names[0].Name() != markerName {
		t.Fatal("empty check changed initialized root")
	}
}
func TestRequireEmptyPreservesEveryUnknownOrTaskEntry(t *testing.T) {
	for _, name := range []string{"task.media", "task.json", ".fpl-incoming-unknown", "unknown-original", "unknown-directory"} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := fixture(t)
			path := filepath.Join(s.path, name)
			if name == "unknown-directory" {
				os.Mkdir(path, 0700)
			} else {
				os.WriteFile(path, []byte("sole original"), 0600)
			}
			if e := s.RequireEmpty(context.Background()); e == nil {
				t.Fatal("nonempty video root accepted for account adoption")
			}
			if _, e := os.Stat(path); e != nil {
				t.Fatal("read-only check deleted retained entry")
			}
			entries, _ := os.ReadDir(s.path)
			if len(entries) != 2 {
				t.Fatal("empty check repaired or removed content")
			}
		})
	}
}
func TestRequireEmptyRejectsMissingChangedClosedOrCancelledRoot(t *testing.T) {
	for _, kind := range []string{"missing-marker", "changed-marker", "replaced-root", "closed", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			s, _, _ := fixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch kind {
			case "missing-marker":
				os.Rename(filepath.Join(s.path, markerName), filepath.Join(s.path, "retained-marker"))
			case "changed-marker":
				os.WriteFile(filepath.Join(s.path, markerName), []byte(`{"version":999,"id":"unknown"}`), 0600)
			case "replaced-root":
				os.Rename(s.path, s.path+"-retained")
				os.Mkdir(s.path, 0700)
				os.WriteFile(filepath.Join(s.path, "unknown"), []byte("preserve"), 0600)
			case "closed":
				s.Close()
			case "cancelled":
				cancel()
			}
			if e := s.RequireEmpty(ctx); e == nil {
				t.Fatal("invalid root accepted as empty")
			}
			if kind == "replaced-root" {
				raw, _ := os.ReadFile(filepath.Join(s.path, "unknown"))
				if string(raw) != "preserve" {
					t.Fatal("replacement directory modified")
				}
			}
		})
	}
}
