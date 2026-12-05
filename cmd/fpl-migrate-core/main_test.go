package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const testOwner = "11111111-1111-4111-8111-111111111111"
const testOther = "22222222-2222-4222-8222-222222222222"
const testProvider = "12345678-abcd-4123-8123-123456789abc"
const testRetired = "66666666-6666-4666-8666-666666666666"
const testModel = "33333333-3333-4333-8333-333333333333"
const testSupplier = "44444444-4444-4444-8444-444444444444"
const testKey = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
const testSecret = "synthetic-source-credential-private"
const testDate = "2026-12-01 12:13:14.123456"

func testSHA(raw []byte) string { s := sha256.Sum256(raw); return hex.EncodeToString(s[:]) }
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func testJSON(t *testing.T, v any) []byte { t.Helper(); b, e := json.Marshal(v); must(t, e); return b }
func privateDir(t *testing.T, path string) {
	t.Helper()
	must(t, os.MkdirAll(path, 0700))
	must(t, os.Chmod(path, 0700))
}

// Only the provider's checked-in DDL metadata is extracted here. No fixture
// reimplements a relaxed schema, executes Python, reads real source rows or
// substitutes reader attestation. Identity uses its real SourceMigrations.
func modelSchema(t *testing.T) map[string]string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(filepath.Dir(file), "../../internal/catalog/legacy_reader_schema.go"), nil, 0)
	must(t, err)
	result := map[string]string{}
	ast.Inspect(parsed, func(n ast.Node) bool {
		v, ok := n.(*ast.ValueSpec)
		if !ok || len(v.Names) != 1 || v.Names[0].Name != "legacyReaderDDL" {
			return true
		}
		m, ok := v.Values[0].(*ast.CompositeLit)
		if !ok {
			t.Fatal("DDL metadata shape changed")
		}
		for _, item := range m.Elts {
			k := item.(*ast.KeyValueExpr)
			key, e := strconv.Unquote(k.Key.(*ast.BasicLit).Value)
			must(t, e)
			val, e := strconv.Unquote(k.Value.(*ast.BasicLit).Value)
			must(t, e)
			result[key] = val
		}
		return false
	})
	if len(result) != 7 {
		t.Fatal("DDL metadata closure changed")
	}
	return result
}
func execSQL(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	_, e := db.Exec(q, args...)
	must(t, e)
}

type cliFixture struct {
	request stageRequest
	path    string
}

