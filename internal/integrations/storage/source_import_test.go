package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type sourceTestMembers struct{ manifest, identity string }

func (m sourceTestMembers) VerifySourceMember(ctx context.Context, owner, manifest, identity string) error {
	if (owner != "owner-a" && owner != "owner-b") || manifest != m.manifest || identity != m.identity {
		return ErrSourceIntegrations
	}
	return ctx.Err()
}

type sourceReaderFixture struct {
	reader                     SourceAccountReader
	request                    SourceReadRequest
	root                       string
	sourceCipher, targetCipher *secrets.Cipher
}

func sourceTestInsert(t *testing.T, db *sql.DB, table string, values map[string]any) {
	t.Helper()
	rows, e := db.Query("PRAGMA table_info(" + sourceImportQuote(table) + ")")
	if e != nil {
		t.Fatal(e)
	}
	var columns []string
	var args []any
	for rows.Next() {
		var cid, nn, pk int
		var name, kind string
		var def any
		if rows.Scan(&cid, &name, &kind, &nn, &def, &pk) != nil {
			t.Fatal("columns")
		}
		value, exists := values[name]
		if !exists && (nn == 0 || def != nil) {
			continue
		}
		if !exists {
			switch kind {
			case "INTEGER", "BOOLEAN":
				value = 0
			case "JSON":
				value = "{}"
			case "DATETIME":
				value = "2026-12-05 12:34:56.000000"
			default:
				value = "synthetic"
			}
		}
		columns = append(columns, sourceImportQuote(name))
		args = append(args, value)
	}
	rows.Close()
	q := "INSERT INTO " + sourceImportQuote(table) + "(" + strings.Join(columns, ",") + ") VALUES(" + strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",") + ")"
	if _, e = db.Exec(q, args...); e != nil {
		t.Fatal(e)
	}
}
func integrationsSourceFixture(t *testing.T, mutate func(*sql.DB)) sourceReaderFixture {
	t.Helper()
	ctx := context.Background()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(base, 0700)
	root := filepath.Join(base, "frozen")
	path := filepath.Join(root, filepath.FromSlash(SourceIntegrationsPath))
	os.MkdirAll(filepath.Dir(path), 0700)
	db, e := sqlite.Create(ctx, path)
	if e != nil {
		t.Fatal(e)
	}
	if e = sqlite.Apply(ctx, db, "integrations", sourceIntegrationMigrations()); e != nil {
		t.Fatal(e)
	}
	sourceCipher, e := secrets.DecodeKey("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if e != nil {
		t.Fatal(e)
	}
	targetCipher, e := secrets.DecodeKey("Hx4dHBsaGRgXFhUUExIREA8ODQwLCgkIBwYFBAMCAQA=")
	if e != nil {
		t.Fatal(e)
	}
	secret, _ := sourceCipher.Encrypt("SYNTHETIC-PRIVATE-SECRET")
	env, _ := sourceCipher.Encrypt(`{"TOKEN":"synthetic-env","EXACT":"9007199254740993"}`)
	for _, owner := range []string{"owner-a", "owner-b"} {
		sourceTestInsert(t, db, "integration_tool_apis", map[string]any{"id": "1tool-" + owner, "owner_user_id": owner, "name": "private-tool-" + owner, "method": "POST", "url": "https://synthetic.invalid/tool?value=%2F", "secret_ciphertext": secret, "parameters_schema": `{"id":9007199254740993,"whole":1.0,"future":{"preserved":true}}`, "enabled": 0, "revision": int64(9007199254740993)})
		sourceTestInsert(t, db, "integration_mcp_servers", map[string]any{"id": "2mcp-" + owner, "owner_user_id": owner, "name": "private-mcp-" + owner, "bearer_ciphertext": secret, "environment_ciphertext": env, "arguments": `["--inert"]`, "environment_keys": `["TOKEN","EXACT"]`})
		sourceTestInsert(t, db, "integration_mcp_tools", map[string]any{"id": "3tool-" + owner, "server_id": "2mcp-" + owner, "name": "native:tool", "input_schema": `{"minimum":9007199254740993}`})
		sourceTestInsert(t, db, "integration_skills", map[string]any{"id": "4skill-" + owner, "owner_user_id": owner, "name": "private-skill-" + owner, "default_version": "v1", "latest_version": "v2", "tags": `["保留"]`, "enabled": 0, "status": "healthy"})
		for _, v := range []string{"v1", "v2"} {
			sourceTestInsert(t, db, "integration_skill_versions", map[string]any{"id": "5version-" + owner + "-" + v, "skill_id": "4skill-" + owner, "version": v, "name": "private-skill-" + owner, "storage_path": "/INERT/UNTRUSTED/ABSOLUTE/" + owner + "/" + v, "content_sha256": strings.Repeat("a", 64), "file_count": 1, "expanded_bytes": 123})
		}
		sourceTestInsert(t, db, "integration_external_connections", map[string]any{"id": "6external-" + owner, "owner_user_id": owner, "name": "private-external-" + owner, "secret_ciphertext": secret, "enabled": 0})
		sourceTestInsert(t, db, "integration_checks", map[string]any{"id": "7check-" + owner, "owner_user_id": owner, "resource_id": "deleted-tool", "resource_kind": "tool_api", "summary": "old historical check", "ok": 0})
	}
	sourceTestInsert(t, db, "integration_validation_attempts", map[string]any{"id": "old-unknown", "owner_user_id": "owner-a", "scope": `{"state":"unknown","extension":9007199254740993}`, "status": "unknown"})
	sourceTestInsert(t, db, "integration_native_mcp_observations", map[string]any{"id": "global-history", "payload": `{"unowned":"keep-private"}`})
	if _, e = db.Exec(`CREATE TABLE future_unknown_global(id TEXT PRIMARY KEY,payload BLOB);INSERT INTO future_unknown_global VALUES('opaque',X'00FF01')`); e != nil {
		t.Fatal(e)
	}
	if mutate != nil {
		mutate(db)
	}
	db.Close()
	config := []byte("[security]\nsecrets_key='AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8='\n")
	configPath := filepath.Join(root, "backend", "config.toml")
	os.MkdirAll(filepath.Dir(configPath), 0700)
	os.WriteFile(configPath, config, 0600)
	dbRaw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	manifestPath := filepath.Join(base, "manifest.json")
	manifestFiles := map[string]any{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if !d.IsDir() {
			raw, e := os.ReadFile(p)
			if e != nil {
				t.Fatal(e)
			}
			relative, _ := filepath.Rel(root, p)
			manifestFiles[filepath.ToSlash(relative)] = map[string]any{"bytes": len(raw), "sha256": sourceImportHash(raw), "mode": 0600}
		}
		return nil
	})
	manifest, _ := json.Marshal(map[string]any{"files": manifestFiles, "symlinks": map[string]string{}})
	os.WriteFile(manifestPath, manifest, 0600)
	mf := sourcebusiness.FileEvidence{Path: manifestPath, Bytes: int64(len(manifest)), SHA256: sourceImportHash(manifest)}
	creds, e := sourceimport.ReadCredentials(ctx, sourceimport.CredentialsRequest{SnapshotRoot: root, SourceRevision: SourceIntegrationsRevision, Manifest: sourceimport.CredentialsFileEvidence{Path: mf.Path, Bytes: mf.Bytes, SHA256: mf.SHA256}, Config: sourceimport.CredentialsFileEvidence{Path: configPath, Bytes: int64(len(config)), SHA256: sourceImportHash(config)}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { creds.Close() })
	temp := filepath.Join(base, "temp")
	os.Mkdir(temp, 0700)
	request := SourceReadRequest{Business: sourcebusiness.Request{SnapshotRoot: root, Manifest: mf, Database: sourcebusiness.FileEvidence{Path: path, Bytes: int64(len(dbRaw)), SHA256: sourceImportHash(dbRaw)}, TempDir: temp}, SourceOwner: "owner-a", TargetAccount: "target-a", IdentitySHA256: strings.Repeat("b", 64)}
	reader := SourceAccountReader{Members: sourceTestMembers{mf.SHA256, request.IdentitySHA256}, Credentials: creds, TargetCipher: targetCipher, CheckStaging: func(ctx context.Context, b SourceImportBinding) error {
		if b.SourceOwner == "owner-a" && b.TargetAccount == "target-a" || b.SourceOwner == "owner-b" && b.TargetAccount == "target-b" {
			return ctx.Err()
		}
		return ErrSourceIntegrations
	}}
	return sourceReaderFixture{reader, request, root, sourceCipher, targetCipher}
}
func TestSourceIntegrationPlanReadsActual19TablesAndProjectsOneOwnerPrivately(t *testing.T) {
	f := integrationsSourceFixture(t, nil)
	ctx := context.Background()
	p, e := f.reader.Plan(ctx, f.request)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	s, e := p.Summary()
	if e != nil {
		t.Fatal(e)
	}
	if len(s.ArchiveRows) != 21 || s.ArchiveRows["_fpl_service_schema"] != 10 || s.ArchiveRows["integration_skills"] != 2 || s.ProjectedRows["integration_skills"] != 1 || s.ProjectedRows["integration_skill_versions"] != 2 || !s.RequiresMaintenanceArchive || !s.RequiresSkillOriginals {
		t.Fatal("closure/account facts missing", s)
	}
	if _, ok := s.ProjectedRows["integration_transfer_receipts"]; ok {
		t.Fatal("invented old transfer receipts")
	}
	for _, r := range p.state.rows {
		if strings.Contains(sourceImportText(r, "id"), "owner-b") {
			t.Fatal("foreign parent child leaked")
		}
		if own := sourceImportText(r, "owner_user_id"); own != "" && own != "local-owner" {
			t.Fatal("owner not mapped")
		}
		if r.Table == "integration_tool_apis" {
			if sourceImportText(r, "created_at") != "2026-12-05 12:34:56.000000" {
				t.Fatal("valid DATETIME original lexical text lost")
			}
			if sourceImportText(r, "parameters_schema") != `{"id":9007199254740993,"whole":1.0,"future":{"preserved":true}}` {
				t.Fatal("JSON original lost")
			}
			plain, e := f.targetCipher.Decrypt(sourceImportText(r, "secret_ciphertext"))
			if e != nil || plain != "SYNTHETIC-PRIVATE-SECRET" {
				t.Fatal("not reencrypted", e)
			}
			if _, e = f.sourceCipher.Decrypt(sourceImportText(r, "secret_ciphertext")); e == nil {
				t.Fatal("source key reused")
			}
		}
		if r.Table == "integration_mcp_servers" {
			if sourceImportText(r, "header_keys") != "[]" || sourceImportText(r, "headers_ciphertext") != "" || sourceImportText(r, "cwd") != "" {
				t.Fatal("unsupported source fields invented")
			}
		}
		if r.Table == "integration_skill_versions" {
			if !strings.HasPrefix(sourceImportText(r, "storage_path"), "accounts/local-owner/integrations/skills/") {
				t.Fatal("legacy absolute path trusted")
			}
			if sourceImportText(r, "content_sha256") != strings.Repeat("a", 64) {
				t.Fatal("archive digest replaced with files digest")
			}
		}
	}
	if _, e = json.Marshal(p); e == nil {
		t.Fatal("private plan serialized")
	}
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "owner-a") || strings.Contains(string(raw), "SECRET") {
		t.Fatal("summary exposed private data")
	}
	s.ArchiveRows["integration_skills"] = 999
	next, _ := p.Summary()
	if next.ArchiveRows["integration_skills"] != 2 {
		t.Fatal("summary mutated plan")
	}
	other := f.request
	other.SourceOwner, other.TargetAccount = "owner-b", "target-b"
	b, e := f.reader.Plan(ctx, other)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if b.state.summary.InputSHA256 == p.state.summary.InputSHA256 {
		t.Fatal("owner binding omitted")
	}
	copy := p
	p.Close()
	if _, e = copy.Summary(); e == nil {
		t.Fatal("closed cap survived copy")
	}
}
func TestSourceIntegrationPlanRejectsDriftWrongAccountSchemaAndLateRevoke(t *testing.T) {
	for _, mode := range []string{"missing-members", "foreign-owner", "foreign-target", "identity", "manifest", "closed-credentials", "drift", "ledger", "schema", "invalid-text", "oversized-cell", "missing-version", "late-revoke", "post-read-drift", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			var mutation func(*sql.DB)
			switch mode {
			case "ledger":
				mutation = func(db *sql.DB) { db.Exec(`UPDATE _fpl_service_schema SET checksum='wrong' WHERE position=0`) }
			case "schema":
				mutation = func(db *sql.DB) {
					db.Exec(`ALTER TABLE integration_skills RENAME COLUMN description TO missing_description`)
				}
			case "invalid-text":
				mutation = func(db *sql.DB) {
					db.Exec(`UPDATE integration_skills SET name=CAST(X'FF' AS TEXT) WHERE owner_user_id='owner-a'`)
				}
			case "oversized-cell":
				mutation = func(db *sql.DB) {
					db.Exec(`UPDATE integration_tool_apis SET parameters_schema=? WHERE owner_user_id='owner-a'`, strings.Repeat("x", 4<<20))
				}
			case "missing-version":
				mutation = func(db *sql.DB) {
					db.Exec(`UPDATE integration_skills SET default_version='v99' WHERE owner_user_id='owner-a'`)
				}
			}
			f := integrationsSourceFixture(t, mutation)
			ctx := context.Background()
			switch mode {
			case "missing-members":
				f.reader.Members = nil
			case "foreign-owner":
				f.request.SourceOwner = "foreign"
			case "foreign-target":
				f.request.TargetAccount = "target-b"
			case "identity":
				f.request.IdentitySHA256 = strings.Repeat("c", 64)
			case "manifest":
				f.request.Business.Manifest.SHA256 = strings.Repeat("c", 64)
			case "closed-credentials":
				f.reader.Credentials.Close()
			case "drift":
				file, _ := os.OpenFile(f.request.Business.Database.Path, os.O_WRONLY, 0)
				file.WriteAt([]byte("x"), 500)
				file.Close()
			case "late-revoke":
				n := 0
				old := f.reader.CheckStaging
				f.reader.CheckStaging = func(ctx context.Context, b SourceImportBinding) error {
					n++
					if n == 3 {
						return errors.New("synthetic revoked")
					}
					return old(ctx, b)
				}
			case "post-read-drift":
				n := 0
				old := f.reader.CheckStaging
				f.reader.CheckStaging = func(ctx context.Context, b SourceImportBinding) error {
					n++
					if n == 2 {
						file, err := os.OpenFile(f.request.Business.Database.Path, os.O_WRONLY, 0)
						if err != nil {
							return err
						}
						_, err = file.WriteAt([]byte("x"), 500)
						file.Close()
						if err != nil {
							return err
						}
					}
					return old(ctx, b)
				}
			case "cancelled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			if p, e := f.reader.Plan(ctx, f.request); e == nil {
				p.Close()
				t.Fatal("bad source/scope accepted")
			}
		})
	}
}
func TestSourceIntegrationPlanReadOnlySourceAndConcurrentIsolation(t *testing.T) {
	f := integrationsSourceFixture(t, nil)
	before, _ := os.ReadFile(f.request.Business.Database.Path)
	set := func(dir, file os.FileMode) {
		filepath.Walk(f.root, func(path string, info os.FileInfo, e error) error {
			if e != nil {
				return e
			}
			m := file
			if info.IsDir() {
				m = dir
			}
			return os.Chmod(path, m)
		})
	}
	set(0500, 0400)
	defer set(0700, 0600)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, e := f.reader.Plan(context.Background(), f.request)
			if e != nil {
				t.Error(e)
				return
			}
			defer p.Close()
			s, e := p.Summary()
			if e != nil || s.ProjectedRows["integration_skill_versions"] != 2 {
				t.Error("plan isolation", e)
			}
		}()
	}
	wg.Wait()
	after, _ := os.ReadFile(f.request.Business.Database.Path)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("source changed")
	}
	entries, _ := os.ReadDir(f.request.Business.TempDir)
	if len(entries) != 0 {
		t.Fatal("reader left scratch")
	}
}

func TestSourceIntegrationSchemaIsNotTargetEightTableSchema(t *testing.T) {
	f := integrationsSourceFixture(t, nil)
	db, err := sql.Open("sqlite", "file:"+f.request.Business.Database.Path+"?mode=ro&immutable=1")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if Check(context.Background(), db) == nil {
		t.Fatal("target v1 accepted source service ledger")
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	target, err := Create(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if _, err = checkSourceIntegrationSchema(context.Background(), target.db); err == nil {
		t.Fatal("source reader accepted target v1 database")
	}
}
