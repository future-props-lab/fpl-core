package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func sourceCatalogApplyFixture(t *testing.T, retired bool) (SourceCatalogImporter, SourceSnapshot, *sourceimport.Credentials, string) {
	t.Helper()
	ctx := context.Background()
	req, _ := legacyReaderFixture(t)
	db, err := sql.Open("sqlite", req.Models.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE model_providers SET name='<中文>&保留' WHERE id=?`, legacyProviderID); err != nil {
		t.Fatal(err)
	}
	if retired {
		if _, err = db.Exec(`INSERT INTO model_providers SELECT '6aaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',owner_user_id,origin,template_key,'Retired',supplier_id,'senseaudio_image',base_url,api_key_ciphertext,1,sort_order,created_at,updated_at FROM model_providers WHERE id=?`, legacyProviderID); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`INSERT INTO model_entries SELECT '6bbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb',owner_user_id,'6aaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa',origin,template_key,'retired-model',label,description,'["image_generation"]','["image_generation"]',1,sort_order,created_at,updated_at FROM model_entries WHERE id=?`, legacyModelID); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	legacyRefreshEvidence(t, &req)
	config := []byte("[security]\nsecrets_key = 'AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8='\n")
	path := filepath.Join(req.SnapshotRoot, "backend", "config.toml")
	os.MkdirAll(filepath.Dir(path), 0700)
	if err = os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	var manifest legacyManifest
	raw, _ := os.ReadFile(req.Manifest.Path)
	json.Unmarshal(raw, &manifest)
	manifest.Files["backend/config.toml"] = legacyManifestFile{int64(len(config)), legacyHash(config), 0600}
	raw = legacyRaw(t, manifest)
	os.WriteFile(req.Manifest.Path, raw, 0600)
	req.Manifest.Bytes = int64(len(raw))
	req.Manifest.SHA256 = legacyHash(raw)
	readTemp, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(readTemp, 0700)
	req.TempDir = readTemp
	if err = filepath.Walk(req.SnapshotRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		mode := os.FileMode(0400)
		if info.IsDir() {
			mode = 0500
		}
		return os.Chmod(path, mode)
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		filepath.Walk(req.SnapshotRoot, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			mode := os.FileMode(0600)
			if info.IsDir() {
				mode = 0700
			}
			return os.Chmod(path, mode)
		})
	})
	creds, err := sourceimport.ReadCredentials(ctx, sourceimport.CredentialsRequest{SnapshotRoot: req.SnapshotRoot, SourceRevision: req.SourceRevision, Manifest: sourceimport.CredentialsFileEvidence{Path: req.Manifest.Path, Bytes: req.Manifest.Bytes, SHA256: req.Manifest.SHA256}, Config: sourceimport.CredentialsFileEvidence{Path: path, Bytes: int64(len(config)), SHA256: legacyHash(config)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { creds.Close() })
	snapshot, err := ReadLegacySnapshot(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	store, err := taskstore.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	_, cipher := legacyTestCiphers(t)
	m := SourceCatalogImporter{Store: store, Cipher: cipher, CheckStaging: func(ctx context.Context, b taskstore.SourceCatalogBinding) error {
		if b.SourceOwner != legacyOwner || b.TargetAccount != legacyOwner || b.IdentitySHA256 != snapshot.source.IdentitySHA256 {
			return errors.New("synthetic staging rejected")
		}
		return ctx.Err()
	}}
	return m, snapshot, creds, root
}
func TestSourceCatalogApplyRealReaderReencryptsPreservesAndRetiresWithoutActivation(t *testing.T) {
	m, snapshot, creds, _ := sourceCatalogApplyFixture(t, true)
	ctx := context.Background()
	r, err := m.Import(ctx, snapshot, legacyOwner, legacyOwner, creds)
	if err != nil || r.State != "staged" || r.Storage.State != "committed" || r.Providers != 2 || r.RetiredProviders != 1 {
		t.Fatal("component not staged", err)
	}
	c := Catalog{Store: m.Store, Cipher: m.Cipher}
	doc, rev, err := c.Saved(ctx)
	if err != nil || rev != 9007199254740993 || len(doc.Providers) != 1 || doc.Providers[0].ID != legacyProviderID || doc.Providers[0].Name != "<中文>&保留" || doc.Defaults["chat"] != legacyModelID {
		t.Fatal("source IDs/order/extension/default/revision changed", err)
	}
	if string(doc.Providers[0].extra["sort_order"]) != "9007199254740993" {
		t.Fatal("sort order precision lost")
	}
	plain, err := c.Secret(ctx, credentialReference(legacyProviderID))
	if err != nil || plain != "合成凭据-secret" {
		t.Fatal("target credential domain not verified", err)
	}
	archive, err := m.Store.Config(ctx, "_go_source_catalog_retired_v1", nil)
	if err != nil || !strings.Contains(string(archive.Value), "senseaudio_image") {
		t.Fatal("retired archive missing", err)
	}
	encoded, _ := json.Marshal(r)
	if strings.Contains(string(encoded), legacyOwner) || strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "<中文>") {
		t.Fatal("safe receipt exposed private source content")
	}
	creds.Close()
	again, err := m.Import(ctx, snapshot, legacyOwner, legacyOwner, creds)
	if err != nil || again != r {
		t.Fatal("repeat re-decrypted/re-encrypted source", err)
	}
}
func TestSourceCatalogApplyRequiresReaderScopeStagingAndSameTargetKeyDomain(t *testing.T) {
	for _, mode := range []string{"decoded-only", "foreign-account", "missing-stage", "stage-revoked", "foreign-target-key"} {
		t.Run(mode, func(t *testing.T) {
			m, snapshot, creds, _ := sourceCatalogApplyFixture(t, false)
			ctx := context.Background()
			target := legacyOwner
			switch mode {
			case "decoded-only":
				snapshot.readerVerified = false
			case "foreign-account":
				target = legacyOther
			case "missing-stage":
				m.CheckStaging = nil
			case "stage-revoked":
				m.CheckStaging = func(context.Context, taskstore.SourceCatalogBinding) error {
					return errors.New("synthetic staging ended")
				}
			case "foreign-target-key":
				if _, err := m.Import(ctx, snapshot, legacyOwner, target, creds); err != nil {
					t.Fatal(err)
				}
				m.Cipher, _ = secrets.DecodeKey("CwsLCwsLCwsLCwsLCwsLCwsLCwsLCwsLCwsLCwsLCws=")
			}
			if _, err := m.Import(ctx, snapshot, legacyOwner, target, creds); err == nil {
				t.Fatal("unverified scope accepted", mode)
			}
		})
	}
}
func TestSourceCatalogApplyUnknownCommitRestartsFromFrozenEncryptedIntent(t *testing.T) {
	m, snapshot, creds, root := sourceCatalogApplyFixture(t, false)
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(root, "core.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE catalog_parent(id TEXT PRIMARY KEY);CREATE TABLE catalog_child(id TEXT REFERENCES catalog_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER catalog_unknown AFTER INSERT ON configs WHEN NEW.id='defaults' BEGIN INSERT INTO catalog_child VALUES('missing'); END`); err != nil {
		t.Fatal(err)
	}
	result, err := m.Import(ctx, snapshot, legacyOwner, legacyOwner, creds)
	var unknown *sqlite.CommitError
	if !errors.As(err, &unknown) || result.State == "staged" {
		t.Fatal("unknown claimed staged", err)
	}
	path := filepath.Join(root, ".source-catalog-import-v1", "frozen", "intent.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`DROP TRIGGER catalog_unknown`)
	db.Close()
	m.Store.Close()
	next, err := taskstore.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	m.Store = next
	creds.Close()
	if r, err := m.Import(ctx, snapshot, legacyOwner, legacyOwner, creds); err != nil || r.State != "staged" {
		t.Fatal("restarted import needed source decryption again", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("unknown retry replaced randomized ciphertext")
	}
}
func TestSourceCatalogApplyConcurrentAndLateStagingFailureRetainOneReceipt(t *testing.T) {
	m, snapshot, creds, _ := sourceCatalogApplyFixture(t, false)
	var wg sync.WaitGroup
	var success atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := m.Import(context.Background(), snapshot, legacyOwner, legacyOwner, creds); err == nil && r.State == "staged" {
				success.Add(1)
			} else if err != nil {
				t.Error("concurrent staging failed")
			}
		}()
	}
	wg.Wait()
	if success.Load() != 8 {
		t.Fatal("concurrent component import failed")
	}
	var calls int
	m.CheckStaging = func(context.Context, taskstore.SourceCatalogBinding) error {
		calls++
		if calls >= 3 {
			return errors.New("late staging ended")
		}
		return nil
	}
	if r, err := m.Import(context.Background(), snapshot, legacyOwner, legacyOwner, creds); err == nil || r.Storage.State != "committed" {
		t.Fatal("late failure lost known receipt", err)
	}
}

func TestSourceCatalogReaderRejectsInvalidUTF8BeforeJSONConversion(t *testing.T) {
	for _, mode := range []string{"name", "raw-json"} {
		t.Run(mode, func(t *testing.T) {
			r, _ := legacyReaderFixture(t)
			db, err := sql.Open("sqlite", r.Models.Path)
			if err != nil {
				t.Fatal(err)
			}
			query := `UPDATE model_providers SET name=CAST(X'ff' AS TEXT) WHERE id=?`
			id := legacyProviderID
			if mode == "raw-json" {
				query = `UPDATE model_entries SET capabilities=CAST(X'5b22ff225d' AS TEXT) WHERE id=?`
				id = legacyModelID
			}
			if _, err = db.Exec(query, id); err != nil {
				t.Fatal(err)
			}
			db.Close()
			legacyRefreshEvidence(t, &r)
			if _, err = ReadLegacySnapshot(context.Background(), r); err == nil {
				t.Fatal("invalid Source UTF8 silently became replacement text")
			}
		})
	}
}
