package stopcheck

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func ledgerDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Create(ctx, filepath.Join(root, "synthetic.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestLifecycleLedgerUsesDeclaredTerminalsAndRejectsMissingOrUnsafeStores(t *testing.T) {
	ctx := t.Context()
	db := ledgerDB(t)

	if _, err := db.ExecContext(ctx, "CREATE TABLE owned_receipts(state TEXT);INSERT INTO owned_receipts VALUES('completed'),('unknown'),('unknown'),('succeeded'),(NULL)"); err != nil {
		t.Fatal(err)
	}
	checks := []Ledger{{DB: db, Table: "owned_receipts", Column: "state", Terminal: []string{"completed"}}}
	items, err := Ledgers(ctx, checks)
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	var unknown, succeeded bool
	for _, item := range items {
		if item.Error == "unknown" {
			unknown = true
		}
		if item.Error == "succeeded" {
			succeeded = true
		}
	}
	if !unknown || !succeeded {
		t.Fatal("unknown state or undeclared terminal was ignored", items)
	}
	checks[0].Table = "missing"
	if _, err = Ledgers(ctx, checks); err == nil {
		t.Fatal("missing ledger treated as empty")
	}
	checks[0].Table = "owned_receipts; DROP TABLE owned_receipts"
	if _, err = Ledgers(ctx, checks); err == nil {
		t.Fatal("invalid declaration accepted")
	}
	var n int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM owned_receipts").Scan(&n); err != nil || n != 5 {
		t.Fatal("checking changed ledger", n, err)
	}
}
