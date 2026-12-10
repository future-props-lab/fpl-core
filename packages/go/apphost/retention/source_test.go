package retention

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type fixtureReferences struct {
	prepared                    map[string]assets.ReferenceReceipt
	committed                   map[string]assets.ReferenceReceipt
	aborted                     map[string]bool
	losePrepare, loseCommit     bool
	logicalCommits, commitCalls int
}

func (f *fixtureReferences) PrepareLibraryReferences(_ context.Context, owner, service string, c assets.ReferenceChange) (assets.ReferenceReceipt, error) {
	key := owner + ":" + c.RequestID
	if prior, ok := f.prepared[key]; ok {
		return prior, nil
	}
	r := assets.ReferenceReceipt{IntentID: "intent-" + c.RequestID, State: "prepared", Revision: 1}
	f.prepared[key] = r
	if f.losePrepare {
		f.losePrepare = false
		return assets.ReferenceReceipt{}, errors.New("lost preparation acknowledgement")
	}
	return r, nil
}
func (f *fixtureReferences) PreparedReference(_ context.Context, owner, service string, c assets.ReferenceChange) (*assets.ReferenceReceipt, error) {
	if r, ok := f.prepared[owner+":"+c.RequestID]; ok {
		return &r, nil
	}
	return nil, nil
}
func (f *fixtureReferences) CommitReferences(_ context.Context, owner, service, id string, revision int64, deleted bool) (assets.ReferenceReceipt, error) {
	f.commitCalls++
	if prior, ok := f.committed[id]; ok {
		return prior, nil
	}
	r := assets.ReferenceReceipt{IntentID: id, State: "committed", Revision: 2, ResourceRevision: &revision}
	f.committed[id] = r
	f.logicalCommits++
	if f.loseCommit {
		f.loseCommit = false
		return assets.ReferenceReceipt{}, errors.New("lost committed acknowledgement")
	}
	return r, nil
}
func (f *fixtureReferences) AbortReferences(_ context.Context, owner, service, id string) (assets.ReferenceReceipt, error) {
	if _, ok := f.committed[id]; ok {
		return assets.ReferenceReceipt{}, errors.New("committed mutation cannot abort")
	}
	f.aborted[id] = true
	return assets.ReferenceReceipt{IntentID: id, State: "aborted", Revision: 2}, nil
}
func sourceFixture(t *testing.T) (*Source, *sql.DB, *fixtureReferences) {
	t.Helper()
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.ExecContext(ctx, `CREATE TABLE annotation_reference_mutations(owner_user_id TEXT NOT NULL,request_id TEXT NOT NULL,change_sha256 TEXT NOT NULL,"change" JSON NOT NULL,authority TEXT NOT NULL,state TEXT NOT NULL,asset_intent_id TEXT,resource_revision INTEGER,deleted BOOLEAN NOT NULL,delivered_result JSON,created_at DATETIME NOT NULL,updated_at DATETIME NOT NULL,PRIMARY KEY(owner_user_id,request_id));CREATE TABLE business(id TEXT PRIMARY KEY,revision INTEGER NOT NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	refs := &fixtureReferences{prepared: map[string]assets.ReferenceReceipt{}, committed: map[string]assets.ReferenceReceipt{}, aborted: map[string]bool{}}
	s, err := New(db, refs, "annotation_reference_mutations", "annotation")
	if err != nil {
		t.Fatal(err)
	}
	return s, db, refs
}
func request(id string) assets.ReferenceChange {
	return assets.ReferenceChange{RequestID: id, ResourceID: "project", Kind: "project", Expected: -1, Assets: []string{"audio"}}
}
func state(t *testing.T, db *sql.DB, request string) string {
	t.Helper()
	var result string
	if err := db.QueryRow("SELECT state FROM annotation_reference_mutations WHERE owner_user_id='owner' AND request_id=?", request).Scan(&result); err != nil {
		t.Fatal(err)
	}
	return result
}
func TestSourceCommitAndLostAssetAcknowledgementRecoverWithoutAbort(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := context.Background()
	p, err := s.Prepare(ctx, "owner", request("create"))
	if err != nil {
		t.Fatal(err)
	}
	err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO business VALUES('project',0)"); err != nil {
			return err
		}
		return s.Record(ctx, tx, p, 0, false)
	})
	if err != nil {
		t.Fatal(err)
	}
	refs.loseCommit = true
	if err := s.Deliver(ctx, "owner", "create"); err == nil {
		t.Fatal("lost acknowledgement reported as delivered")
	}
	if state(t, db, "create") != "commit" || len(refs.aborted) != 0 {
		t.Fatal("uncertain delivery falsely released source protection")
	}
	restarted, err := New(db, refs, "annotation_reference_mutations", "annotation")
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.RecoverExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	if err := restarted.ResumePending(ctx); err != nil {
		t.Fatal(err)
	}
	if state(t, db, "create") != "delivered" || refs.logicalCommits != 1 || refs.commitCalls != 2 || len(refs.aborted) != 0 {
		t.Fatal("restart did not reconcile original committed outcome")
	}
}
func TestBusinessRollbackAndOutcomeMarkerAreAtomic(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := context.Background()
	p, err := s.Prepare(ctx, "owner", request("rollback"))
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("business transaction rejected")
	err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO business VALUES('project',0)"); err != nil {
			return err
		}
		if err := s.Record(ctx, tx, p, 0, false); err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) || state(t, db, "rollback") != "prepared" {
		t.Fatal("source outcome escaped rollback", err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM business").Scan(&n); err != nil || n != 0 {
		t.Fatal("business mutation committed without outcome marker", err)
	}
	if err := s.AbortAfterRollback(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.Deliver(ctx, "owner", "rollback"); err != nil {
		t.Fatal(err)
	}
	if state(t, db, "rollback") != "delivered" || !refs.aborted[p.IntentID] || refs.logicalCommits != 0 {
		t.Fatal("confirmed rollback was not delivered as abort")
	}
}
func TestLostPreparationReceiptIsLookedUpAfterExclusiveRecovery(t *testing.T) {
	s, db, refs := sourceFixture(t)
	ctx := context.Background()
	refs.losePrepare = true
	p, err := s.Prepare(ctx, "owner", request("prepare"))
	if err == nil || p.Owner != "owner" || p.RequestID != "prepare" {
		t.Fatal("uncertain preparation lost its durable handle")
	}
	if state(t, db, "prepare") != "preparing" {
		t.Fatal("lost prepare acknowledgement fabricated a prepared source")
	}
	if err := s.RecoverExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumePending(ctx); err != nil {
		t.Fatal(err)
	}
	if !refs.aborted["intent-prepare"] || state(t, db, "prepare") != "delivered" {
		t.Fatal("accepted preparation was not found and reconciled")
	}
}
