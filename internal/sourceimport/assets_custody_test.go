package sourceimport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type custodyAdapter struct {
	store            *custody.Store
	lookups, imports int
	mu               sync.Mutex
	beforeLookup     func()
	afterImport      func()
}

func custodyRequest(in AssetsCustodyInput) custody.ImportRequest {
	return custody.ImportRequest{Owner: in.OwnerID, RequestID: in.RequestID, AssetID: in.AssetID, Filename: in.Filename, MIME: in.MIME, SHA256: in.SHA256, ByteSize: in.ByteSize, MaxBytes: in.MaxBytes, Disposition: custody.Quarantined, RawPlacement: in.RawPlacement, RawHistory: in.RawHistory, Source: custody.SourceEvidence{Revision: in.Source.Revision, ManifestSHA256: in.Source.ManifestSHA256, IdentitySHA256: in.Source.IdentitySHA256, AssetsSHA256: in.Source.AssetsSHA256, AssetRowSHA256: in.AssetRowSHA256, PlacementSHA256: credentialsSHA(in.RawPlacement), HistorySHA256: credentialsSHA(in.RawHistory)}}
}
func (a *custodyAdapter) LookupCustody(ctx context.Context, in AssetsCustodyInput) (AssetsCustodyReceipt, bool, error) {
	a.mu.Lock()
	a.lookups++
	a.mu.Unlock()
	if a.beforeLookup != nil {
		a.beforeLookup()
	}
	r, err := a.store.ImportStatus(ctx, in.OwnerID, in.RequestID)
	var problem *fault.Error
	if errors.As(err, &problem) && problem.Status == 404 {
		return AssetsCustodyReceipt{}, false, nil
	}
	if err != nil {
		return AssetsCustodyReceipt{}, false, err
	}
	raw, _ := json.Marshal(custodyRequest(in))
	if credentialsSHA(raw) != r.Fingerprint {
		return AssetsCustodyReceipt{}, true, errors.New("source input binding mismatch")
	}
	return AssetsCustodyReceipt{r.RequestID, r.AssetID, r.State}, true, nil
}
func (a *custodyAdapter) ImportCustody(ctx context.Context, in AssetsCustodyInput, f *os.File) (AssetsCustodyReceipt, error) {
	a.mu.Lock()
	a.imports++
	a.mu.Unlock()
	r, err := a.store.Import(ctx, custodyRequest(in), f)
	if a.afterImport != nil {
		a.afterImport()
	}
	return AssetsCustodyReceipt{r.RequestID, r.AssetID, r.State}, err
}
func custodyDestination(t *testing.T) (*custodyAdapter, string) {
	t.Helper()
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(parent, 0700)
	root := filepath.Join(parent, "custody")
	store, e := custody.Initialize(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	return &custodyAdapter{store: store}, root
}
func custodySourceFixture(t *testing.T, body []byte, two bool) (AssetsReadRequest, AssetsSnapshot, AssetsPlan, string) {
	t.Helper()
	r := assetsFixture(t, func(db *sql.DB) {
		ids := []string{assetsOne}
		if two {
			ids = append(ids, assetsTwo)
		}
		for _, id := range ids {
			assetsFixtureInsert(t, db, "visual_assets", map[string]any{"id": id, "owner_user_id": assetsOwner, "storage_key": "key-" + id, "storage_version": int64(2), "byte_size": int64(len(body)), "original_filename": "中文.txt", "mime_type": "text/plain", "description": string([]byte{0xff, 0})})
		}
		assetsFixtureInsert(t, db, "asset_reference_sets", map[string]any{"id": "old-set", "owner_user_id": assetsOwner, "service_id": "visual", "resource_kind": "history", "resource_id": "old-project"})
		assetsFixtureInsert(t, db, "asset_reference_intents", map[string]any{"id": "unknown-intent", "owner_user_id": assetsOwner, "service_id": "visual", "reference_set_id": "old-set", "state": "unknown", "prepared_result": `{"id":9007199254740993,"real":1.0}`})
		if _, e := db.Exec("CREATE TABLE future_private_history(owner_user_id TEXT, raw TEXT, number INTEGER)"); e != nil {
			t.Fatal(e)
		}
		if _, e := db.Exec("INSERT INTO future_private_history VALUES(?,?,?)", assetsOwner, string([]byte{0xff, 0}), int64(9007199254740993)); e != nil {
			t.Fatal(e)
		}
	})
	extra := map[string]assetsManifestEntry{}
	first := ""
	ids := []string{assetsOne}
	if two {
		ids = append(ids, assetsTwo)
	}
	for _, id := range ids {
		rel := assetsRootRelative + "accounts/" + assetsOwner + "/library/assets/key-" + id
		p := filepath.Join(r.SnapshotRoot, filepath.FromSlash(rel))
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, body, 0600); e != nil {
			t.Fatal(e)
		}
		extra[rel] = assetsManifestEntry{int64(len(body)), credentialsSHA(body), 0600}
		if first == "" {
			first = p
		}
	}
	assetsRefreshFixture(t, &r, extra)
	snapshot, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	plan, e := PlanAssetsImport(context.Background(), snapshot, AssetsPlanRequest{OwnerID: assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	return r, snapshot, plan, first
}
func TestCustodyFactsStreamLosslesslyWithoutOriginalsOrGrants(t *testing.T) {
	_, snapshot, plan, file := custodySourceFixture(t, []byte("original\n"), false)
	if e := os.Remove(file); e != nil {
		t.Fatal(e)
	}
	unknown, typed := false, false
	count := 0
	e := plan.VisitCustodyFacts(context.Background(), func(f AssetsCustodyFact) error {
		count++
		if f.OwnerID != assetsOwner || f.PlanSHA256 != plan.Summary().PlanSHA256 {
			t.Fatal("source binding missing")
		}
		var fact assetsFact
		if json.Unmarshal(f.TypedRow, &fact) != nil {
			t.Fatal("not typed facts")
		}
		if f.Table == "asset_reference_intents" {
			unknown = fact.text("state") == "unknown" && strings.Contains(fact.text("prepared_result"), "9007199254740993")
		}
		if f.Table == "future_private_history" {
			typed = !f.KnownTable && fact.Cells["number"].Value == "9007199254740993" && fact.Cells["raw"].Value == "/wA="
		}
		if _, err := json.Marshal(f); err == nil {
			t.Fatal("private fact serialized implicitly")
		}
		return nil
	})
	if e != nil || !unknown || !typed || count < 4 {
		t.Fatal(count, unknown, typed, e)
	}
	snapshot.Close()
	if e = plan.VisitCustodyFacts(context.Background(), func(AssetsCustodyFact) error { return nil }); e == nil {
		t.Fatal("closed plan retained capability")
	}
}
func TestCustodyExplicitCopySharesOriginalAndRetryDoesNotReopenSource(t *testing.T) {
	ctx := context.Background()
	r, snapshot, plan, file := custodySourceFixture(t, []byte("共享 original\n"), true)
	bound, e := BindCustodyOriginals(ctx, plan, r)
	if e != nil {
		t.Fatal(e)
	}
	defer bound.Close()
	adapter, root := custodyDestination(t)
	got, e := bound.CopyCustodyOriginals(ctx, 1<<20, adapter)
	if e != nil || got.Submitted != 2 || got.Last.State != "committed" {
		t.Fatal(got, e)
	}
	db, e := sqlite.Open(ctx, filepath.Join(root, "custody.sqlite3"), true)
	if e != nil {
		t.Fatal(e)
	}
	var physical, aliases int
	db.QueryRow("SELECT count(*) FROM visual_assets").Scan(&physical)
	db.QueryRow("SELECT count(*) FROM custody_aliases").Scan(&aliases)
	db.Close()
	if physical != 1 || aliases != 2 {
		t.Fatal("original replicated per alias", physical, aliases)
	}
	alias, e := adapter.store.InspectAlias(ctx, assetsOwner, assetsOne)
	if e != nil || alias.Disposition != custody.Quarantined || !bytes.Contains(alias.RawHistory, []byte("source-assets-custody-evidence-v1")) {
		t.Fatal(alias, e)
	}
	os.Remove(file)
	os.Remove(filepath.Join(filepath.Dir(file), "key-"+assetsTwo))
	again, e := bound.CopyCustodyOriginals(ctx, 1<<20, adapter)
	if e != nil || again.Existing != 2 || again.Submitted != 0 || adapter.imports != 2 || again.Last.RequestID != got.Last.RequestID {
		t.Fatal("retry reopened/reimported originals", again, e)
	}
	snapshot.Close()
	if _, e = bound.CopyCustodyOriginals(ctx, 1<<20, adapter); e == nil {
		t.Fatal("Snapshot.Close did not revoke copy")
	}
}
func TestCustodyBindingRejectsSummaryWrongManifestAndClosedPlan(t *testing.T) {
	r, snapshot, plan, _ := custodySourceFixture(t, []byte("original\n"), false)
	raw, _ := json.Marshal(plan)
	var public AssetsPlan
	if json.Unmarshal(raw, &public) != nil {
		t.Fatal("fixture summary")
	}
	if _, e := BindCustodyOriginals(context.Background(), public, r); e == nil {
		t.Fatal("summary minted source capability")
	}
	bad := r
	bad.Manifest.SHA256 = strings.Repeat("a", 64)
	if _, e := BindCustodyOriginals(context.Background(), plan, bad); e == nil {
		t.Fatal("wrong manifest bound")
	}
	snapshot.Close()
	if _, e := BindCustodyOriginals(context.Background(), plan, r); e == nil {
		t.Fatal("closed plan rebound")
	}
}
func TestCustodySourceDriftHashLinksAndCancellationStopBeforeImport(t *testing.T) {
	for _, which := range []string{"hash", "link", "ancestor-link", "root-swap", "manifest", "metadata", "wal", "cancel"} {
		t.Run(which, func(t *testing.T) {
			ctx := context.Background()
			r, _, plan, file := custodySourceFixture(t, []byte("original\n"), false)
			bound, e := BindCustodyOriginals(ctx, plan, r)
			if e != nil {
				t.Fatal(e)
			}
			defer bound.Close()
			adapter, _ := custodyDestination(t)
			switch which {
			case "hash":
				os.WriteFile(file, []byte("modified\n"), 0600)
			case "link":
				os.Rename(file, file+".kept")
				os.Symlink(file+".kept", file)
			case "ancestor-link":
				parent := filepath.Dir(file)
				os.Rename(parent, parent+".kept")
				os.Symlink(parent+".kept", parent)
			case "root-swap":
				root := r.SnapshotRoot
				os.Rename(root, root+".kept")
				os.Mkdir(root, 0700)
				t.Cleanup(func() { os.Remove(root); os.Rename(root+".kept", root) })
			case "manifest":
				f, e := os.OpenFile(r.Manifest.Path, os.O_WRONLY, 0)
				if e != nil {
					t.Fatal(e)
				}
				f.WriteAt([]byte("X"), 0)
				f.Close()
			case "metadata":
				f, e := os.OpenFile(r.Assets.Path, os.O_WRONLY, 0)
				if e != nil {
					t.Fatal(e)
				}
				f.WriteAt([]byte("X"), 0)
				f.Close()
			case "wal":
				os.WriteFile(r.Assets.Path+"-wal", []byte("new uncheckpointed metadata"), 0600)
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if _, e = bound.CopyCustodyOriginals(ctx, 1<<20, adapter); e == nil {
				t.Fatal("source drift accepted")
			}
			if adapter.imports != 0 {
				t.Fatal("bad original reached target")
			}
		})
	}
}
func TestCustodyLateDriftPreservesTargetReceiptAndStopsFollowingOriginal(t *testing.T) {
	ctx := context.Background()
	r, _, plan, _ := custodySourceFixture(t, []byte("retained\n"), true)
	bound, e := BindCustodyOriginals(ctx, plan, r)
	if e != nil {
		t.Fatal(e)
	}
	defer bound.Close()
	adapter, _ := custodyDestination(t)
	adapter.afterImport = func() {
		f, e := os.OpenFile(r.Manifest.Path, os.O_WRONLY, 0)
		if e != nil {
			t.Fatal(e)
		}
		f.WriteAt([]byte("X"), 0)
		f.Close()
	}
	got, e := bound.CopyCustodyOriginals(ctx, 1<<20, adapter)
	if e == nil || got.Last.State != "committed" || got.Submitted != 1 || adapter.imports != 1 {
		t.Fatal("late drift lost receipt or copied next", got, e)
	}
	if result, e := adapter.store.ImportStatus(ctx, assetsOwner, got.Last.RequestID); e != nil || result.State != "committed" {
		t.Fatal("real result unavailable", result, e)
	}
}

type pendingCustody struct {
	request string
	imports int
}

func (p *pendingCustody) LookupCustody(_ context.Context, in AssetsCustodyInput) (AssetsCustodyReceipt, bool, error) {
	p.request = in.RequestID
	return AssetsCustodyReceipt{in.RequestID, in.AssetID, "prepared"}, true, nil
}
func (p *pendingCustody) ImportCustody(context.Context, AssetsCustodyInput, *os.File) (AssetsCustodyReceipt, error) {
	p.imports++
	return AssetsCustodyReceipt{}, errors.New("must not execute")
}
func TestCustodyPendingReceiptAndCloseNeverReadOriginal(t *testing.T) {
	r, _, plan, file := custodySourceFixture(t, []byte("pending\n"), false)
	bound, e := BindCustodyOriginals(context.Background(), plan, r)
	if e != nil {
		t.Fatal(e)
	}
	os.Remove(file)
	sink := &pendingCustody{}
	got, e := bound.CopyCustodyOriginals(context.Background(), 1<<20, sink)
	if !errors.Is(e, ErrAssetsCustodyPending) || got.Existing != 1 || got.Last.State != "prepared" || sink.imports != 0 {
		t.Fatal(got, e)
	}
	copy := bound
	bound.Close()
	if _, e = copy.CopyCustodyOriginals(context.Background(), 1<<20, sink); e == nil {
		t.Fatal("closed source copy retained authority")
	}
}
func TestCustodyLargeOriginalStreamsIntoSingleActualDestination(t *testing.T) {
	if testing.Short() {
		t.Skip("257MiB streamed original")
	}
	ctx := context.Background()
	r := assetsFixture(t, func(db *sql.DB) {
		assetsFixtureInsert(t, db, "visual_assets", map[string]any{"id": assetsOne, "owner_user_id": assetsOwner, "storage_key": "large-key", "storage_version": int64(2), "byte_size": int64(257<<20) + 44, "original_filename": "large.wav", "mime_type": "audio/wav"})
	})
	size := int64(257<<20) + 44
	relative := assetsRootRelative + "accounts/" + assetsOwner + "/library/assets/large-key"
	path := filepath.Join(r.SnapshotRoot, filepath.FromSlash(relative))
	os.MkdirAll(filepath.Dir(path), 0700)
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	header := make([]byte, 44)
	copy(header, "RIFF")
	binary.LittleEndian.PutUint32(header[4:], uint32(size-8))
	copy(header[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], 1)
	binary.LittleEndian.PutUint32(header[24:], 8000)
	binary.LittleEndian.PutUint32(header[28:], 16000)
	binary.LittleEndian.PutUint16(header[32:], 2)
	binary.LittleEndian.PutUint16(header[34:], 16)
	copy(header[36:], "data")
	binary.LittleEndian.PutUint32(header[40:], uint32(size-44))
	f.Write(header)
	f.Truncate(size)
	h := shaFileForCustody(t, f, size)
	f.Close()
	assetsRefreshFixture(t, &r, map[string]assetsManifestEntry{relative: {size, h, 0600}})
	snapshot, e := assetsTestRead(t, ctx, r)
	if e != nil {
		t.Fatal(e)
	}
	plan, e := PlanAssetsImport(ctx, snapshot, AssetsPlanRequest{OwnerID: assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	bound, e := BindCustodyOriginals(ctx, plan, r)
	if e != nil {
		t.Fatal(e)
	}
	defer bound.Close()
	adapter, _ := custodyDestination(t)
	got, e := bound.CopyCustodyOriginals(ctx, size, adapter)
	if e != nil || got.Submitted != 1 || got.Last.State != "committed" {
		t.Fatal(got, e)
	}
	again, e := bound.CopyCustodyOriginals(ctx, size, adapter)
	if e != nil || again.Existing != 1 || adapter.imports != 1 {
		t.Fatal("large original replayed", again, e)
	}
}
func shaFileForCustody(t *testing.T, f *os.File, size int64) string {
	t.Helper()
	h := sha256.New()
	if _, e := io.CopyBuffer(h, io.NewSectionReader(f, 0, size), make([]byte, 64<<10)); e != nil {
		t.Fatal(e)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type waitingCustodyTarget struct{ started chan struct{} }

func (w waitingCustodyTarget) LookupCustody(ctx context.Context, _ AssetsCustodyInput) (AssetsCustodyReceipt, bool, error) {
	close(w.started)
	<-ctx.Done()
	return AssetsCustodyReceipt{}, false, ctx.Err()
}
func (waitingCustodyTarget) ImportCustody(context.Context, AssetsCustodyInput, *os.File) (AssetsCustodyReceipt, error) {
	return AssetsCustodyReceipt{}, errors.New("must not import")
}
func TestCustodyCloseCancelsInFlightCopyWithoutOpeningOriginal(t *testing.T) {
	r, _, plan, file := custodySourceFixture(t, []byte("cancel running\n"), false)
	bound, e := BindCustodyOriginals(context.Background(), plan, r)
	if e != nil {
		t.Fatal(e)
	}
	os.Remove(file)
	sink := waitingCustodyTarget{started: make(chan struct{})}
	done := make(chan error, 1)
	go func() { _, err := bound.CopyCustodyOriginals(context.Background(), 1<<20, sink); done <- err }()
	<-sink.started
	if e = bound.Close(); e != nil {
		t.Fatal(e)
	}
	if e = <-done; !errors.Is(e, context.Canceled) {
		t.Fatal("Close did not revoke active call", e)
	}
}

func TestCustodyActualUnknownCommitStopsBatchAndRetryQueriesOnly(t *testing.T) {
	ctx := context.Background()
	r, _, plan, file := custodySourceFixture(t, []byte("unknown commit\n"), true)
	bound, e := BindCustodyOriginals(ctx, plan, r)
	if e != nil {
		t.Fatal(e)
	}
	defer bound.Close()
	adapter, root := custodyDestination(t)
	db, e := sqlite.Open(ctx, filepath.Join(root, "custody.sqlite3"), false)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE missing_parent(id INTEGER PRIMARY KEY);CREATE TABLE uncertain_child(id INTEGER REFERENCES missing_parent(id) DEFERRABLE INITIALLY DEFERRED);CREATE TRIGGER commit_uncertain AFTER INSERT ON custody_aliases BEGIN INSERT INTO uncertain_child VALUES(9); END;`)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	got, e := bound.CopyCustodyOriginals(ctx, 1<<20, adapter)
	var uncertain *sqlite.CommitError
	if !errors.As(e, &uncertain) || got.Last.State != "prepared" || got.Submitted != 1 || adapter.imports != 1 {
		t.Fatal("unknown commit lost/still copied next", got, e)
	}
	os.Remove(file)
	again, e := bound.CopyCustodyOriginals(ctx, 1<<20, adapter)
	if !errors.Is(e, ErrAssetsCustodyPending) || again.Last.State != "prepared" || again.Existing != 1 || again.Submitted != 0 || adapter.imports != 1 {
		t.Fatal("unknown original replayed", again, e)
	}
}
