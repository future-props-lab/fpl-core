package apphost

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestLifecycleLedgerUsesDeclaredTerminalsAndRejectsMissingOrUnsafeStores(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "synthetic.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(ctx, "CREATE TABLE owned_receipts(state TEXT);INSERT INTO owned_receipts VALUES('completed'),('unknown'),('unknown'),('succeeded'),(NULL)"); err != nil {
		t.Fatal(err)
	}
	checks := []LedgerCheck{{DB: db, Table: "owned_receipts", Column: "state", Terminal: []string{"completed"}}}
	items, err := LifecycleBlockers(ctx, checks)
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
	if _, err = LifecycleBlockers(ctx, checks); err == nil {
		t.Fatal("missing ledger treated as empty")
	}
	checks[0].Table = "owned_receipts; DROP TABLE owned_receipts"
	if _, err = LifecycleBlockers(ctx, checks); err == nil {
		t.Fatal("invalid declaration accepted")
	}
	var n int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM owned_receipts").Scan(&n); err != nil || n != 5 {
		t.Fatal("checking changed ledger", n, err)
	}
}
