package sourcebusiness

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func archivedDatabaseFixture(t *testing.T) ArchivedDatabaseRequest {
	t.Helper()
	reader, q := readFixture(t)
	ctx := context.Background()
	base := filepath.Dir(q.SnapshotRoot)
	manifest := filepath.Join(base, "archive-manifest.json")
	raw, _ := json.Marshal(map[string]any{"files": map[string]any{"frozen/source.db": map[string]any{"bytes": q.Database.Bytes, "sha256": q.Database.SHA256, "mode": 0600}}, "symlinks": map[string]string{}})
	if e := os.WriteFile(manifest, raw, 0600); e != nil {
		t.Fatal(e)
	}
	targetBase, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(targetBase, 0700)
	target := filepath.Join(targetBase, "archive")
	receipt, e := PreserveTree(ctx, TreeContract{Provider: "synthetic-history", SourceRevision: reader.Contract.SourceRevision, RootRelative: "frozen", MaximumFiles: 10, MaximumBytes: 16 << 20, MaximumFileBytes: 16 << 20}, TreeRequest{SnapshotRoot: base, Manifest: evidence(t, manifest), Destination: target})
	if e != nil {
		t.Fatal(e)
	}
	return ArchivedDatabaseRequest{Root: target, Receipt: receipt, Database: "source.db", TempDir: q.TempDir}
}
func TestArchivedDatabaseReadsOnlyVerifiedScratchAndLeavesOriginalClosed(t *testing.T) {
	q := archivedDatabaseFixture(t)
	var binding Binding
	called := false
	e := WithArchivedDatabase(context.Background(), q, func(db *sql.DB, b Binding) error {
		called = true
		binding = b
		var raw string
		if e := db.QueryRow("SELECT value FROM facts").Scan(&raw); e != nil {
			t.Fatal(e)
		}
		if raw != `{"id":9007199254740993,"whole":1.0}` {
			t.Fatal("lexical value changed")
		}
		if _, e := db.Exec("DELETE FROM facts"); e == nil {
			t.Fatal("scratch writable")
		}
		return nil
	})
	if e != nil || !called {
		t.Fatal(e)
	}
	if binding.Validate() == nil {
		t.Fatal("callback evidence outlived verified read")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, e = os.Stat(filepath.Join(q.Root, "files/source.db"+suffix)); !os.IsNotExist(e) {
			t.Fatal("opened archived DB with SQLite", suffix)
		}
	}
}
func TestArchivedDatabaseRejectsWrongScopeAndChangesBeforePublishing(t *testing.T) {
	for _, kind := range []string{"traversal", "missing-db", "wrong-receipt", "changed-after-read", "extra-file"} {
		t.Run(kind, func(t *testing.T) {
			q := archivedDatabaseFixture(t)
			switch kind {
			case "traversal":
				q.Database = "../source.db"
			case "missing-db":
				q.Database = "other.db"
			case "wrong-receipt":
				q.Receipt.Bytes++
			}
			called := false
			e := WithArchivedDatabase(context.Background(), q, func(_ *sql.DB, _ Binding) error {
				called = true
				switch kind {
				case "changed-after-read":
					p := filepath.Join(q.Root, "files/source.db")
					os.Chmod(p, 0600)
					os.WriteFile(p, []byte("changed"), 0600)
				case "extra-file":
					os.WriteFile(filepath.Join(q.Root, "files/unclaimed"), []byte("extra"), 0400)
				}
				return nil
			})
			if e == nil {
				t.Fatal("unverified read published")
			}
			if (kind == "traversal" || kind == "missing-db" || kind == "wrong-receipt") && called {
				t.Fatal("unauthorized selection reached callback")
			}
		})
	}
}
