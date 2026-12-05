package sourcearchive

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/sourceimport"
)

func TestFullFactsAllOwnersLedgerExactBytesAndCrossOwnerReuse(t *testing.T) {
	snap, plan, _ := fixture(t, func(db *sql.DB) {
		exec(t, db, "CREATE TABLE future_history(owner_user_id TEXT,big INTEGER,raw TEXT,payload BLOB,future JSON)")
		for _, owner := range []any{ownerA, ownerB, "unknown", nil, string([]byte{0xff})} {
			exec(t, db, "INSERT INTO future_history VALUES(?,?,?,?,?)", owner, int64(9007199254740993), string([]byte{0xff, 0, 0xfe}), []byte{0, 0xff}, `{"future":9007199254740993}`)
		}
		exec(t, db, "CREATE TABLE empty_future(value TEXT)")
	})
	s, path := newStore(t)
	ctx := context.Background()
	receipt, e := s.WriteAssets(ctx, plan)
	if e != nil {
		t.Fatal(e)
	}
	if receipt.Tables != 38 || receipt.Rows != 26 || receipt.FirstPlanSHA256 != plan.Summary().PlanSHA256 {
		t.Fatalf("closure %v tables=%d rows=%d", receipt, receipt.Tables, receipt.Rows)
	}
	raw, e := os.ReadFile(filepath.Join(path, "archives", receipt.Key, "manifest.json"))
	if e != nil {
		t.Fatal(e)
	}
	var m manifest
	json.Unmarshal(raw, &m)
	if m.Counts != (counts{Known: 2, Unknown: 1, Global: 22, Unclassified: 1}) {
		t.Fatalf("owner closure %+v", m.Counts)
	}
	facts, e := os.ReadFile(filepath.Join(path, "archives", receipt.Key, "facts.bin"))
	if e != nil {
		t.Fatal(e)
	}
	for _, exact := range []string{"9007199254740993", base64.StdEncoding.EncodeToString([]byte{0xff, 0, 0xfe}), base64.StdEncoding.EncodeToString([]byte{0, 0xff}), base64.StdEncoding.EncodeToString([]byte("_fpl_service_schema")), base64.StdEncoding.EncodeToString([]byte("empty_future"))} {
		if !bytes.Contains(facts, []byte(exact)) {
			t.Fatal("lost exact fact", exact)
		}
	}
	second, e := sourceimport.PlanAssetsImport(ctx, snap, sourceimport.AssetsPlanRequest{OwnerID: ownerB})
	if e != nil {
		t.Fatal(e)
	}
	again, e := s.WriteAssets(ctx, second)
	if e != nil || again != receipt {
		t.Fatal("owner plans did not reuse first proof", e)
	}
	entries, _ := os.ReadDir(filepath.Join(path, "archives"))
	if len(entries) != 1 {
		t.Fatal("duplicate physical archive")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(ctx, path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	again, e = s.Verify(ctx, receipt.Key)
	if e != nil || again != receipt {
		t.Fatal("reopen full verify", e)
	}
	snap.Close()
	if _, e = s.WriteAssets(ctx, plan); e == nil {
		t.Fatal("revoked plan accepted even with receipt")
	}
}
func TestNoSummaryAuthorityAndNoDirectoryAdoption(t *testing.T) {
	_, p, _ := fixture(t, nil)
	s, path := newStore(t)
	ctx := context.Background()
	var fake sourceimport.AssetsPlan
	raw, _ := json.Marshal(p)
	json.Unmarshal(raw, &fake)
	if _, e := s.WriteAssets(ctx, fake); e == nil {
		t.Fatal("summary granted archive authority")
	}
	if _, e := Initialize(ctx, path); e == nil {
		t.Fatal("adopted existing root")
	}
	empty := filepath.Join(filepath.Dir(path), "empty")
	os.Mkdir(empty, 0700)
	if _, e := Open(ctx, empty); e == nil {
		t.Fatal("adopted unmarked root")
	}
	if _, e := Open(ctx, path); e == nil {
		t.Fatal("second writer lock")
	}
}
func TestPartialBytesRetainedAndRetryDoesNotRewrite(t *testing.T) {
	_, p, _ := fixture(t, func(db *sql.DB) {
		exec(t, db, "CREATE TABLE future(value BLOB)")
		exec(t, db, "INSERT INTO future VALUES(?)", bytes.Repeat([]byte{0xab}, 200000))
	})
	for _, phase := range []string{"frame", "facts-synced", "before-publish", "published"} {
		t.Run(phase, func(t *testing.T) {
			s, path := newStore(t)
			boom := errors.New("synthetic IO failure")
			n := 0
			s.checkpoint = func(at string) error {
				if at == phase {
					n++
					if at != "frame" || n == 5 {
						return boom
					}
				}
				return nil
			}
			r, e := s.WriteAssets(context.Background(), p)
			if !errors.Is(e, boom) {
				t.Fatal(e)
			}
			entries, _ := os.ReadDir(filepath.Join(path, "archives"))
			if len(entries) != 1 {
				t.Fatal("lost staged bytes")
			}
			facts := filepath.Join(path, "archives", entries[0].Name(), "facts.bin")
			before, e := os.ReadFile(facts)
			if e != nil || len(before) == 0 {
				t.Fatal("no retained bytes", e)
			}
			s.Close()
			s, e = Open(context.Background(), path)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			again, e := s.WriteAssets(context.Background(), p)
			if phase == "published" {
				if e != nil || again != r {
					t.Fatal("lost known receipt", e)
				}
			} else if !errors.Is(e, ErrPending) {
				t.Fatal("partial automatically replayed", e)
			}
			after, _ := os.ReadFile(facts)
			if !bytes.Equal(before, after) {
				t.Fatal("partial overwritten")
			}
		})
	}
}
func TestCancelDriftAndParentSwapKeepBytesNoCompletion(t *testing.T) {
	for _, mode := range []string{"cancel", "source-drift", "parent-swap"} {
		t.Run(mode, func(t *testing.T) {
			_, p, copies := fixture(t, nil)
			s, path := newStore(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			once := false
			s.checkpoint = func(at string) error {
				if at != "frame" || once {
					return nil
				}
				once = true
				switch mode {
				case "cancel":
					cancel()
				case "source-drift":
					entries, _ := os.ReadDir(copies)
					if len(entries) != 1 {
						t.Fatal("copy root")
					}
					inside, _ := os.ReadDir(filepath.Join(copies, entries[0].Name()))
					for _, f := range inside {
						if strings.HasSuffix(f.Name(), ".db") {
							file := filepath.Join(copies, entries[0].Name(), f.Name())
							info, _ := os.Stat(file)
							os.Chtimes(file, time.Now(), info.ModTime())
							break
						}
					}
				case "parent-swap":
					os.Rename(filepath.Join(path, "archives"), filepath.Join(path, "held-archives"))
					os.Mkdir(filepath.Join(path, "archives"), 0700)
				}
				return nil
			}
			if _, e := s.WriteAssets(ctx, p); e == nil {
				t.Fatal("completed after revocation/drift")
			}
			archiveDir := "archives"
			if mode == "parent-swap" {
				archiveDir = "held-archives"
			}
			entries, _ := os.ReadDir(filepath.Join(path, archiveDir))
			if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), ".pending-") {
				t.Fatal("lost private partial")
			}
			b, e := os.ReadFile(filepath.Join(path, archiveDir, entries[0].Name(), "facts.bin"))
			if e != nil || len(b) == 0 {
				t.Fatal("lost received bytes", e)
			}
		})
	}
}
func TestConcurrentPublishOnceAndVerifyCorruption(t *testing.T) {
	_, p, _ := fixture(t, nil)
	s, path := newStore(t)
	var wg sync.WaitGroup
	results := make(chan Receipt, 8)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r, e := s.WriteAssets(context.Background(), p); results <- r; errs <- e }()
	}
	wg.Wait()
	close(results)
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	var first Receipt
	for r := range results {
		if first.Key == "" {
			first = r
		}
		if r != first {
			t.Fatal("different receipt")
		}
	}
	file := filepath.Join(path, "archives", first.Key, "facts.bin")
	f, e := os.OpenFile(file, os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteAt([]byte{0xff}, int64(len(magic)+15))
	f.Close()
	if _, e = s.Verify(context.Background(), first.Key); e == nil {
		t.Fatal("corrupt facts verified")
	}
}
func TestStreamLargeFactsBoundedHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("large synthetic table")
	}
	_, p, _ := fixture(t, func(db *sql.DB) {
		exec(t, db, "CREATE TABLE large_future(owner_user_id TEXT,value BLOB)")
		tx, e := db.Begin()
		if e != nil {
			t.Fatal(e)
		}
		stmt, e := tx.Prepare("INSERT INTO large_future VALUES(?,?)")
		if e != nil {
			t.Fatal(e)
		}
		defer stmt.Close()
		payload := bytes.Repeat([]byte{0xa5}, 32<<10)
		for i := 0; i < 2000; i++ {
			if _, e = stmt.Exec("unknown", payload); e != nil {
				t.Fatal(e)
			}
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
	})
	s, _ := newStore(t)
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	peak.Store(before.HeapAlloc)
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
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
	r, e := s.WriteAssets(context.Background(), p)
	close(done)
	<-finished
	if e != nil {
		t.Fatal(e)
	}
	if r.Bytes < 80<<20 {
		t.Fatal("large fixture was not streamed")
	}
	if peak.Load() > before.HeapAlloc+64<<20 {
		t.Fatalf("heap grew with archive: before=%d peak=%d bytes=%d", before.HeapAlloc, peak.Load(), r.Bytes)
	}
	t.Logf("facts=%d peak additional heap=%d", r.Bytes, peak.Load()-before.HeapAlloc)
}
func TestVerifyRejectsSymlinkAndMode(t *testing.T) {
	_, p, _ := fixture(t, nil)
	s, path := newStore(t)
	r, e := s.WriteAssets(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(path, "archives", r.Key, "facts.bin")
	os.Chmod(file, 0644)
	if _, e = s.Verify(context.Background(), r.Key); e == nil {
		t.Fatal("public facts accepted")
	}
	os.Chmod(file, 0600)
	os.Rename(file, file+".held")
	os.Symlink(file+".held", file)
	if _, e = s.Verify(context.Background(), r.Key); e == nil {
		t.Fatal("link accepted")
	}
}

// Keep the frame boundary independently readable without reimplementing SQLite
// cell/schema decoding: the payload remains exactly sourceimport's typed bytes.
func TestFrameLengthsKeepWholePayload(t *testing.T) {
	var b bytes.Buffer
	h := new(bytes.Buffer)
	m := manifest{Binding: sourceimport.AssetsArchiveBinding{Tables: 1}}
	s := stream{output: &b, hash: h, manifest: &m}
	if e := s.fact(context.Background(), sourceimport.AssetsArchiveFact{Kind: 'T', Table: []byte("future"), Payload: []byte{0, 0xff, 1}}); e != nil {
		t.Fatal(e)
	}
	var header [10]byte
	io.ReadFull(&b, header[:])
	if binary.LittleEndian.Uint64(header[2:]) != 3 || !bytes.Equal(b.Bytes(), []byte{0, 0xff, 1}) {
		t.Fatal("frame loss")
	}
}

func TestLookupOnlyLivePlanPendingAndCompleted(t *testing.T) {
	_, p, _ := fixture(t, nil)
	s, _ := newStore(t)
	ctx := context.Background()
	if _, found, e := s.LookupAssets(ctx, p); e != nil || found {
		t.Fatal("fresh lookup", e)
	}
	s.checkpoint = func(phase string) error {
		if phase == "frame" {
			return io.ErrClosedPipe
		}
		return nil
	}
	if _, e := s.WriteAssets(ctx, p); e == nil {
		t.Fatal("missing failure")
	}
	if _, found, e := s.LookupAssets(ctx, p); !errors.Is(e, ErrPending) || found {
		t.Fatal("pending treated completed", e)
	}
	s2, _ := newStore(t)
	r, e := s2.WriteAssets(ctx, p)
	if e != nil {
		t.Fatal(e)
	}
	got, found, e := s2.LookupAssets(ctx, p)
	if e != nil || !found || got != r {
		t.Fatal("completed lookup", e)
	}
}
func TestConcurrentInitializeNeverAdoptsOrOverwrites(t *testing.T) {
	parent, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(parent, 0700)
	target := filepath.Join(parent, "archive")
	var wg sync.WaitGroup
	var winners atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, e := Initialize(context.Background(), target)
			if e == nil {
				winners.Add(1)
				s.Close()
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatal("exclusive publication", winners.Load())
	}
	s, e := Open(context.Background(), target)
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
}

func TestSchemaAndCellIdentifiersKeepInvalidUTF8(t *testing.T) {
	_, p, _ := fixture(t, func(db *sql.DB) {
		name := string([]byte{0xff, 0xfe})
		exec(t, db, "CREATE TABLE future_names(\""+name+"\" TEXT)")
		exec(t, db, "INSERT INTO future_names VALUES(?)", string([]byte{0xff, 0, 0xfe}))
	})
	s, path := newStore(t)
	r, e := s.WriteAssets(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(path, "archives", r.Key, "facts.bin"))
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString([]byte{0xff, 0xfe}))) || !bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString([]byte{0xff, 0, 0xfe}))) {
		t.Fatal("invalid schema/text bytes repaired")
	}
}
func TestOwnerCustodyIteratorKeepsOriginalScope(t *testing.T) {
	_, p, _ := fixture(t, func(db *sql.DB) {
		exec(t, db, "CREATE TABLE future(owner_user_id TEXT,value BLOB)")
		for _, owner := range []any{ownerA, ownerB, nil, "unknown"} {
			exec(t, db, "INSERT INTO future VALUES(?,?)", owner, []byte{0xff})
		}
	})
	var n int
	if e := p.VisitCustodyFacts(context.Background(), func(f sourceimport.AssetsCustodyFact) error {
		n++
		if f.OwnerID != ownerA || f.Table != "future" {
			t.Fatal("original scope widened")
		}
		return nil
	}); e != nil || n != 1 {
		t.Fatal("original custody scope", n, e)
	}
}

