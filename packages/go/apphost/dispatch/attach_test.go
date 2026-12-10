package dispatch

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"testing"
)

func TestAttachedDispatchAdmissionJoinsOwningBusinessTransaction(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	registry := append([]sqlite.Migration{{ID: "owner-v1", SQL: "CREATE TABLE owned_job(id TEXT PRIMARY KEY);"}}, Migrations()...)
	if err := sqlite.Apply(ctx, db, "owner", registry); err != nil {
		t.Fatal(err)
	}
	store, err := Attach(ctx, db, "owner")
	if err != nil {
		t.Fatal(err)
	}
	envelope := Envelope{Request: protocol.Execution{RequestID: "once", ApplicationID: "dsh-galgame-workshop", SessionID: "project", Capability: "speech_recognition", ConnectionID: "provider", Model: "generated"}}
	err = sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO owned_job(id) VALUES('once')"); err != nil {
			return err
		}
		if _, _, err := AdmitTx(ctx, tx, "owner", "once", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", envelope); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO owned_job(id) VALUES('once')")
		return err
	})
	if err == nil {
		t.Fatal("synthetic source rollback was ignored")
	}
	if _, err := store.Get(ctx, "owner", "once"); err == nil {
		t.Fatal("dispatch survived source rollback")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM owned_job").Scan(&count); err != nil || count != 0 {
		t.Fatal("business row survived source rollback", err)
	}
	if _, _, err := store.Admit(ctx, "owner", "once", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", envelope); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.PingContext(ctx); err != nil {
		t.Fatal("borrowed database was closed", err)
	}
	if _, err := db.Exec("UPDATE _fpl_service_schema SET checksum='changed' WHERE version='core-dispatch-v1'"); err != nil {
		t.Fatal(err)
	}
	if _, err := Attach(ctx, db, "owner"); err == nil {
		t.Fatal("drifted dispatch migration accepted")
	}
}
