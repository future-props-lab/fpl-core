package dispatch

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func batchFixture(t *testing.T, n int) (*Store, []Admission) {
	t.Helper()
	store, envelope, _, _ := fixture(t)
	admissions := make([]Admission, n)
	for i := range admissions {
		id := fmt.Sprint("child-", i)
		sum := sha256.Sum256([]byte("synthetic batch child " + id))
		e := envelope
		e.Input = Input{}
		e.Request.RequestID = id
		e.Request.SessionID = "batch-project"
		e.Request.Parameters = map[string]any{"large": json.Number("9007199254740993"), "whole": json.Number("1.0"), "index": json.Number(fmt.Sprint(i))}
		admissions[i] = Admission{Owner: "owner", ID: id, Fingerprint: hex.EncodeToString(sum[:]), Envelope: e}
	}
	if _, err := store.db.Exec(`CREATE TABLE source_batch_children(id TEXT PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	return store, admissions
}
func batchRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func batchApply(ctx context.Context, tx *sql.Tx, records []Record) error {
	for _, r := range records {
		if _, err := tx.ExecContext(ctx, "INSERT INTO source_batch_children VALUES(?)", r.ID); err != nil {
			return err
		}
	}
	return nil
}
func TestBatchKnownCommitMintsDetachedIndependentPermitsAndEachChildIssuesOnce(t *testing.T) {
	for _, n := range []int{1, 4, 9} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s, admissions := batchFixture(t, n)
			ctx := context.Background()
			records, permits, err := s.AdmitManyOwned(ctx, admissions, func(tx *sql.Tx, rows []Record) error {
				if err := batchApply(ctx, tx, rows); err != nil {
					return err
				}
				// Caller slices and maps are not the post-callback verification identity.
				rows[0].Envelope.Request.Parameters["large"] = "callback mutation"
				rows[0] = Record{Owner: "other", ID: "wrong"}
				return nil
			})
			if err != nil || len(records) != n || len(permits) != n {
				t.Fatal(records, err)
			}
			if batchRows(t, s, "dispatch") != n || batchRows(t, s, "source_batch_children") != n {
				t.Fatal("partial commit")
			}
			records[0].Envelope.Request.Parameters["large"] = "returned mutation"
			admissions[0].Envelope.Request.Parameters["large"] = "argument mutation"
			for i, permit := range permits {
				core := &fakeCore{}
				runner := Runner{s, core}
				copy := *permit
				for range 2 {
					row, err := runner.StartOwned(ctx, "token", &copy, nil)
					if err != nil || row.Status != "bound" {
						t.Fatal(i, row, err)
					}
				}
				if core.puts != 0 || core.submits != 1 || core.task.Request.RequestID != admissions[i].ID || core.task.Request.Parameters["large"] != json.Number("9007199254740993") || core.task.Request.Parameters["whole"] != json.Number("1.0") {
					t.Fatal("child replay or frozen input changed", i, core)
				}
			}
			// Existing rows can be read with no caller Envelope, but cannot run apply.
			for i := range admissions {
				admissions[i].Envelope = Envelope{}
			}
			old, again, err := s.AdmitManyOwned(ctx, admissions, func(*sql.Tx, []Record) error { t.Error("existing batch reran business apply"); return nil })
			if err != nil || again != nil || len(old) != n {
				t.Fatal(old, err)
			}
			for _, r := range old {
				if r.Status != "bound" {
					t.Fatal("known task link lost")
				}
			}
		})
	}
}
func TestBatchFailureAndIgnoredInsertRollBackEveryChildAndSourceRow(t *testing.T) {
	for _, mode := range []string{"callback", "ignored-insert", "callback-mutation"} {
		t.Run(mode, func(t *testing.T) {
			s, admissions := batchFixture(t, 4)
			ctx := context.Background()
			if mode == "ignored-insert" {
				if _, err := s.db.Exec(`CREATE TRIGGER deny_batch_child BEFORE INSERT ON dispatch WHEN NEW.id='child-2' BEGIN SELECT RAISE(IGNORE); END`); err != nil {
					t.Fatal(err)
				}
			}
			_, permits, err := s.AdmitManyOwned(ctx, admissions, func(tx *sql.Tx, rows []Record) error {
				for i, r := range rows {
					if _, err := tx.ExecContext(ctx, "INSERT INTO source_batch_children VALUES(?)", r.ID); err != nil {
						return err
					}
					if mode == "callback" && i == 2 {
						return errors.New("child source callback rejected")
					}
				}
				if mode == "callback-mutation" {
					_, err := tx.ExecContext(ctx, `UPDATE dispatch SET fingerprint=? WHERE id='child-2'`, admissions[0].Fingerprint)
					return err
				}
				return nil
			})
			if err == nil || permits != nil {
				t.Fatal("failed batch minted permission", err)
			}
			if batchRows(t, s, "dispatch") != 0 || batchRows(t, s, "source_batch_children") != 0 {
				t.Fatal("partial batch survived rollback")
			}
		})
	}
}
func TestBatchMixedExistingNewNeverReclaimsOldOrCommitsNewChildren(t *testing.T) {
	s, admissions := batchFixture(t, 4)
	ctx := context.Background()
	old := admissions[1]
	if _, _, err := s.Admit(ctx, old.Owner, old.ID, old.Fingerprint, old.Envelope); err != nil {
		t.Fatal(err)
	}
	_, permits, err := s.AdmitManyOwned(ctx, admissions, func(*sql.Tx, []Record) error { t.Error("mixed batch ran apply"); return nil })
	if err == nil || permits != nil || batchRows(t, s, "dispatch") != 1 || batchRows(t, s, "source_batch_children") != 0 {
		t.Fatal("mixed batch partly committed", err)
	}
	r, err := s.Get(ctx, old.Owner, old.ID)
	if err != nil || r.Status != "prepared" || r.Fingerprint != old.Fingerprint {
		t.Fatal("old record changed", r, err)
	}
	core := &fakeCore{}
	runner := Runner{s, core}
	if _, err := runner.Start(ctx, "token", old.Owner, old.ID, old.Fingerprint, old.Envelope, nil); err == nil || core.submits != 0 {
		t.Fatal("mixed old row acquired new execution")
	}
}
func TestBatchScopeAndIdentityFailuresRollBackAllNewRows(t *testing.T) {
	for _, mode := range []string{"owner", "application", "session", "empty-session", "duplicate-id", "duplicate-core-request", "bad-fingerprint", "empty", "too-many"} {
		t.Run(mode, func(t *testing.T) {
			n := 4
			if mode == "empty" {
				n = 0
			}
			if mode == "too-many" {
				n = 10
			}
			s, admissions := batchFixture(t, n)
			switch mode {
			case "owner":
				admissions[2].Owner = "other"
			case "application":
				admissions[2].Envelope.Request.ApplicationID = "dsh-other"
			case "session":
				admissions[2].Envelope.Request.SessionID = "other-project"
			case "empty-session":
				for i := range admissions {
					admissions[i].Envelope.Request.SessionID = ""
				}
			case "duplicate-id":
				admissions[2].ID = admissions[0].ID
			case "duplicate-core-request":
				admissions[2].Envelope.Request.RequestID = admissions[0].Envelope.Request.RequestID
			case "bad-fingerprint":
				admissions[2].Fingerprint = "bad"
			}
			_, permits, err := s.AdmitManyOwned(context.Background(), admissions, nil)
			if err == nil || permits != nil || batchRows(t, s, "dispatch") != 0 {
				t.Fatal("invalid scope partly admitted", mode, err)
			}
		})
	}
}
func TestBatchConcurrentAdmissionHasOneWholeWinnerAndNoPartialPermits(t *testing.T) {
	s, admissions := batchFixture(t, 9)
	ctx := context.Background()
	var winners, callbacks atomic.Int32
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			records, permits, err := s.AdmitManyOwned(ctx, admissions, func(tx *sql.Tx, rows []Record) error { callbacks.Add(1); return batchApply(ctx, tx, rows) })
			if err != nil || len(records) != 9 {
				t.Error(err)
				return
			}
			if permits != nil {
				winners.Add(1)
				if len(permits) != 9 {
					t.Error("partial permit batch")
				}
				for _, p := range permits {
					if p == nil {
						t.Error("missing child permit")
					}
				}
			}
		})
	}
	group.Wait()
	if winners.Load() != 1 || callbacks.Load() != 1 || batchRows(t, s, "dispatch") != 9 || batchRows(t, s, "source_batch_children") != 9 {
		t.Fatal("batch admission was split/repeated", winners.Load(), callbacks.Load())
	}
}
func TestBatchActualSQLiteUnknownCommitRetainsAllFactsButMintsNoPermission(t *testing.T) {
	original, admissions := batchFixture(t, 4)
	s, lose := uncertainStore(t, original)
	ctx := context.Background()
	lose.Store(true)
	records, permits, err := s.AdmitManyOwned(ctx, admissions, func(tx *sql.Tx, rows []Record) error { return batchApply(ctx, tx, rows) })
	var unknown *sqlite.CommitError
	if !errors.As(err, &unknown) || permits != nil || len(records) != 4 {
		t.Fatal("unknown batch COMMIT granted permission", err)
	}
	if batchRows(t, original, "dispatch") != 4 || batchRows(t, original, "source_batch_children") != 4 {
		t.Fatal("actual committed facts missing")
	}
	old, again, err := s.AdmitManyOwned(ctx, admissions, func(*sql.Tx, []Record) error { t.Error("unknown COMMIT reran source mutation"); return nil })
	if err != nil || again != nil || len(old) != 4 {
		t.Fatal("unknown commit reacquired permits", err)
	}
	for _, record := range old {
		core := &fakeCore{}
		runner := Runner{s, core}
		if _, err := runner.Start(ctx, "token", record.Owner, record.ID, record.Fingerprint, record.Envelope, nil); err == nil || core.submits != 0 {
			t.Fatal("unknown batch restarted paid work")
		}
	}
}

func TestBatchInsertTriggerCannotRewriteOriginalFingerprintEnvelopeOrCoreLink(t *testing.T) {
	for _, field := range []string{"fingerprint", "envelope", "core-link"} {
		t.Run(field, func(t *testing.T) {
			s, admissions := batchFixture(t, 4)
			update := "fingerprint='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'"
			if field == "envelope" {
				update = `result=json_set(result,'$.request.prompt','changed by insert trigger')`
			}
			if field == "core-link" {
				update = `task_id='forged-task',status='bound'`
			}
			if _, err := s.db.Exec(`CREATE TRIGGER mutate_original AFTER INSERT ON dispatch WHEN NEW.id='child-2' BEGIN UPDATE dispatch SET ` + update + ` WHERE id=NEW.id; END`); err != nil {
				t.Fatal(err)
			}
			_, permits, err := s.AdmitManyOwned(context.Background(), admissions, func(*sql.Tx, []Record) error { t.Error("rewritten input reached business apply"); return nil })
			if err == nil || permits != nil || batchRows(t, s, "dispatch") != 0 {
				t.Fatal("insert trigger silently changed frozen intent", field, err)
			}
		})
	}
}