func stageFixture(t *testing.T) cliFixture {
	t.Helper()
	ctx := context.Background()
	base, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	must(t, os.Chmod(base, 0700))
	r := stageRequest{SchemaVersion: 1, CoreRoot: filepath.Join(base, "core"), SourceOwner: testOwner, TargetAccount: testOwner, MaintenanceKeyDirectory: filepath.Join(base, "maintenance-key"), SettingsArchiveRoot: filepath.Join(base, "archive")}
	sourceRoot := filepath.Join(base, "source")
	temp := filepath.Join(base, "reader-temp")
	for _, d := range []string{r.CoreRoot, sourceRoot, temp, r.MaintenanceKeyDirectory, r.SettingsArchiveRoot} {
		privateDir(t, d)
	}
	r.Catalog = catalog.LegacyReadRequest{SnapshotRoot: sourceRoot, SourceRevision: catalog.LegacyModelsSourceRevision, TempDir: temp, Manifest: catalog.LegacyFileEvidence{Path: filepath.Join(sourceRoot, "manifest.json")}, Models: catalog.LegacyFileEvidence{Path: filepath.Join(sourceRoot, ".runtime/independent-services/targets/models/service.db")}, Identity: catalog.LegacyFileEvidence{Path: filepath.Join(sourceRoot, ".runtime/independent-services/targets/identity/service.db")}}
	for _, p := range []string{r.Catalog.Models.Path, r.Catalog.Identity.Path} {
		privateDir(t, filepath.Dir(p))
	}
	ids, e := sqlite.Create(ctx, r.Catalog.Identity.Path)
	must(t, e)
	must(t, sqlite.Apply(ctx, ids, "identity", identity.SourceMigrations()))
	for _, owner := range []string{testOwner, testOther} {
		execSQL(t, ids, `INSERT INTO users(id,username,username_normalized,display_name,avatar_relative_path,avatar_content_type,avatar_content_sha256,password_hash,status,is_platform_admin,platform_role,must_change_password,revision,created_at,updated_at) VALUES(?,?,?,'','','','','synthetic','active',0,'user',0,1,?,?)`, owner, owner, owner, testDate, testDate)
	}
	must(t, ids.Close())
	db, e := sqlite.Create(ctx, r.Catalog.Models.Path)
	must(t, e)
	ddl := modelSchema(t)
	for _, name := range []string{"model_suppliers", "model_providers", "model_entries", "model_catalog_state", "model_account_defaults", "_fpl_service_schema"} {
		execSQL(t, db, ddl[name])
	}
	for _, m := range catalog.LegacyModelsLedger() {
		execSQL(t, db, "INSERT INTO _fpl_service_schema VALUES(?,?,?,?)", m.Position, m.Service, m.Version, m.Checksum)
	}
	sourceCipher, e := secrets.DecodeKey(testKey)
	must(t, e)
	encrypted, e := sourceCipher.Encrypt(testSecret)
	must(t, e)
	execSQL(t, db, `INSERT INTO model_suppliers VALUES(?,?,?,?,'user',NULL,?,?)`, testSupplier, testOwner, "中文分组", int64(9007199254740993), testDate, testDate)
	for _, p := range []struct{ id, owner, kind, cipher string }{{testProvider, testOwner, "openai", encrypted}, {testRetired, testOwner, "senseaudio_image", encrypted}, {"55555555-5555-4555-8555-555555555555", testOther, "openai", "unselected-bad-ciphertext"}} {
		execSQL(t, db, `INSERT INTO model_providers VALUES(?,?,'user',NULL,'synthetic',NULL,?,'https://synthetic.invalid/v1',?,1,?,?,?)`, p.id, p.owner, p.kind, p.cipher, int64(9007199254740993), testDate, testDate)
	}
	execSQL(t, db, `INSERT INTO model_entries VALUES(?,?,?,'user',NULL,'original-model','中文模型','原描述','["chat"]','["text_generation"]',0,?,?,?)`, testModel, testOwner, testProvider, int64(9007199254740993), testDate, testDate)
	execSQL(t, db, `INSERT INTO model_entries VALUES('77777777-7777-4777-8777-777777777777',?,?,'user',NULL,'retired-model','退役','原描述','["image_generation"]','["image_generation"]',1,1,?,?)`, testOwner, testRetired, testDate, testDate)
	execSQL(t, db, `INSERT INTO model_catalog_state VALUES(?,?,?)`, testOwner, int64(9007199254740993), testDate)
	execSQL(t, db, `INSERT INTO model_account_defaults VALUES(?,?,?, ?,?)`, testOwner, `{"chat":"`+testModel+`"}`, int64(9007199254740994), testDate, testDate)
	must(t, db.Close())
	config := []byte("[security]\nsecrets_key='" + testKey + "'\n[integrations]\ntemp_media_upload_url='https://synthetic.invalid/upload?token=private'\nautodl_temp_media_upload_url=''\n[agent_workbench]\nenabled=false\npoll_seconds=9007199254740993\n")
	configPath := filepath.Join(sourceRoot, "backend/config.toml")
	privateDir(t, filepath.Dir(configPath))
	must(t, os.WriteFile(configPath, config, 0600))
	files := map[string]any{}
	for _, p := range []*catalog.LegacyFileEvidence{&r.Catalog.Models, &r.Catalog.Identity} {
		raw, e := os.ReadFile(p.Path)
		must(t, e)
		p.Bytes = int64(len(raw))
		p.SHA256 = testSHA(raw)
		rel, e := filepath.Rel(sourceRoot, p.Path)
		must(t, e)
		files[rel] = map[string]any{"bytes": p.Bytes, "sha256": p.SHA256, "mode": 384}
	}
	files["backend/config.toml"] = map[string]any{"bytes": len(config), "sha256": testSHA(config), "mode": 384}
	manifest := testJSON(t, map[string]any{"files": files, "symlinks": map[string]string{}})
	must(t, os.WriteFile(r.Catalog.Manifest.Path, manifest, 0600))
	r.Catalog.Manifest.Bytes = int64(len(manifest))
	r.Catalog.Manifest.SHA256 = testSHA(manifest)
	r.Credentials = sourceimport.CredentialsRequest{SnapshotRoot: sourceRoot, SourceRevision: r.Catalog.SourceRevision, Manifest: sourceimport.CredentialsFileEvidence{Path: r.Catalog.Manifest.Path, Bytes: r.Catalog.Manifest.Bytes, SHA256: r.Catalog.Manifest.SHA256}, Config: sourceimport.CredentialsFileEvidence{Path: configPath, Bytes: int64(len(config)), SHA256: testSHA(config)}}
	r.IdentitySourceSHA256 = r.Catalog.Identity.SHA256
	modes := func(dir, file os.FileMode) error {
		return filepath.Walk(sourceRoot, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			mode := file
			if info.IsDir() {
				mode = dir
			}
			return os.Chmod(path, mode)
		})
	}
	must(t, modes(0500, 0400))
	t.Cleanup(func() { _ = modes(0700, 0600) })
	for _, d := range []string{"accounts", "provisioning", "identity"} {
		privateDir(t, filepath.Join(r.CoreRoot, d))
	}
	must(t, privatefile.JSON(filepath.Join(r.CoreRoot, "owner.json"), map[string]any{"schema_version": 1, "service": "fpl-core", "runtime": "go", "instance": "synthetic-instance", "agent_runtime": true}))
	manager, e := tenants.New(r.CoreRoot)
	must(t, e)
	lock, e := lifecycle.Acquire(r.CoreRoot)
	must(t, e)
	target, e := identity.Initialize(ctx, filepath.Join(r.CoreRoot, "identity"))
	must(t, e)
	_, e = target.ImportSourceSnapshot(ctx, r.Catalog.Identity.Path, r.IdentitySourceSHA256, func(ctx context.Context, a identity.Account) error {
		return manager.PrepareMigration(ctx, a, r.IdentitySourceSHA256)
	})
	must(t, e)
	must(t, target.Close())
	must(t, manager.Close())
	must(t, lock.Close())
	_, e = secrets.Initialize(r.MaintenanceKeyDirectory)
	must(t, e)
	f := cliFixture{r, filepath.Join(base, "approved.json")}
	f.save(t)
	return f
}
func (f cliFixture) save(t *testing.T) { t.Helper(); must(t, privatefile.JSON(f.path, f.request)) }
func runFixture(t *testing.T, f cliFixture) (int, stageReport, string) {
	t.Helper()
	var b bytes.Buffer
	code := run(context.Background(), []string{"stage-catalog-settings", "--request", f.path}, &b)
	var report stageReport
	must(t, json.Unmarshal(b.Bytes(), &report))
	for _, s := range []string{testOwner, testOther, testSecret, testKey, f.request.CoreRoot, "synthetic.invalid", "private-token", f.request.Catalog.SnapshotRoot} {
		if strings.Contains(b.String(), s) {
			t.Fatal("CLI leaked private request or source data")
		}
	}
	if report.Activated {
		t.Fatal("CLI activated account")
	}
	return code, report, b.String()
}
func readConfigs(t *testing.T, r stageRequest) map[string]string {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(r.CoreRoot, "accounts", testSHA([]byte(r.TargetAccount)), "state/core.sqlite3")
	db, e := sqlite.Open(ctx, path, true)
	must(t, e)
	defer db.Close()
	rows, e := db.Query(`SELECT id,value FROM configs ORDER BY id`)
	must(t, e)
	defer rows.Close()
	values := map[string]string{}
	for rows.Next() {
		var id, v string
		must(t, rows.Scan(&id, &v))
		values[id] = v
	}
	must(t, rows.Err())
	return values
}

