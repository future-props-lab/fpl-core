package assets

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestScanFileProjects(t *testing.T) {
	_, db, _ := assetFixture(t)
	ctx := t.Context()
	items, err := ScanFileProjects(db.QueryContext(ctx, "SELECT 'b','乙' UNION ALL SELECT 'a','甲'"))
	if err != nil || !slices.Equal(items, []protocol.FileProjectSummary{{ID: "b", Title: "乙"}, {ID: "a", Title: "甲"}}) {
		t.Fatal(items, err)
	}
	empty, err := ScanFileProjects(db.QueryContext(ctx, "SELECT 'id','title' WHERE 0"))
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := json.Marshal(empty); err != nil || string(raw) != "[]" {
		t.Fatal(string(raw), err)
	}
}

func TestScanFileProjectsErrorsReleaseCursor(t *testing.T) {
	_, db, _ := assetFixture(t)
	// A scan failure and a SQLite evaluation failure after a valid row must
	// both discard the partial result and release the only connection.
	db.SetMaxOpenConns(1)
	for name, stmt := range map[string]string{
		"query":     "SELECT missing_column",
		"scan":      "SELECT 'a','valid' UNION ALL SELECT 'b',NULL",
		"iteration": "SELECT 'a','valid' UNION ALL SELECT 'b',abs(-9223372036854775808)",
	} {
		t.Run(name, func(t *testing.T) {
			rows, queryErr := db.QueryContext(t.Context(), stmt)
			if (queryErr != nil) != (name == "query") {
				t.Fatalf("unexpected query result: %v", queryErr)
			}
			items, err := ScanFileProjects(rows, queryErr)
			if err == nil || items != nil || db.Stats().InUse != 0 {
				t.Fatal(items, err, db.Stats().InUse)
			}
			if queryErr != nil && !errors.Is(err, queryErr) {
				t.Fatal("query error not propagated")
			}
		})
	}
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		rows, err := db.QueryContext(ctx, "WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10000) SELECT i,'entry' FROM n")
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		items, err := ScanFileProjects(rows, nil)
		if !errors.Is(err, context.Canceled) || items != nil || db.Stats().InUse != 0 {
			t.Fatal("cancelled cursor", len(items), err, db.Stats().InUse)
		}
	})
}
