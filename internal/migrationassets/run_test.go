package migrationassets

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/sourcearchive"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

var background = context.Background()

func queryCount(t *testing.T, root, table string) int {
	t.Helper()
	db, e := sqlite.Open(background, filepath.Join(root, "custody.sqlite3"), true)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var n int
	if e = db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}
func faultDB(t *testing.T, root, query string) {
	t.Helper()
	db, e := sql.Open("sqlite", filepath.Join(root, "custody.sqlite3"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	execute(t, db, query)
}
func TestOrderedArchiveThenCustodyPreservesUUIDHistoryQuarantineAndPrivateSummary(t *testing.T) {
	source := sourceFixture(t, false)
	dst := targets(t)
	result, e := dst.service.Run(background, source.plan, source.request, 1<<30)
	if e != nil {
		t.Fatal(e)
	}
	summary := result.Summary()
	if !summary.ArchiveConfirmed || !summary.OriginalsComplete || summary.SubmittedOriginals != 2 || summary.ExistingOriginals != 0 || summary.ExpectedOriginals != 2 || summary.OwnerReceiptSHA256 == "" {
		t.Fatal("copy closure", summary)
	}
	archived, e := dst.archive.Verify(background, summary.ArchiveKey)
	if e != nil {
		t.Fatal(e)
	}
	if archived.ManifestSHA256 != summary.ArchiveManifestSHA256 {
		t.Fatal("archive proof changed")
	}
	facts, e := os.ReadFile(filepath.Join(dst.archiveRoot, "archives", archived.Key, "facts.bin"))
	if e != nil {
		t.Fatal(e)
	}
	for _, fact := range []string{base64.StdEncoding.EncodeToString([]byte("future_history")), base64.StdEncoding.EncodeToString([]byte(`{"integer":9007199254740993,"real":1.0}`)), base64.StdEncoding.EncodeToString([]byte{0xff, 0})} {
		if !bytes.Contains(facts, []byte(fact)) {
			t.Fatal("complete history missing", fact)
		}
	}
	rows := map[string][]byte{}
	if e = source.plan.VisitCustodyFacts(background, func(f sourceimport.AssetsCustodyFact) error {
		if f.Table == "visual_assets" {
			rows[f.RowSHA256] = append([]byte(nil), f.TypedRow...)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{assetA, assetA2} {
		alias, e := dst.custody.InspectAlias(background, ownerA, id)
		if e != nil {
			t.Fatal(e)
		}
		if alias.ID != id || alias.Owner != ownerA || alias.Disposition != custody.Quarantined || alias.Blob.SHA256 != source.sha {
			t.Fatal("alias changed", alias.ID)
		}
		var history struct {
			Format, PlanSHA256 string
			AssetRow           json.RawMessage
		}
		if json.Unmarshal(alias.RawHistory, &history) != nil || history.Format != "source-assets-custody-evidence-v1" || history.PlanSHA256 != source.plan.Summary().PlanSHA256 || !bytes.Equal(history.AssetRow, rows[alias.Source.AssetRowSHA256]) {
			t.Fatal("immutable raw history/row changed")
		}
	}
	if queryCount(t, dst.custodyRoot, "visual_assets") != 1 || queryCount(t, dst.custodyRoot, "custody_aliases") != 2 || queryCount(t, dst.custodyRoot, "custody_holds") != 2 || queryCount(t, dst.custodyRoot, "custody_provider_projections") != 0 || queryCount(t, dst.custodyRoot, "asset_reference_pins") != 0 || queryCount(t, dst.custodyRoot, "asset_prepared_pins") != 0 {
		t.Fatal("physical dedup/hold/no-grant closure")
	}
	reader, e := dst.custody.Reader(ownerA, "dsh-visual-workshop", func(context.Context, custody.ReadScope) error { return nil }, func(context.Context, custody.Projection) error { return nil }, custody.ReadPolicy{})
	if e != nil {
		t.Fatal(e)
	}
	if f, _, e := reader.Open(background, custody.ReadRequest{AssetID: assetA, ResourceKind: "project", ResourceID: "visual-owned", Mode: custody.CurrentProjection}); e == nil || f != nil {
		t.Fatal("copy accidentally granted application content")
	}
	raw, _ := json.Marshal(result)
	for _, private := range []string{ownerA, assetA, source.request.SnapshotRoot, "unknown-intent", "key-"} {
		if bytes.Contains(raw, []byte(private)) || bytes.Contains([]byte(fmt.Sprintf("%#v", result)), []byte(private)) {
			t.Fatal("public summary leaked private fields")
		}
	}
}
func TestResumeUsesExactReceiptsWithoutSourceOriginalsAndOwnerArchivesShareOnlyFacts(t *testing.T) {
	source := sourceFixture(t, false)
	dst := targets(t)
	first, e := dst.service.Run(background, source.plan, source.request, 1<<30)
	if e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{assetA, assetA2} {
		if e = os.Remove(source.originals[id]); e != nil {
			t.Fatal(e)
		}
	}
	resumed, e := dst.service.Run(background, source.plan, source.request, 1<<30)
	if e != nil {
		t.Fatal("reopened missing source original", e)
	}
	a, b := first.Summary(), resumed.Summary()
	if !b.OriginalsComplete || b.SubmittedOriginals != 0 || b.ExistingOriginals != 2 || a.OwnerReceiptSHA256 != b.OwnerReceiptSHA256 {
		t.Fatal("replay changed owner receipt", a, b)
	}
	changed, e := dst.service.Run(background, source.plan, source.request, (1<<30)+1)
	var problem *fault.Error
	if e == nil || !errors.As(e, &problem) || problem.Code != "migration_assets_unconfirmed" || changed.Summary().OriginalsComplete || changed.Summary().SubmittedOriginals != 0 {
		t.Fatal("lookup ignored full input/max binding", e)
	}
	other, e := sourceimport.PlanAssetsImport(background, source.snapshot, sourceimport.AssetsPlanRequest{OwnerID: ownerB})
	if e != nil {
		t.Fatal(e)
	}
	foreign, e := dst.service.Run(background, other, source.request, 1<<30)
	if e != nil {
		t.Fatal(e)
	}
	c := foreign.Summary()
	if !c.OriginalsComplete || c.ExpectedOriginals != 1 || c.ArchiveKey != a.ArchiveKey || c.ArchiveManifestSHA256 != a.ArchiveManifestSHA256 || c.OwnerReceiptSHA256 == a.OwnerReceiptSHA256 || c.OwnerSHA256 == a.OwnerSHA256 || c.PlanSHA256 == a.PlanSHA256 {
		t.Fatal("owner closure confused with global archive")
	}
	entries, e := os.ReadDir(filepath.Join(dst.archiveRoot, "archives"))
	if e != nil || len(entries) != 1 {
		t.Fatal("global archive copied per owner", e)
	}
	if queryCount(t, dst.custodyRoot, "visual_assets") != 2 || queryCount(t, dst.custodyRoot, "custody_holds") != 3 {
		t.Fatal("owner bytes not isolated/shared correctly")
	}
	dst.archive.Close()
	dst.custody.Close()
	dst.archive, e = sourcearchive.Open(background, dst.archiveRoot)
	if e != nil {
		t.Fatal(e)
	}
	defer dst.archive.Close()
	dst.custody, e = custody.Open(background, dst.custodyRoot)
	if e != nil {
		t.Fatal(e)
	}
	defer dst.custody.Close()
	service, _ := New(dst.archive, dst.custody)
	restarted, e := service.Run(background, source.plan, source.request, 1<<30)
	if e != nil || restarted.Summary().OwnerReceiptSHA256 != a.OwnerReceiptSHA256 || restarted.Summary().SubmittedOriginals != 0 {
		t.Fatal("restart recopy", e)
	}
}
func TestArchiveCorruptionOrPendingBlocksAllOriginalAdmission(t *testing.T) {
	for _, kind := range []string{"corrupt", "pending"} {
		t.Run(kind, func(t *testing.T) {
			source := sourceFixture(t, false)
			dst := targets(t)
			receipt, e := dst.archive.WriteAssets(background, source.plan)
			if e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(dst.archiveRoot, "archives", receipt.Key)
			if kind == "corrupt" {
				f, e := os.OpenFile(filepath.Join(path, "facts.bin"), os.O_RDWR, 0600)
				if e != nil {
					t.Fatal(e)
				}
				f.WriteAt([]byte{0xff}, 22)
				f.Close()
			} else {
				if e = os.Rename(path, filepath.Join(dst.archiveRoot, "archives", ".pending-known-evidence")); e != nil {
					t.Fatal(e)
				}
			}
			os.Remove(source.originals[assetA])
			result, e := dst.service.Run(background, source.plan, source.request, 1<<30)
			if e == nil || result.Summary().ArchiveConfirmed || result.Summary().OriginalsComplete || queryCount(t, dst.custodyRoot, "custody_imports") != 0 {
				t.Fatal("copy preceded archive confirmation", e)
			}
			if kind == "corrupt" && !errors.Is(e, sourcearchive.ErrInvalid) {
				t.Fatal("reached source bytes before archive verify", e)
			}
			if kind == "pending" && !errors.Is(e, sourcearchive.ErrPending) {
				t.Fatal("pending archive auto-retried", e)
			}
		})
	}
}
func TestCustodyAdmittedRolledBackAndUnknownCommitNeverReopenSource(t *testing.T) {
	for _, phase := range []string{"admitted", "rolled_back", "prepared"} {
		t.Run(phase, func(t *testing.T) {
			source := sourceFixture(t, false)
			dst := targets(t)
			switch phase {
			case "admitted":
				faultDB(t, dst.custodyRoot, `CREATE TRIGGER fail_preparation BEFORE UPDATE ON custody_imports WHEN NEW.state='prepared' BEGIN SELECT RAISE(ABORT,'synthetic preparation refusal');END;`)
			case "rolled_back":
				faultDB(t, dst.custodyRoot, `CREATE TRIGGER fail_alias BEFORE INSERT ON custody_aliases BEGIN SELECT RAISE(ABORT,'synthetic publish refusal');END;`)
			case "prepared":
				faultDB(t, dst.custodyRoot, `CREATE TABLE future_parent(id INTEGER PRIMARY KEY);CREATE TABLE future_child(id INTEGER REFERENCES future_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER commit_unknown AFTER INSERT ON custody_aliases BEGIN INSERT INTO future_child VALUES(123);END;`)
			}
			first, e := dst.service.Run(background, source.plan, source.request, 1<<30)
			if e == nil || !first.Summary().ArchiveConfirmed || first.Summary().OriginalsComplete || first.Summary().LastReceiptState != phase {
				t.Fatal("false failure closure", first.Summary(), e)
			}
			if phase == "prepared" {
				var unknown *sqlite.CommitError
				if !errors.As(e, &unknown) {
					t.Fatal("expected real COMMIT unknown", e)
				}
			}
			if e = os.Remove(source.originals[assetA]); e != nil {
				t.Fatal(e)
			}
			repeat, e := dst.service.Run(background, source.plan, source.request, 1<<30)
			if !errors.Is(e, sourceimport.ErrAssetsCustodyPending) || repeat.Summary().SubmittedOriginals != 0 || repeat.Summary().LastReceiptState != phase || repeat.Summary().OriginalsComplete {
				t.Fatal("pending receipt reopened missing original", e, repeat.Summary())
			}
			dst.custody.Close()
			reopened, e := custody.Open(background, dst.custodyRoot)
			if e != nil {
				t.Fatal(e)
			}
			defer reopened.Close()
			service, _ := New(dst.archive, reopened)
			restart, e := service.Run(background, source.plan, source.request, 1<<30)
			if !errors.Is(e, sourceimport.ErrAssetsCustodyPending) || restart.Summary().SubmittedOriginals != 0 || restart.Summary().LastReceiptState != phase || restart.Summary().OriginalsComplete {
				t.Fatal("restart replayed source original", e)
			}
		})
	}
}
func TestWrongOriginalSHAAndRevokedOrForgedPlanCannotClaimClosure(t *testing.T) {
	source := sourceFixture(t, false)
	dst := targets(t)
	body := bytes.Repeat([]byte{'x'}, len(source.body))
	if e := os.WriteFile(source.originals[assetA], body, 0600); e != nil {
		t.Fatal(e)
	}
	result, e := dst.service.Run(background, source.plan, source.request, 1<<30)
	if e == nil || result.Summary().OriginalsComplete || !result.Summary().ArchiveConfirmed || queryCount(t, dst.custodyRoot, "custody_imports") != 0 {
		t.Fatal("wrong original admitted", e)
	}
	raw, _ := json.Marshal(source.plan)
	var fake sourceimport.AssetsPlan
	json.Unmarshal(raw, &fake)
	if _, e = dst.service.Run(background, fake, source.request, 1<<30); e == nil {
		t.Fatal("summary reconstructed authority")
	}
	source.snapshot.Close()
	if _, e = dst.service.Run(background, source.plan, source.request, 1<<30); e == nil {
		t.Fatal("revoked plan")
	}
	var nilService *Service
	if _, e = nilService.Run(background, source.plan, source.request, 1<<30); e == nil {
		t.Fatal("unconfigured ports")
	}
	if _, e = New(nil, dst.custody); e == nil {
		t.Fatal("nil archive")
	}
}
func TestConcurrentRunsKeepOneOwnerReceiptAndOnePhysicalBlob(t *testing.T) {
	source := sourceFixture(t, false)
	dst := targets(t)
	var wg sync.WaitGroup
	results := make(chan Summary, 8)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, e := dst.service.Run(background, source.plan, source.request, 1<<30)
			results <- result.Summary()
			errs <- e
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	var receipt string
	submitted := 0
	for r := range results {
		if receipt == "" {
			receipt = r.OwnerReceiptSHA256
		}
		if !r.OriginalsComplete || r.OwnerReceiptSHA256 != receipt {
			t.Fatal("inconsistent concurrent closure")
		}
		submitted += r.SubmittedOriginals
	}
	if submitted != 2 || queryCount(t, dst.custodyRoot, "visual_assets") != 1 || queryCount(t, dst.custodyRoot, "custody_holds") != 2 {
		t.Fatal("concurrent recopy")
	}
}
func Test257MiBOriginalAndLateMetadataDriftKeepReceiptWithoutReplay(t *testing.T) {
	if testing.Short() {
		t.Skip("large original")
	}
	source := sourceFixture(t, true)
	dst := targets(t)
	watch, cancel := context.WithTimeout(background, 15*time.Second)
	defer cancel()
	observed := make(chan error, 1)
	go func() {
		db, e := sqlite.Open(watch, filepath.Join(dst.custodyRoot, "custody.sqlite3"), true)
		if e != nil {
			observed <- e
			return
		}
		defer db.Close()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			var n int
			e = db.QueryRowContext(watch, "SELECT count(*) FROM custody_imports").Scan(&n)
			if e != nil {
				observed <- e
				return
			}
			if n > 0 {
				now := time.Now()
				observed <- os.Chtimes(source.request.Manifest.Path, now, now)
				return
			}
			select {
			case <-watch.Done():
				observed <- watch.Err()
				return
			case <-ticker.C:
			}
		}
	}()
	first, e := dst.service.Run(background, source.plan, source.request, source.size)
	if changed := <-observed; changed != nil {
		t.Fatal(changed)
	}
	if e == nil || first.Summary().OriginalsComplete || first.Summary().LastReceiptState != "committed" {
		t.Fatal("late drift lost actual receipt/claimed closure", first.Summary(), e)
	}
	if e = os.Remove(source.originals[assetA]); e != nil {
		t.Fatal(e)
	}
	repeat, e := dst.service.Run(background, source.plan, source.request, source.size)
	if e != nil || !repeat.Summary().OriginalsComplete || repeat.Summary().SubmittedOriginals != 0 || repeat.Summary().ExistingOriginals != 1 {
		t.Fatal("large receipt required source recopy", e)
	}
	db, e := sqlite.Open(background, filepath.Join(dst.custodyRoot, "custody.sqlite3"), true)
	if e != nil {
		t.Fatal(e)
	}
	var key string
	var size int64
	if e = db.QueryRow("SELECT storage_key,byte_size FROM visual_assets").Scan(&key, &size); e != nil {
		t.Fatal(e)
	}
	db.Close()
	var path string
	filepath.WalkDir(filepath.Join(dst.custodyRoot, "objects"), func(p string, entry os.DirEntry, e error) error {
		if e == nil && !entry.IsDir() && entry.Name() == key {
			path = p
		}
		return e
	})
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	h := newDigest()
	n, e := io.CopyBuffer(h, f, make([]byte, 64<<10))
	if e != nil || n != source.size || size != source.size || hashString(h) != source.sha {
		t.Fatal("large original SHA/length", n, e)
	}
	if queryCount(t, dst.custodyRoot, "custody_holds") != 1 || queryCount(t, dst.custodyRoot, "custody_provider_projections") != 0 {
		t.Fatal("large copy granted scope or released hold")
	}
}

func TestCancellationAndInvalidMaximumDoNotAdmitOriginals(t *testing.T) {
	source := sourceFixture(t, false)
	dst := targets(t)
	ctx, cancel := context.WithCancel(background)
	cancel()
	result, e := dst.service.Run(ctx, source.plan, source.request, 1<<30)
	if !errors.Is(e, context.Canceled) || result.Summary().OriginalsComplete || queryCount(t, dst.custodyRoot, "custody_imports") != 0 {
		t.Fatal("cancelled operation claimed closure", e)
	}
	for _, max := range []int64{0, -1} {
		if result, e = dst.service.Run(background, source.plan, source.request, max); e == nil || result.Summary().OriginalsComplete {
			t.Fatal("missing maintenance limit accepted")
		}
	}
	entries, e := os.ReadDir(filepath.Join(dst.archiveRoot, "archives"))
	if e != nil || len(entries) != 0 {
		t.Fatal("cancel/invalid request created archive", e)
	}
}

type captureInput struct {
	input sourceimport.AssetsCustodyInput
}

func (c *captureInput) LookupCustody(_ context.Context, in sourceimport.AssetsCustodyInput) (sourceimport.AssetsCustodyReceipt, bool, error) {
	c.input = in
	return sourceimport.AssetsCustodyReceipt{RequestID: in.RequestID, AssetID: in.AssetID, State: "admitted"}, true, nil
}
func (*captureInput) ImportCustody(context.Context, sourceimport.AssetsCustodyInput, *os.File) (sourceimport.AssetsCustodyReceipt, error) {
	return sourceimport.AssetsCustodyReceipt{}, errors.New("unexpected original import")
}
func TestFinalAuditTargetCannotOpenOrImportMissingOriginal(t *testing.T) {
	source := sourceFixture(t, false)
	dst := targets(t)
	receipt, e := dst.archive.WriteAssets(background, source.plan)
	if e != nil {
		t.Fatal(e)
	}
	bound, e := sourceimport.BindCustodyOriginals(background, source.plan, source.request)
	if e != nil {
		t.Fatal(e)
	}
	defer bound.Close()
	capture := &captureInput{}
	if _, e = bound.CopyCustodyOriginals(background, 1<<30, capture); !errors.Is(e, sourceimport.ErrAssetsCustodyPending) {
		t.Fatal(e)
	}
	os.Remove(source.originals[assetA])
	var b sourceimport.AssetsArchiveBinding
	source.plan.WithArchiveBinding(background, func(binding sourceimport.AssetsArchiveBinding) error { b = binding; return nil })
	audit := newTarget(dst.custody, b, receipt)
	audit.noImport = true
	if _, e = bound.CopyCustodyOriginals(background, 1<<30, audit); e == nil || queryCount(t, dst.custodyRoot, "custody_imports") != 0 {
		t.Fatal("audit opened/copied a source instead of rejecting missing receipt", e)
	}
	if _, e = audit.ImportCustody(background, capture.input, nil); e == nil {
		t.Fatal("audit permitted import")
	}
	for _, mutate := range []func(*sourceimport.AssetsCustodyInput){func(in *sourceimport.AssetsCustodyInput) { in.OwnerID = ownerB }, func(in *sourceimport.AssetsCustodyInput) { in.PlanSHA256 = digest([]byte("another plan")) }, func(in *sourceimport.AssetsCustodyInput) { in.RequestID = "another request" }, func(in *sourceimport.AssetsCustodyInput) { in.Disposition = "owned" }} {
		in := capture.input
		mutate(&in)
		if _, _, e = audit.LookupCustody(background, in); e == nil {
			t.Fatal("audit accepted unbound input")
		}
	}
}
