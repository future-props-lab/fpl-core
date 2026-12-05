package sourcebusiness

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func evidence(t *testing.T, path string) FileEvidence {
	t.Helper()
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(raw)
	return FileEvidence{path, int64(len(raw)), hex.EncodeToString(sum[:])}
}
func readFixture(t *testing.T) (Reader, Request) {
	t.Helper()
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(base, 0700)
	source := filepath.Join(base, "frozen")
	temp := filepath.Join(base, "scratch")
	os.Mkdir(source, 0700)
	os.Mkdir(temp, 0700)
	path := filepath.Join(source, "source.db")
	db, e := sqlite.Create(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`CREATE TABLE facts(owner TEXT NOT NULL, value TEXT NOT NULL); INSERT INTO facts VALUES('synthetic-owner','{"id":9007199254740993,"whole":1.0}')`); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	os.Chmod(path, 0400)
	file := evidence(t, path)
	manifest := filepath.Join(base, "manifest.json")
	raw, _ := json.Marshal(map[string]any{"files": map[string]any{"source.db": map[string]any{"bytes": file.Bytes, "sha256": file.SHA256, "mode": 0600}}, "symlinks": map[string]string{}})
	if e = os.WriteFile(manifest, raw, 0600); e != nil {
		t.Fatal(e)
	}
	os.Chmod(source, 0500)
	t.Cleanup(func() { _ = os.Chmod(source, 0700) })
	return Reader{Contract{"synthetic-provider", strings.Repeat("a", 40), "source.db", 4 << 20}}, Request{source, evidence(t, manifest), file, temp}
}

func TestReaderBindsRealBytesReadOnlySQLAndExpiresEvidence(t *testing.T) {
	r, q := readFixture(t)
	ctx := context.Background()
	var retained Binding
	e := r.WithVerifiedDatabase(ctx, q, func(db *sql.DB, b Binding) error {
		retained = b
		if b.Validate() != nil || b.Summary().DatabaseSHA256 != q.Database.SHA256 || b.Summary().ManifestSHA256 != q.Manifest.SHA256 {
			t.Fatal("binding")
		}
		var value string
		if e := db.QueryRow(`SELECT value FROM facts`).Scan(&value); e != nil || value != `{"id":9007199254740993,"whole":1.0}` {
			t.Fatalf("exact source value %s %v", value, e)
		}
		if _, e := db.Exec(`UPDATE facts SET value='changed'`); e == nil {
			t.Fatal("writable source reader")
		}
		if _, e := json.Marshal(b); e == nil {
			t.Fatal("serialized capability")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if retained.Validate() == nil || retained.Summary() != (Summary{}) {
		t.Fatal("escaped live binding")
	}
	if (Binding{}).Validate() == nil {
		t.Fatal("zero binding")
	}
	if actual := evidence(t, q.Database.Path); actual != q.Database {
		t.Fatal("source changed")
	}
	names, e := os.ReadDir(q.TempDir)
	if e != nil || len(names) != 0 {
		t.Fatal("private scratch leak", e)
	}
}

func TestReaderRefusesUnboundManifestJournalLinksAndOverlap(t *testing.T) {
	for _, scenario := range []string{"manifest", "database", "wal", "symlink", "overlap", "path"} {
		t.Run(scenario, func(t *testing.T) {
			r, q := readFixture(t)
			switch scenario {
			case "manifest":
				q.Manifest.SHA256 = strings.Repeat("0", 64)
			case "database":
				q.Database.SHA256 = strings.Repeat("0", 64)
			case "wal":
				os.Chmod(q.SnapshotRoot, 0700)
				os.WriteFile(q.Database.Path+"-wal", []byte("pending"), 0600)
			case "symlink":
				link := q.Database.Path + ".link"
				os.Chmod(q.SnapshotRoot, 0700)
				os.Symlink(q.Database.Path, link)
				q.Database.Path = link
			case "overlap":
				q.TempDir = q.SnapshotRoot
			case "path":
				r.Contract.DatabasePath = "../source.db"
			}
			called := false
			e := r.WithVerifiedDatabase(context.Background(), q, func(*sql.DB, Binding) error { called = true; return nil })
			if e == nil || called {
				t.Fatal("unbound source reached callback", e)
			}
		})
	}
}

func TestReaderLateSourceChangeCancellationAndParallelCopies(t *testing.T) {
	for _, scenario := range []string{"source", "manifest", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			r, q := readFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e := r.WithVerifiedDatabase(ctx, q, func(*sql.DB, Binding) error {
				if scenario == "cancel" {
					cancel()
					return nil
				}
				path := q.Database.Path
				if scenario == "manifest" {
					path = q.Manifest.Path
				}
				os.Chmod(path, 0600)
				return os.WriteFile(path, []byte("changed"), 0600)
			})
			if e == nil {
				t.Fatal("post-read source evidence accepted")
			}
		})
	}
	r, q := readFixture(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if e := r.WithVerifiedDatabase(context.Background(), q, func(db *sql.DB, _ Binding) error {
				var n int
				return db.QueryRow(`SELECT COUNT(*) FROM facts`).Scan(&n)
			}); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	denied := errors.New("provider schema denied")
	if e := r.WithVerifiedDatabase(context.Background(), q, func(*sql.DB, Binding) error { return denied }); !errors.Is(e, denied) {
		t.Fatal(e)
	}
}