func TestCLIStageCatalogSettingsRepeatAndReloadRealIdentity(t *testing.T) {
	f := stageFixture(t)
	must(t, validateRequest(f.request))
	_, err := catalog.ReadLegacySnapshot(context.Background(), f.request.Catalog)
	if err != nil {
		t.Fatal("catalog reader", err)
	}
	c, err := sourceimport.ReadCredentials(context.Background(), f.request.Credentials)
	if err != nil {
		t.Fatal("credentials reader", err)
	}
	c.Close()
	st, err := sourceimport.ReadSettings(context.Background(), f.request.Credentials)
	if err != nil {
		t.Fatal("settings reader", err)
	}
	st.Close()
	code, report, _ := runFixture(t, f)
	if code != 0 || report.State != "staged" || report.Catalog.State != "staged" || report.Settings.State != "staged" || report.MaintenanceArchive.State != "staged" || report.Catalog.Providers != 2 || report.Catalog.Models != 2 || report.Catalog.RetiredProviders != 1 {
		t.Fatalf("component staging failed: %+v", report)
	}
	before := readConfigs(t, f.request)
	if len(before) == 0 {
		t.Fatal("no real store writes")
	}
	for _, raw := range before {
		if strings.Contains(raw, testSecret) || strings.Contains(raw, "unselected-bad-ciphertext") || strings.Contains(raw, testOther) {
			t.Fatal("source secret/foreign owner leaked to account")
		}
	}
	code, replay, _ := runFixture(t, f)
	if code != 0 || !reflect.DeepEqual(report, replay) {
		t.Fatal("retry receipt drift")
	}
	if !reflect.DeepEqual(before, readConfigs(t, f.request)) {
		t.Fatal("retry regenerated ciphertext/overwrote component")
	}
	p, e := tenants.OpenSourceImportProfile(context.Background(), f.request.CoreRoot, testOwner, f.request.IdentitySourceSHA256)
	must(t, e)
	must(t, p.Close())
	if tenants.CheckSourceImportGate(f.request.CoreRoot) == nil {
		t.Fatal("complete account gate released")
	}
	// Public settings have only projected URLs. Complete source TOML remains in
	// the separate encrypted archive, never a second account config source.
	settings := before["settings"]
	if !strings.Contains(settings, "temporary_upload_url") || strings.Contains(settings, "secrets_key") || strings.Contains(settings, "enabled") {
		t.Fatal("settings scope changed")
	}
	archive, e := os.ReadFile(filepath.Join(f.request.SettingsArchiveRoot, ".source-settings-maintenance-v1/frozen/archive.json"))
	must(t, e)
	if bytes.Contains(archive, []byte(testKey)) || bytes.Contains(archive, []byte("token=private")) {
		t.Fatal("maintenance archive unencrypted")
	}
}

