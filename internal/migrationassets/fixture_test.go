package migrationassets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/sourcearchive"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
)

const ownerA = "11111111-1111-4111-8111-111111111111"
const ownerB = "22222222-2222-4222-8222-222222222222"
const assetA = "33333333-3333-4333-8333-333333333333"
const assetA2 = "44444444-4444-4444-8444-444444444444"
const assetB = "55555555-5555-4555-8555-555555555555"
const assetsRelative = ".runtime/independent-services/targets/assets/"
const identityRelative = ".runtime/independent-services/targets/identity/service.db"

type synthetic struct {
	request   sourceimport.AssetsReadRequest
	snapshot  sourceimport.AssetsSnapshot
	plan      sourceimport.AssetsPlan
	originals map[string]string
	body      []byte
	size      int64
	sha       string
}

// Synthetic SQL is obtained from the canonical generated Source metadata, not
// from a second handwritten schema or a replacement row decoder.
func sourceFixture(t *testing.T, large bool, mutations ...func(*sql.DB)) synthetic {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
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
	for _, r := range []string{identityRelative, assetsRelative + "service.db"} {
		if e = os.MkdirAll(filepath.Dir(filepath.Join(root, r)), 0700); e != nil {
			t.Fatal(e)
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(root, identityRelative))
	if e != nil {
		t.Fatal(e)
	}
	execute(t, db, text(values["assetsIdentityDDL"]))
	for _, owner := range []string{ownerA, ownerB} {
		execute(t, db, `INSERT INTO users(id,username,username_normalized,display_name,avatar_relative_path,avatar_content_type,avatar_content_sha256,password_hash,status,is_platform_admin,platform_role,must_change_password,revision,created_at,updated_at)VALUES(?,?,?,'','','','','synthetic','active',0,'user',0,1,'2026','2026')`, owner, owner, owner)
	}
	db.Close()
	db, e = sql.Open("sqlite", filepath.Join(root, assetsRelative+"service.db"))
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range values["assetsDDL"].(*ast.CompositeLit).Elts {
		execute(t, db, text(v.(*ast.KeyValueExpr).Value))
	}
	for _, v := range values["assetsLedger"].(*ast.CompositeLit).Elts {
		v := v.(*ast.CompositeLit)
		position, e := strconv.Atoi(v.Elts[0].(*ast.BasicLit).Value)
		if e != nil {
			t.Fatal(e)
		}
		execute(t, db, "INSERT INTO _fpl_service_schema VALUES(?,?,?,?)", position, text(v.Elts[1]), text(v.Elts[2]), text(v.Elts[3]))
	}
	body := []byte("synthetic 中文 original\n")
	filename, mime := "中文.txt", "text/plain"
	size := int64(len(body))
	sha := digest(body)
	specs := []struct{ id, owner, field, project string }{{assetA, ownerA, "project_id", "visual-owned"}, {assetA2, ownerA, "video_editor_project_id", "video-owned"}, {assetB, ownerB, "", ""}}
	if large {
		specs = specs[:1]
		size = (257 << 20) + 44
		body = make([]byte, 44)
		copy(body, "RIFF")
		binary.LittleEndian.PutUint32(body[4:], uint32(size-8))
		copy(body[8:], "WAVEfmt ")
		binary.LittleEndian.PutUint32(body[16:], 16)
		binary.LittleEndian.PutUint16(body[20:], 1)
		binary.LittleEndian.PutUint16(body[22:], 1)
		binary.LittleEndian.PutUint32(body[24:], 8000)
		binary.LittleEndian.PutUint32(body[28:], 16000)
		binary.LittleEndian.PutUint16(body[32:], 2)
		binary.LittleEndian.PutUint16(body[34:], 16)
		copy(body[36:], "data")
		binary.LittleEndian.PutUint32(body[40:], uint32(size-44))
		filename, mime = "large.wav", "audio/wav"
	}
	originals := map[string]string{}
	files := map[string]any{}
	for _, spec := range specs {
		placement := "library/assets/"
		switch spec.field {
		case "project_id":
			placement = "applications/visual-workshop/projects/" + spec.project + "/assets/"
		case "video_editor_project_id":
			placement = "applications/video-editor/projects/" + spec.project + "/assets/"
		}
		rel := assetsRelative + "accounts/" + spec.owner + "/" + placement + "key-" + spec.id
		path := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(path), 0700)
		if e = os.WriteFile(path, body, 0600); e != nil {
			t.Fatal(e)
		}
		if large {
			f, e := os.OpenFile(path, os.O_RDWR, 0600)
			if e != nil {
				t.Fatal(e)
			}
			if e = f.Truncate(size); e != nil {
				t.Fatal(e)
			}
			h := newDigest()
			if _, e = io.CopyBuffer(h, io.NewSectionReader(f, 0, size), make([]byte, 64<<10)); e != nil {
				t.Fatal(e)
			}
			sha = hashString(h)
			f.Close()
		}
		originals[spec.id] = path
		files[rel] = map[string]any{"bytes": size, "sha256": sha, "mode": 0600}
		row := map[string]any{"id": spec.id, "owner_user_id": spec.owner, "storage_key": "key-" + spec.id, "storage_version": int64(2), "byte_size": size, "original_filename": filename, "mime_type": mime, "description": string([]byte{0xff, 0}), "sort_order": int64(9007199254740993)}
		if spec.field != "" {
			row[spec.field] = spec.project
		}
		insert(t, db, "visual_assets", row)
	}
	insert(t, db, "asset_reference_sets", map[string]any{"id": "historic-set", "owner_user_id": ownerA, "service_id": "visual", "resource_kind": "history", "resource_id": "old-project"})
	insert(t, db, "asset_reference_intents", map[string]any{"id": "unknown-intent", "owner_user_id": ownerA, "service_id": "visual", "reference_set_id": "historic-set", "state": "unknown", "prepared_result": `{"integer":9007199254740993,"real":1.0}`})
	for _, mutate := range mutations {
		mutate(db)
	}
	execute(t, db, "CREATE TABLE future_history(owner_user_id TEXT,value TEXT)")
	execute(t, db, "INSERT INTO future_history VALUES(?,?)", "unknown-owner", string([]byte{0xff, 0}))
	execute(t, db, "INSERT INTO future_history VALUES(NULL,?)", `{"global":9007199254740993}`)
	db.Close()
	evidence := func(rel string) sourceimport.AssetsFileEvidence {
		raw, e := os.ReadFile(filepath.Join(root, rel))
		if e != nil {
			t.Fatal(e)
		}
		files[rel] = map[string]any{"bytes": len(raw), "sha256": digest(raw), "mode": 0600}
		return sourceimport.AssetsFileEvidence{Path: filepath.Join(root, rel), Bytes: int64(len(raw)), SHA256: digest(raw)}
	}
	identity, assets := evidence(identityRelative), evidence(assetsRelative+"service.db")
	manifest, _ := json.Marshal(map[string]any{"files": files, "symlinks": map[string]string{}})
	mp := filepath.Join(root, "manifest.json")
	os.WriteFile(mp, manifest, 0600)
	copies := filepath.Join(root, "copies")
	os.Mkdir(copies, 0700)
	request := sourceimport.AssetsReadRequest{SnapshotRoot: root, SourceRevision: sourceimport.AssetsSourceRevision, Manifest: sourceimport.AssetsFileEvidence{Path: mp, Bytes: int64(len(manifest)), SHA256: digest(manifest)}, Identity: identity, Assets: assets, TempDir: copies}
	snapshot, e := sourceimport.ReadAssetsSnapshot(context.Background(), request)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { snapshot.Close() })
	plan, e := sourceimport.PlanAssetsImport(context.Background(), snapshot, sourceimport.AssetsPlanRequest{OwnerID: ownerA})
	if e != nil {
		t.Fatal(e)
	}
	return synthetic{request, snapshot, plan, originals, body, size, sha}
}
func execute(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, e := db.Exec(query, args...); e != nil {
		t.Fatal(e)
	}
}
func insert(t *testing.T, db *sql.DB, table string, values map[string]any) {
	t.Helper()
	rows, e := db.Query(`PRAGMA table_info("` + table + `")`)
	if e != nil {
		t.Fatal(e)
	}
	var columns, marks []string
	var args []any
	for rows.Next() {
		var cid, nn, pk int
		var name, kind string
		var def any
		if e = rows.Scan(&cid, &name, &kind, &nn, &def, &pk); e != nil {
			t.Fatal(e)
		}
		v, ok := values[name]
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
		columns = append(columns, `"`+name+`"`)
		marks = append(marks, "?")
		args = append(args, v)
	}
	rows.Close()
	execute(t, db, "INSERT INTO "+table+"("+strings.Join(columns, ",")+")VALUES("+strings.Join(marks, ",")+")", args...)
}

type destination struct {
	service                  *Service
	archive                  *sourcearchive.Store
	custody                  *custody.Store
	archiveRoot, custodyRoot string
}

func targets(t *testing.T) destination {
	t.Helper()
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(parent, 0700)
	archiveRoot, custodyRoot := filepath.Join(parent, "facts"), filepath.Join(parent, "custody")
	a, e := sourcearchive.Initialize(context.Background(), archiveRoot)
	if e != nil {
		t.Fatal(e)
	}
	c, e := custody.Initialize(context.Background(), custodyRoot)
	if e != nil {
		t.Fatal(e)
	}
	service, e := New(a, c)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.Close(); c.Close() })
	return destination{service, a, c, archiveRoot, custodyRoot}
}

func newDigest() hash.Hash          { return sha256.New() }
func hashString(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }
