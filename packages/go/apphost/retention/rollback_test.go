package retention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestAbortOnErrorSettlesOnlyFailedSourceTransactions(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled=%v", cancelled), func(t *testing.T) {
			s, db, refs := sourceFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p, err := s.Prepare(ctx, "owner", request("first"))
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("reject write")
			err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
				if _, err := tx.Exec("INSERT INTO business VALUES('project',0)"); err != nil {
					return err
				}
				if err := s.Record(ctx, tx, p, 0, false); err != nil {
					return err
				}
				if cancelled {
					cancel()
					return ctx.Err()
				}
				return failure
			})
			if cancelled {
				failure = context.Canceled
			}
			if !errors.Is(err, failure) {
				t.Fatal("wrong failure", err)
			}
			s.AbortOnError(err, p)
			var n int
			if err := db.QueryRow("SELECT count(*) FROM business").Scan(&n); err != nil || n != 0 {
				t.Fatal("source not rolled back", n, err)
			}
			if state(t, db, p.RequestID) != "delivered" || !refs.aborted[p.IntentID] || refs.commitCalls != 0 {
				t.Fatal("rollback was not delivered")
			}
		})
	}
}

func TestAbortOnErrorDoesNotDecideUnknownOutcomes(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := t.Context()
	pending, err := s.Prepare(ctx, "owner", request("pending"))
	if err != nil {
		t.Fatal(err)
	}
	committed, err := s.Prepare(ctx, "owner", request("committed"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return s.Record(ctx, tx, committed, 0, false) }); err != nil {
		t.Fatal(err)
	}
	lost := &sqlite.CommitError{Cause: errors.New("lost acknowledgement")}
	for _, cause := range []error{nil, lost, errors.Join(context.Canceled, fmt.Errorf("publish: %w", lost))} {
		s.AbortOnError(cause, pending, committed)
		s.AbortBatchOnError(ctx, cause, []Prepared{pending, committed})
		if state(t, db, pending.RequestID) != "prepared" || state(t, db, committed.RequestID) != "commit" || len(refs.aborted) != 0 || refs.commitCalls != 0 {
			t.Fatal("unexpected settlement for", cause)
		}
	}
	if err := s.ResumePending(ctx); err != nil {
		t.Fatal(err)
	}
	if refs.logicalCommits != 1 || len(refs.aborted) != 0 || state(t, db, pending.RequestID) != "prepared" {
		t.Fatal("recovery changed uncertain preparation")
	}
}

func TestBatchCleanupHonorsBudgetAndPendingCommits(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := t.Context()
	committed, err := s.Prepare(ctx, "owner", request("committed"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return s.Record(ctx, tx, committed, 0, false) }); err != nil {
		t.Fatal(err)
	}
	unused, err := s.Prepare(ctx, "owner", request("unused"))
	if err != nil {
		t.Fatal(err)
	}
	batch := []Prepared{committed, {}, unused}
	expired, cancel := context.WithCancel(ctx)
	cancel()
	s.AbortBatchOnError(expired, context.Canceled, batch)
	if refs.commitCalls != 0 || state(t, db, unused.RequestID) != "prepared" {
		t.Fatal("expired cleanup settled a request")
	}
	s.AbortBatchOnError(ctx, context.Canceled, batch)
	if refs.commitCalls != 0 || state(t, db, committed.RequestID) != "commit" || !refs.aborted[unused.IntentID] {
		t.Fatal("cleanup should deliver only its own abort")
	}
}

func TestAbortOnErrorContinuesAfterOneMarkerFails(t *testing.T) {
	s, db, refs := sourceFixture(t)
	a, err := s.Prepare(t.Context(), "owner", request("first"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Prepare(t.Context(), "owner", request("second"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TRIGGER deny_abort BEFORE UPDATE ON annotation_reference_mutations WHEN OLD.request_id='first' AND NEW.state='abort' BEGIN SELECT RAISE(ABORT,'denied'); END"); err != nil {
		t.Fatal(err)
	}
	s.AbortOnError(errors.New("preflight failed"), a, b)
	if state(t, db, a.RequestID) != "prepared" || refs.aborted[a.IntentID] || state(t, db, b.RequestID) != "delivered" || !refs.aborted[b.IntentID] {
		t.Fatal("incorrect batch cleanup")
	}
}
