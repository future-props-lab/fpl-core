package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/dispatch"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestRealCoreQueueCancellationCapabilityFinalizesProviderAndAllowsStop(t *testing.T) {
	f := newNativeImageFixture(t, func(http.ResponseWriter, *http.Request, *nativeImageFixture) {
		t.Error("queue cancellation called a supplier")
	})
	ctx := context.Background()
	native := f.input
	native.ApplicationID = f.app.ID
	queued, _, err := f.tenant.Store.Admit(ctx, native, json.RawMessage(`{"kind":"volcengine_image"}`))
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = sqlite.Apply(ctx, db, "source", dispatch.Migrations()); err != nil {
		t.Fatal(err)
	}
	local, err := dispatch.Attach(ctx, db, "source")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE source_queue(id TEXT PRIMARY KEY,status TEXT);INSERT INTO source_queue VALUES('source-task','queued')`)
	if err != nil {
		t.Fatal(err)
	}
	expected, _, err := local.Admit(ctx, "legacy-provider-owner", "source-task", strings.Repeat("a", 64), dispatch.Envelope{Request: queued.Public().Request})
	if err != nil {
		t.Fatal(err)
	}
	expected, err = local.BeginSubmit(ctx, expected.Owner, expected.ID)
	if err != nil {
		t.Fatal(err)
	}
	expected, err = local.BindTask(ctx, expected.Owner, expected.ID, queued.Public())
	if err != nil {
		t.Fatal(err)
	}
	cap, err := f.sdk.CancelQueued(ctx, f.session.Token, queued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cap.AccountID() == "legacy-provider-owner" || cap.AccountID() == "" {
		t.Fatal("provider alias replaced canonical account")
	}
	final, err := local.FinalizeQueuedCancellation(ctx, expected, cap.AccountID(), cap, func(tx *sql.Tx, _ dispatch.Record) error {
		r, err := tx.Exec(`UPDATE source_queue SET status='cancelled' WHERE id='source-task' AND status='queued'`)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			t.Fatal("provider CAS did not happen")
		}
		return nil
	})
	if err != nil || final.Status != "cancelled" {
		t.Fatal(err)
	}
	if blockers, err := local.LifecycleBlockers(ctx); err != nil || len(blockers) != 0 {
		t.Fatal("provider still blocks normal stop", blockers, err)
	}
	if blockers, err := f.tenant.Store.ControllerBlockers(ctx); err != nil || len(blockers) != 0 {
		t.Fatal("Core still blocks normal stop", blockers, err)
	}
	if f.calls.Load() != 0 {
		t.Fatal("supplier I/O occurred")
	}
}
