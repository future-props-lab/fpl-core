package workshopschema

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyImportKeepsDateTimeReadableAndRemapsOnlyOwnership(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	source, err := sqlite.Create(ctx, filepath.Join(root, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := sqlite.Create(ctx, filepath.Join(root, "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	for _, db := range []*sql.DB{source, target} {
		if _, err = db.Exec(`CREATE TABLE sample(id TEXT PRIMARY KEY,owner_user_id TEXT,created_at DATETIME,body TEXT)`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = source.Exec(`INSERT INTO sample VALUES('id','old','2026-10-14 05:15:23.643925','unchanged')`); err != nil {
		t.Fatal(err)
	}
	if err = importLegacyService(ctx, source, target, "old", "new", nil); err != nil {
		t.Fatal(err)
	}
	var owner, stamp, body string
	if err = target.QueryRow(`SELECT owner_user_id,CAST(created_at AS TEXT),body FROM sample`).Scan(&owner, &stamp, &body); err != nil {
		t.Fatal(err)
	}
	if owner != "new" || stamp != "2026-10-14T05:15:23.643925Z" || body != "unchanged" {
		t.Fatal("legacy field preservation failed")
	}
}
