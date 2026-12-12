package retention

import (
	"database/sql"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestPrepareNewOwnsOnlyItsFreshRequest(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := t.Context()
	stable, err := s.Prepare(ctx, "owner", request("reserved"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareNew(ctx, "owner", stable.Change); err == nil {
		t.Fatal("new preparation accepted a caller-owned identity")
	}
	refs.losePrepare = true
	if _, err := s.PrepareNew(ctx, "owner", request("")); err == nil {
		t.Fatal("lost preparation acknowledgement reported success")
	}
	var failed string
	if err := db.QueryRow("SELECT request_id FROM annotation_reference_mutations WHERE request_id <> 'reserved'").Scan(&failed); err != nil {
		t.Fatal(err)
	}
	if failed == "" || state(t, db, failed) != "delivered" || !refs.aborted["intent-"+failed] {
		t.Fatal("lost acknowledgement left an unowned preparation", failed)
	}
	next, err := s.PrepareNew(ctx, "owner", request(""))
	if err != nil || next.RequestID == failed || next.IntentID == "" || state(t, db, next.RequestID) != "prepared" {
		t.Fatal("next operation did not get its own preparation", err)
	}
	s.AbortUnused(next)
	if state(t, db, next.RequestID) != "delivered" || state(t, db, stable.RequestID) != "prepared" || refs.aborted[stable.IntentID] {
		t.Fatal("cleanup affected the stable request")
	}
}

func TestAbortUnusedCannotDispatchACommit(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := t.Context()
	committed, err := s.PrepareNew(ctx, "owner", request(""))
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return s.Record(ctx, tx, committed, 0, false) }); err != nil {
		t.Fatal(err)
	}
	other, err := s.PrepareNew(ctx, "owner", request(""))
	if err != nil {
		t.Fatal(err)
	}
	stale := other
	stale.Digest = "wrong digest"
	s.AbortUnused(committed, stale)
	if refs.commitCalls != 0 || len(refs.aborted) != 0 || state(t, db, committed.RequestID) != "commit" || state(t, db, other.RequestID) != "prepared" {
		t.Fatal("stale cleanup changed a different or already committed outcome")
	}
	if err := s.ResumePending(ctx); err != nil || refs.logicalCommits != 1 {
		t.Fatal("original decision was not recoverable", err)
	}
}
