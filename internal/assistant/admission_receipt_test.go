package assistant

import (
	"context"
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestAdmissionUncertainCommitRequiresIndependentDurableOwnership(t *testing.T) {
	s, r, _ := fixture(t)
	ctx := context.Background()
	c, _ := r.Create(ctx)
	o := admit(t, r, c, "boot")
	lost := &sqlite.CommitError{Cause: errors.New("synthetic acknowledgement loss")}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	detail, ok := o.reconcileAdmission(cancelled, lost)
	if !ok || len(detail.Run) == 0 {
		t.Fatal("known durable admission lost its recovery path")
	}
	if _, ok = o.reconcileAdmission(ctx, errors.New("ordinary rejected mutation")); ok {
		t.Fatal("ordinary failure treated as confirmed admission")
	}
	forged := o
	forged.token = "uncommitted-token"
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE amadeus_go_run_ownership SET lease_digest=? WHERE run_id=?`, leaseDigest(forged.token), o.id); err != nil {
		t.Fatal(err)
	}
	if _, ok = forged.reconcileAdmission(ctx, lost); ok {
		t.Fatal("uncommitted ownership was mistaken for a durable receipt")
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err = o.Finish(ctx, "completed", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok = o.reconcileAdmission(ctx, lost); ok {
		t.Fatal("terminal lease was revived after lost acknowledgement")
	}
}
