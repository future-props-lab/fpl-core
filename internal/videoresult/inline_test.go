package videoresult

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/google/uuid"
)

func inlinePoll(t *testing.T, s *Stager, id, body string, observe func(taskstore.ModelObservation) error) (videoprovider.Observation, error) {
	t.Helper()
	sink, e := s.BindInline(context.Background(), id, appID, allow, observe)
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
	defer server.Close()
	c, e := videoprovider.NewClient(videoprovider.AutoDL, server.URL, server.Client().Transport)
	if e != nil {
		t.Fatal(e)
	}
	return c.WithInlineSink(sink).Poll(context.Background(), videoprovider.Access{Authorize: allow, ResolveCredential: func(context.Context) (string, error) { return "synthetic-key", nil }}, "provider-task")
}
func inlineBody(uri string) string {
	raw, _ := json.Marshal(uri)
	return `{"code":"success","data":{"results":[{"url":` + string(raw) + `,"type":"video"}],"status":"completed"}}`
}

func TestInlineSourceBase64AndMIMEVectors(t *testing.T) {
	for _, v := range []struct {
		uri string
		ok  bool
	}{
		{"data:video/mp4;base64,QUJD", true}, {"data:application/octet-stream;base64,", true},
		{"data:text/plain;charset=utf-8;base64,AB==", true}, {"data:video/mp4;base64suffix,AAB=", true},
		{"data:Video/MP4;base64,AAAA", true}, {"data:video/mp4;base64,AAAA=", false},
		{"data:video/mp4;base64,AA===", false}, {"data:video/mp4;base64,AA==AA", false},
		{"data:video/mp4;base64,AA==\n", false}, {"data:video/mp4;base64,AA\r==", false},
		{"data:video/mp4;base64,é", false}, {"data:video/mp4;base64,AAA", false},
		{"data:video/mp4;BASE64,AAAA", false}, {"DATA:video/mp4;base64,AAAA", false},
		{"data:;base64,AAAA", false}, {"data:video/mp4 ;base64,AAAA", false},
		{"data:video/mp4;base64", false},
	} {
		t.Run(fmt.Sprintf("case-%x", []byte(v.uri)[:min(12, len(v.uri))]), func(t *testing.T) {
			var out bytes.Buffer
			d, sum, e := decodeInline(context.Background(), strings.NewReader(v.uri), &out, allow)
			if (e == nil) != v.ok || sum.Complete != v.ok {
				t.Fatalf("source acceptance mismatch: ok=%v error=%v", v.ok, e)
			}
			if v.ok && (d.ReadSHA256 != digest(out.Bytes()) || sum.SourceSHA256 != digest([]byte(v.uri)) || d.URL != "") {
				t.Fatal("wrong exact hashes or retained URL")
			}
		})
	}
}

func TestInlinePinnedSourceVectors(t *testing.T) {
	raw, e := os.ReadFile("testdata/source_inline_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Sources map[string]string `json:"source_sha256"`
		Vectors []struct {
			URI      string `json:"uri"`
			Accepted bool   `json:"accepted"`
			MIME     string `json:"mime"`
			Size     int64  `json:"size"`
			SHA      string `json:"sha256"`
		} `json:"vectors"`
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Vectors) != 225 {
		t.Fatal("invalid Source vectors")
	}
	for path, want := range fixture.Sources {
		source, e := os.ReadFile(filepath.Join("../..", path))
		if e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(source)
		if hex.EncodeToString(sum[:]) != want {
			t.Fatal("Source changed; regenerate pure vectors")
		}
	}
	for i, v := range fixture.Vectors {
		d, summary, e := decodeInline(context.Background(), strings.NewReader(v.URI), io.Discard, allow)
		if (e == nil) != v.Accepted {
			t.Fatalf("Source vector %d acceptance mismatch", i)
		}
		if v.Accepted && (d.MIME != v.MIME || summary.DecodedBytes != v.Size || d.WrittenSHA256 != v.SHA) {
			t.Fatalf("Source vector %d result differs", i)
		}
	}
}

