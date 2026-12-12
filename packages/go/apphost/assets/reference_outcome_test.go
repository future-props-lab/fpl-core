package assets

import (
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestReferencePreparationRequiresEachWrite(t *testing.T) {
	for _, target := range []string{
		"INSERT ON asset_reference_sets", "UPDATE OF revision ON asset_reference_sets",
		"INSERT ON asset_reference_intents", "INSERT ON asset_prepared_pins",
	} {
		t.Run(target, func(t *testing.T) {
			s, db, _ := assetFixture(t)
			ctx := t.Context()
			// An empty new project has no pin row that could catch a missing intent via its foreign key.
			input := change("create", -1)
			if target == "INSERT ON asset_prepared_pins" {
				input.Assets = []string{"audio"}
			}
			if _, err := db.Exec("CREATE TRIGGER ignore_prepare BEFORE " + target + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			var problem *fault.Error
			if _, err := s.PrepareLibraryReferences(ctx, "owner", "presentation", input); !errors.As(err, &problem) || problem.Status != 503 || problem.Code != "retention_unconfirmed" {
				t.Fatal("missing preparation record should be unconfirmed", err)
			}
			if count(t, db, "SELECT count(*) FROM asset_reference_sets") != 0 || count(t, db, "SELECT count(*) FROM asset_reference_intents") != 0 {
				t.Fatal("partial preparation persisted")
			}
			if _, err := db.Exec("DROP TRIGGER ignore_prepare"); err != nil {
				t.Fatal(err)
			}
			p, err := s.PrepareLibraryReferences(ctx, "owner", "presentation", input)
			if err != nil || p.State != "prepared" || p.Revision != 1 || count(t, db, "SELECT count(*) FROM asset_prepared_pins") != len(input.Assets) {
				t.Fatal("retry failed", err)
			}
		})
	}
}

func TestReferenceOutcomeRequiresPinsRevisionAndReceipt(t *testing.T) {
	for _, tc := range []struct{ target, state string }{
		{"INSERT ON asset_reference_pins", "committed"},
		{"UPDATE OF resource_revision ON asset_reference_sets", "committed"},
		{"UPDATE OF committed_result ON asset_reference_intents", "committed"},
		{"UPDATE OF revision ON asset_reference_sets", "aborted"},
		{"UPDATE OF aborted_result ON asset_reference_intents", "aborted"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			s, db, _ := assetFixture(t)
			ctx := t.Context()
			p, err := s.PrepareLibraryReferences(ctx, "owner", "annotation", change("create", -1, "audio"))
			if err != nil {
				t.Fatal(err)
			}
			settle := func() (ReferenceReceipt, error) {
				if tc.state == "aborted" {
					return s.AbortReferences(ctx, "owner", "annotation", p.IntentID)
				}
				return s.CommitReferences(ctx, "owner", "annotation", p.IntentID, 0, false)
			}
			if _, err := db.Exec("CREATE TRIGGER ignore_outcome BEFORE " + tc.target + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			var problem *fault.Error
			if _, err := settle(); !errors.As(err, &problem) || problem.Status != 503 || problem.Code != "retention_unconfirmed" {
				t.Fatal("missing outcome should be unconfirmed", err)
			}
			if count(t, db, "SELECT count(*) FROM asset_reference_sets WHERE resource_revision=-1 AND revision=1") != 1 ||
				count(t, db, "SELECT count(*) FROM asset_reference_intents WHERE state='prepared'") != 1 ||
				count(t, db, "SELECT count(*) FROM asset_prepared_pins") != 1 ||
				count(t, db, "SELECT count(*) FROM asset_reference_pins") != 0 {
				t.Fatal("incomplete outcome did not roll back")
			}
			if _, err := db.Exec("DROP TRIGGER ignore_outcome"); err != nil {
				t.Fatal(err)
			}
			first, err := settle()
			if err != nil || first.State != tc.state || first.Revision != 2 {
				t.Fatal("retry failed", err)
			}
			again, err := settle()
			if err != nil || again.State != first.State || again.Revision != first.Revision {
				t.Fatal("retry did not replay original outcome", err)
			}
		})
	}
}