func TestActualFilesystemCollisionsKeepEvidenceWithoutOverwrite(t *testing.T) {
	for _, where := range []string{"manifest", "publication"} {
		t.Run(where, func(t *testing.T) {
			_, p, _ := fixture(t, nil)
			s, path := newStore(t)
			ctx := context.Background()
			var binding sourceimport.AssetsArchiveBinding
			p.WithArchiveBinding(ctx, func(b sourceimport.AssetsArchiveBinding) error { binding = b; return nil })
			key := sourceKey(binding)
			var collision string
			var expected = []byte("unknown evidence must survive")
			s.checkpoint = func(phase string) error {
				if where == "manifest" && phase == "facts-synced" {
					entries, _ := os.ReadDir(filepath.Join(path, "archives"))
					collision = filepath.Join(path, "archives", entries[0].Name(), "manifest.json")
					return os.WriteFile(collision, expected, 0600)
				}
				if where == "publication" && phase == "before-publish" {
					collision = filepath.Join(path, "archives", key)
					if e := os.Mkdir(collision, 0700); e != nil {
						return e
					}
					return os.WriteFile(filepath.Join(collision, "unknown"), expected, 0600)
				}
				return nil
			}
			if _, e := s.WriteAssets(ctx, p); e == nil {
				t.Fatal("filesystem collision acknowledged")
			}
			if where == "publication" {
				collision = filepath.Join(collision, "unknown")
			}
			raw, e := os.ReadFile(collision)
			if e != nil || !bytes.Equal(raw, expected) {
				t.Fatal("overwrote unknown file", e)
			}
			entries, _ := os.ReadDir(filepath.Join(path, "archives"))
			var stage string
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".pending-") {
					stage = entry.Name()
				}
			}
			if stage == "" {
				t.Fatal("lost prepared stage")
			}
			info, e := os.Stat(filepath.Join(path, "archives", stage, "facts.bin"))
			if e != nil || info.Size() <= int64(len(magic)) {
				t.Fatal("lost prepared bytes", e)
			}
			if _, found, e := s.LookupAssets(ctx, p); e == nil || found {
				t.Fatal("collision treated as complete")
			}
		})
	}
}
