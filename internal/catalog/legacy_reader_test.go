package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func legacyReaderFixture(t *testing.T) (LegacyReadRequest, legacySnapshotWire) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wire := legacyFixtureWire(t)
	req := LegacyReadRequest{SnapshotRoot: root, SourceRevision: LegacyModelsSourceRevision, TempDir: root, Manifest: LegacyFileEvidence{Path: filepath.Join(root, "manifest.json")}, Identity: LegacyFileEvidence{Path: filepath.Join(root, legacyIdentityPath)}, Models: LegacyFileEvidence{Path: filepath.Join(root, legacyModelsPath)}}
	for _, path := range []string{req.Identity.Path, req.Models.Path} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	identity, err := sql.Open("sqlite", req.Identity.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = identity.Exec(legacyReaderDDL["users"]); err != nil {
		t.Fatal(err)
	}
	for _, id := range wire.Accounts {
		if _, err = identity.Exec(`INSERT INTO users(id,username,username_normalized,display_name,avatar_relative_path,avatar_content_type,avatar_content_sha256,password_hash,status,is_platform_admin,platform_role,must_change_password,revision,created_at,updated_at) VALUES(?,?,?,'','','','','synthetic','active',0,'user',0,1,?,?)`, id, id, id, legacyDateValue, legacyDateValue); err != nil {
			t.Fatal(err)
		}
	}
	identity.Close()
	db, err := sql.Open("sqlite", req.Models.Path)
	if err != nil {
		t.Fatal(err)
	}
	for name, ddl := range legacyReaderDDL {
		if name == "users" {
			continue
		}
		if _, err = db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range LegacyModelsLedger() {
		if _, err = db.Exec("INSERT INTO _fpl_service_schema VALUES(?,?,?,?)", m.Position, m.Service, m.Version, m.Checksum); err != nil {
			t.Fatal(err)
		}
	}
	groups := map[string][]json.RawMessage{"model_suppliers": wire.Suppliers, "model_providers": wire.Providers, "model_entries": wire.Entries, "model_catalog_state": wire.States, "model_account_defaults": wire.Defaults}
	for table, rows := range groups {
		cols := LegacyModelsColumns()[table]
		marks := strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")
		for _, raw := range rows {
			var values map[string]json.RawMessage
			if json.Unmarshal(raw, &values) != nil {
				t.Fatal("fixture")
			}
			args := []any{}
			for _, col := range cols {
				v := values[col]
				var value any
				switch col {
				case "model_ids", "capabilities", "categories":
					value = string(v)
				default:
					if err := json.Unmarshal(v, &value); err != nil {
						t.Fatal(err)
					}
					if col == "sort_order" || col == "revision" {
						var exact int64
						if err := json.Unmarshal(v, &exact); err != nil {
							t.Fatal(err)
						}
						value = exact
					}
				}
				args = append(args, value)
			}
			if _, err := db.Exec(`INSERT INTO "`+table+`" (`+strings.Join(cols, ",")+`) VALUES (`+marks+`)`, args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	db.Close()
	legacyRefreshEvidence(t, &req)
	return req, wire
}
func legacyRefreshEvidence(t *testing.T, r *LegacyReadRequest) {
	t.Helper()
	files := map[string]legacyManifestFile{}
	for _, pair := range []struct {
		e    *LegacyFileEvidence
		name string
	}{{&r.Identity, legacyIdentityPath}, {&r.Models, legacyModelsPath}} {
		raw, err := os.ReadFile(pair.e.Path)
		if err != nil {
			t.Fatal(err)
		}
		pair.e.Bytes = int64(len(raw))
		pair.e.SHA256 = legacyHash(raw)
		files[pair.name] = legacyManifestFile{pair.e.Bytes, pair.e.SHA256, 0600}
	}
	raw := legacyRaw(t, legacyManifest{Files: files, Symlinks: map[string]string{}})
	if err := os.WriteFile(r.Manifest.Path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	r.Manifest.Bytes = int64(len(raw))
	r.Manifest.SHA256 = legacyHash(raw)
}
func legacyMutateReaderDB(t *testing.T, path, query string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}
func TestLegacyReaderVerifiedPlanPrecisionAndCleanup(t *testing.T) {
	req, _ := legacyReaderFixture(t)
	snapshot, err := ReadLegacySnapshot(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.providers[0].CreatedAt != legacyDateValue {
		t.Fatal("timestamp text normalized")
	}
	if !snapshot.readerVerified || len(snapshot.accounts) != 2 || snapshot.states[0].Revision != 9007199254740993 || snapshot.defaults[0].Revision != 9007199254740994 {
		t.Fatal("proof/account/precision lost")
	}
	source, target := legacyTestCiphers(t)
	plan, err := PlanLegacyImport(context.Background(), snapshot, legacyOwner, source, target)
	if err != nil {
		t.Fatal(err)
	}
	gate := false
	for _, b := range plan.Summary().Blockers {
		if b.Code == "source_reader_attestation_required" {
			t.Fatal("reader proof not honored")
		}
		gate = gate || b.Code == "account_full_import_gate_required"
	}
	if !gate {
		t.Fatal("account gate removed")
	}
	matches, _ := filepath.Glob(filepath.Join(req.TempDir, "fpl-catalog-source-*"))
	if len(matches) != 0 {
		t.Fatal("private copies remain")
	}
	plain := legacyFixtureWire(t)
	raw := legacyRaw(t, plain)
	decoded, err := DecodeLegacySnapshot(raw)
	if err != nil || decoded.readerVerified {
		t.Fatal("JSON forged reader proof")
	}
	var forged map[string]json.RawMessage
	json.Unmarshal(raw, &forged)
	forged["readerVerified"] = json.RawMessage("true")
	if _, err := DecodeLegacySnapshot(legacyRaw(t, forged)); err == nil {
		t.Fatal("proof field accepted")
	}
}
func TestLegacyReaderRejectsUnboundOrInvalidSources(t *testing.T) {
	cases := map[string]func(*testing.T, *LegacyReadRequest){
		"models-sha":   func(t *testing.T, r *LegacyReadRequest) { r.Models.SHA256 = strings.Repeat("0", 64) },
		"identity-sha": func(t *testing.T, r *LegacyReadRequest) { r.Identity.SHA256 = strings.Repeat("0", 64) },
		"manifest-sha": func(t *testing.T, r *LegacyReadRequest) { r.Manifest.SHA256 = strings.Repeat("0", 64) },
		"size":         func(t *testing.T, r *LegacyReadRequest) { r.Models.Bytes++ },
		"revision":     func(t *testing.T, r *LegacyReadRequest) { r.SourceRevision = "unknown" },
		"ledger": func(t *testing.T, r *LegacyReadRequest) {
			legacyMutateReaderDB(t, r.Models.Path, "UPDATE _fpl_service_schema SET checksum='bad' WHERE position=0")
			legacyRefreshEvidence(t, r)
		},
		"foreign-owner": func(t *testing.T, r *LegacyReadRequest) {
			legacyMutateReaderDB(t, r.Models.Path, "UPDATE model_entries SET owner_user_id='99999999-9999-4999-8999-999999999999'")
			legacyRefreshEvidence(t, r)
		},
		"cross-owner": func(t *testing.T, r *LegacyReadRequest) {
			legacyMutateReaderDB(t, r.Models.Path, "UPDATE model_entries SET owner_user_id='"+legacyOther+"'")
			legacyRefreshEvidence(t, r)
		},
		"fk": func(t *testing.T, r *LegacyReadRequest) {
			legacyMutateReaderDB(t, r.Models.Path, "UPDATE model_entries SET provider_id='99999999-9999-4999-8999-999999999999'")
			legacyRefreshEvidence(t, r)
		},
		"column": func(t *testing.T, r *LegacyReadRequest) {
			legacyMutateReaderDB(t, r.Models.Path, "ALTER TABLE model_entries ADD COLUMN drift TEXT")
			legacyRefreshEvidence(t, r)
		},
		"wal": func(t *testing.T, r *LegacyReadRequest) { os.WriteFile(r.Models.Path+"-wal", []byte("pending"), 0600) },
		"journal": func(t *testing.T, r *LegacyReadRequest) {
			os.WriteFile(r.Identity.Path+"-journal", []byte("pending"), 0600)
		},
		"symlink": func(t *testing.T, r *LegacyReadRequest) {
			os.Rename(r.Models.Path, r.Models.Path+".other")
			os.Symlink(r.Models.Path+".other", r.Models.Path)
		},
		"manifest-mismatch": func(t *testing.T, r *LegacyReadRequest) {
			var m legacyManifest
			raw, _ := os.ReadFile(r.Manifest.Path)
			json.Unmarshal(raw, &m)
			f := m.Files[legacyModelsPath]
			f.SHA256 = strings.Repeat("1", 64)
			m.Files[legacyModelsPath] = f
			raw = legacyRaw(t, m)
			os.WriteFile(r.Manifest.Path, raw, 0600)
			r.Manifest.Bytes = int64(len(raw))
			r.Manifest.SHA256 = legacyHash(raw)
		},
		"manifest-wal": func(t *testing.T, r *LegacyReadRequest) {
			var m legacyManifest
			raw, _ := os.ReadFile(r.Manifest.Path)
			json.Unmarshal(raw, &m)
			m.Files[legacyModelsPath+"-wal"] = legacyManifestFile{12, strings.Repeat("1", 64), 0600}
			raw = legacyRaw(t, m)
			os.WriteFile(r.Manifest.Path, raw, 0600)
			r.Manifest.Bytes = int64(len(raw))
			r.Manifest.SHA256 = legacyHash(raw)
		},
		"manifest-duplicate": func(t *testing.T, r *LegacyReadRequest) {
			raw, _ := os.ReadFile(r.Manifest.Path)
			raw = append([]byte(`{"files":{},`), raw[1:]...)
			os.WriteFile(r.Manifest.Path, raw, 0600)
			r.Manifest.Bytes = int64(len(raw))
			r.Manifest.SHA256 = legacyHash(raw)
		},
		"json-duplicate": func(t *testing.T, r *LegacyReadRequest) {
			legacyMutateReaderDB(t, r.Models.Path, `UPDATE model_account_defaults SET model_ids='{"chat":"`+legacyModelID+`","chat":"`+legacyModelID+`"}'`)
			legacyRefreshEvidence(t, r)
		},
		"bad-boolean": func(t *testing.T, r *LegacyReadRequest) {
			legacyMutateReaderDB(t, r.Models.Path, "UPDATE model_providers SET enabled=2")
			legacyRefreshEvidence(t, r)
		},
		"float-order": func(t *testing.T, r *LegacyReadRequest) {
			legacyMutateReaderDB(t, r.Models.Path, "UPDATE model_providers SET sort_order=0.25")
			legacyRefreshEvidence(t, r)
		},
		"corrupt": func(t *testing.T, r *LegacyReadRequest) {
			os.WriteFile(r.Models.Path, []byte("not sqlite"), 0600)
			legacyRefreshEvidence(t, r)
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r, _ := legacyReaderFixture(t)
			mutate(t, &r)
			s, err := ReadLegacySnapshot(context.Background(), r)
			if err == nil || s.readerVerified {
				t.Fatal("invalid source attested")
			}
			if strings.Contains(err.Error(), "synthetic") || strings.Contains(err.Error(), "cipher") {
				t.Fatal("raw contents leaked")
			}
		})
	}
}
func TestLegacyReaderHeldReplacementAndMutation(t *testing.T) {
	for _, kind := range []string{"replace", "rewrite"} {
		t.Run(kind, func(t *testing.T) {
			r, _ := legacyReaderFixture(t)
			h, err := legacyOpenHeld(r.Models, true)
			if err != nil {
				t.Fatal(err)
			}
			defer h.file.Close()
			raw, _ := os.ReadFile(r.Models.Path)
			if kind == "replace" {
				os.Rename(r.Models.Path, r.Models.Path+".old")
			}
			if err := os.WriteFile(r.Models.Path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(r.Models.Path, h.info.ModTime(), h.info.ModTime())
			if err := legacyCopyHeld(context.Background(), h, r.Models, filepath.Join(t.TempDir(), "copy")); err == nil {
				t.Fatal("changed source accepted")
			}
		})
	}
}
func TestLegacyReaderCancellationAndZeroWAL(t *testing.T) {
	r, _ := legacyReaderFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadLegacySnapshot(ctx, r); err != context.Canceled {
		t.Fatal(err)
	}
	os.WriteFile(r.Models.Path+"-wal", nil, 0600)
	os.WriteFile(r.Models.Path+"-shm", []byte("ignored nontransactional index"), 0600)
	if _, err := ReadLegacySnapshot(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyReaderPrivateCopyAndCancelledCopy(t *testing.T) {
	r, _ := legacyReaderFixture(t)
	h, err := legacyOpenHeld(r.Models, true)
	if err != nil {
		t.Fatal(err)
	}
	defer h.file.Close()
	p := filepath.Join(t.TempDir(), "private-copy")
	if err := legacyCopyHeld(context.Background(), h, r.Models, p); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private file permissions")
	}
	raw, _ := os.ReadFile(p)
	if legacyHash(raw) != r.Models.SHA256 {
		t.Fatal("copy not bound")
	}
	h.file.Seek(0, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p = filepath.Join(t.TempDir(), "cancelled")
	if err := legacyCopyHeld(ctx, h, r.Models, p); err != context.Canceled {
		t.Fatal(err)
	}
}
