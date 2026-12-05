package dispatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

func TestOwnedAdmissionRollsBackBusinessAndIgnoredWrites(t *testing.T) {
	for _, phase := range []string{"insert", "business", "update"} {
		t.Run(phase, func(t *testing.T) {
			s, e, content, fp := fixture(t)
			ctx := context.Background()
			if _, err := s.db.Exec("CREATE TABLE owner_job(id TEXT PRIMARY KEY)"); err != nil {
				t.Fatal(err)
			}
			if phase == "insert" {
				if _, err := s.db.Exec("CREATE TRIGGER deny BEFORE INSERT ON dispatch BEGIN SELECT RAISE(IGNORE); END"); err != nil {
					t.Fatal(err)
				}
			}
			apply := func(tx *sql.Tx, _ Record) error {
				_, err := tx.Exec("INSERT INTO owner_job VALUES('once')")
				if err != nil {
					return err
				}
				if phase == "business" {
					return errors.New("business rollback")
				}
				return nil
			}
			record, permit, err := s.AdmitOwned(ctx, "owner", "attempt", fp, e, apply)
			if phase != "update" {
				if err == nil || permit != nil {
					t.Fatal("failed admission granted permission", record, err)
				}
				var count int
				if err := s.db.QueryRow("SELECT count(*) FROM owner_job").Scan(&count); err != nil || count != 0 {
					t.Fatal("business escaped rollback", count, err)
				}
				if _, err := s.Get(ctx, "owner", "attempt"); err == nil {
					t.Fatal("dispatch escaped rollback")
				}
				return
			}
			if err != nil || permit == nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("CREATE TRIGGER deny BEFORE UPDATE ON dispatch BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			core := &fakeCore{}
			r := Runner{s, core}
			if _, err := r.StartOwned(ctx, "token", permit, content); err == nil {
				t.Fatal("ignored stage accepted")
			}
			if core.puts != 0 || core.submits != 0 {
				t.Fatal("ignored phase issued side effect")
			}
			actual, err := s.Get(ctx, "owner", "attempt")
			if err != nil || actual.Status != "prepared" {
				t.Fatal(actual, err)
			}
		})
	}
}

func TestExistingPreparedNeverGrantsExecutionAndOnlyExactObservedTaskBinds(t *testing.T) {
	s, e, content, fp := fixture(t)
	ctx := context.Background()
	core := &fakeCore{}
	r := Runner{s, core}
	e.Input = Input{} // A legitimate multi-input/pre-uploaded request can have no scalar upload.
	if _, _, err := s.Admit(ctx, "owner", "attempt", fp, e); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := r.Start(ctx, "token", "owner", "attempt", fp, e, content); err == nil {
			t.Fatal("old prepared accepted as new execution")
		}
	}
	if core.puts != 0 || core.submits != 0 || core.finds != 3 {
		t.Fatal("old prepared performed side effects", core)
	}
	stored, err := s.Get(ctx, "owner", "attempt")
	if err != nil {
		t.Fatal(err)
	}
	core.task.Request = stored.Envelope.Request
	core.task.ID = "observed"
	core.task.Request.Prompt = "wrong"
	if _, err := r.Reconcile(ctx, "token", "owner", "attempt"); err == nil {
		t.Fatal("foreign task binding accepted")
	}
	core.task.Request = stored.Envelope.Request
	actual, err := r.Reconcile(ctx, "token", "owner", "attempt")
	if err != nil || actual.Status != "bound" || core.submits != 0 {
		t.Fatal(actual, err)
	}
}

func TestOwnedPermitIsPrivateDetachedAndSingleIssueAcrossCopies(t *testing.T) {
	s, e, content, fp := fixture(t)
	ctx := context.Background()
	core := &fakeCore{}
	r := Runner{s, core}
	record, permit, err := s.AdmitOwned(ctx, "owner", "attempt", fp, e, nil)
	if err != nil || permit == nil {
		t.Fatal(err)
	}
	record.Envelope.Request.Parameters["large"] = "tampered"
	e.Request.Parameters["large"] = "also tampered"
	if _, err := json.Marshal(permit); err == nil {
		t.Fatal("serialized live permission")
	}
	repeated, again, err := s.AdmitOwned(ctx, "owner", "attempt", fp, Envelope{}, func(*sql.Tx, Record) error { t.Error("callback on replay"); return nil })
	if err != nil || again != nil || repeated.Status != "prepared" {
		t.Fatal(repeated, err)
	}
	copy := *permit
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if _, err := r.StartOwned(ctx, "token", &copy, content); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if core.puts != 1 || core.submits != 1 || core.task.Request.Parameters["large"] != json.Number("9007199254740993") {
		t.Fatal("copied permit replayed or frozen input mutated", core)
	}
	other, _, _, _ := fixture(t)
	if _, err := (Runner{other, core}).StartOwned(ctx, "token", permit, content); err == nil {
		t.Fatal("cross store permission accepted")
	}
}

func TestWaitCancellationOnlyStopsObservation(t *testing.T) {
	s, e, b, fp := fixture(t)
	core := &fakeCore{}
	r := Runner{s, core}
	ctx := context.Background()
	record, err := r.Start(ctx, "token", "owner", "attempt", fp, e, b)
	if err != nil {
		t.Fatal(err)
	}
	core.task.Status = "processing"
	wait, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.Wait(wait, "token", record); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if core.cancels != 0 || core.submits != 1 {
		t.Fatal("observer cancellation cancelled execution", core)
	}
}

func TestLostUploadWithoutLivePermitIsOnlyObserved(t *testing.T) {
	s, e, b, fp := fixture(t)
	core := &fakeCore{loseUpload: true}
	r := Runner{s, core}
	ctx := context.Background()
	if _, err := r.Start(ctx, "token", "owner", "attempt", fp, e, b); err == nil {
		t.Fatal("lost upload ack hidden")
	}
	if _, err := r.Start(ctx, "token", "owner", "attempt", fp, e, b); err == nil {
		t.Fatal("old prepared advanced without a live permit")
	}
	record, err := s.Get(ctx, "owner", "attempt")
	if err != nil || record.Status != "prepared" || core.puts != 1 || core.submits != 0 {
		t.Fatal(record, err)
	}
}
