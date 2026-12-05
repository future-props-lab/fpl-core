package sourcearchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/sourceimport"
)

const ownerA = "11111111-1111-4111-8111-111111111111"
const ownerB = "22222222-2222-4222-8222-222222222222"

// The fixture reads the canonical frozen generated metadata rather than keeping
// another schema/ledger copy. Production still uses only sourceimport's reader.
func fixture(t *testing.T, setup func(*sql.DB)) (sourceimport.AssetsSnapshot, sourceimport.AssetsPlan, string) {
	t.Helper()
	base, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(base, 0700)
	file, e := parser.ParseFile(token.NewFileSet(), "../sourceimport/assets_schema.go", nil, 0)
	if e != nil {
		t.Fatal(e)
	}
	values := map[string]ast.Expr{}
	for _, d := range file.Decls {
		if g, ok := d.(*ast.GenDecl); ok {
			for _, v := range g.Specs {
				if v, ok := v.(*ast.ValueSpec); ok {
					for i, n := range v.Names {
						if i < len(v.Values) {
							values[n.Name] = v.Values[i]
						}
					}
				}
			}
		}
	}
	text := func(x ast.Expr) string {
		v, e := strconv.Unquote(x.(*ast.BasicLit).Value)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	identityRel := ".runtime/independent-services/targets/identity/service.db"
	assetsRel := ".runtime/independent-services/targets/assets/service.db"
	for _, r := range []string{identityRel, assetsRel} {
		if e = os.MkdirAll(filepath.Dir(filepath.Join(base, r)), 0700); e != nil {
			t.Fatal(e)
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(base, identityRel))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(text(values["assetsIdentityDDL"])); e != nil {
		t.Fatal(e)
	}
	for _, owner := range []string{ownerA, ownerB} {
		_, e = db.Exec(`INSERT INTO users(id,username,username_normalized,display_name,avatar_relative_path,avatar_content_type,avatar_content_sha256,password_hash,status,is_platform_admin,platform_role,must_change_password,revision,created_at,updated_at)VALUES(?,?,?,'','','','','synthetic','active',0,'user',0,1,'2026','2026')`, owner, owner, owner)
		if e != nil {
			t.Fatal(e)
		}
	}
	db.Close()
	db, e = sql.Open("sqlite", filepath.Join(base, assetsRel))
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range values["assetsDDL"].(*ast.CompositeLit).Elts {
		v := v.(*ast.KeyValueExpr)
		if _, e = db.Exec(text(v.Value)); e != nil {
			t.Fatal(e)
		}
	}
	for _, v := range values["assetsLedger"].(*ast.CompositeLit).Elts {
		v := v.(*ast.CompositeLit)
		n, e := strconv.Atoi(v.Elts[0].(*ast.BasicLit).Value)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec("INSERT INTO _fpl_service_schema VALUES(?,?,?,?)", n, text(v.Elts[1]), text(v.Elts[2]), text(v.Elts[3])); e != nil {
			t.Fatal(e)
		}
	}
	if setup != nil {
		setup(db)
	}
	db.Close()
	files := map[string]any{}
	evidence := func(rel string) sourceimport.AssetsFileEvidence {
		b, e := os.ReadFile(filepath.Join(base, rel))
		if e != nil {
			t.Fatal(e)
		}
		files[rel] = map[string]any{"bytes": len(b), "sha256": digest(b), "mode": 0600}
		return sourceimport.AssetsFileEvidence{Path: filepath.Join(base, rel), Bytes: int64(len(b)), SHA256: digest(b)}
	}
	id, assets := evidence(identityRel), evidence(assetsRel)
	raw, e := json.Marshal(map[string]any{"files": files, "symlinks": map[string]string{}})
	if e != nil {
		t.Fatal(e)
	}
	mp := filepath.Join(base, "manifest.json")
	os.WriteFile(mp, raw, 0600)
	copies := filepath.Join(base, "copies")
	os.Mkdir(copies, 0700)
	snap, e := sourceimport.ReadAssetsSnapshot(context.Background(), sourceimport.AssetsReadRequest{SnapshotRoot: base, SourceRevision: sourceimport.AssetsSourceRevision, Manifest: sourceimport.AssetsFileEvidence{Path: mp, Bytes: int64(len(raw)), SHA256: digest(raw)}, Identity: id, Assets: assets, TempDir: copies})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { snap.Close() })
	plan, e := sourceimport.PlanAssetsImport(context.Background(), snap, sourceimport.AssetsPlanRequest{OwnerID: ownerA})
	if e != nil {
		t.Fatal(e)
	}
	return snap, plan, copies
}
func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(parent, 0700)
	path := filepath.Join(parent, "archive")
	s, e := Initialize(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}
func exec(t *testing.T, db *sql.DB, sql string, args ...any) {
	t.Helper()
	if _, e := db.Exec(sql, args...); e != nil {
		t.Fatal(e)
	}
}