func TestInlineLateAuthorizationDoesNotEraseCompletedBytes(t *testing.T) {
	calls := 0
	auth := func(context.Context) error {
		calls++
		if calls >= 2 {
			return errors.New("late revoke")
		}
		return nil
	}
	d, summary, e := decodeInline(context.Background(), strings.NewReader("data:text/plain;base64,QUJD"), io.Discard, auth)
	if e == nil || d.Authorized || !d.TransferVerified || !summary.Complete || summary.DecodedSHA256 != digest([]byte("ABC")) {
		t.Fatal("late authorization erased completed-byte facts")
	}
	r := record{TaskID: uuid.NewString(), ApplicationID: appID, Download: &d}
	r.ResourceID = ResourceID(r.TaskID)
	if _, e := expectedResource(r); e != nil {
		t.Fatal("freshly authorized publisher cannot verify retained inline bytes", e)
	}
}

func TestInlineActualResourceAndEncodedSizeBoundaries(t *testing.T) {
	if testing.Short() {
		t.Skip("actual streaming boundary bytes")
	}
	for _, extra := range []int64{0, 1} {
		encoded := int64(357913944)
		tail := "AA=="
		if extra == 1 {
			tail = "AAA="
		}
		input := io.MultiReader(strings.NewReader("data:application/octet-stream;base64,"), &repeatByteReader{encoded - 4, 'A'}, strings.NewReader(tail))
		d, sum, e := decodeInline(context.Background(), input, io.Discard, allow)
		if extra == 0 && (e != nil || !sum.Complete || d.WrittenBytes != 256<<20) {
			t.Fatal("exact 256MiB rejected", e)
		}
		if extra == 1 && (e == nil || sum.Complete) {
			t.Fatal("256MiB+1 accepted")
		}
	}
	for _, extra := range []int64{0, 1} {
		r := &base64Input{input: &repeatByteReader{inlineEncodedLimit + extra, 'A'}, ctx: context.Background(), auth: allow}
		n, e := io.Copy(io.Discard, r)
		if extra == 0 && (e != nil || n != inlineEncodedLimit) {
			t.Fatal("exact 350MiB encoded boundary rejected")
		}
		if extra == 1 && e == nil {
			t.Fatal("350MiB+1 encoded accepted")
		}
	}
}

func TestInlineHTTPDisconnectAndCancellationRetainPrivateCandidate(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelled), func(t *testing.T) {
			s, _, _ := fixture(t)
			id := uuid.NewString()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sink, e := s.BindInline(ctx, id, appID, allow, observed)
			if e != nil {
				t.Fatal(e)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"code":"success","data":{"results":[{"url":"data:video/mp4;base64,`)
				io.Copy(w, &repeatByteReader{2 << 20, 'A'})
				w.(http.Flusher).Flush()
				if cancelled {
					time.AfterFunc(10*time.Millisecond, cancel)
					<-r.Context().Done()
					return
				}
				conn, _, e := w.(http.Hijacker).Hijack()
				if e == nil {
					conn.Close()
				}
			}))
			defer server.Close()
			c, _ := videoprovider.NewClient(videoprovider.AutoDL, server.URL, server.Client().Transport)
			o, e := c.WithInlineSink(sink).Poll(ctx, videoprovider.Access{Authorize: allow, ResolveCredential: func(context.Context) (string, error) { return "fake", nil }}, "task")
			if _, ok := o.InlineResult(); e == nil || ok {
				t.Fatal("broken response minted result")
			}
			paths, _ := filepath.Glob(filepath.Join(s.path, id+".inline-*.media"))
			if len(paths) != 1 {
				t.Fatal("partial original lost")
			}
			info, e := os.Stat(paths[0])
			if e != nil || info.Size() == 0 || info.Size() > 2<<20 || info.Mode().Perm() != 0600 {
				t.Fatal("partial bytes/permissions invalid")
			}
			receipts, _ := filepath.Glob(filepath.Join(s.path, id+".inline-*.json"))
			if len(receipts) != 2 {
				t.Fatal("intent/partial receipt missing")
			}
			for _, path := range receipts {
				raw, e := os.ReadFile(path)
				if e != nil || bytes.Contains(raw, []byte("data:")) || len(raw) > recordLimit {
					t.Fatal("unsafe partial receipt")
				}
			}
		})
	}
}

