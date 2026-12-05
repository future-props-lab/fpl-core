package retention

import (
	"context"
	"database/sql"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestExplicitRetryAdvancesOnlyAfterDeliveredSourceAbort(t *testing.T) {
	ctx := context.Background()
	source, db, refs := sourceFixture(t)
	change := request("stable-input")
	refs.losePrepare = true
	if _, err := source.PrepareAttempt(ctx, "owner", change); err == nil {
		t.Fatal("lost prepare acknowledgement hidden")
	}
	if state(t, db, change.RequestID) != "preparing" || len(refs.prepared) != 1 {
		t.Fatal("unknown preparation was replayed")
	}
	first, err := source.PrepareAttempt(ctx, "owner", change)
	if err != nil || first.RequestID != change.RequestID || len(refs.prepared) != 1 {
		t.Fatal("unknown preparation did not reconcile original receipt", first, err)
	}
	same, err := source.PrepareAttempt(ctx, "owner", change)
	if err != nil || same.IntentID != first.IntentID || len(refs.prepared) != 1 {
		t.Fatal("prepared request advanced before a source outcome", same, err)
	}
	if err := source.AbortAfterRollback(ctx, first); err != nil {
		t.Fatal(err)
	}
	next, err := source.PrepareAttempt(ctx, "owner", change)
	if err != nil || next.RequestID == first.RequestID || len(refs.prepared) != 2 || !refs.aborted[first.IntentID] {
		t.Fatal("known rollback did not settle before a distinct attempt", next, err)
	}
	if state(t, db, first.RequestID) != "delivered" || change.RequestID != "stable-input" {
		t.Fatal("changed original request or rewrote its terminal outcome")
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO business VALUES('project',0)"); err != nil {
			return err
		}
		return source.Record(ctx, tx, next, 0, false)
	}); err != nil {
		t.Fatal(err)
	}
	refs.loseCommit = true
	if err := source.Deliver(ctx, "owner", next.RequestID); err == nil {
		t.Fatal("lost completion acknowledgement hidden")
	}
	if _, err := source.PrepareAttempt(ctx, "owner", change); err == nil || len(refs.prepared) != 2 || refs.logicalCommits != 1 {
		t.Fatal("known source commit advanced as a new attempt", err)
	}
	if err := source.Deliver(ctx, "owner", next.RequestID); err != nil {
		t.Fatal(err)
	}
	if _, err := source.PrepareAttempt(ctx, "owner", change); err == nil || len(refs.prepared) != 2 || refs.logicalCommits != 1 {
		t.Fatal("delivered commit advanced as a new attempt", err)
	}
}
func TestRetryCannotChangeAbortedInputOrInferAbortFromUnknownReceipt(t *testing.T) {
	ctx := context.Background()
	source, db, refs := sourceFixture(t)
	change := request("immutable-input")
	prepared, err := source.PrepareAttempt(ctx, "owner", change)
	if err != nil {
		t.Fatal(err)
	}
	if err := source.AbortAfterRollback(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	if err := source.Deliver(ctx, "owner", prepared.RequestID); err != nil {
		t.Fatal(err)
	}
	changed := change
	changed.Assets = []string{"different"}
	if _, err := source.PrepareAttempt(ctx, "owner", changed); err == nil || len(refs.prepared) != 1 {
		t.Fatal("aborted request accepted different input", err)
	}
	if _, err := db.Exec(`UPDATE annotation_reference_mutations SET delivered_result='{"state":"unknown"}' WHERE request_id=?`, change.RequestID); err != nil {
		t.Fatal(err)
	}
	if _, err := source.PrepareAttempt(ctx, "owner", change); err == nil || len(refs.prepared) != 1 {
		t.Fatal("unknown delivered receipt treated as abort", err)
	}
}

func TestAttemptUsesDeclaredProviderPolicyForSelectedReferences(t *testing.T) {
	_, db, refs := sourceFixture(t)
	source, err := NewWithPolicy(db, refs, "annotation_reference_mutations", "selected", metadataPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	p, receipt := metadataPreparation()
	refs.prepared["owner:"+p.Change.RequestID] = receipt
	prepared, err := source.PrepareAttempt(context.Background(), "owner", p.Change)
	if err != nil || prepared.Metadata == nil || len(*prepared.Metadata) != 1 || prepared.UnavailableAssets[0] != "missing" {
		t.Fatal("attempt bypassed declared selected-reference policy", prepared, err)
	}
}