func TestCLIRejectsScopeKeysDirectoriesAndSourceMismatch(t *testing.T) {
	for _, name := range []string{"cross-account", "nonmember", "source-sha", "manifest-sha", "config-outside", "key-missing", "key-source", "key-personal", "archive-source", "archive-temp", "archive-account", "core-missing", "active-lock"} {
		t.Run(name, func(t *testing.T) {
			f := stageFixture(t)
			r := &f.request
			switch name {
			case "cross-account":
				r.TargetAccount = testOther
			case "nonmember":
				r.TargetAccount = "88888888-8888-4888-8888-888888888888"
				r.SourceOwner = r.TargetAccount
			case "source-sha":
				r.IdentitySourceSHA256 = strings.Repeat("a", 64)
			case "manifest-sha":
				r.Credentials.Manifest.SHA256 = strings.Repeat("b", 64)
			case "config-outside":
				r.Credentials.Config.Path = filepath.Join(r.SettingsArchiveRoot, "same-config.toml")
				raw, e := os.ReadFile(filepath.Join(r.Catalog.SnapshotRoot, "backend/config.toml"))
				must(t, e)
				must(t, os.WriteFile(r.Credentials.Config.Path, raw, 0400))
			case "key-missing":
				must(t, os.Remove(filepath.Join(r.MaintenanceKeyDirectory, "secret.key")))
			case "key-source":
				must(t, privatefile.Write(filepath.Join(r.MaintenanceKeyDirectory, "secret.key"), []byte(testKey)))
			case "key-personal":
				raw, e := os.ReadFile(filepath.Join(r.CoreRoot, "accounts", testSHA([]byte(r.TargetAccount)), "access/secret.key"))
				must(t, e)
				must(t, privatefile.Write(filepath.Join(r.MaintenanceKeyDirectory, "secret.key"), raw))
			case "archive-source":
				r.SettingsArchiveRoot = r.Catalog.SnapshotRoot
			case "archive-temp":
				r.SettingsArchiveRoot = r.Catalog.TempDir
			case "archive-account":
				r.SettingsArchiveRoot = filepath.Join(r.CoreRoot, "accounts", testSHA([]byte(r.TargetAccount)))
			case "core-missing":
				r.CoreRoot = filepath.Join(r.CoreRoot, "missing")
			case "active-lock":
				lock, e := lifecycle.Acquire(r.CoreRoot)
				must(t, e)
				defer lock.Close()
			}
			f.save(t)
			code, report, _ := runFixture(t, f)
			if code == 0 || report.State != "blocked" || report.Catalog.State != "not_started" {
				t.Fatal("bad staging scope accepted")
			}
		})
	}
}

