package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type sourceSettingsApplyFixture struct {
	importer    SourceSettingsImporter
	models      SourceSnapshot
	settings    sourceimport.SettingsSnapshot
	archive     sourceimport.SettingsArchiveReceipt
	maintenance sourceimport.SettingsArchive
	root        string
}

func settingsApplyFixture(t *testing.T) sourceSettingsApplyFixture {
	t.Helper()
	ctx := context.Background()
	req, _ := legacyReaderFixture(t)
	config := []byte("[security]\nsecrets_key='AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8='\n[integrations]\ntemp_media_upload_url='https://generic.invalid/upload?token=keep%2F&empty='\nautodl_temp_media_upload_url=''\n[autodl]\nenabled=false\nbase_url='https://inert.invalid'\n[future_unknown]\nsecret='PRIVATE-MAINTENANCE-SECRET'\npath='/inert/old-machine'\n")
	path := filepath.Join(req.SnapshotRoot, "backend", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	var manifest legacyManifest
	raw, _ := os.ReadFile(req.Manifest.Path)
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Files["backend/config.toml"] = legacyManifestFile{int64(len(config)), legacyHash(config), 0600}
	raw = legacyRaw(t, manifest)
	if err := os.WriteFile(req.Manifest.Path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	req.Manifest.Bytes, req.Manifest.SHA256 = int64(len(raw)), legacyHash(raw)
	temp, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(temp, 0700)
	req.TempDir = temp
	setModes := func(dir, file os.FileMode) error {
		return filepath.Walk(req.SnapshotRoot, func(path string, info os.FileInfo, err error) error {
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
	if err := setModes(0500, 0400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { setModes(0700, 0600) })
	cr := sourceimport.CredentialsRequest{SnapshotRoot: req.SnapshotRoot, SourceRevision: req.SourceRevision, Manifest: sourceimport.CredentialsFileEvidence{Path: req.Manifest.Path, Bytes: req.Manifest.Bytes, SHA256: req.Manifest.SHA256}, Config: sourceimport.CredentialsFileEvidence{Path: path, Bytes: int64(len(config)), SHA256: legacyHash(config)}}
	settings, err := sourceimport.ReadSettings(ctx, cr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { settings.Close() })
	models, err := ReadLegacySnapshot(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	creds, err := sourceimport.ReadCredentials(ctx, cr)
	// Unknown sections are intentionally accepted by settings but the stricter
	// credential reader rejects them. Use the already verified catalog fixture's
	// key only to plan the model rows; the writer still binds this exact manifest.
	if err == nil {
		creds.Close()
		t.Fatal("credential reader unexpectedly accepts unknown fields")
	}
	_, personal := legacyTestCiphers(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	store, err := taskstore.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	gate := func(ctx context.Context, b taskstore.SourceCatalogBinding) error {
		if b.SourceOwner != legacyOwner || b.TargetAccount != legacyOwner || b.IdentitySHA256 != models.source.IdentitySHA256 {
			return errors.New("synthetic staging rejected")
		}
		return ctx.Err()
	}
	// Seed the existing model component using its verified snapshot and the exact
	// source key. This is not an account activation or a public Create API.
	source, _ := legacyTestCiphers(t)
	plan, err := PlanLegacyImport(ctx, models, legacyOwner, source, personal)
	if err != nil {
		t.Fatal(err)
	}
	domain, _ := personal.SourceImportDomain()
	selected := legacyRaw(t, struct {
		Version         int
		Snapshot, Owner string
	}{2, models.digest, legacyOwner})
	b := taskstore.SourceCatalogBinding{SourceOwner: legacyOwner, TargetAccount: legacyOwner, SourceRevision: models.source.SourceRevision, ManifestSHA256: models.source.ManifestSHA256, ModelsSHA256: models.source.DatabaseSHA256, IdentitySHA256: models.source.IdentitySHA256, SnapshotSHA256: models.digest, SelectionSHA256: legacyHash(selected), CredentialsSHA256: cr.Config.SHA256, TargetKeyDomain: domain}
	in, err := sourceCatalogStorage(plan, b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ImportConfigsOnce(ctx, in); err != nil {
		t.Fatal(err)
	}
	archiveRoot, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(archiveRoot, 0700)
	maintenanceCipher, err := secrets.DecodeKey("HR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0dHR0=")
	if err != nil {
		t.Fatal(err)
	}
	maintenance := sourceimport.SettingsArchive{Root: archiveRoot, MaintenanceCipher: maintenanceCipher, CheckMaintenance: func(ctx context.Context, s sourceimport.SettingsArchiveScope) error {
		if s.Source != settings.Fingerprint() {
			return errors.New("synthetic maintenance mismatch")
		}
		return ctx.Err()
	}}
	archive, err := maintenance.Write(ctx, settings)
	if err != nil {
		t.Fatal(err)
	}
	return sourceSettingsApplyFixture{SourceSettingsImporter{store, personal, gate}, models, settings, archive, maintenance, root}
}

func TestSourceSettingsApplyAfterModelsPreservesURLsAndPrivateArchive(t *testing.T) {
	f := settingsApplyFixture(t)
	ctx := context.Background()
	r, err := f.importer.Import(ctx, f.models, legacyOwner, legacyOwner, f.settings, f.archive)
	if err != nil || r.State != "staged" || r.Storage.State != "committed" {
		t.Fatal("not staged", err)
	}
	cfg, err := f.importer.Store.Config(ctx, "settings", nil)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	if json.Unmarshal(cfg.Value, &values) != nil || len(values) != 2 || values["temporary_upload_url"] != "https://generic.invalid/upload?token=keep%2F&empty=" || values["autodl_temporary_upload_url"] != "" {
		t.Fatal("settings changed")
	}
	cat, err := f.importer.Store.Config(ctx, "catalog", nil)
	if err != nil || cat.Revision != 9007199254740993 {
		t.Fatal("models modified", err)
	}
	ref, err := f.importer.Store.Config(ctx, "_go_source_settings_archive_v1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ref.Value), "SECRET") || strings.Contains(string(ref.Value), "old-machine") || strings.Contains(string(ref.Value), "security") || strings.Contains(string(ref.Value), f.maintenance.Root) {
		t.Fatal("private machine values entered account")
	}
	again, err := f.importer.Import(ctx, f.models, legacyOwner, legacyOwner, f.settings, f.archive)
	if err != nil || again != r {
		t.Fatal("repeat not read-only", err)
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), legacyOwner) || strings.Contains(string(raw), "keep%2F") {
		t.Fatal("receipt leaked source")
	}
}

func TestSourceSettingsApplyRequiresLiveCapabilitiesOwnerAndDistinctKeyDomain(t *testing.T) {
	for _, mode := range []string{"reader", "source-owner", "target-owner", "manifest", "closed", "missing-gate", "revoked-gate", "same-key"} {
		t.Run(mode, func(t *testing.T) {
			f := settingsApplyFixture(t)
			owner, target := legacyOwner, legacyOwner
			switch mode {
			case "reader":
				f.models.readerVerified = false
			case "source-owner":
				owner = "not-a-source-account"
			case "target-owner":
				target = legacyOther
			case "manifest":
				f.models.source.ManifestSHA256 = strings.Repeat("a", 64)
			case "closed":
				f.settings.Close()
			case "missing-gate":
				f.importer.CheckStaging = nil
			case "revoked-gate":
				f.importer.CheckStaging = func(context.Context, taskstore.SourceCatalogBinding) error { return errors.New("synthetic revoked") }
			case "same-key":
				f.importer.PersonalCipher = f.maintenance.MaintenanceCipher
			}
			if _, err := f.importer.Import(context.Background(), f.models, owner, target, f.settings, f.archive); err == nil {
				t.Fatal("invalid authority accepted")
			}
			cfg, err := f.importer.Store.Config(context.Background(), "settings", nil)
			if err != nil || len(cfg.Value) != 0 {
				t.Fatal("failed authority wrote settings", err, string(cfg.Value))
			}
		})
	}
}

func TestSourceSettingsApplyUnknownCommitReusesSameArchiveAcrossRestart(t *testing.T) {
	f := settingsApplyFixture(t)
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(f.root, "core.sqlite3"), false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE settings_parent(id TEXT PRIMARY KEY);CREATE TABLE settings_child(id TEXT REFERENCES settings_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER settings_unknown AFTER INSERT ON configs WHEN NEW.id='settings' BEGIN INSERT INTO settings_child VALUES('missing'); END`)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.importer.Import(ctx, f.models, legacyOwner, legacyOwner, f.settings, f.archive)
	var unknown *sqlite.CommitError
	if !errors.As(err, &unknown) || r.State != "unconfirmed" {
		t.Fatal("unknown claimed complete", err)
	}
	db.Exec(`DROP TRIGGER settings_unknown`)
	db.Close()
	f.importer.Store.Close()
	next, err := taskstore.Open(ctx, f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	f.importer.Store = next
	if r, err = f.importer.Import(ctx, f.models, legacyOwner, legacyOwner, f.settings, f.archive); err != nil || r.State != "staged" {
		t.Fatal("restart needed new archive", err)
	}
	if err = f.archive.Verify(ctx); err != nil {
		t.Fatal("archive changed", err)
	}
}

func TestSourceSettingsApplyLateStagingRevocationRetainsKnownReceipt(t *testing.T) {
	f := settingsApplyFixture(t)
	calls := 0
	prior := f.importer.CheckStaging
	f.importer.CheckStaging = func(ctx context.Context, b taskstore.SourceCatalogBinding) error {
		calls++
		if calls == 3 {
			return errors.New("synthetic late revoke")
		}
		return prior(ctx, b)
	}
	r, err := f.importer.Import(context.Background(), f.models, legacyOwner, legacyOwner, f.settings, f.archive)
	if err == nil || r.State != "staged" || r.Storage.State != "committed" {
		t.Fatal("lost confirmed facts", err)
	}
	f.importer.CheckStaging = prior
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			again, e := f.importer.Import(context.Background(), f.models, legacyOwner, legacyOwner, f.settings, f.archive)
			if e != nil || again != r {
				t.Error("known retry changed receipt", e)
			}
		}()
	}
	wg.Wait()
}
