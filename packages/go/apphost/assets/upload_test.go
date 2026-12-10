package assets

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestConcurrentUploadCommitsOneOriginalAndReceipt(t *testing.T) {
	store, db, _ := assetFixture(t)
	ctx := context.Background()
	input := Upload{RequestID: "upload-once", Filename: "note.txt", MIME: "text/plain", Data: []byte("synthetic original"), MaxBytes: 1000}
	ids := make(chan string, 20)
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() {
			f, err := store.UploadLibrary(ctx, "owner", input)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- f.ID
		})
	}
	workers.Wait()
	close(ids)
	id := ""
	for next := range ids {
		if id != "" && id != next {
			t.Fatal("upload duplicated")
		}
		id = next
	}
	if count(t, db, "SELECT count(*) FROM asset_upload_receipts") != 1 {
		t.Fatal("upload receipts duplicated")
	}
	file, _, err := store.Content(ctx, "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	input.Data = []byte("changed")
	if _, err := store.UploadLibrary(ctx, "owner", input); err == nil {
		t.Fatal("same receipt accepted different file")
	}
	if _, _, err := store.Content(ctx, "other-owner", id); err == nil {
		t.Fatal("foreign original accessible")
	}
}
func TestFailedUploadTransactionRetainsReservedBytesWithoutFalseReceipt(t *testing.T) {
	store, db, _ := assetFixture(t)
	ctx := context.Background()
	if _, err := db.Exec(`CREATE TRIGGER reject_upload BEFORE INSERT ON asset_upload_receipts BEGIN SELECT RAISE(ABORT,'synthetic failure');END`); err != nil {
		t.Fatal(err)
	}
	input := Upload{RequestID: "reserved-once", Filename: "note.txt", MIME: "text/plain", Data: []byte("reserved original"), MaxBytes: 1000}
	if _, err := store.UploadLibrary(ctx, "owner", input); err == nil {
		t.Fatal("receipt failure ignored")
	}
	if count(t, db, "SELECT count(*) FROM asset_upload_receipts") != 0 {
		t.Fatal("false receipt")
	}
	changed := input
	changed.Data = []byte("other bytes")
	if _, err := store.UploadLibrary(ctx, "owner", changed); err == nil {
		t.Fatal("reserved original overwritten")
	}
	if _, err := db.Exec("DROP TRIGGER reject_upload"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UploadLibrary(ctx, "owner", input); err != nil {
		t.Fatal("identical reserved bytes could not recover", err)
	}
}
func TestAssetsUpgradeIsExplicitAndPreservesAllLegacyChecksums(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "service.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all := Migrations()
	legacy := all[:len(all)-1]
	if len(legacy) != 21 {
		t.Fatal("unreviewed historical prefix")
	}
	if err := sqlite.Apply(ctx, db, "assets", legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, db, root); err == nil {
		t.Fatal("startup silently upgraded old storage")
	}
	if count(t, db, "SELECT count(*) FROM sqlite_master WHERE name='asset_upload_receipts'") != 0 {
		t.Fatal("startup mutated schema")
	}
	if err := sqlite.Apply(ctx, db, "assets", all); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, db, root); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query("SELECT position,version,checksum FROM _fpl_service_schema WHERE position<21 ORDER BY position")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var position int
		var id, checksum string
		if err := rows.Scan(&position, &id, &checksum); err != nil {
			t.Fatal(err)
		}
		if legacy[position].ID != id || legacy[position].Checksum() != checksum {
			t.Fatal("legacy schema rewritten")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