func TestCLIPrivateRequestStrictJSONAndNoEcho(t *testing.T) {
	for _, name := range []string{"wide", "symlink", "hardlink", "duplicate", "unknown", "null", "trailing", "relative", "oversize", "directory"} {
		t.Run(name, func(t *testing.T) {
			base, e := filepath.EvalSymlinks(t.TempDir())
			must(t, e)
			must(t, os.Chmod(base, 0700))
			path := filepath.Join(base, "request.json")
			data := []byte(`{"schema_version":1}`)
			switch name {
			case "duplicate":
				data = []byte(`{"schema_version":1,"SCHEMA_VERSION":1}`)
			case "unknown":
				data = []byte(`{"unknown":"PRIVATE-CONTENT"}`)
			case "null":
				data = []byte(`{"catalog":null}`)
			case "trailing":
				data = []byte(`{} {}`)
			case "oversize":
				data = bytes.Repeat([]byte("x"), 1<<20+1)
			}
			must(t, os.WriteFile(path, data, 0600))
			switch name {
			case "wide":
				must(t, os.Chmod(path, 0644))
			case "symlink":
				must(t, os.Rename(path, path+"-real"))
				must(t, os.Symlink(path+"-real", path))
			case "hardlink":
				must(t, os.Link(path, path+"-alias"))
			case "relative":
				path = "relative-request.json"
			case "directory":
				path = base
			}
			var out bytes.Buffer
			code := run(context.Background(), []string{"stage-catalog-settings", "--request", path}, &out)
			if code == 0 || strings.Contains(out.String(), path) || strings.Contains(out.String(), "PRIVATE-CONTENT") {
				t.Fatal("unsafe request accepted/echoed")
			}
		})
	}
}

func TestCLIPartialStageRetainsCatalogAndUnknownArchive(t *testing.T) {
	f := stageFixture(t)
	folder := filepath.Join(f.request.SettingsArchiveRoot, ".source-settings-maintenance-v1/frozen")
	privateDir(t, folder)
	unknown := []byte("synthetic unknown original")
	path := filepath.Join(folder, "archive.json")
	must(t, os.WriteFile(path, unknown, 0600))
	code, report, _ := runFixture(t, f)
	if code == 0 || report.State != "unconfirmed" || report.Catalog.State != "staged" || report.Settings.State != "not_started" || report.MaintenanceArchive.State != "unconfirmed" {
		t.Fatalf("lost partial component facts: %+v", report)
	}
	saved := readConfigs(t, f.request)
	code, retry, _ := runFixture(t, f)
	if code == 0 || !reflect.DeepEqual(report, retry) || !reflect.DeepEqual(saved, readConfigs(t, f.request)) {
		t.Fatal("unknown retry rewrote catalog")
	}
	actual, e := os.ReadFile(path)
	must(t, e)
	if !bytes.Equal(actual, unknown) {
		t.Fatal("unknown archive adopted/overwritten")
	}
}

