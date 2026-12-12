package retention

import (
	"database/sql"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestSourceRequiresPreparationMarkers(t *testing.T) {
	for _, event := range []string{"INSERT", "UPDATE"} {
		t.Run(event, func(t *testing.T) {
			s, db, refs := sourceFixture(t)
			ctx := t.Context()
			if _, err := db.Exec("CREATE TRIGGER ignore_prepare BEFORE " + event + " ON annotation_reference_mutations BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Prepare(ctx, "owner", request("create")); err == nil {
				t.Fatal("missing source marker accepted")
			}
			if event == "INSERT" && len(refs.prepared) != 0 {
				t.Fatal("asked Assets to pin a change the source cannot recover")
			}
			if _, err := db.Exec("DROP TRIGGER ignore_prepare"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Prepare(ctx, "owner", request("create")); err != nil || state(t, db, "create") != "prepared" || len(refs.prepared) != 1 {
				t.Fatal("retry failed", err)
			}
		})
	}
}

func TestSourceRetriesOnlyDeliveryAfterIgnoredAcknowledgement(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := t.Context()
	p, err := s.Prepare(ctx, "owner", request("create"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return s.Record(ctx, tx, p, 0, false) }); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TRIGGER ignore_delivery BEFORE UPDATE ON annotation_reference_mutations WHEN NEW.state='delivered' BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.Deliver(ctx, "owner", p.RequestID); err == nil || state(t, db, p.RequestID) != "commit" {
		t.Fatal("missing delivery acknowledgement accepted", err)
	}
	if _, err := db.Exec("DROP TRIGGER ignore_delivery"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumePending(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Deliver(ctx, "owner", p.RequestID); err != nil {
		t.Fatal(err)
	}
	if state(t, db, p.RequestID) != "delivered" || refs.logicalCommits != 1 || refs.commitCalls != 2 || len(refs.aborted) != 0 {
		t.Fatal("recovery changed the committed decision")
	}
}

func TestSourceAbortChecksOutstandingMarkers(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := t.Context()
	if err := s.AbortAfterRollback(ctx, Prepared{Owner: "owner", RequestID: "missing"}); err != nil {
		t.Fatal("missing attempt should be a no-op", err)
	}
	p, err := s.Prepare(ctx, "owner", request("create"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TRIGGER ignore_abort BEFORE UPDATE ON annotation_reference_mutations WHEN NEW.state='abort' BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.AbortAfterRollback(ctx, p); err == nil || state(t, db, p.RequestID) != "prepared" {
		t.Fatal("missing abort marker accepted", err)
	}
	if _, err := db.Exec("DROP TRIGGER ignore_abort"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.AbortAfterRollback(ctx, p); err != nil {
			t.Fatal(err)
		}
		if err := s.Deliver(ctx, "owner", p.RequestID); err != nil {
			t.Fatal(err)
		}
	}
	if !refs.aborted[p.IntentID] || state(t, db, p.RequestID) != "delivered" {
		t.Fatal("abort did not settle")
	}
}
