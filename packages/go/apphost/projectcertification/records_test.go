package projectcertification

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func fixture(t *testing.T) (*sql.DB, Command) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Create(context.Background(), filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(Schema + `CREATE TABLE fixture_project(revision INTEGER); INSERT INTO fixture_project VALUES(0);`); err != nil {
		t.Fatal(err)
	}
	return db, Command{Kind: "visual", ProjectID: "project", OwnerID: "local-owner", ActorID: "canonical-account", SessionID: "synthetic-session", RequestID: "operation", ExpectedRevision: 0, IsOfficial: true, Refresh: func(context.Context) error { return nil }}
}
func commitFixture(ctx context.Context, db *sql.DB, c Command) error {
	return sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE fixture_project SET revision=1`); err != nil {
			return err
		}
		return Record(ctx, tx, c, false, Result{ID: c.ProjectID, IsOfficial: true, Revision: 1}, time.Now())
	})
}
func TestReceiptValidatesFieldsAndKeepsOriginalActorWithoutCredentials(t *testing.T) {
	db, c := fixture(t)
	ctx := context.Background()
	if err := commitFixture(ctx, db, c); err != nil {
		t.Fatal(err)
	}
	var actor, session string
	if err := db.QueryRow(`SELECT actor_account_id,actor_session_digest FROM project_certification_events`).Scan(&actor, &session); err != nil {
		t.Fatal(err)
	}
	if actor != c.ActorID || len(session) != 64 || strings.Contains(session, c.SessionID) {
		t.Fatal(actor, session)
	}
	if err := sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		result, found, err := Existing(ctx, tx, c)
		if err != nil || !found || result.ID != c.ProjectID || result.Revision != 1 {
			t.Fatalf("%+v %v %v", result, found, err)
		}
		other := c
		other.IsOfficial = false
		if _, _, err = Existing(ctx, tx, other); err == nil {
			t.Fatal("reused request for different payload")
		}
		if _, err = tx.ExecContext(ctx, `UPDATE project_certification_events SET project_id='corrupt'`); err != nil {
			return err
		}
		if _, _, err = Existing(ctx, tx, c); err == nil {
			t.Fatal("corrupt result accepted")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func TestIgnoredAuditWriteRollsBackProjectTransaction(t *testing.T) {
	db, c := fixture(t)
	if _, err := db.Exec(`CREATE TRIGGER ignore_audit BEFORE INSERT ON project_certification_events BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	if err := commitFixture(context.Background(), db, c); err == nil {
		t.Fatal("ignored event allowed publication")
	}
	var revision, count int
	if err := db.QueryRow(`SELECT revision FROM fixture_project`).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM project_certification_events`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if revision != 0 || count != 0 {
		t.Fatal("partial state committed", revision, count)
	}
}
