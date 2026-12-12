package sourceassets

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestSourceOriginalReadFrozenV1(t *testing.T) {
	// Captured from a synthetic aa45b67 import. Seed both rows directly so a
	// change to the writer and reader together cannot mask an incompatible read.
	const owner = "historical-owner"
	const id = "e26a9842-ab52-4ced-b101-de1530204f00"
	const key = "1a285d88-24b5-57d5-afbe-02596a999523"
	const digest = "a9defaa917369e71beb4837072ee1ab1949864df141ceb1dfbefd0e591fbe187"
	const locator = "source-7fa6ce6140ea30990fc026affa02868e5e16c22500bcf707d88ecc3f69d29bfa"
	raw, err := os.ReadFile("testdata/source-original-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _, db := fixtureAssets(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := db.ExecContext(t.Context(), q, args...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`INSERT INTO visual_assets(id,owner_user_id,original_filename,display_name,media_kind,mime_type,byte_size,revision,storage_key,storage_version,created_at,updated_at)
 VALUES(?,?,'原件0.png','Renamed','image','image/png',128,5,?,3,'2026-01-01 00:00:00','2026-02-02 00:00:00')`, id, owner, locator)
	exec(`INSERT INTO asset_upload_receipts(id,owner_user_id,fingerprint,asset_id,result,created_at)
 VALUES(?,?,?,?,?,'2026-01-03 00:00:00')`, key, owner, digest, id, string(raw))
	store := SourceOriginalBindings{DB: db, Application: "dsh-video-editor"}
	lookup := func() (Binding, error) { return store.LookupSourceOriginal(t.Context(), owner, id) }
	b, err := lookup()
	if err != nil || b.Owner != owner || b.AssetID != id || b.Application != store.Application || b.Locator != locator || b.Filename != "原件0.png" {
		t.Fatal(b, err)
	}
	conflict := func() {
		t.Helper()
		got, err := lookup()
		var problem *fault.Error
		if got != (Binding{}) || !errors.As(err, &problem) || problem.Status != 409 || problem.Code != "source_original_binding_conflict" {
			t.Fatal("expected rejected evidence", got, err)
		}
	}
	exec("UPDATE visual_assets SET revision=3 WHERE id=?", id)
	conflict()
	exec("UPDATE visual_assets SET revision=4 WHERE id=?", id)
	if got, err := lookup(); err != nil || got != b {
		t.Fatal("equal revision", got, err)
	}
	// Recompute the digest so each mutation reaches the envelope checks.
	for _, body := range []string{
		string(raw) + " ",
		string(raw) + "{}",
		strings.Replace(string(raw), `"Schema":1`, `"Schema":1,"Extra":1`, 1),
		strings.Replace(string(raw), "fpl-source-original-binding-v1", "visual-source-original-binding-v1", 1),
	} {
		exec("UPDATE asset_upload_receipts SET fingerprint=?,result=? WHERE id=?", fmt.Sprintf("%x", sha256.Sum256([]byte(body))), body, key)
		conflict()
	}
}
