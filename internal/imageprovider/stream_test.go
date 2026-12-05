package imageprovider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type zeros struct{ left int64 }

func (r *zeros) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n := min(r.left, int64(len(p)))
	clear(p[:n])
	r.left -= n
	return int(n), nil
}
func TestFourteenMaximumReferencesStreamWithBoundedHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("actual 14 x 45 MiB streaming proof")
	}
	ids := []string{}
	for i := 0; i < 14; i++ {
		ids = append(ids, string(rune('a'+i)))
	}
	raw, _ := json.Marshal(map[string]any{"prompt": "中文", "size": "2048x2048", "reference_asset_ids": ids})
	p, e := Prepare(SeedreamModel, raw)
	if e != nil {
		t.Fatal(e)
	}
	h := sha256.New()
	io.Copy(h, &zeros{MaxReferenceBytes})
	sum := hex.EncodeToString(h.Sum(nil))
	refs := []Reference{}
	for _, slot := range p.References() {
		r, e := NewReference(slot, "image/png", MaxReferenceBytes, sum, func(context.Context) (io.ReadCloser, error) { return io.NopCloser(&zeros{MaxReferenceBytes}), nil })
		if e != nil {
			t.Fatal(e)
		}
		refs = append(refs, r)
	}
	var received atomic.Int64
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		n, e := io.Copy(io.Discard, r.Body)
		received.Store(n)
		if e != nil || n != r.ContentLength {
			t.Error("stream truncation")
		}
		io.WriteString(w, `{"data":[{"url":"https://cdn.example/result.png"}]}`)
	})
	runtime.GC()
	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)
	var peak atomic.Uint64
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				var now runtime.MemStats
				runtime.ReadMemStats(&now)
				for old := peak.Load(); now.HeapAlloc > old; old = peak.Load() {
					if peak.CompareAndSwap(old, now.HeapAlloc) {
						break
					}
				}
			}
		}
	}()
	o, e := c.Submit(context.Background(), access(), p, refs)
	close(done)
	<-finished
	if e != nil || !o.HasResultURL() || received.Load() < 840<<20 {
		t.Fatal("maximum Source request rejected", e)
	}
	if peak.Load() > baseline.HeapAlloc+16<<20 {
		t.Fatalf("media request buffered in heap: growth=%d", peak.Load()-baseline.HeapAlloc)
	}
	t.Logf("references=14 raw_bytes=%d request_bytes=%d peak_heap_growth=%d", 14*MaxReferenceBytes, received.Load(), peak.Load()-baseline.HeapAlloc)
}
func TestCancelledAndDisconnectedPOSTRemainUnknownWithoutRetry(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disconnect", true: "cancel"}[cancelled], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.CopyN(io.Discard, r.Body, 1024)
				if cancelled {
					cancel()
					return
				}
				conn, _, e := w.(http.Hijacker).Hijack()
				if e == nil {
					conn.Close()
				}
			}))
			defer server.Close()
			c, e := NewClient(server.URL, server.Client().Transport)
			if e != nil {
				t.Fatal(e)
			}
			p, e := Prepare(SeedreamModel, []byte(`{"prompt":"ok","size":"2048x2048","reference_asset_ids":["a"]}`))
			if e != nil {
				t.Fatal(e)
			}
			data := strings.Repeat("A", 1<<20)
			ref, e := NewReference(p.References()[0], "image/jpeg", int64(len(data)), sha([]byte(data)), func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(data)), nil })
			if e != nil {
				t.Fatal(e)
			}
			o, e := c.Submit(ctx, access(), p, []Reference{ref})
			if e == nil || calls.Load() != 1 || o.State() != "unknown" {
				t.Fatal("uncertain POST retried or terminal invented")
			}
		})
	}
}