func TestInlineActualHTTPResourcePublicationAndLocalRecovery(t *testing.T) {
	for _, mime := range []string{"video/mp4", "application/octet-stream", "text/plain"} {
		t.Run(mime, func(t *testing.T) {
			s, lib, _ := fixture(t)
			id := uuid.NewString()
			data := []byte("Source inline allows bytes without video magic")
			if mime == "text/plain" {
				data = nil
			}
			uri := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
			var observations int
			observe := func(o taskstore.ModelObservation) error {
				observations++
				if len(o.Private) > recordLimit || bytes.Contains(o.Private, []byte("data:")) || bytes.Contains(o.Private, []byte(uri)) {
					t.Fatal("inline URL serialized")
				}
				return nil
			}
			o, e := inlinePoll(t, s, id, inlineBody(uri), observe)
			if e != nil {
				t.Fatal(e)
			}
			result, ok := o.InlineResult()
			if !ok {
				t.Fatal("inline result unavailable")
			}
			if f, _, lookupErr := lib.Content(context.Background(), ResourceID(id)); lookupErr == nil {
				f.Close()
				t.Fatal("candidate published before protocol selection")
			}
			got, e := s.MaterializeInline(context.Background(), id, appID, result, allow, observe)
			if e != nil {
				t.Fatal(e)
			}
			if got.SHA256 != digest(data) || got.ByteSize != int64(len(data)) || got.MIMEType != mime || got.Name != "generated."+strings.Split(mime, "/")[1] {
				t.Fatal("Source resource contract lost")
			}
			r, _, e := s.load(id, appID)
			if e != nil || !inlineToken(id, r.Token) {
				t.Fatal("selected original not reused")
			}
			original, e := os.ReadFile(filepath.Join(s.path, r.Token))
			if e != nil || !bytes.Equal(original, data) {
				t.Fatal("sole original lost")
			}
			recovered, e := s.Recover(context.Background(), id, appID, allow, observe)
			if e != nil || recovered != got || observations < 4 {
				t.Fatal("local receipt recovery failed", e)
			}
		})
	}
}
func TestInlineWrongTaskLateRevokeAndMalformedResponseRetainOriginal(t *testing.T) {
	s, lib, _ := fixture(t)
	id := uuid.NewString()
	o, e := inlinePoll(t, s, id, inlineBody("data:video/mp4;base64,QUJD"), observed)
	if e != nil {
		t.Fatal(e)
	}
	result, _ := o.InlineResult()
	if _, e = s.MaterializeInline(context.Background(), uuid.NewString(), appID, result, allow, observed); e == nil {
		t.Fatal("foreign task adopted candidate")
	}
	if _, e = s.MaterializeInline(context.Background(), id, appID, result, func(context.Context) error { return errors.New("revoked") }, observed); e == nil {
		t.Fatal("late revoke ignored")
	}
	if f, _, e := lib.Content(context.Background(), ResourceID(id)); e == nil {
		f.Close()
		t.Fatal("revoked original published")
	}
	paths, _ := filepath.Glob(filepath.Join(s.path, id+".inline-*.media"))
	if len(paths) != 1 {
		t.Fatal("candidate missing")
	}
	bad := uuid.NewString()
	o, e = inlinePoll(t, s, bad, strings.TrimSuffix(inlineBody("data:video/mp4;base64,REVG"), "}"), observed)
	if _, ok := o.InlineResult(); ok || e == nil {
		t.Fatal("incomplete JSON minted capability")
	}
	paths, _ = filepath.Glob(filepath.Join(s.path, bad+".inline-*.media"))
	if len(paths) != 1 {
		t.Fatal("malformed response deleted candidate")
	}
}
func TestInlineObservationFailureNeverPublishes(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	o, e := inlinePoll(t, s, id, inlineBody("data:video/mp4;base64,QUJD"), func(taskstore.ModelObservation) error { return errors.New("offline") })
	if _, ok := o.InlineResult(); ok || e == nil {
		t.Fatal("unobserved candidate given publication authority")
	}
	paths, _ := filepath.Glob(filepath.Join(s.path, id+".inline-*.media"))
	if len(paths) != 1 {
		t.Fatal("failed observation lost original")
	}
}

func TestInlineLateObservationErrorPreservesCompleteSelectedFact(t *testing.T) {
	s, lib, _ := fixture(t)
	id := uuid.NewString()
	calls := 0
	o, e := inlinePoll(t, s, id, inlineBody("data:text/plain;base64,QUJD"), func(taskstore.ModelObservation) error {
		calls++
		if calls == 2 {
			return errors.New("late observer failure")
		}
		return nil
	})
	if e == nil {
		t.Fatal("late observation error erased")
	}
	result, ok := o.InlineResult()
	if !ok {
		t.Fatal("complete selected original erased")
	}
	var summary videoprovider.InlineSummary
	result.Use(func(r videoprovider.InlineRetention) error { summary = r.Summary(); return nil })
	if !summary.Complete {
		t.Fatal("complete original downgraded")
	}
	if f, _, e := lib.Content(context.Background(), ResourceID(id)); e == nil {
		f.Close()
		t.Fatal("late error published")
	}
	got, e := s.RecoverSelectedInline(context.Background(), id, appID, summary, allow, observed)
	if e != nil || got.SHA256 != digest([]byte("ABC")) {
		t.Fatal("complete candidate not locally recoverable", e)
	}
}

