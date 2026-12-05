package imageprovider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func allow(context.Context) error { return nil }
func access() Access {
	return Access{Authorize: allow, ResolveCredential: func(context.Context) (string, error) { return "synthetic-key", nil }}
}
func sha(data []byte) string { s := sha256.Sum256(data); return hex.EncodeToString(s[:]) }
func makeReferences(t *testing.T, p Prepared, body []byte) []Reference {
	t.Helper()
	out := []Reference{}
	for _, slot := range p.References() {
		ref, e := NewReference(slot, "image/png", int64(len(body)), sha(body), func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil })
		if e != nil {
			t.Fatal(e)
		}
		out = append(out, ref)
	}
	return out
}
func basic(t *testing.T) Prepared {
	t.Helper()
	p, e := Prepare(SeedreamModel, []byte(`{"prompt":"中文", "size":"2048x2048"}`))
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func TestPinnedSeedreamSourceRequestVectors(t *testing.T) {
	raw, e := os.ReadFile("testdata/source_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Source, SHA256 string
		Vectors        []struct {
			Model, Prompt, Size string
			References          int
			Seed                json.RawMessage
			Accepted            bool
			Request             struct {
				URL  string
				Body map[string]any
			}
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Vectors) != 144 {
		t.Fatal("invalid source fixture")
	}
	source, e := os.ReadFile(filepath.Join("../..", fixture.Source))
	if e != nil || sha(source) != fixture.SHA256 {
		t.Fatal("Source changed; regenerate pure vectors")
	}
	for i, v := range fixture.Vectors {
		ids := []string{}
		for n := 0; n < v.References; n++ {
			ids = append(ids, string(rune('a'+n)))
		}
		input, _ := json.Marshal(map[string]any{"prompt": v.Prompt, "size": v.Size, "seed": v.Seed, "reference_asset_ids": ids, "watermark": false})
		p, e := Prepare(v.Model, input)
		if (e == nil) != v.Accepted {
			t.Fatalf("Source acceptance vector %d", i)
		}
		if e != nil {
			continue
		}
		refs := makeReferences(t, p, []byte("ABC"))
		prefix, length, e := wireParts(p, refs)
		if e != nil {
			t.Fatal(e)
		}
		files := []io.ReadCloser{}
		for _, ref := range refs {
			f, _ := ref.open(context.Background())
			files = append(files, f)
		}
		body, done := streamBody(context.Background(), access(), prefix, refs, files)
		encoded, e := io.ReadAll(body)
		body.Close()
		for _, f := range files {
			f.Close()
		}
		if e != nil || <-done != nil || int64(len(encoded)) != length {
			t.Fatal("stream length or write mismatch")
		}
		var wire map[string]any
		if json.Unmarshal(encoded, &wire) != nil || !reflect.DeepEqual(wire, v.Request.Body) {
			t.Fatalf("Source exact wire vector %d differs", i)
		}
	}
}
func TestPreparationSourceShapeOrderAndExactNumbers(t *testing.T) {
	p, e := Prepare(SeedreamModel, []byte(`{"kind":"image","prompt":" \u001c中文\u001f ","size":"2048x2048","reference_asset_ids":["b","a"],"reference_asset_id":"b","canvas_node_id":"node","expected_canvas_revision":9007199254740993,"unknown":1.1234567890123456789}`))
	if e != nil || p.prompt != "中文" || !reflect.DeepEqual(p.References(), []ReferenceSlot{{"b"}, {"a"}}) {
		t.Fatal("normalization/order/large number mismatch", e)
	}
	snapshot, e := p.Snapshot()
	if e != nil {
		t.Fatal(e)
	}
	restored, e := RestorePrepared(snapshot)
	if e != nil || !reflect.DeepEqual(restored, p) {
		t.Fatal("snapshot not exact", e)
	}
	invalid := []string{
		`{"prompt":"ok","size":"2048x2048","seed":9007199254740993}`,
		`{"prompt":"ok","size":"2048x2048","reference_asset_ids":["a","a"]}`,
		`{"prompt":"ok","size":"2048x2048","canvas_node_id":"n"}`,
		`{"prompt":"ok","size":"2048x2048","canvas_node_id":"n","expected_canvas_revision":1e99999999}`,
		`{"prompt":"ok","size":"2048x2048","canvas_node_id":"n","expected_canvas_revision":5.1}`,
		`{"prompt":"ok","prompt":"again","size":"2048x2048"}`,
		`{"prompt":" "}`, `{"prompt":"ok"}`, `{"prompt":"ok","size":"2K"}`,
	}
	for _, raw := range invalid {
		if _, e := Prepare(SeedreamModel, []byte(raw)); e == nil {
			t.Fatal("invalid Source shape accepted")
		}
	}
	// Python json.loads rounds this float token to the integral binary64 value
	// 9007199254740994 before Pydantic validates the revision (pinned primitive
	// fixture). Exact integer tokens remain precise; this is a typed float input.
	if _, e := Prepare(SeedreamModel, []byte(`{"prompt":"ok","size":"2048x2048","canvas_node_id":"n","expected_canvas_revision":9007199254740993.1}`)); e != nil {
		t.Fatal("Source rounded typed integer rejected", e)
	}
	raw, _ := json.Marshal(map[string]any{"prompt": strings.Repeat("中", 2000), "size": "2048x2048"})
	if _, e := Prepare(SeedreamModel, raw); e != nil {
		t.Fatal("Source max prompt rejected")
	}
	raw, _ = json.Marshal(map[string]any{"prompt": strings.Repeat("中", 2001), "size": "2048x2048"})
	if _, e := Prepare(SeedreamModel, raw); e == nil {
		t.Fatal("Source prompt limit widened")
	}
}
func TestReferenceBoundariesAndNoAggregateVideoLimit(t *testing.T) {
	p, e := Prepare(SeedreamModel, []byte(`{"prompt":"ok","size":"2048x2048","reference_asset_ids":["a","b"]}`))
	if e != nil {
		t.Fatal(e)
	}
	refs := []Reference{}
	for _, slot := range p.References() {
		ref, e := NewReference(slot, "image/webp", MaxReferenceBytes, sha(nil), func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("")), nil })
		if e != nil {
			t.Fatal(e)
		}
		refs = append(refs, ref)
	}
	if _, length, e := wireParts(p, refs); e != nil || length < 120<<20 {
		t.Fatal("video aggregate limit incorrectly reused")
	}
	if _, e := NewReference(ReferenceSlot{"a"}, "image/png", MaxReferenceBytes+1, sha(nil), refs[0].open); e == nil {
		t.Fatal("45MiB per-image limit widened")
	}
	if _, e := NewReference(ReferenceSlot{"a"}, "image/gif", 0, sha(nil), refs[0].open); e == nil {
		t.Fatal("unsupported reference MIME")
	}
}
