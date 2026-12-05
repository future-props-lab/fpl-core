package sourceimport

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const assetsOwner = "11111111-1111-4111-8111-111111111111"
const assetsOtherOwner = "22222222-2222-4222-8222-222222222222"
const assetsOne = "33333333-3333-4333-8333-333333333333"

func assetsFixture(t *testing.T, setup func(*sql.DB)) AssetsReadRequest {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if os.Chmod(root, 0700) != nil {
		t.Fatal("private test root")
	}
	r := AssetsReadRequest{SnapshotRoot: root, Manifest: AssetsFileEvidence{Path: filepath.Join(root, "manifest.json")}, Identity: AssetsFileEvidence{Path: filepath.Join(root, assetsIdentityRelative)}, Assets: AssetsFileEvidence{Path: filepath.Join(root, assetsDBRelative)}, SourceRevision: AssetsSourceRevision, TempDir: root}
	for _, file := range []AssetsFileEvidence{r.Identity, r.Assets} {
		if e := os.MkdirAll(filepath.Dir(file.Path), 0700); e != nil {
			t.Fatal(e)
		}
	}
	identity, e := sql.Open("sqlite", r.Identity.Path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = identity.Exec(assetsIdentityDDL); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{assetsOwner, assetsOtherOwner} {
		_, e = identity.Exec(`INSERT INTO users(id,username,username_normalized,display_name,avatar_relative_path,avatar_content_type,avatar_content_sha256,password_hash,status,is_platform_admin,platform_role,must_change_password,revision,created_at,updated_at) VALUES(?,?,?,'','','','','synthetic','active',0,'user',0,1,'2026-01-01','2026-01-01')`, id, id, id)
		if e != nil {
			t.Fatal(e)
		}
	}
	identity.Close()
	db, e := sql.Open("sqlite", r.Assets.Path)
	if e != nil {
		t.Fatal(e)
	}
	for _, ddl := range assetsDDL {
		if _, e = db.Exec(ddl); e != nil {
			t.Fatal(e)
		}
	}
	for _, v := range assetsLedger {
		if _, e = db.Exec("INSERT INTO _fpl_service_schema VALUES(?,?,?,?)", v.Position, v.Service, v.Version, v.Checksum); e != nil {
			t.Fatal(e)
		}
	}
	if setup != nil {
		setup(db)
	}
	db.Close()
	assetsRefreshFixture(t, &r, nil)
	return r
}
func assetsRefreshFixture(t *testing.T, r *AssetsReadRequest, extra map[string]assetsManifestEntry) {
	t.Helper()
	files := map[string]assetsManifestEntry{}
	for _, entry := range []struct {
		v   *AssetsFileEvidence
		rel string
	}{{&r.Identity, assetsIdentityRelative}, {&r.Assets, assetsDBRelative}} {
		raw, e := os.ReadFile(entry.v.Path)
		if e != nil {
			t.Fatal(e)
		}
		entry.v.Bytes = int64(len(raw))
		entry.v.SHA256 = credentialsSHA(raw)
		files[entry.rel] = assetsManifestEntry{entry.v.Bytes, entry.v.SHA256, 0600}
	}
	for p, v := range extra {
		files[p] = v
	}
	raw, e := json.Marshal(map[string]any{"files": files, "symlinks": map[string]string{}})
	if e != nil {
		t.Fatal(e)
	}
	if os.WriteFile(r.Manifest.Path, raw, 0600) != nil {
		t.Fatal("fixture")
	}
	r.Manifest.Bytes = int64(len(raw))
	r.Manifest.SHA256 = credentialsSHA(raw)
}
func assetsFixtureInsert(t *testing.T, db *sql.DB, table string, values map[string]any) {
	t.Helper()
	rows, e := db.Query("PRAGMA table_info(" + assetsQuote(table) + ")")
	if e != nil {
		t.Fatal(e)
	}
	cols := []string{}
	args := []any{}
	marks := []string{}
	for rows.Next() {
		var cid, nn, pk int
		var col, kind string
		var def any
		if rows.Scan(&cid, &col, &kind, &nn, &def, &pk) != nil {
			t.Fatal("schema")
		}
		v, ok := values[col]
		if !ok && nn != 0 {
			switch kind {
			case "INTEGER", "BOOLEAN":
				v = int64(1)
			case "DATETIME":
				v = "2026-01-01 12:34:56.123456"
			case "JSON":
				v = `{"opaque":9007199254740993}`
			default:
				v = "synthetic"
			}
		}
		cols = append(cols, assetsQuote(col))
		args = append(args, v)
		marks = append(marks, "?")
	}
	rows.Close()
	if _, e = db.Exec("INSERT INTO "+assetsQuote(table)+" ("+strings.Join(cols, ",")+") VALUES ("+strings.Join(marks, ",")+")", args...); e != nil {
		t.Fatal(e)
	}
}
func TestAssetsReaderPinsOriginalSchemaAndLosslessTypedFacts(t *testing.T) {
	r := assetsFixture(t, func(db *sql.DB) {
		assetsFixtureInsert(t, db, "visual_assets", map[string]any{"id": assetsOne, "owner_user_id": assetsOwner, "storage_key": "original-key", "sort_order": int64(9007199254740993), "byte_size": int64(9007199254740993), "storage_version": int64(2)})
		if _, e := db.Exec("CREATE TABLE extra_history(owner_user_id TEXT,big INTEGER,real REAL,raw TEXT,blob BLOB,unknown JSON)"); e != nil {
			t.Fatal(e)
		}
		if _, e := db.Exec("INSERT INTO extra_history VALUES(?,?,?,?,?,?)", assetsOtherOwner, int64(9007199254740993), 0.125, string([]byte{0xff, 0x00}), []byte{0x00, 0xff}, `{"hidden":{"value":9007199254740993}}`); e != nil {
			t.Fatal(e)
		}
	})
	snapshot, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	if snapshot.Summary().Tables != 37 || snapshot.Summary().UnknownTables != 1 || snapshot.Summary().Accounts != 2 {
		t.Fatal("schema inventory wrong")
	}
	row := assetsTestFact(t, snapshot, "extra_history", 0)
	if row.RowID == nil || *row.RowID != 1 {
		t.Fatal("original rowid discarded")
	}
	if row.Cells["big"].Value != "9007199254740993" || row.Cells["real"].Value != "3fc0000000000000" || row.Cells["raw"].Value != base64.StdEncoding.EncodeToString([]byte{0xff, 0x00}) || row.Cells["blob"].Type != "blob" {
		t.Fatal("typed values changed")
	}
	if _, e = json.Marshal(snapshot); e == nil {
		t.Fatal("snapshot exposed private rows")
	}
	left, _ := filepath.Glob(filepath.Join(r.TempDir, "fpl-assets-metadata-*"))
	if len(left) != 1 {
		t.Fatal("owned private DB copy missing before Close")
	}
}
func TestAssetsReaderRejectsBadEvidenceSchemaLedgerAndLimits(t *testing.T) {
	cases := map[string]func(*testing.T, *AssetsReadRequest){"sha": func(t *testing.T, r *AssetsReadRequest) { r.Assets.SHA256 = strings.Repeat("0", 64) }, "size": func(t *testing.T, r *AssetsReadRequest) { r.Identity.Bytes++ }, "revision": func(t *testing.T, r *AssetsReadRequest) { r.SourceRevision = "unknown" }, "db-limit": func(t *testing.T, r *AssetsReadRequest) { r.Assets.Bytes = assetsMaxDatabaseBytes + 1 }, "wal": func(t *testing.T, r *AssetsReadRequest) { os.WriteFile(r.Assets.Path+"-wal", []byte("pending"), 0600) }, "symlink": func(t *testing.T, r *AssetsReadRequest) {
		os.Rename(r.Assets.Path, r.Assets.Path+".old")
		os.Symlink(r.Assets.Path+".old", r.Assets.Path)
	}, "ledger": func(t *testing.T, r *AssetsReadRequest) {
		db, _ := sql.Open("sqlite", r.Assets.Path)
		db.Exec("UPDATE _fpl_service_schema SET checksum='bad' WHERE position=0")
		db.Close()
		assetsRefreshFixture(t, r, nil)
	}, "columns": func(t *testing.T, r *AssetsReadRequest) {
		db, _ := sql.Open("sqlite", r.Assets.Path)
		db.Exec("ALTER TABLE visual_assets ADD COLUMN drift TEXT")
		db.Close()
		assetsRefreshFixture(t, r, nil)
	}}
	for name, modify := range cases {
		t.Run(name, func(t *testing.T) {
			r := assetsFixture(t, nil)
			modify(t, &r)
			if s, e := assetsTestRead(t, context.Background(), r); e == nil || s.state != nil {
				t.Fatal("bad source accepted")
			}
		})
	}
	r := assetsFixture(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := assetsTestRead(t, ctx, r); e != context.Canceled {
		t.Fatal(e)
	}
}

func TestAssetsReaderResourceBoundsBeforeRowMaterialization(t *testing.T) {
	r := assetsFixture(t, func(db *sql.DB) {
		if _, e := db.Exec("CREATE TABLE oversized_history(value BLOB)"); e != nil {
			t.Fatal(e)
		}
		if _, e := db.Exec("INSERT INTO oversized_history VALUES(zeroblob(?))", assetsMaxCellBytes+1); e != nil {
			t.Fatal(e)
		}
	})
	if snapshot, e := assetsTestRead(t, context.Background(), r); e == nil || snapshot.state != nil {
		t.Fatal("oversized cell accepted")
	}
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("CREATE TABLE budget_test(value TEXT);INSERT INTO budget_test VALUES('one')"); e != nil {
		t.Fatal(e)
	}
	for _, budget := range []struct{ rows, total, cells int }{{assetsMaxRows, 0, 0}, {0, assetsMaxStreamBytes, 0}, {0, 0, assetsMaxCells}} {
		rows, total, cells := budget.rows, budget.total, budget.cells
		if e := assetsScanFacts(context.Background(), db, "budget_test", []string{"value"}, &rows, &total, &cells, func(assetsFact) error { return nil }); e == nil {
			t.Fatal("total source budget silently truncated")
		}
	}
}

func assetsTestRead(t *testing.T, ctx context.Context, r AssetsReadRequest) (AssetsSnapshot, error) {
	t.Helper()
	s, e := ReadAssetsSnapshot(ctx, r)
	if e == nil {
		t.Cleanup(func() { s.Close() })
	}
	return s, e
}
func assetsTestFact(t *testing.T, s AssetsSnapshot, table string, index int) assetsFact {
	t.Helper()
	s.state.disk.mu.RLock()
	defer s.state.disk.mu.RUnlock()
	want := s.state.tables[table].Rows[index].SHA256
	var out assetsFact
	if e := s.state.eachFact(context.Background(), table, func(f assetsFact) error {
		if f.SHA256 == want {
			out = f
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if out.SHA256 == "" {
		t.Fatal("fact missing")
	}
	return out
}
