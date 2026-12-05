package sqlite

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestJSONRowsUsesExplicitProjectionAndPreservesExactNumbers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	ctx := context.Background()
	db, err := Create(ctx, filepath.Join(root, "rows.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `CREATE TABLE facts(owner TEXT,label TEXT,data JSON,optional TEXT);INSERT INTO facts VALUES('a','true','{"number":9007199254740993,"float":1.0}',NULL),('b','other','{}',NULL)`); err != nil {
		t.Fatal(err)
	}
	rows, err := JSONRows(ctx, db, "SELECT label,data,optional FROM facts WHERE owner=?", map[string]bool{"data": true}, "a")
	if err != nil || len(rows) != 1 {
		t.Fatal(err)
	}
	if rows[0]["label"] != "true" || rows[0]["optional"] != nil {
		t.Fatal("ordinary strings or SQL NULL changed")
	}
	body := rows[0]["data"].(map[string]any)
	if body["number"] != json.Number("9007199254740993") || body["float"] != json.Number("1.0") {
		t.Fatal("JSON numbers rounded or retyped")
	}
	if _, err := db.ExecContext(ctx, `UPDATE facts SET data='{} {}' WHERE owner='a'`); err != nil {
		t.Fatal(err)
	}
	if _, err := JSONRows(ctx, db, "SELECT data FROM facts WHERE owner=?", map[string]bool{"data": true}, "a"); err == nil {
		t.Fatal("trailing JSON accepted")
	}
	var retained string
	if err := db.QueryRowContext(ctx, "SELECT data FROM facts WHERE owner='a'").Scan(&retained); err != nil || retained != "{} {}" {
		t.Fatal("read failure overwrote original data", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := JSONRows(cancelled, db, "SELECT data FROM facts", nil); err == nil {
		t.Fatal("cancelled read succeeded")
	}
}