type repeatByteReader struct {
	remaining int64
	value     byte
}

type repeatPatternReader struct {
	remaining int64
	pattern   string
	offset    int
}

func (r *repeatPatternReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), r.remaining)
	for i := range p[:n] {
		p[i] = r.pattern[r.offset]
		r.offset = (r.offset + 1) % len(r.pattern)
	}
	r.remaining -= n
	return int(n), nil
}
func TestInlineLargeEscapedJSONStreamsWithoutWireSizePenalty(t *testing.T) {
	s, _, _ := fixture(t)
	id := uuid.NewString()
	sink, e := s.BindInline(context.Background(), id, appID, allow, observed)
	if e != nil {
		t.Fatal(e)
	}
	const encoded = 4 << 20
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":"success","data":{"results":[{"url":"data:video\/mp4;base64,`)
		io.Copy(w, &repeatPatternReader{remaining: encoded * 6, pattern: `\u0041`})
		io.WriteString(w, `","type":"video"}],"status":"completed"}}`)
	}))
	defer server.Close()
	c, _ := videoprovider.NewClient(videoprovider.AutoDL, server.URL, server.Client().Transport)
	o, e := c.WithInlineSink(sink).Poll(context.Background(), videoprovider.Access{Authorize: allow, ResolveCredential: func(context.Context) (string, error) { return "fake", nil }}, "task")
	if e != nil {
		t.Fatal(e)
	}
	result, ok := o.InlineResult()
	if !ok {
		t.Fatal("escaped media lost")
	}
	var summary videoprovider.InlineSummary
	result.Use(func(r videoprovider.InlineRetention) error { summary = r.Summary(); return nil })
	if summary.EncodedBytes != encoded || summary.DecodedBytes != encoded/4*3 {
		t.Fatal("JSON wire escape bytes counted as payload")
	}
}

func (r *repeatByteReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(p)), r.remaining)
	for i := range p[:n] {
		p[i] = r.value
	}
	r.remaining -= n
	return int(n), nil
}

func TestInlineLargeHTTPBoundedHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("streaming disk/heap evidence")
	}
	const encoded = 32 << 20 // 24 MiB decoded; > both former 2 MiB/16 KiB gates.
	s, _, _ := fixture(t)
	id := uuid.NewString()
	sink, e := s.BindInline(context.Background(), id, appID, allow, observed)
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":"success","data":{"results":[{"url":"data:application/octet-stream;base64,`)
		io.Copy(w, &repeatByteReader{encoded, 'A'})
		io.WriteString(w, `","type":"video"}],"status":"completed"}}`)
	}))
	defer server.Close()
	c, _ := videoprovider.NewClient(videoprovider.AutoDL, server.URL, server.Client().Transport)
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	done := make(chan struct{})
	finished := make(chan struct{})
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
				runtime.Gosched()
			}
		}
	}()
	o, e := c.WithInlineSink(sink).Poll(context.Background(), videoprovider.Access{Authorize: allow, ResolveCredential: func(context.Context) (string, error) { return "synthetic", nil }}, "task")
	close(done)
	<-finished
	if e != nil {
		t.Fatal(e)
	}
	result, ok := o.InlineResult()
	if !ok {
		t.Fatal("large media lost")
	}
	raw, _ := o.PrivateJSON()
	if len(raw) > 2048 {
		t.Fatal("large observation")
	}
	if peak.Load() > before.HeapAlloc+(16<<20) {
		t.Fatalf("streaming heap exceeded budget: growth=%d", peak.Load()-before.HeapAlloc)
	}
	t.Logf("encoded=%d decoded=%d peak_heap_growth=%d observation=%d", encoded, encoded/4*3, peak.Load()-before.HeapAlloc, len(raw))
	got, e := s.MaterializeInline(context.Background(), id, appID, result, allow, observed)
	if e != nil || got.ByteSize != encoded/4*3 {
		t.Fatal("large original not publishable", e)
	}
}
