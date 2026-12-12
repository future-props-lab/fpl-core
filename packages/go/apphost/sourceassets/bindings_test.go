package sourceassets

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	coreoriginals "github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"

	"github.com/google/uuid"
)

func sourceOriginalInput(n int) SourceOriginalImport {
	in := SourceOriginalImport{Origin: SourceOriginalImportOrigin{ManifestSHA256: strings.Repeat("a", 64), ProviderReceiptSHA256: strings.Repeat("b", 64), TargetInstance: "synthetic-instance"}}
	for i := 0; i < n; i++ {
		id := uuid.NewString()
		fp := sourceOriginalDigest([]byte(fmt.Sprintf("verified source asset %s", id)))
		b := Binding{Schema: 1, Owner: "historical-owner", AssetID: id, Application: "dsh-visual-workshop", Locator: "source-" + fp, Filename: fmt.Sprintf("原件%d.png", i), Kind: "image", MIME: "image/png", ByteSize: 128, SHA256: strings.Repeat("d", 64), SourceFingerprint: fp}
		old := assets.Asset{ID: id, OwnerID: b.Owner, OriginalFilename: b.Filename, DisplayName: "Source 展示名", Kind: "image", MIMEType: "image/png", ByteSize: b.ByteSize, StorageVersion: 2, StorageKey: "actual-old-storage-key-" + id, Revision: 4, CreatedAt: "2026-01-01 00:00:00", UpdatedAt: "2026-01-02 00:00:00"}
		target := old
		target.StorageVersion = assets.ImportedStorageVersion
		target.StorageKey = b.Locator
		raw := []byte(fmt.Sprintf("{\n\"table\":\"visual_assets\",\"rowid\":%d,\"cells\":{\"id\":{\"type\":\"text\",\"value\":%q},\"unknown\":{\"type\":\"integer\",\"value\":\"9007199254740993\"}},\"sha256\":%q}\n", i, id, strings.Repeat("e", 64)))
		// This is deliberately not SHA(raw): Source's trusted RowID/Cells
		// canonical digest is independently verified by the external callback.
		in.Items = append(in.Items, SourceOriginalImportItem{SourceRow: raw, SourceAssetRowSHA256: strings.Repeat("e", 64), Original: SnapshotSourceOriginal(old), Projection: SnapshotSourceOriginal(target), Binding: b})
	}
	return in
}

func sourceOriginalChecks(db *sql.DB) SourceOriginalImportChecks {
	return SourceOriginalImportChecks{CheckStaging: func(ctx context.Context, origin SourceOriginalImportOrigin) error {
		if !sourceOriginalOriginValid(origin) {
			return errors.New("synthetic staging rejected")
		}
		var n int
		return db.QueryRowContext(ctx, `SELECT count(*) FROM asset_upload_receipts`).Scan(&n)
	}, VerifySource: func(ctx context.Context, origin SourceOriginalImportOrigin, item SourceOriginalImportItem) error {
		if !json.Valid(item.SourceRow) || item.SourceAssetRowSHA256 != strings.Repeat("e", 64) {
			return errors.New("synthetic source mismatch")
		}
		return ctx.Err()
	}}
}

func sourceOriginalCount(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if e := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}

