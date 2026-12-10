package assets

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOriginalStageDestinationAndMarkerChangesCannotBeAcknowledgedOrDeleted(t *testing.T) {
	for _, mode := range []string{"changed-original", "changed-marker", "replaced-marker", "published-key-alias"} {
		t.Run(mode, func(t *testing.T) {
			store, db, _ := assetFixture(t)
			ctx := context.Background()
			body := []byte("exactly owned original")
			source, hash := originalSource(t, body)
			stage, err := store.PrepareOriginal(ctx, originalRequest(hash, int64(len(body))), source)
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			path, marker := originalPaths(t, stage)
			switch mode {
			case "changed-original":
				changed := append([]byte{}, body...)
				changed[0] = 'X'
				if err = os.WriteFile(path, changed, 0600); err != nil {
					t.Fatal(err)
				}
			case "changed-marker":
				if err = os.WriteFile(marker, []byte(`{"schema_version":99,"unknown":"evidence"}`), 0600); err != nil {
					t.Fatal(err)
				}
			case "replaced-marker":
				if err = os.Rename(marker, marker+".held"); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(marker, stage.marker, 0600); err != nil {
					t.Fatal(err)
				}
			case "published-key-alias":
				record := stage.Record()
				record.ID = "another-published-identity"
				originalRecordInsert(t, db, record)
			}
			if mode == "changed-original" || mode == "published-key-alias" {
				if err = stage.DiscardKnownRollback(ctx); err == nil {
					t.Fatal("changed or published original deleted", mode)
				}
			}
			if mode != "published-key-alias" {
				originalRecordInsert(t, db, stage.Record())
			}
			if err = stage.Committed(ctx); err == nil {
				t.Fatal("unconfirmed original/evidence acknowledged", mode)
			}
			requireOriginalExists(t, path)
			requireOriginalExists(t, marker)
		})
	}
}
func TestOriginalStagePrepareRejectsSymlinkAndRetainsUnknownAfterAncestorSwap(t *testing.T) {
	for _, mode := range []string{"existing-link", "swap-during-copy"} {
		t.Run(mode, func(t *testing.T) {
			store, _, root := assetFixture(t)
			body := []byte("must stay in held scope")
			source, hash := originalSource(t, body)
			request := originalRequest(hash, int64(len(body)))
			scope := filepath.Join(root, "accounts", "owner", "applications", "video-editor", "projects", "project", "assets")
			outside, _ := filepath.EvalSymlinks(t.TempDir())
			os.Chmod(outside, 0700)
			os.WriteFile(filepath.Join(outside, "keep"), []byte("external"), 0600)
			var ctx context.Context = context.Background()
			swapped := false
			if mode == "existing-link" {
				if err := os.MkdirAll(filepath.Dir(scope), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, scope); err != nil {
					t.Fatal(err)
				}
			} else {
				ctx = &originalHookContext{Context: ctx, root: root, hook: func() {
					swapped = true
					if err := os.Rename(scope, scope+"-held"); err != nil {
						t.Error(err)
					}
					if err := os.Symlink(outside, scope); err != nil {
						t.Error(err)
					}
				}}
			}
			if prepared, err := store.PrepareOriginal(ctx, request, source); err == nil || prepared != nil {
				if prepared != nil {
					prepared.Close()
				}
				t.Fatal("symlink ancestry accepted", err)
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 1 || entries[0].Name() != "keep" {
				t.Fatal("preparation wrote through an ancestor link", entries, err)
			}
			if mode == "swap-during-copy" {
				if !swapped {
					t.Fatal("ancestor-swap injection did not run")
				}
				held, err := os.ReadDir(scope + "-held")
				if err != nil || len(held) != 1 {
					t.Fatal("unknown original was discarded", held, err)
				}
				markers, err := os.ReadDir(filepath.Join(root, originalStageDirectory))
				if err != nil || len(markers) != 1 {
					t.Fatal("unknown stage evidence discarded", markers, err)
				}
			}
		})
	}
}
func TestOriginalStageCancellationAfterMarkerReclaimsOnlyKnownTemporaryWork(t *testing.T) {
	store, _, root := assetFixture(t)
	body := []byte("canceled before original publication")
	source, hash := originalSource(t, body)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	injected := false
	ctx := &originalHookContext{Context: base, root: root, hook: func() { injected = true; cancel() }}
	started := time.Now()
	stage, err := store.PrepareOriginal(ctx, originalRequest(hash, int64(len(body))), source)
	if !errors.Is(err, context.Canceled) || stage != nil || !injected {
		t.Fatal("cancel did not stop original publication", stage, err, injected)
	}
	if time.Since(started) > 4*time.Second {
		t.Fatal("canceled cleanup was unbounded")
	}
	if _, err = source.Stat(); err != nil {
		t.Fatal("caller source descriptor was closed", err)
	}
	markers, err := os.ReadDir(filepath.Join(root, originalStageDirectory))
	if err != nil || len(markers) != 0 {
		t.Fatal("known canceled prepublication work left prepared evidence", markers, err)
	}
	scope := filepath.Join(root, "accounts", "owner", "applications", "video-editor", "projects", "project", "assets")
	files, err := os.ReadDir(scope)
	if err != nil || len(files) != 0 {
		t.Fatal("known canceled temp/original leaked", files, err)
	}
}

func TestOriginalStageUnknownMarkerNeverAuthorizesOriginalDeletion(t *testing.T) {
	for _, mode := range []string{"changed", "replaced", "missing"} {
		t.Run(mode, func(t *testing.T) {
			store, _, _ := assetFixture(t)
			ctx := context.Background()
			body := []byte("retain bytes with unknown stage evidence")
			source, hash := originalSource(t, body)
			stage, err := store.PrepareOriginal(ctx, originalRequest(hash, int64(len(body))), source)
			if err != nil {
				t.Fatal(err)
			}
			defer stage.Close()
			path, marker := originalPaths(t, stage)
			switch mode {
			case "changed":
				err = os.WriteFile(marker, []byte(`{"schema_version":99,"state":"unknown"}`), 0600)
			case "replaced":
				err = os.Rename(marker, marker+".held")
				if err == nil {
					err = os.WriteFile(marker, stage.marker, 0600)
				}
			case "missing":
				err = os.Remove(marker)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = stage.DiscardKnownRollback(ctx); err == nil {
				t.Fatal("unknown evidence permitted cleanup", mode)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != string(body) {
				t.Fatal("original deleted before stage evidence was validated", mode, err)
			}
		})
	}
}

func TestOriginalStageAlreadyAbsentRollbackIsIdempotentWithoutExecution(t *testing.T) {
	store, _, _ := assetFixture(t)
	ctx := context.Background()
	body := []byte("already cleaned after a lost cleanup acknowledgement")
	source, hash := originalSource(t, body)
	stage, err := store.PrepareOriginal(ctx, originalRequest(hash, int64(len(body))), source)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	path, marker := originalPaths(t, stage)
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err = stage.DiscardKnownRollback(ctx); err != nil {
		t.Fatal("already absent known rollback not reconciled", err)
	}
	if err = stage.DiscardKnownRollback(ctx); err != nil {
		t.Fatal("repeated cleanup not idempotent", err)
	}
}
