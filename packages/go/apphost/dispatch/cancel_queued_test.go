package dispatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func boundCancellationFixture(t *testing.T) (*Store, Record, client.QueuedCancellation, *client.Client) {
	t.Helper()
	s, e, _, fp := fixture(t)
	e.Input = Input{}
	ctx := context.Background()
	r, _, err := s.Admit(ctx, "legacy-owner", "attempt", fp, e)
	if err != nil {
		t.Fatal(err)
	}
	r, err = s.BeginSubmit(ctx, r.Owner, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	task := protocol.Task{ID: "core-task", Request: r.Envelope.Request, Status: "queued"}
	r, err = s.BindTask(ctx, r.Owner, r.ID, task)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/identity/introspect" {
			json.NewEncoder(w).Encode(client.Session{Account: protocol.Account{ID: "canonical-account", Active: true}, Audience: e.Request.ApplicationID, Kind: "browser"})
			return
		}
		var in struct {
			Method string
			Params struct {
				ID     string
				Queued bool `json:"queued_only"`
			}
		}
		if json.NewDecoder(req.Body).Decode(&in) != nil || in.Method != "task.cancel" || !in.Params.Queued || in.Params.ID != "core-task" {
			w.WriteHeader(400)
			return
		}
		reply := task
		reply.Status = "cancelled"
		json.NewEncoder(w).Encode(reply)
	}))
	t.Cleanup(server.Close)
	c, err := client.New(server.URL, e.Request.ApplicationID, strings.Repeat("s", 43))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	cap, err := c.CancelQueued(ctx, "token", "core-task")
	if err != nil {
		t.Fatal(err)
	}
	return s, r, cap, c
}
func TestQueuedCancellationFinalizesSourceAtomicallyAndStopsOnlyWithProof(t *testing.T) {
	s, r, cap, _ := boundCancellationFixture(t)
	ctx := context.Background()
	s.db.Exec(`CREATE TABLE source_queue(id TEXT PRIMARY KEY,status TEXT);INSERT INTO source_queue VALUES('attempt','queued')`)
	if out, err := s.LifecycleBlockers(ctx); err != nil || len(out) != 1 {
		t.Fatal("bound unexpectedly terminal", err)
	}
	done, err := s.FinalizeQueuedCancellation(ctx, r, "canonical-account", cap, func(tx *sql.Tx, _ Record) error {
		v, e := tx.Exec(`UPDATE source_queue SET status='cancelled' WHERE id='attempt' AND status='queued'`)
		return wroteOne(v, e)
	})
	if err != nil || done.Owner != "legacy-owner" || done.Status != "cancelled" || !confirmedUnissuedCancellation(done) {
		t.Fatal("alias or cancellation not preserved", err)
	}
	if out, err := s.LifecycleBlockers(ctx); err != nil || len(out) != 0 {
		t.Fatal("known unissued still blocks stop", out, err)
	}
	if _, err = s.FinalizeQueuedCancellation(ctx, r, "canonical-account", cap, nil); err == nil {
		t.Fatal("copied capability reused")
	}
	// A bound cancelled Task DTO is no replacement for the private local proof.
	e := done.Envelope
	e.Value, _ = json.Marshal(cap.Task())
	raw, _ := json.Marshal(e)
	s.db.Exec(`UPDATE dispatch SET result=? WHERE id=?`, string(raw), r.ID)
	if out, err := s.LifecycleBlockers(ctx); err != nil || len(out) != 1 {
		t.Fatal("ordinary cancelled nil outcome bypassed stop", out, err)
	}
}
func TestQueuedCancellationRollsBackSourceAndRequiresNewLiveReceipt(t *testing.T) {
	for _, mode := range []string{"ignore", "rewrite", "abort", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, r, cap, c := boundCancellationFixture(t)
			ctx := context.Background()
			s.db.Exec(`CREATE TABLE source_queue(id TEXT PRIMARY KEY)`)
			trigger := `CREATE TRIGGER deny_cancel BEFORE UPDATE ON dispatch WHEN NEW.status='cancelled' BEGIN SELECT RAISE(IGNORE); END`
			switch mode {
			case "rewrite":
				trigger = `CREATE TRIGGER deny_cancel AFTER UPDATE ON dispatch WHEN NEW.status='cancelled' BEGIN UPDATE dispatch SET fingerprint='changed' WHERE id=NEW.id; END`
			case "abort":
				trigger = `CREATE TRIGGER deny_cancel BEFORE UPDATE ON dispatch WHEN NEW.status='cancelled' BEGIN SELECT RAISE(ABORT,'synthetic'); END`
			case "unknown":
				trigger = `CREATE TABLE cancellation_parent(id TEXT PRIMARY KEY);CREATE TABLE cancellation_child(id TEXT REFERENCES cancellation_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER deny_cancel AFTER UPDATE ON dispatch WHEN NEW.status='cancelled' BEGIN INSERT INTO cancellation_child VALUES('missing'); END`
			}
			if _, err := s.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			_, err := s.FinalizeQueuedCancellation(ctx, r, "canonical-account", cap, func(tx *sql.Tx, _ Record) error { _, e := tx.Exec(`INSERT INTO source_queue VALUES('once')`); return e })
			if err == nil {
				t.Fatal("SQL failure acknowledged")
			}
			if mode == "unknown" {
				var unknown *sqlite.CommitError
				if !errors.As(err, &unknown) {
					t.Fatal(err)
				}
			}
			if countDispatchRows(t, s, "source_queue") != 0 {
				t.Fatal("source write escaped rollback")
			}
			if out, err := s.LifecycleBlockers(ctx); err != nil || len(out) != 1 {
				t.Fatal("unknown dropped lifecycle evidence", err)
			}
			if _, err = s.FinalizeQueuedCancellation(ctx, r, "canonical-account", cap, nil); err == nil {
				t.Fatal("rollback reminted old live receipt")
			}
			s.db.Exec(`DROP TRIGGER deny_cancel`)
			fresh, err := c.CancelQueued(ctx, "token", r.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.FinalizeQueuedCancellation(ctx, r, "canonical-account", fresh, nil); err != nil {
				t.Fatal("explicit new real RPC could not deliver fact", err)
			}
		})
	}
}
func countDispatchRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func TestQueuedCancellationCopiesHaveOneLocalTransaction(t *testing.T) {
	s, r, cap, _ := boundCancellationFixture(t)
	var wg sync.WaitGroup
	var won atomic.Int32
	for range 8 {
		wg.Add(1)
		go func(copy client.QueuedCancellation) {
			defer wg.Done()
			if _, err := s.FinalizeQueuedCancellation(context.Background(), r, "canonical-account", copy, nil); err == nil {
				won.Add(1)
			}
		}(cap)
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatal("multiple consumption", won.Load())
	}
}
