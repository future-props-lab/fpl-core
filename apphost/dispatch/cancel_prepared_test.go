package dispatch

import (
	"context"
	"database/sql"
	"testing"
)

func TestPreparedCancellationCommitsWithBusinessAndRevokesOriginalPermit(t *testing.T) {
	s, e, content, fp := fixture(t)
	ctx := context.Background()
	if _, err := s.db.Exec(`CREATE TABLE native_queue(id TEXT PRIMARY KEY,status TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	r, permit, err := s.AdmitOwned(ctx, "owner", "attempt", fp, e, func(tx *sql.Tx, _ Record) error {
		_, err := tx.Exec(`INSERT INTO native_queue VALUES('attempt','queued')`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.CancelPrepared(ctx, r, func(tx *sql.Tx, _ Record) error {
		result, err := tx.Exec(`UPDATE native_queue SET status='cancelled' WHERE id='attempt' AND status='queued'`)
		return wroteOne(result, err)
	})
	if err != nil || done.Status != "cancelled" {
		t.Fatal(err)
	}
	if blockers, err := s.LifecycleBlockers(ctx); err != nil || len(blockers) != 0 {
		t.Fatal("proved prepared cancel still blocks normal stop", blockers, err)
	}
	core := &fakeCore{}
	if _, err := (Runner{s, core}).StartOwned(ctx, "token", permit, content); err == nil || core.puts != 0 || core.submits != 0 {
		t.Fatal("cancelled prepared work issued", err)
	}
	if _, err := s.CancelPrepared(ctx, r, nil); err == nil {
		t.Fatal("old prepared snapshot reused")
	}
}
func TestPreparedCancellationIgnoresNoWritesAndRollsBackBusiness(t *testing.T) {
	for _, rewrite := range []bool{false, true} {
		s, e, _, fp := fixture(t)
		ctx := context.Background()
		r, _, err := s.AdmitOwned(ctx, "owner", "attempt", fp, e, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`CREATE TABLE native_queue(id TEXT PRIMARY KEY)`); err != nil {
			t.Fatal(err)
		}
		trigger := `CREATE TRIGGER deny BEFORE UPDATE ON dispatch WHEN NEW.status='cancelled' BEGIN SELECT RAISE(IGNORE); END`
		if rewrite {
			trigger = `CREATE TRIGGER deny AFTER UPDATE ON dispatch WHEN NEW.status='cancelled' BEGIN UPDATE dispatch SET fingerprint='changed' WHERE id=NEW.id; END`
		}
		if _, err := s.db.Exec(trigger); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CancelPrepared(ctx, r, func(tx *sql.Tx, _ Record) error {
			_, err := tx.Exec(`INSERT INTO native_queue VALUES('once')`)
			return err
		}); err == nil {
			t.Fatal("unconfirmed cancellation acknowledged")
		}
		var count int
		s.db.QueryRow(`SELECT count(*) FROM native_queue`).Scan(&count)
		if count != 0 {
			t.Fatal("business cancellation escaped rollback")
		}
		current, err := s.Get(ctx, "owner", "attempt")
		if err != nil || current.Status != "prepared" || current.Fingerprint != fp {
			t.Fatal("original intent changed", err)
		}
	}
}
