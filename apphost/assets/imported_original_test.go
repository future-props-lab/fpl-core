package assets

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type importedOriginalFunc func(context.Context, Asset) (*os.File, error)

func (f importedOriginalFunc) OpenImported(ctx context.Context, a Asset) (*os.File, error) {
	return f(ctx, a)
}

func TestImportedOriginalRequiresExplicitPortAndCannotFallBackToLocalPath(t *testing.T) {
	s, db, root := assetFixture(t)
	ctx := context.Background()
	// Deliberately leave a real old native file at the locator's would-be path.
	dir := filepath.Join(root, "accounts", "owner", "library", "assets")
	os.MkdirAll(dir, 0700)
	if e := os.WriteFile(filepath.Join(dir, "blob-audio"), []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec(`UPDATE visual_assets SET storage_version=3 WHERE id='audio'`); e != nil {
		t.Fatal(e)
	}
	if f, _, e := s.Content(ctx, "owner", "audio"); e == nil || f != nil {
		t.Fatal("read native replacement for imported content")
	}
	expected, e := s.Describe(ctx, "owner", "audio")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.candidate(expected); e == nil {
		t.Fatal("imported locator became deletion path")
	}
	private := filepath.Join(root, "verified-cache")
	if e = os.WriteFile(private, []byte("new"), 0600); e != nil {
		t.Fatal(e)
	}
	calls := 0
	configured, e := s.WithImportedOriginals(importedOriginalFunc(func(_ context.Context, a Asset) (*os.File, error) {
		calls++
		if a != expected {
			t.Fatal("wrong original scope")
		}
		f, e := os.Open(private)
		if e == nil {
			f.Seek(2, 0)
		}
		return f, e
	}))
	if e != nil {
		t.Fatal(e)
	}
	f, a, e := configured.Content(ctx, "owner", "audio")
	if e != nil {
		t.Fatal(e)
	}
	raw, e := io.ReadAll(f)
	f.Close()
	if e != nil || string(raw) != "new" || a != expected || calls != 1 {
		t.Fatal("original FD or metadata", string(raw), e)
	}
	if _, _, e = configured.Content(ctx, "other-owner", "audio"); e == nil || calls != 1 {
		t.Fatal("foreign row reached resolver")
	}
	if f, _, e = s.Content(ctx, "owner", "audio"); e == nil || f != nil {
		t.Fatal("configuration mutated ordinary store")
	}
}

func TestImportedOriginalClosesFailedFDAndRefusesLateMetadataChange(t *testing.T) {
	for _, scenario := range []string{"revoked", "metadata", "size", "permissions", "cancelled", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			s, db, root := assetFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if _, e := db.Exec(`UPDATE visual_assets SET storage_version=3 WHERE id='audio'`); e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(root, "cache")
			body := []byte("new")
			mode := os.FileMode(0600)
			if scenario == "size" {
				body = []byte("wrong-size")
			}
			if scenario == "permissions" {
				mode = 0644
			}
			if e := os.WriteFile(path, body, mode); e != nil {
				t.Fatal(e)
			}
			os.Chmod(path, mode)
			var opened *os.File
			configured, e := s.WithImportedOriginals(importedOriginalFunc(func(context.Context, Asset) (*os.File, error) {
				if scenario == "missing" {
					return nil, nil
				}
				var e error
				opened, e = os.Open(path)
				if e != nil {
					return nil, e
				}
				if scenario == "revoked" {
					return opened, errors.New("revoked")
				}
				if scenario == "metadata" {
					_, e = db.Exec(`UPDATE visual_assets SET revision=revision+1 WHERE id='audio'`)
				}
				if scenario == "cancelled" {
					cancel()
				}
				return opened, e
			}))
			if e != nil {
				t.Fatal(e)
			}
			if f, _, e := configured.Content(ctx, "owner", "audio"); e == nil || f != nil {
				t.Fatal("unconfirmed imported original returned")
			}
			if opened != nil {
				if _, e = opened.Stat(); e == nil {
					t.Fatal("failed FD leaked")
				}
			}
		})
	}
}
