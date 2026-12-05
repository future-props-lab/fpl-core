package assets

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type originalSelectedPolicy struct {
	selectedProjectPolicy
	check func(context.Context, ReferenceChange, Asset) error
}

func (p originalSelectedPolicy) ValidateSelectedAsset(ctx context.Context, f ReferenceFacts, c ReferenceChange, a Asset) error {
	if err := p.selectedProjectPolicy.ValidateSelectedAsset(ctx, f, c, a); err != nil {
		return err
	}
	if p.check != nil {
		return p.check(ctx, c, a)
	}
	return nil
}
func selectedOriginalFixture(t *testing.T, policy ReferencePolicy) (*Store, *sql.DB, string) {
	t.Helper()
	_, db, root := assetFixture(t)
	s, err := New(context.Background(), db, root, PolicyDeclaration{Service: "owned-provider", Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"audio", "private"} {
		a, err := s.Describe(context.Background(), "owner", id)
		if err != nil {
			t.Fatal(err)
		}
		path, err := s.candidate(a)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`INSERT INTO asset_visual_project_links(id,owner_user_id,project_id,asset_id,display_name,revision,created_at,updated_at) VALUES('current','owner','project','audio','Linked',0,'2026-01-01','2026-01-01')`)
	if err != nil {
		t.Fatal(err)
	}
	return s, db, root
}
func TestSelectedOriginalReadsCurrentOwnedOrLinkedFilesWithoutCreatingPins(t *testing.T) {
	s, db, _ := selectedOriginalFixture(t, originalSelectedPolicy{})
	ctx := context.Background()
	change := selectedChange("read-original", -1, []string{"private", "audio"}, []string{"private", "audio"}, nil)
	for _, id := range []string{"private", "audio"} {
		description, err := s.DescribeSelectedOriginal(ctx, "owner", "owned-provider", change, id)
		if err != nil || description.ID != id {
			t.Fatal(description, err)
		}
		file, actual, err := s.ContentSelectedOriginal(ctx, "owner", "owned-provider", change, id)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(file)
		file.Close()
		if err != nil || string(body) != "abc" || actual != description {
			t.Fatal(actual, err)
		}
		raw, _ := json.Marshal(actual)
		if strings.Contains(string(raw), "storage_key") || strings.Contains(string(raw), "owner_user_id") {
			t.Fatal("private original placement leaked")
		}
	}
	for _, table := range []string{"asset_reference_sets", "asset_reference_intents", "asset_prepared_pins", "asset_reference_pins"} {
		if count(t, db, "SELECT count(*) FROM "+table) != 0 {
			t.Fatal("readonly scope created evidence", table)
		}
	}
}
func TestSelectedOriginalRejectsUnregisteredCarriedMissingMetadataAndForeignScope(t *testing.T) {
	s, db, _ := selectedOriginalFixture(t, originalSelectedPolicy{})
	ctx := context.Background()
	base := selectedChange("read-original", -1, []string{"audio"}, []string{"audio"}, nil)
	cases := []struct {
		owner, service, id string
		change             ReferenceChange
	}{
		{"owner", "unknown-provider", "audio", base},
		{"other-owner", "owned-provider", "audio", base},
		{"owner", "owned-provider", "private", base},
		{"owner", "owned-provider", "foreign", selectedChange("other", -1, []string{"foreign"}, []string{"foreign"}, nil)},
		{"owner", "owned-provider", "audio", selectedChange("carry", -1, []string{"audio"}, []string{"audio"}, []string{"audio"})},
		{"owner", "owned-provider", "audio", selectedChange("no-metadata", -1, []string{"audio"}, []string{}, nil)},
	}
	wrongProject := base
	wrongProject.ResourceID = "other-project"
	cases = append(cases, struct {
		owner, service, id string
		change             ReferenceChange
	}{"owner", "owned-provider", "audio", wrongProject})
	for _, entry := range cases {
		if _, err := s.DescribeSelectedOriginal(ctx, entry.owner, entry.service, entry.change, entry.id); err == nil {
			t.Fatal("scope granted", entry)
		}
		if file, _, err := s.ContentSelectedOriginal(ctx, entry.owner, entry.service, entry.change, entry.id); err == nil || file != nil {
			if file != nil {
				file.Close()
			}
			t.Fatal("content scope granted", entry, err)
		}
	}
	if _, err := db.Exec(`DELETE FROM asset_visual_project_links WHERE asset_id='audio'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM visual_assets WHERE id='audio'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DescribeSelectedOriginal(ctx, "owner", "owned-provider", base, "audio"); err == nil {
		t.Fatal("deleted original read")
	}
}
func TestSelectedOriginalHistoricalPinNeverGrantsFreshScope(t *testing.T) {
	s, db, _ := selectedOriginalFixture(t, originalSelectedPolicy{})
	ctx := context.Background()
	change := selectedChange("pin-history", -1, []string{"audio"}, []string{"audio"}, nil)
	receipt, err := s.PrepareLibraryReferences(ctx, "owner", "owned-provider", change)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "owned-provider", receipt.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM asset_visual_project_links WHERE id='current'`); err != nil {
		t.Fatal(err)
	}
	if count(t, db, `SELECT count(*) FROM asset_reference_pins WHERE asset_id='audio'`) != 1 {
		t.Fatal("missing actual history pin")
	}
	change.RequestID = "read-unlinked"
	change.Expected = 0
	if _, err := s.DescribeSelectedOriginal(ctx, "owner", "owned-provider", change, "audio"); err == nil {
		t.Fatal("historical pin became fresh read permission")
	}
	if file, _, err := s.ContentSelectedOriginal(ctx, "owner", "owned-provider", change, "audio"); err == nil || file != nil {
		if file != nil {
			file.Close()
		}
		t.Fatal("unlinked history original read")
	}
}
func TestSelectedOriginalContentRechecksPolicyAndFileVersion(t *testing.T) {
	for _, fault := range []string{"policy", "file", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls atomic.Int64
			var originalPath string
			policy := originalSelectedPolicy{check: func(_ context.Context, _ ReferenceChange, _ Asset) error {
				if calls.Add(1) != 2 {
					return nil
				}
				switch fault {
				case "policy":
					return errors.New("scope changed before returning FD")
				case "file":
					return os.WriteFile(originalPath, []byte("xyz"), 0600)
				case "cancel":
					cancel()
				}
				return nil
			}}
			s, _, _ := selectedOriginalFixture(t, policy)
			a, err := s.Describe(ctx, "owner", "audio")
			if err != nil {
				t.Fatal(err)
			}
			originalPath, err = s.candidate(a)
			if err != nil {
				t.Fatal(err)
			}
			change := selectedChange("content-race", -1, []string{"audio"}, []string{"audio"}, nil)
			file, metadata, err := s.ContentSelectedOriginal(ctx, "owner", "owned-provider", change, "audio")
			if err == nil || file != nil || metadata != (Description{}) {
				if file != nil {
					file.Close()
				}
				t.Fatal("changed/cancelled read exposed descriptor", metadata, err)
			}
		})
	}
}
func TestSelectedOriginalConcurrentReadAndUnlinkNeverCreatesWriteReceipts(t *testing.T) {
	s, db, _ := selectedOriginalFixture(t, originalSelectedPolicy{})
	ctx := context.Background()
	change := selectedChange("parallel", -1, []string{"audio"}, []string{"audio"}, nil)
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			file, _, err := s.ContentSelectedOriginal(ctx, "owner", "owned-provider", change, "audio")
			if err == nil {
				if file == nil {
					t.Error("missing FD")
				} else {
					file.Close()
				}
			} else if file != nil {
				file.Close()
				t.Error("failed read leaked FD")
			}
		})
	}
	group.Go(func() {
		if _, err := db.Exec(`DELETE FROM asset_visual_project_links WHERE id='current'`); err != nil {
			t.Error(err)
		}
	})
	group.Wait()
	if _, err := s.DescribeSelectedOriginal(ctx, "owner", "owned-provider", change, "audio"); err == nil {
		t.Fatal("unlink was not authoritative")
	}
	if count(t, db, `SELECT count(*) FROM asset_reference_sets`)+count(t, db, `SELECT count(*) FROM asset_reference_intents`) != 0 {
		t.Fatal("read race mutated ledgers")
	}
}

// Embedding the public base interface does not also declare selected scope.
type originalReferenceOnly struct{ ReferencePolicy }

func TestSelectedOriginalRequiresExplicitSelectedPolicyDeclaration(t *testing.T) {
	_, db, root := assetFixture(t)
	s, err := New(context.Background(), db, root, PolicyDeclaration{Service: "base-only", Policy: originalReferenceOnly{selectedProjectPolicy{}}})
	if err != nil {
		t.Fatal(err)
	}
	c := selectedChange("base-read", -1, []string{"private"}, []string{"private"}, nil)
	if _, err := s.DescribeSelectedOriginal(context.Background(), "owner", "base-only", c, "private"); err == nil {
		t.Fatal("base policy implicitly granted selected original reads")
	}
}
