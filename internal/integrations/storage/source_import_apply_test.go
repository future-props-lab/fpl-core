package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func sourceApplyFixture(t *testing.T, skills bool, mutations ...func(*sql.DB)) (sourceReaderFixture, SourceAccountImporter, string) {
	t.Helper()
	f := integrationsSourceFixture(t, func(db *sql.DB) {
		if !skills {
			if _, err := db.Exec(`DELETE FROM integration_skill_versions;DELETE FROM integration_skills`); err != nil {
				t.Fatal(err)
			}
		}
		for _, mutate := range mutations {
			mutate(db)
		}
	})
	archiveRoot, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(archiveRoot, 0700)
	cipher, _ := secrets.DecodeKey("HR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0=")
	a := SourceMaintenanceArchive{archiveRoot, cipher, func(ctx context.Context, _ SourceMaintenanceScope) error { return ctx.Err() }}
	archive, err := a.Write(context.Background(), f.reader, f.request)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	store, err := Create(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err = store.InitializeSourceImport(context.Background(), func(ctx context.Context) error { return ctx.Err() }); err != nil {
		t.Fatal(err)
	}
	return f, SourceAccountImporter{store, f.reader, archive}, root
}

func TestSourceIntegrationApplyEmptyOwnerKeepsOtherOwnersOnlyInMaintenanceArchive(t *testing.T) {
	f, m, _ := sourceApplyFixture(t, false, func(db *sql.DB) {
		for _, table := range []string{"integration_tool_apis", "integration_mcp_servers", "integration_external_connections", "integration_checks"} {
			if _, err := db.Exec("DELETE FROM " + table + " WHERE owner_user_id='owner-a'"); err != nil {
				t.Fatal(err)
			}
		}
	})
	r, err := m.Import(context.Background(), f.request)
	if err != nil || r.State != "staged" || r.Rows != 0 {
		t.Fatal("empty source owner failed", r, err)
	}
	if err = m.Store.RequireEmpty(context.Background()); err != nil {
		t.Fatal("other owner imported", err)
	}
	if _, err = m.Archive.Verify(context.Background()); err != nil {
		t.Fatal("global history archive lost", err)
	}
}
func sourceAssertEmpty(t *testing.T, s *Store) {
	t.Helper()
	if err := s.RequireEmpty(context.Background()); err != nil {
		t.Fatal("partial business rows", err)
	}
	var n int
	if s.db.QueryRow("SELECT count(*) FROM "+sourceImportReceiptTable).Scan(&n) != nil || n != 0 {
		t.Fatal("partial completion receipt")
	}
}
func TestSourceIntegrationInitializeIsExplicitUnusedAndDoesNotChangeOriginalLedger(t *testing.T) {
	for _, mode := range []string{"normal-open", "repeat", "no-gate", "revoked", "nonempty", "wrong-table", "late-revoke"} {
		t.Run(mode, func(t *testing.T) {
			root, _ := filepath.EvalSymlinks(t.TempDir())
			os.Chmod(root, 0700)
			s, err := Create(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx := context.Background()
			gate := func(ctx context.Context) error { return ctx.Err() }
			switch mode {
			case "normal-open":
				s.Close()
				s, err = Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				present, e := checkSourceImportReceiptTable(ctx, s.db)
				if e != nil || present {
					t.Fatal("normal Open installed receipt")
				}
				return
			case "no-gate":
				gate = nil
			case "revoked":
				gate = func(context.Context) error { return errors.New("synthetic revoked") }
			case "nonempty":
				sourceTestInsert(t, s.db, "integration_external_connections", map[string]any{"id": "old", "owner_user_id": "local-owner", "name": "old"})
			case "wrong-table":
				s.db.Exec(`CREATE TABLE go_source_integration_import_v1(id INTEGER PRIMARY KEY,unknown TEXT)`)
			case "late-revoke":
				calls := 0
				gate = func(context.Context) error {
					calls++
					if calls == 2 {
						return errors.New("synthetic late revoke")
					}
					return nil
				}
			}
			err = s.InitializeSourceImport(ctx, gate)
			if mode == "repeat" {
				if err != nil {
					t.Fatal(err)
				}
				if err = s.InitializeSourceImport(ctx, gate); err != nil {
					t.Fatal("explicit idempotency", err)
				}
			} else if err == nil {
				t.Fatal("unsafe initialization succeeded")
			}
			if err = Check(ctx, s.db); err != nil {
				t.Fatal("original v1 ledger changed", err)
			}
		})
	}
}
func TestSourceIntegrationApplyPersistsExactRowsWithReceiptAndReadOnlyRetry(t *testing.T) {
	f, m, root := sourceApplyFixture(t, false)
	ctx := context.Background()
	r, err := m.Import(ctx, f.request)
	if err != nil || r.State != "staged" || r.Rows != 5 {
		t.Fatal("not staged", r, err)
	}
	for _, table := range sourceTargetTables {
		var n int
		m.Store.db.QueryRow("SELECT count(*) FROM " + sourceImportQuote(table)).Scan(&n)
		want := 1
		if table == "integration_skill_versions" || table == "integration_skills" || table == "integration_transfer_receipts" {
			want = 0
		}
		if n != want {
			t.Fatal("wrong account closure", table, n)
		}
	}
	var secret, parameters, owner string
	var revision int64
	if err = m.Store.db.QueryRow(`SELECT owner_user_id,secret_ciphertext,parameters_schema,revision FROM integration_tool_apis`).Scan(&owner, &secret, &parameters, &revision); err != nil || owner != "local-owner" || revision != 9007199254740993 || parameters != `{"id":9007199254740993,"whole":1.0,"future":{"preserved":true}}` {
		t.Fatal("original facts changed", err)
	}
	plain, err := f.targetCipher.Decrypt(secret)
	if err != nil || plain != "SYNTHETIC-PRIVATE-SECRET" {
		t.Fatal("wrong secret domain", err)
	}
	public, err := m.Store.IntegrationRecords(ctx, "mcp")
	if err != nil || len(public.Items) != 1 {
		t.Fatal("real target reader failed", err)
	}
	intentPath := filepath.Join(root, sourceAccountIntentDirectory, "frozen", "intent.json")
	before, err := os.ReadFile(intentPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(before, []byte("SYNTHETIC-PRIVATE-SECRET")) || bytes.Contains(before, []byte("owner-b")) {
		t.Fatal("intent leaks plaintext or foreign owner")
	}
	// This is a local receipt retry: no source path or decrypt capability remains.
	f.reader.Credentials.Close()
	os.Remove(f.request.Business.Database.Path)
	again, err := m.Import(ctx, f.request)
	if err != nil || again != r {
		t.Fatal("retry required source/decryption", err)
	}
	after, _ := os.ReadFile(intentPath)
	if !bytes.Equal(before, after) {
		t.Fatal("random ciphertext replaced")
	}
	var n int
	m.Store.db.QueryRow("SELECT count(*) FROM " + sourceImportReceiptTable).Scan(&n)
	if n != 1 {
		t.Fatal("not one receipt")
	}
}
func TestSourceIntegrationSkillsStayPreparedBlockedWithoutAnyBusinessInsert(t *testing.T) {
	f, m, root := sourceApplyFixture(t, true)
	r, err := m.Import(context.Background(), f.request)
	if err != nil || r.State != "prepared_blocked" || r.SkillVersions != 2 || r.Rows != 0 || r.PlannedRows == 0 {
		t.Fatal("missing file closure hidden", r, err)
	}
	sourceAssertEmpty(t, m.Store)
	before, _ := os.ReadFile(filepath.Join(root, sourceAccountIntentDirectory, "frozen", "intent.json"))
	f.reader.Credentials.Close()
	os.Remove(f.request.Business.Database.Path)
	again, err := m.Import(context.Background(), f.request)
	if err != nil || again != r {
		t.Fatal("prepared retry re-staged", err)
	}
	after, _ := os.ReadFile(filepath.Join(root, sourceAccountIntentDirectory, "frozen", "intent.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("prepared intent replaced")
	}
	sourceAssertEmpty(t, m.Store)
	if _, err = os.Stat(filepath.Join(root, "accounts", "local-owner")); !os.IsNotExist(err) {
		t.Fatal("unverified Skill original directory invented")
	}
}
func TestSourceIntegrationApplyFaultsKeepFrozenPlanAndNeverPartiallyCommit(t *testing.T) {
	for _, mode := range []string{"ignore", "rewrite", "extra-row", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			f, m, root := sourceApplyFixture(t, false)
			trigger := `CREATE TRIGGER import_fault BEFORE INSERT ON integration_tool_apis BEGIN SELECT RAISE(IGNORE); END`
			if mode == "rewrite" {
				trigger = `CREATE TRIGGER import_fault AFTER INSERT ON integration_tool_apis BEGIN UPDATE integration_tool_apis SET description='rewritten' WHERE id=NEW.id; END`
			}
			if mode == "extra-row" {
				trigger = `CREATE TRIGGER import_fault AFTER INSERT ON go_source_integration_import_v1 BEGIN INSERT INTO integration_checks SELECT 'extra',owner_user_id,resource_kind,resource_id,resource_name,ok,status_code,latency_ms,summary,created_at FROM integration_checks; END`
			}
			if mode == "unknown" {
				trigger = `CREATE TEMP TABLE import_parent(id TEXT PRIMARY KEY);CREATE TEMP TABLE import_child(id TEXT REFERENCES import_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TEMP TRIGGER import_fault AFTER INSERT ON main.go_source_integration_import_v1 BEGIN INSERT INTO import_child VALUES('missing'); END`
			}
			if _, err := m.Store.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			r, err := m.Import(context.Background(), f.request)
			if err == nil || r.State != "unconfirmed" {
				t.Fatal("fault claimed complete", r, err)
			}
			if mode == "unknown" {
				var commit *sqlite.CommitError
				if !errors.As(err, &commit) {
					t.Fatal("not real unknown COMMIT", err)
				}
			}
			sourceAssertEmpty(t, m.Store)
			intentPath := filepath.Join(root, sourceAccountIntentDirectory, "frozen", "intent.json")
			before, err := os.ReadFile(intentPath)
			if err != nil {
				t.Fatal(err)
			}
			m.Store.db.Exec(`DROP TRIGGER import_fault`)
			m.Store.Close()
			next, err := Open(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			m.Store = next
			f.reader.Credentials.Close()
			os.Remove(f.request.Business.Database.Path)
			if r, err = m.Import(context.Background(), f.request); err != nil || r.State != "staged" {
				t.Fatal("restart failed exact local replay", r, err)
			}
			after, _ := os.ReadFile(intentPath)
			if !bytes.Equal(before, after) {
				t.Fatal("retry replaced encrypted intent")
			}
		})
	}
}
func TestSourceIntegrationApplyRequiresSameScopeAndRejectsForgedIntent(t *testing.T) {
	for _, mode := range []string{"new-target-key", "foreign-target", "forged-intent", "changed-row", "missing-init"} {
		t.Run(mode, func(t *testing.T) {
			f, m, root := sourceApplyFixture(t, false)
			ctx := context.Background()
			if mode == "missing-init" {
				m.Store.db.Exec("DROP TABLE " + sourceImportReceiptTable)
				if _, err := m.Import(ctx, f.request); err == nil {
					t.Fatal("normal import installed schema")
				}
				return
			}
			if _, err := m.Import(ctx, f.request); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "new-target-key":
				m.Reader.TargetCipher = f.sourceCipher
			case "foreign-target":
				f.request.TargetAccount = "other"
			case "changed-row":
				m.Store.db.Exec(`UPDATE integration_tool_apis SET url='https://changed.invalid'`)
			case "forged-intent":
				p := filepath.Join(root, sourceAccountIntentDirectory, "frozen", "intent.json")
				raw, _ := os.ReadFile(p)
				var intent sourceAccountIntent
				json.Unmarshal(raw, &intent)
				intent.Body.Rows[0].Values[0] = sourceImportCell{"text", "forged-id"}
				raw, _ = jsonio.Bytes(intent)
				os.WriteFile(p, raw, 0600)
			}
			if _, err := m.Import(ctx, f.request); err == nil {
				t.Fatal("different scope/corrupted facts accepted")
			}
		})
	}
}
func TestSourceIntegrationApplyConcurrentAndLateRevocationKeepOneReceipt(t *testing.T) {
	f, m, _ := sourceApplyFixture(t, false)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first SourceAccountReceipt
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := m.Import(context.Background(), f.request)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if first.IntentSHA256 == "" {
				first = r
			} else if first != r {
				t.Error("multiple randomized plans")
			}
		}()
	}
	wg.Wait()
	var count int
	m.Store.db.QueryRow("SELECT count(*) FROM " + sourceImportReceiptTable).Scan(&count)
	if count != 1 {
		t.Fatal("not one SQL receipt")
	}
	// The known receipt is retained even if the final authorization is withdrawn.
	calls := 0
	prior := m.Reader.CheckStaging
	m.Reader.CheckStaging = func(ctx context.Context, b SourceImportBinding) error {
		calls++
		if calls == 3 {
			return errors.New("synthetic post-commit revoke")
		}
		return prior(ctx, b)
	}
	r, err := m.Import(context.Background(), f.request)
	if err == nil || r.State != "staged" || r.IntentSHA256 != first.IntentSHA256 {
		t.Fatal("confirmed rows lost on late revoke", r, err)
	}
	if strings.Contains(first.State, "active") {
		t.Fatal("component activated account")
	}
}
