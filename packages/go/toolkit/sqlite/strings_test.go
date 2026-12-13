package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
)

func TestStringsKeepProjectionAndReleaseSingleConnection(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	ctx := t.Context()
	if _, err := db.ExecContext(ctx, "CREATE TABLE items(owner TEXT,id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO items VALUES('a','z'),('b','q'),('a','x'),('a','z')"); err != nil {
		t.Fatal(err)
	}
	ids, err := Strings(ctx, db, "SELECT id FROM items WHERE owner=? ORDER BY rowid", "a")
	if err != nil || !slices.Equal(ids, []string{"z", "x", "z"}) || db.Stats().InUse != 0 {
		t.Fatal(ids, err)
	}
	empty, err := Strings(ctx, db, "SELECT id FROM items WHERE owner=?", "unused")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatal(empty, err)
	}
	if err := Transaction(ctx, db, func(tx *sql.Tx) error {
		pairs, err := StringPairs(ctx, tx, "SELECT owner,id FROM items ORDER BY id LIMIT ?", 3)
		if err != nil || !slices.Equal(pairs, [][2]string{{"b", "q"}, {"a", "x"}, {"a", "z"}}) {
			t.Fatalf("%v %v", pairs, err)
		}
		none, err := StringPairs(ctx, tx, "SELECT owner,id FROM items LIMIT 0")
		if err != nil || none == nil || len(none) != 0 {
			t.Fatalf("%v %v", none, err)
		}
		_, err = tx.ExecContext(ctx, "DROP TABLE items")
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestStringRowsRejectPartialDataAndReleaseOnFailure(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	for _, statement := range []string{
		"SELECT id FROM absent",
		"SELECT 'first' UNION ALL SELECT NULL",
		"SELECT 'first' UNION ALL SELECT json_extract('invalid','$')",
		"SELECT 'one','extra'",
	} {
		rows, err := Strings(t.Context(), db, statement)
		if err == nil || rows != nil || db.Stats().InUse != 0 {
			t.Fatal(statement, rows, err)
		}
	}
	pairs, err := StringPairs(t.Context(), db, "SELECT 'a','first' UNION ALL SELECT 'b',NULL")
	if err == nil || pairs != nil || db.Stats().InUse != 0 {
		t.Fatal(pairs, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if rows, err := Strings(ctx, db, "SELECT 'one'"); rows != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(rows, err)
	}
}