func TestCLISettingsFailureKeepsSuccessfulCatalogAndArchive(t *testing.T) {
	f := stageFixture(t)
	db, e := sqlite.Open(context.Background(), filepath.Join(f.request.CoreRoot, "accounts", testSHA([]byte(testOwner)), "state/core.sqlite3"), false)
	must(t, e)
	// Real SQLite aborts the settings transaction only, after the independent
	// catalog and maintenance archive receipts have been durably confirmed.
	execSQL(t, db, `CREATE TRIGGER synthetic_settings_failure BEFORE INSERT ON configs WHEN NEW.id='settings' BEGIN SELECT RAISE(ABORT,'synthetic settings write failure'); END`)
	must(t, db.Close())
	code, report, _ := runFixture(t, f)
	if code == 0 || report.State != "unconfirmed" || report.Catalog.State != "staged" || report.MaintenanceArchive.State != "staged" || report.Settings.State != "unconfirmed" {
		t.Fatalf("component state lost: %+v", report)
	}
	before := readConfigs(t, f.request)
	db, e = sqlite.Open(context.Background(), filepath.Join(f.request.CoreRoot, "accounts", testSHA([]byte(testOwner)), "state/core.sqlite3"), false)
	must(t, e)
	execSQL(t, db, `DROP TRIGGER synthetic_settings_failure`)
	must(t, db.Close())
	code, recovered, _ := runFixture(t, f)
	if code != 0 || recovered.State != "staged" || recovered.Catalog.Fingerprint != report.Catalog.Fingerprint || recovered.MaintenanceArchive.Fingerprint != report.MaintenanceArchive.Fingerprint {
		t.Fatal("component retry did not reuse receipts")
	}
	after := readConfigs(t, f.request)
	for k, v := range before {
		if after[k] != v {
			t.Fatal("retry rewrote completed catalog")
		}
	}
}

func TestCLIExplicitMaintenanceSubdirectoryAndCancelledRequest(t *testing.T) {
	f := stageFixture(t)
	f.request.SettingsArchiveRoot = filepath.Join(f.request.CoreRoot, "maintenance", "source-settings")
	privateDir(t, f.request.SettingsArchiveRoot)
	f.save(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if run(ctx, []string{"stage-catalog-settings", "--request", f.path}, &out) == 0 {
		t.Fatal("cancelled request staged")
	}
	if len(readConfigs(t, f.request)) != 0 {
		t.Fatal("cancelled request wrote component")
	}
	code, report, _ := runFixture(t, f)
	if code != 0 || report.State != "staged" {
		t.Fatal("explicit Core maintenance subtree rejected")
	}
}

func TestCLIRequestReplacementAfterCatalogKeepsItsReceipt(t *testing.T) {
	f := stageFixture(t)
	r, held, e := readRequest(f.path)
	must(t, e)
	defer held.Close()
	out := stageReport{State: "blocked", Catalog: componentResult{State: "not_started"}, Settings: componentResult{State: "not_started"}, MaintenanceArchive: componentResult{State: "not_started"}}
	replaced := false
	check := func() error {
		if out.Catalog.State == "staged" && !replaced {
			replaced = true
			// Same JSON bytes with a new inode must not be silently adopted.
			f.save(t)
		}
		return held.Check()
	}
	if err := stage(context.Background(), r, check, &out); err == nil || !replaced || out.Catalog.State != "staged" || out.MaintenanceArchive.State != "unconfirmed" || out.Settings.State != "not_started" {
		t.Fatal("late approval replacement lost partial facts")
	}
	before := readConfigs(t, f.request)
	code, report, _ := runFixture(t, f)
	if code != 0 || report.Catalog.Fingerprint != out.Catalog.Fingerprint {
		t.Fatal("new explicit retry did not read original component receipt")
	}
	after := readConfigs(t, f.request)
	for k, v := range before {
		if after[k] != v {
			t.Fatal("retry overwrote staged component")
		}
	}
}
