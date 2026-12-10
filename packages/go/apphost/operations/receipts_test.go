package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func fixture(t *testing.T) (*sql.DB, Scope) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	db, err := sqlite.Create(context.Background(), filepath.Join(root, "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`CREATE TABLE project_operation_receipts(owner_user_id TEXT,resource_kind TEXT,resource_id TEXT,request_id TEXT,fingerprint TEXT,result JSON NOT NULL,created_at TEXT,PRIMARY KEY(owner_user_id,resource_kind,resource_id,request_id));CREATE TABLE business(id TEXT PRIMARY KEY,value TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	if err := PrepareSession(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db, Scope{Owner: "synthetic-owner", Kind: "presentation", Resource: "project", Request: "once", Fingerprint: strings.Repeat("a", 64)}
}

func TestUnreadableOrNullHistoricalReceiptIsNeverInventedOrOverwritten(t *testing.T) {
	for _, raw := range []string{"null", " \n null\t", "{broken"} {
		t.Run(raw, func(t *testing.T) {
			db, scope := fixture(t)
			ctx := context.Background()
			if err := Reserve(ctx, db, scope); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE project_operation_receipts SET result=?", raw); err != nil {
				t.Fatal(err)
			}
			if _, found, err := Lookup(ctx, db, scope); err == nil || found {
				t.Fatal("unknown historical outcome became a completed empty result")
			}
			err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return Record(ctx, tx, scope, map[string]bool{"invented": true}) })
			if err == nil {
				t.Fatal("unreadable historical result overwritten")
			}
			var saved string
			if err := db.QueryRow("SELECT result FROM project_operation_receipts").Scan(&saved); err != nil || saved != raw {
				t.Fatal("original receipt was changed", err)
			}
		})
	}
}
func TestReceiptJoinsBusinessCommitAndCannotBeOverwritten(t *testing.T) {
	db, scope := fixture(t)
	ctx := context.Background()
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if err := Reserve(ctx, db, scope); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if _, found, err := Lookup(ctx, db, scope); err != nil || found {
		t.Fatal("prepared receipt reported completed", err)
	}
	rejected := errors.New("synthetic rollback")
	err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO business VALUES('project','first')"); err != nil {
			return err
		}
		if err := Record(ctx, tx, scope, map[string]string{"id": "project", "value": "first"}); err != nil {
			return err
		}
		return rejected
	})
	if !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if _, found, err := Lookup(ctx, db, scope); err != nil || found {
		t.Fatal("rolled-back business left a completed receipt", err)
	}
	var count int
	db.QueryRow("SELECT count(*) FROM business").Scan(&count)
	if count != 0 {
		t.Fatal("business rollback lost")
	}
	err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO business VALUES('project','committed')"); err != nil {
			return err
		}
		return Record(ctx, tx, scope, map[string]string{"id": "project", "value": "committed"})
	})
	if err != nil {
		t.Fatal(err)
	}
	before, found, err := Lookup(ctx, db, scope)
	if err != nil || !found {
		t.Fatal(found, err)
	}
	err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		tx.Exec("UPDATE business SET value='must rollback'")
		return Record(ctx, tx, scope, map[string]string{"id": "project", "value": "overwrite"})
	})
	if err == nil {
		t.Fatal("completed receipt overwritten")
	}
	after, found, err := Lookup(ctx, db, scope)
	if err != nil || !found || string(after) != string(before) {
		t.Fatal("original receipt changed", err)
	}
	var value string
	db.QueryRow("SELECT value FROM business").Scan(&value)
	if value != "committed" {
		t.Fatal("receipt conflict failed to roll business back")
	}
	other := scope
	other.Owner = "other-owner"
	if _, found, err := Lookup(ctx, db, other); err != nil || found {
		t.Fatal("receipt crossed account boundary", err)
	}
	changed := scope
	changed.Fingerprint = strings.Repeat("b", 64)
	if err := Reserve(ctx, db, changed); err == nil {
		t.Fatal("request fingerprint changed")
	}
}
func TestLegacyReceiptAndPendingMarkersArePreserved(t *testing.T) {
	db, scope := fixture(t)
	ctx := context.Background()
	raw := `{"id":"project","document":{"future_extension":{"keep":true}}}`
	if _, err := db.Exec("INSERT INTO project_operation_receipts VALUES(?,?,?,?,?,?,?)", scope.Owner, scope.Kind, scope.Resource, scope.Request, scope.Fingerprint, raw, "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	result, found, err := Lookup(ctx, db, scope)
	if err != nil || !found || string(result) != raw {
		t.Fatal("legacy result changed", err)
	}
	if _, err := db.Exec("UPDATE project_operation_receipts SET result=?", `{"state":"go_pending"}`); err != nil {
		t.Fatal(err)
	}
	if _, found, err := Lookup(ctx, db, scope); err != nil || found {
		t.Fatal("legacy preparation treated as completed", err)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error { return Record(ctx, tx, scope, json.RawMessage(raw)) }); err != nil {
		t.Fatal(err)
	}
	if result, found, err := Lookup(ctx, db, scope); err != nil || !found || string(result) != raw {
		t.Fatal("legacy reservation could not settle", err)
	}
}