func TestSourceOriginalBindingsAtomicImportExactSnapshotsAndMutableOrganization(t *testing.T) {
	_, _, db := fixtureAssets(t)
	store := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
	input := sourceOriginalInput(2)
	ctx := context.Background()
	result, err := store.ImportSourceOriginals(ctx, input, sourceOriginalChecks(db))
	if err != nil || result.Imported != 2 || result.Existing != 0 || len(result.ReceiptIDs) != 2 {
		t.Fatal(result, err)
	}
	for _, item := range input.Items {
		binding, e := store.LookupSourceOriginal(ctx, item.Binding.Owner, item.Binding.AssetID)
		if e != nil || binding != item.Binding {
			t.Fatal(binding, e)
		}
		receipt, e := store.loadSourceOriginal(ctx, db, binding.Owner, binding.AssetID)
		if e != nil {
			t.Fatal(e)
		}
		if !bytes.Equal(receipt.Item.SourceRow, item.SourceRow) || receipt.Item.Original != item.Original || receipt.Item.Projection != item.Projection {
			t.Fatal("hidden original fields or typed bytes lost")
		}
		if _, e = store.LookupSourceOriginal(ctx, "another-owner", binding.AssetID); e == nil {
			t.Fatal("foreign binding read")
		}
	}
	item := input.Items[0]
	if _, err = db.Exec(`UPDATE visual_assets SET display_name='Renamed',revision=revision+1,updated_at='2026-02-02 00:00:00' WHERE id=?`, item.Binding.AssetID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO visual_asset_folders(id,owner_user_id,name,revision,created_at,updated_at)VALUES('synthetic-folder',?,'Folder',0,'2026-01-01','2026-01-01')`, item.Binding.Owner); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE visual_assets SET folder_id='synthetic-folder' WHERE id=?`, item.Binding.AssetID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.LookupSourceOriginal(ctx, item.Binding.Owner, item.Binding.AssetID); err != nil {
		t.Fatal("metadata edit changed physical binding", err)
	}
	result, err = store.ImportSourceOriginals(ctx, input, sourceOriginalChecks(db))
	if err != nil || result.Existing != 2 || result.Imported != 0 {
		t.Fatal("same-source replay", result, err)
	}
	actual, err := resultAsset(ctx, db, item.Binding.Owner, item.Binding.AssetID)
	if err != nil || actual.DisplayName != "Renamed" || actual.Revision != item.Projection.Revision+1 {
		t.Fatal("retry overwrote mutable edits", actual, err)
	}
	if _, err = db.Exec(`UPDATE visual_assets SET project_id='forged-project' WHERE id=?`, item.Binding.AssetID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.LookupSourceOriginal(ctx, item.Binding.Owner, item.Binding.AssetID); err == nil {
		t.Fatal("project scope change accepted")
	}
}

func TestSourceOriginalBindingsEightConcurrentBatchesHaveOneKnownImporter(t *testing.T) {
	_, _, db := fixtureAssets(t)
	store := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
	input := sourceOriginalInput(3)
	var group sync.WaitGroup
	var imported, existing atomic.Int32
	for range 8 {
		group.Go(func() {
			out, e := store.ImportSourceOriginals(context.Background(), input, sourceOriginalChecks(db))
			if e != nil {
				t.Error(e)
				return
			}
			imported.Add(int32(out.Imported))
			existing.Add(int32(out.Existing))
		})
	}
	group.Wait()
	if imported.Load() != 3 || existing.Load() != 21 || sourceOriginalCount(t, db, "visual_assets") != 3 || sourceOriginalCount(t, db, "asset_upload_receipts") != 3 {
		t.Fatal("batch duplicated or partially applied", imported.Load(), existing.Load())
	}
}

func TestSourceOriginalBindingsRejectMissingChecksDeniedSourceAndNativeCollision(t *testing.T) {
	for _, kind := range []string{"check-missing", "source-missing", "staging-denied", "source-denied", "late-stage-denied", "native-collision", "duplicate-id", "mixed-owner", "bad-projection", "row-sha-missing"} {
		t.Run(kind, func(t *testing.T) {
			_, _, db := fixtureAssets(t)
			store := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
			input := sourceOriginalInput(2)
			checks := sourceOriginalChecks(db)
			switch kind {
			case "check-missing":
				checks.CheckStaging = nil
			case "source-missing":
				checks.VerifySource = nil
			case "staging-denied":
				checks.CheckStaging = func(context.Context, SourceOriginalImportOrigin) error { return errors.New("denied") }
			case "source-denied":
				checks.VerifySource = func(context.Context, SourceOriginalImportOrigin, SourceOriginalImportItem) error {
					return errors.New("denied")
				}
			case "late-stage-denied":
				var calls int
				checks.CheckStaging = func(context.Context, SourceOriginalImportOrigin) error {
					calls++
					if calls == 2 {
						return errors.New("staging revoked")
					}
					return nil
				}
			case "duplicate-id":
				input.Items[1] = input.Items[0]
			case "mixed-owner":
				input.Items[1].Binding.Owner = "other"
			case "bad-projection":
				input.Items[0].Projection.StorageVersion = 2
			case "row-sha-missing":
				input.Items[0].SourceAssetRowSHA256 = ""
			case "native-collision":
				a := input.Items[1].Original.Asset()
				if _, e := db.Exec(`INSERT INTO visual_assets(id,owner_user_id,original_filename,display_name,media_kind,mime_type,byte_size,revision,storage_key,storage_version,created_at,updated_at)VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.OwnerID, a.OriginalFilename, a.DisplayName, a.Kind, a.MIMEType, a.ByteSize, a.Revision, a.StorageKey, a.StorageVersion, a.CreatedAt, a.UpdatedAt); e != nil {
					t.Fatal(e)
				}
			}
			out, err := store.ImportSourceOriginals(context.Background(), input, checks)
			if err == nil || out.Imported != 0 || len(out.ReceiptIDs) != 0 {
				t.Fatal("failed candidate acknowledged", out, err)
			}
			want := 0
			if kind == "native-collision" {
				want = 1
			}
			if sourceOriginalCount(t, db, "visual_assets") != want || sourceOriginalCount(t, db, "asset_upload_receipts") != 0 {
				t.Fatal("failed batch leaked metadata or receipt")
			}
		})
	}
}

func TestSourceOriginalBindingsIgnoredAndRewrittenRowsNeverAcknowledge(t *testing.T) {
	for _, trigger := range []string{
		`CREATE TRIGGER source_ignore_asset BEFORE INSERT ON visual_assets BEGIN SELECT RAISE(IGNORE);END`,
		`CREATE TRIGGER source_ignore_receipt BEFORE INSERT ON asset_upload_receipts BEGIN SELECT RAISE(IGNORE);END`,
		`CREATE TRIGGER source_rewrite_asset AFTER INSERT ON visual_assets BEGIN UPDATE visual_assets SET display_name='rewritten' WHERE id=NEW.id;END`,
		`CREATE TRIGGER source_rewrite_receipt AFTER INSERT ON asset_upload_receipts BEGIN UPDATE asset_upload_receipts SET result=result||' ' WHERE id=NEW.id;END`,
	} {
		t.Run(trigger[15:35], func(t *testing.T) {
			_, _, db := fixtureAssets(t)
			store := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
			input := sourceOriginalInput(2)
			if _, e := db.Exec(trigger); e != nil {
				t.Fatal(e)
			}
			out, e := store.ImportSourceOriginals(context.Background(), input, sourceOriginalChecks(db))
			if e == nil || out.Imported != 0 {
				t.Fatal("ignored/rewrite import acknowledged", out, e)
			}
			if sourceOriginalCount(t, db, "visual_assets") != 0 || sourceOriginalCount(t, db, "asset_upload_receipts") != 0 {
				t.Fatal("trigger failure did not roll back complete batch")
			}
		})
	}
}

func TestSourceOriginalBindingsUnknownCommitRetainsFactsAndDoesNotOverwriteOnRetry(t *testing.T) {
	_, _, db := fixtureAssets(t)
	input := sourceOriginalInput(2)
	var seq int
	var label, path string
	if e := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &label, &path); e != nil {
		t.Fatal(e)
	}
	lost := &atomic.Bool{}
	lost.Store(true)
	uncertain := sql.OpenDB(uploadLostConnector{driver: db.Driver(), path: path, lost: lost})
	uncertain.SetMaxOpenConns(1)
	store := SourceOriginalBindings{DB: uncertain, Application: "dsh-visual-workshop", Service: "visual"}
	out, e := store.ImportSourceOriginals(context.Background(), input, sourceOriginalChecks(uncertain))
	var commit *sqlite.CommitError
	if !errors.As(e, &commit) || out.Imported != 0 || len(out.ReceiptIDs) != 0 {
		t.Fatal("lost commit acknowledged", out, e)
	}
	uncertain.Close()
	store = SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
	for _, item := range input.Items {
		if b, e := store.LookupSourceOriginal(context.Background(), item.Binding.Owner, item.Binding.AssetID); e != nil || b != item.Binding {
			t.Fatal("confirmed source facts lost", b, e)
		}
	}
	out, e = store.ImportSourceOriginals(context.Background(), input, sourceOriginalChecks(db))
	if e != nil || out.Imported != 0 || out.Existing != 2 {
		t.Fatal("explicit reconcile did not observe existing metadata", out, e)
	}
}

func TestSourceOriginalBindingsRejectsPostImportEvidenceOrPhysicalReplacement(t *testing.T) {
	for _, statement := range []string{
		`UPDATE visual_assets SET original_filename='other.png'`,
		`UPDATE visual_assets SET mime_type='image/jpeg'`,
		`UPDATE visual_assets SET media_kind='video'`,
		`UPDATE visual_assets SET storage_version=2`,
		`UPDATE visual_assets SET storage_key='unverified-native-key'`,
		`UPDATE visual_assets SET byte_size=byte_size+1`,
		`UPDATE visual_assets SET created_at='different-created-time'`,
		`UPDATE asset_upload_receipts SET fingerprint='forged'`,
		`UPDATE asset_upload_receipts SET asset_id='different-id'`,
		`UPDATE asset_upload_receipts SET result='{}'`,
	} {
		t.Run(statement[7:28], func(t *testing.T) {
			_, _, db := fixtureAssets(t)
			store := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
			input := sourceOriginalInput(1)
			if _, e := store.ImportSourceOriginals(context.Background(), input, sourceOriginalChecks(db)); e != nil {
				t.Fatal(e)
			}
			if _, e := db.Exec(statement); e != nil {
				t.Fatal(e)
			}
			if _, e := store.LookupSourceOriginal(context.Background(), input.Items[0].Binding.Owner, input.Items[0].Binding.AssetID); e == nil {
				t.Fatal("replaced evidence or physical descriptor accepted")
			}
		})
	}
}

func TestSourceOriginalBindingsFrozenCallbackInputsBatchLimitsAndReadNeverImports(t *testing.T) {
	_, _, db := fixtureAssets(t)
	store := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
	input := sourceOriginalInput(1)
	checks := sourceOriginalChecks(db)
	checks.VerifySource = func(ctx context.Context, _ SourceOriginalImportOrigin, item SourceOriginalImportItem) error {
		for i := range item.SourceRow {
			item.SourceRow[i] = 'X'
		}
		return nil
	}
	if _, e := store.LookupSourceOriginal(context.Background(), input.Items[0].Binding.Owner, input.Items[0].Binding.AssetID); e == nil {
		t.Fatal("read initialized an import")
	}
	if sourceOriginalCount(t, db, "visual_assets") != 0 || sourceOriginalCount(t, db, "asset_upload_receipts") != 0 {
		t.Fatal("lookup wrote rows")
	}
	if _, e := store.ImportSourceOriginals(context.Background(), input, checks); e != nil {
		t.Fatal(e)
	}
	r, e := store.loadSourceOriginal(context.Background(), db, input.Items[0].Binding.Owner, input.Items[0].Binding.AssetID)
	if e != nil || !bytes.Equal(r.Item.SourceRow, input.Items[0].SourceRow) {
		t.Fatal("callback mutated canonical evidence", e)
	}
	tooMany := sourceOriginalInput(513)
	if out, e := store.ImportSourceOriginals(context.Background(), tooMany, checks); e == nil || out.Imported != 0 {
		t.Fatal("batch limit ignored", e)
	}
	if sourceOriginalCount(t, db, "visual_assets") != 1 {
		t.Fatal("oversized batch partially imported")
	}
}

func TestSourceOriginalProjectionVerifierReadsCommittedPlanAndFullBinding(t *testing.T) {
	_, _, db := fixtureAssets(t)
	store := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop", Service: "visual"}
	input := sourceOriginalInput(1)
	input.Items[0].SourcePlanSHA256 = strings.Repeat("c", 64)
	item := input.Items[0]
	p := coreoriginals.Projection{Owner: item.Binding.Owner, Application: item.Binding.Application, AssetID: item.Binding.AssetID, ProviderReceiptSHA256: input.Origin.ProviderReceiptSHA256, PlanSHA256: item.SourcePlanSHA256, ManifestSHA256: input.Origin.ManifestSHA256, SourceAssetRowSHA256: item.SourceAssetRowSHA256, SourceFingerprint: item.Binding.SourceFingerprint, ContentSHA256: item.Binding.SHA256, ByteSize: item.Binding.ByteSize}
	ctx := context.Background()
	if store.VerifyImportedOriginal(ctx, input.Origin, p) == nil {
		t.Fatal("uncommitted projection accepted")
	}
	if _, err := store.ImportSourceOriginals(ctx, input, sourceOriginalChecks(db)); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyImportedOriginal(ctx, input.Origin, p); err != nil {
		t.Fatal("actual committed projection rejected", err)
	}
	wrong := p
	wrong.PlanSHA256 = strings.Repeat("f", 64)
	if store.VerifyImportedOriginal(ctx, input.Origin, wrong) == nil {
		t.Fatal("wrong source plan accepted")
	}
	wrong = p
	wrong.SourceFingerprint = strings.Repeat("f", 64)
	if store.VerifyImportedOriginal(ctx, input.Origin, wrong) == nil {
		t.Fatal("wrong source alias accepted")
	}
	if _, err := db.Exec(`UPDATE visual_assets SET byte_size=byte_size+1 WHERE id=?`, p.AssetID); err != nil {
		t.Fatal(err)
	}
	if store.VerifyImportedOriginal(ctx, input.Origin, p) == nil {
		t.Fatal("changed physical projection still attested")
	}
}

func fixtureAssets(t *testing.T) (string, *assets.Store, *sql.DB) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	db, e := sqlite.Create(context.Background(), filepath.Join(root, "service.db"))
	if e != nil {
		t.Fatal(e)
	}
	if e = sqlite.Apply(context.Background(), db, "assets", assets.Migrations()); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	return root, nil, db
}
func TestImportIsScopedToEveryApplication(t *testing.T) {
	for _, app := range []string{"dsh-video-editor", "dsh-presentation-workshop", "dsh-thought-workshop"} {
		t.Run(app, func(t *testing.T) {
			_, _, db := fixtureAssets(t)
			store := SourceOriginalBindings{DB: db, Application: app}
			input := sourceOriginalInput(1)
			input.Items[0].Binding.Application = app
			if _, e := store.ImportSourceOriginals(context.Background(), input, sourceOriginalChecks(db)); e != nil {
				t.Fatal(e)
			}
			if _, e := store.LookupSourceOriginal(context.Background(), input.Items[0].Binding.Owner, input.Items[0].Binding.AssetID); e != nil {
				t.Fatal(e)
			}
			foreign := SourceOriginalBindings{DB: db, Application: "dsh-visual-workshop"}
			if _, e := foreign.LookupSourceOriginal(context.Background(), input.Items[0].Binding.Owner, input.Items[0].Binding.AssetID); e == nil {
				t.Fatal("cross-application binding")
			}
		})
	}
}

type uploadLostConnector struct {
	driver driver.Driver
	path   string
	lost   *atomic.Bool
}

func (c uploadLostConnector) Connect(context.Context) (driver.Conn, error) {
	raw, err := c.driver.Open(c.path)
	if err != nil {
		return nil, err
	}
	return uploadLostConn{Conn: raw, lost: c.lost}, nil
}
func (c uploadLostConnector) Driver() driver.Driver { return c.driver }

type uploadLostConn struct {
	driver.Conn
	lost *atomic.Bool
}

func (c uploadLostConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return uploadLostTx{Tx: tx, lost: c.lost}, nil
}

type uploadLostTx struct {
	driver.Tx
	lost *atomic.Bool
}

func (t uploadLostTx) Commit() error {
	err := t.Tx.Commit()
	if err == nil && t.lost.Swap(false) {
		return errors.New("synthetic lost commit acknowledgement")
	}
	return err
}
