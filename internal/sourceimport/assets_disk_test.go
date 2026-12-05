package sourceimport

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAssetsDiskCloseRevokesCopiesAndPlans(t *testing.T) {
	r := assetsFixture(t, nil)
	s, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	copy := s
	p, e := PlanAssetsImport(context.Background(), s, AssetsPlanRequest{assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	if !p.Summary().Valid || !s.Summary().Valid {
		t.Fatal("live snapshot invalid")
	}
	dir := s.state.disk.dir
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if e = copy.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("owned copies not cleaned")
	}
	if copy.Summary().Valid || p.Summary().Valid || p.Summary().State != "invalid" {
		t.Fatal("closed capability returned valid proof")
	}
	if _, e = PlanAssetsImport(context.Background(), copy, AssetsPlanRequest{assetsOwner}); e == nil {
		t.Fatal("closed snapshot reused")
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), `"valid":true`) {
		t.Fatal("stale JSON proof")
	}
}

func TestAssetsDiskRefusesChangedMissingAndReplacedCopies(t *testing.T) {
	for _, kind := range []string{"changed", "deleted", "replaced", "directory"} {
		t.Run(kind, func(t *testing.T) {
			r := assetsFixture(t, nil)
			s, e := assetsTestRead(t, context.Background(), r)
			if e != nil {
				t.Fatal(e)
			}
			p, e := PlanAssetsImport(context.Background(), s, AssetsPlanRequest{assetsOwner})
			if e != nil {
				t.Fatal(e)
			}
			file := s.state.disk.files[1].path
			switch kind {
			case "changed":
				f, e := os.OpenFile(file, os.O_WRONLY, 0600)
				if e != nil {
					t.Fatal(e)
				}
				_, e = f.WriteAt([]byte("changed"), 128)
				f.Close()
				if e != nil {
					t.Fatal(e)
				}
			case "deleted":
				if e = os.Remove(file); e != nil {
					t.Fatal(e)
				}
			case "replaced":
				if e = os.Rename(file, file+".owned"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(file, []byte("unknown replacement"), 0600); e != nil {
					t.Fatal(e)
				}
			case "directory":
				dir := s.state.disk.dir
				if e = os.Rename(dir, dir+".owned"); e != nil {
					t.Fatal(e)
				}
				if e = os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(filepath.Join(dir, "unknown"), []byte("keep"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if p.Summary().Valid || s.Summary().Valid {
				t.Fatal("changed source proof remains valid")
			}
			if _, e = PlanAssetsImport(context.Background(), s, AssetsPlanRequest{assetsOwner}); e == nil {
				t.Fatal("changed source accepted")
			}
			if e = s.Close(); e == nil {
				t.Fatal("unsafe cleanup accepted")
			}
			if kind == "replaced" {
				b, e := os.ReadFile(file)
				if e != nil || string(b) != "unknown replacement" {
					t.Fatal("replacement deleted")
				}
			}
			if kind == "directory" {
				b, e := os.ReadFile(filepath.Join(s.state.disk.dir, "unknown"))
				if e != nil || string(b) != "keep" {
					t.Fatal("unknown directory deleted")
				}
			}
		})
	}
}

func TestAssetsDiskWithoutRowIDAndIndexLimits(t *testing.T) {
	r := assetsFixture(t, func(db *sql.DB) {
		if _, e := db.Exec("CREATE TABLE unknown_without_rowid(id INTEGER PRIMARY KEY,opaque BLOB) WITHOUT ROWID;INSERT INTO unknown_without_rowid VALUES(9007199254740993,x'00ff')"); e != nil {
			t.Fatal(e)
		}
	})
	s, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	f := assetsTestFact(t, s, "unknown_without_rowid", 0)
	if f.RowID != nil || f.Cells["id"].Value != "9007199254740993" || f.Cells["opaque"].Value != "AP8=" {
		t.Fatal("WITHOUT ROWID original values lost")
	}
	ref := s.state.tables["unknown_without_rowid"].Rows[0]
	if len(ref.Cells) != 0 {
		t.Fatal("unknown values retained in resident owner index")
	}
	budget := assetsMaxTotalCellBytes
	if _, e = assetsCompactFact(f, false, &budget); e == nil {
		t.Fatal("resident budget relaxed")
	}
}

func TestAssetsCloseKeepsUnknownFilesAndStreamHonorsCancellation(t *testing.T) {
	r := assetsFixture(t, nil)
	s, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	unknown := filepath.Join(s.state.disk.dir, "unknown")
	if e = os.WriteFile(unknown, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e == nil {
		t.Fatal("unknown content silently removed")
	}
	if raw, e := os.ReadFile(unknown); e != nil || string(raw) != "keep" {
		t.Fatal("unknown content changed")
	}
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("CREATE TABLE streaming(value INTEGER);INSERT INTO streaming VALUES(1),(2)"); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n, total, cells := 0, 0, 0
	e = assetsScanFacts(ctx, db, "streaming", []string{"value"}, &n, &total, &cells, func(assetsFact) error { cancel(); return nil })
	if e != context.Canceled {
		t.Fatal("stream cancellation not propagated")
	}
}

func TestAssetsDiskConcurrentCloseAndCancelledPlan(t *testing.T) {
	r := assetsFixture(t, nil)
	s, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = PlanAssetsImport(ctx, s, AssetsPlanRequest{assetsOwner}); e != context.Canceled {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Go(func() {
			for j := 0; j < 3; j++ {
				p, e := PlanAssetsImport(context.Background(), s, AssetsPlanRequest{assetsOwner})
				if e == nil {
					_ = p.Summary()
				}
				_ = s.Summary()
			}
		})
	}
	wg.Go(func() { _ = s.Close() })
	wg.Wait()
	if s.Summary().Valid {
		t.Fatal("close did not revoke")
	}
}

func TestAssetsStreamsHistoryLargerThanResidentBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("large synthetic metadata fixture")
	}
	const rows = 260
	r := assetsFixture(t, func(db *sql.DB) {
		assetsFixtureInsert(t, db, "asset_reference_sets", map[string]any{"id": "history-set", "owner_user_id": assetsOwner, "service_id": "visual"})
		payload := `{"exact":9007199254740993,"padding":"` + strings.Repeat("x", 1<<20) + `"}`
		for i := 0; i < rows; i++ {
			assetsFixtureInsert(t, db, "asset_reference_intents", map[string]any{"id": fmt.Sprintf("history-%d", i), "request_id": fmt.Sprintf("request-%d", i), "owner_user_id": assetsOwner, "service_id": "visual", "reference_set_id": "history-set", "prepared_result": payload})
		}
	})
	if r.Assets.Bytes <= assetsMaxTotalCellBytes {
		t.Fatal("fixture does not exceed former limit")
	}
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak atomic.Uint64
	peak.Store(base.HeapAlloc)
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(time.Millisecond * 2)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				for old := peak.Load(); m.HeapAlloc > old; old = peak.Load() {
					if peak.CompareAndSwap(old, m.HeapAlloc) {
						break
					}
				}
			}
		}
	}()
	defer func() { close(done); <-stopped }()
	s, e := assetsTestRead(t, context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	p, e := PlanAssetsImport(context.Background(), s, AssetsPlanRequest{assetsOwner})
	if e != nil {
		t.Fatal(e)
	}
	if !p.Summary().Valid || p.Summary().ReferenceIntents != rows {
		t.Fatal("large history omitted")
	}
	for _, f := range p.state.facts {
		if _, ok := f.Cells["prepared_result"]; ok {
			t.Fatal("opaque payload retained in Plan")
		}
	}
	if s.state.indexBytes > 4<<20 {
		t.Fatal("resident index scales with historical payloads")
	}
	t.Logf("synthetic_db_bytes=%d retained_index_budget=%d peak_heap_increase=%d", r.Assets.Bytes, s.state.indexBytes, peak.Load()-base.HeapAlloc)
	if delta := peak.Load() - base.HeapAlloc; delta > 192<<20 {
		t.Fatalf("streaming heap increase %d exceeds synthetic bound", delta)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
}
