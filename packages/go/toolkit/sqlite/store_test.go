package sqlite_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestExplicitMigrationAndRollback(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	path := filepath.Join(root, "state.db")
	if _, err := sqlite.Open(ctx, path, false); err == nil {
		t.Fatal("missing storage silently created")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("failed open changed storage")
	}
	db, err := sqlite.Create(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migrations := []sqlite.Migration{{ID: "first", SQL: "CREATE TABLE notes(id TEXT PRIMARY KEY, body TEXT NOT NULL);"}}
	if err := sqlite.Check(ctx, db, "notes", migrations); err == nil {
		t.Fatal("uninitialized store accepted")
	}
	if err := sqlite.Apply(ctx, db, "notes", migrations); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Check(ctx, db, "notes", migrations); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Check(ctx, db, "other", migrations); err == nil {
		t.Fatal("wrong owner accepted")
	}
	drift := []sqlite.Migration{{ID: "first", SQL: migrations[0].SQL + " "}}
	if err := sqlite.Apply(ctx, db, "notes", drift); err == nil {
		t.Fatal("checksum drift accepted")
	}
	broken := append(migrations, sqlite.Migration{ID: "second", SQL: "CREATE TABLE partial(id TEXT); INSERT INTO missing_table VALUES(1);"})
	if err := sqlite.Apply(ctx, db, "notes", broken); err == nil {
		t.Fatal("broken migration succeeded")
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name='partial'").Scan(&count); err != nil || count != 0 {
		t.Fatal("migration did not roll back", err, count)
	}
	if err := sqlite.Check(ctx, db, "notes", migrations); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyStoreAndSymlinks(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	path := filepath.Join(root, "state.db")
	db, err := sqlite.Create(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE notes(id TEXT)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	read, err := sqlite.Open(ctx, path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	if _, err := read.Exec("INSERT INTO notes VALUES('no')"); err == nil {
		t.Fatal("read-only store accepted write")
	}
	link := filepath.Join(root, "linked.db")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.Open(ctx, link, false); err == nil {
		t.Fatal("symlink database accepted")
	}
}
