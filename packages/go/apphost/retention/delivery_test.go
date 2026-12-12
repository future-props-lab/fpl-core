package retention

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestDeliverySelectionKeepsOwnerResourceAndRevisionIsolated(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// The journal fixture allows overlapping pending decisions so each
	// column of the delivery filter can be checked independently.
	book := func(owner, id, resource string, revision int64, deleted bool) Prepared {
		t.Helper()
		change := request(id)
		change.ResourceID = resource
		change.Expected = revision - 1
		change.Assets = []string{}
		p, err := s.Prepare(ctx, owner, change)
		if err != nil {
			t.Fatal(err)
		}
		if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return s.Record(ctx, tx, p, revision, deleted) }); err != nil {
			t.Fatal(err)
		}
		return p
	}
	create := book("owner", "create", "A", 0, false)
	other := book("other", "another", "A", 0, false)
	book("owner", "later", "B", 1, false)
	book("owner", "edit", "A", 1, false)
	book("owner", "deleted", "C", 1, true)
	remove := book("owner", "remove", "A", 1, true)
	book("other", "removed-other", "A", 1, true)
	book("owner", "different-version", "A", 2, true)
	var problem *fault.Error
	err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		for _, c := range []struct {
			resource, kind string
			wait           bool
		}{{"A", "project", true}, {"A", "unrelated", false}, {"B", "project", false}, {"C", "project", false}} {
			err := s.CheckInitialDelivery(ctx, tx, "owner", c.resource, c.kind)
			if c.wait {
				if !errors.As(err, &problem) || problem.Status != 503 || problem.Code != "retention_unconfirmed" {
					t.Fatalf("wrong readiness for %+v: %v", c, err)
				}
			} else if err != nil {
				t.Fatalf("unrelated blocked %+v: %v", c, err)
			}
		}
		return nil
	})
	if err != nil || refs.commitCalls != 0 {
		t.Fatal("readiness emitted a decision", err)
	}
	if err := s.CheckDelivery(ctx, db, "owner", "B", 1, "project"); !errors.As(err, &problem) || problem.Status != 503 {
		t.Fatal("pending edit was reported as delivered", err)
	}
	for _, revision := range []int64{0, 2} {
		if err := s.CheckDelivery(ctx, db, "owner", "B", revision, "project"); err != nil {
			t.Fatal("unrelated edit blocked a different revision", revision, err)
		}
	}
	if err := s.CheckDelivery(ctx, db, "owner", "C", 1, "project"); err != nil {
		t.Fatal("removal blocked a non-deletion receipt", err)
	}
	if err := s.DeliverRemoval(ctx, "owner", "unrelated", "A", 1); err != nil || refs.commitCalls != 0 {
		t.Fatal("unrelated resource kind delivered", err)
	}
	for range 2 {
		if err := s.DeliverRemoval(ctx, "owner", "project", "A", 1); err != nil {
			t.Fatal(err)
		}
	}
	if refs.commitCalls != 1 || state(t, db, remove.RequestID) != "delivered" || state(t, db, create.RequestID) != "commit" {
		t.Fatal("expected a single removal without initial delivery", refs.commitCalls)
	}
	if err := s.DeliverInitial(ctx, create.Owner, "unrelated", "A"); err != nil || refs.commitCalls != 1 {
		t.Fatal("unrelated kind advanced creation", err)
	}
	for range 2 {
		if err := s.DeliverInitial(ctx, create.Owner, "project", "A"); err != nil {
			t.Fatal(err)
		}
	}
	if refs.commitCalls != 2 || state(t, db, create.RequestID) != "delivered" || state(t, db, "edit") != "commit" {
		t.Fatal("expected only the initial creation", refs.commitCalls)
	}
	if err := s.CheckInitialDelivery(ctx, db, create.Owner, "A", "project"); err != nil {
		t.Fatal("pending creation of another owner blocked confirmed creation", err)
	}
	if err := s.CheckInitialDelivery(ctx, db, other.Owner, "A", "project"); !errors.As(err, &problem) || problem.Status != 503 {
		t.Fatal("other owner should still be pending", err)
	}
	if err := s.ResumePending(ctx); err != nil || refs.logicalCommits != 8 {
		t.Fatal("resume", refs.logicalCommits, err)
	}
	if err := s.CheckDelivery(ctx, db, "owner", "B", 1, "project"); err != nil {
		t.Fatal("confirmed edit still blocked", err)
	}
}
