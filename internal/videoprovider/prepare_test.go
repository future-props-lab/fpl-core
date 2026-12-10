package videoprovider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestOriginalPureWorkflowVectors(t *testing.T) {
	raw, e := os.ReadFile("testdata/source_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Source  map[string]string `json:"source_sha256"`
		Vectors []struct {
			Name, Kind, Model string
			Payload           json.RawMessage
			Valid             bool
			Wire              json.RawMessage
			References        []struct {
				ID, Kind, Role, MIME, Value string
				Size                        int64
			}
		}
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	for name, want := range fixture.Source {
		raw, e := os.ReadFile(filepath.Join("../../maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers", name))
		if e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != want {
			t.Fatal("source workflow changed; regenerate and review independent source vectors")
		}
	}
	if len(fixture.Vectors) != 245 {
		t.Fatal("missing source contract vectors")
	}
	for _, v := range fixture.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			seed := uint64(17)
			payload, e := decodeObject(v.Payload, 1<<20)
			if e != nil {
				t.Fatal(e)
			}
			p, e := prepareWorkflow(v.Kind, v.Model, payload, Defaults{Seed: &seed, ClientID: "fpl-fixture"})
			if !v.Valid {
				if e == nil {
					t.Fatal("accepted source-invalid input")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			refs := []ReferenceValue{}
			for _, r := range v.References {
				refs = append(refs, NewReferenceValue(ReferenceSlot{r.ID, r.Kind, r.Role}, r.MIME, r.Size, r.Value))
			}
			wire, e := p.wire(refs)
			if e != nil {
				t.Fatal(e)
			}
			actual, e := json.Marshal(wire)
			if e != nil {
				t.Fatal(e)
			}
			got, e := decodeObject(actual, 64<<20)
			if e != nil {
				t.Fatal(e)
			}
			want, e := decodeObject(v.Wire, 64<<20)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("wire differs from source\ngot %s\nwant %s", actual, v.Wire)
			}
		})
	}
}
func TestPrepareRejectsMalformedAndNeverInventsSeedOrClient(t *testing.T) {
	cases := []struct {
		kind, model, payload string
		d                    Defaults
	}{
		{AutoDL, "minimax_h3_lightx2v_no_pic", `{"prompt":"x"}`, Defaults{}},
		{Zealman, U06, `{"prompt":"x"}`, Defaults{ClientID: "fpl-test"}},
		{Zealman, U17, `{"prompt":"x"}`, Defaults{}},
		{Zealman, U17, `{"prompt":"x","prompt":"y"}`, Defaults{ClientID: "fpl-test"}},
		{Zealman, U17, `{"prompt":"x","duration":true}`, Defaults{ClientID: "fpl-test"}},
		{Zealman, U17, `{"prompt":"x","mode":"reference","reference_asset_ids":["x","x"]}`, Defaults{ClientID: "fpl-test"}},
		{Zealman, U17, `{"prompt":"x","reference_asset_ids":["x"]}`, Defaults{ClientID: "fpl-test"}},
		{Zealman, U17, `{"prompt":"x","mode":"reference","audio_asset_ids":["x"]}`, Defaults{ClientID: "fpl-test"}},
		{Zealman, U17, `{"prompt":"x","workflow_parameters":{"unknown":null}}`, Defaults{ClientID: "fpl-test"}},
		{AutoDL, "lightx2v_no_pic", `{"prompt":"x"}`, Defaults{}},
		{"zealman", U17, `{"prompt":"x"}`, Defaults{ClientID: "fpl-test"}},
	}
	for i, c := range cases {
		if _, e := Prepare(c.kind, c.model, []byte(c.payload), c.d); e == nil {
			t.Errorf("accepted invalid %d", i)
		}
	}
}
func TestPreciseSeedAndImmutableConcurrentPrepared(t *testing.T) {
	p, e := Prepare(Zealman, U06, []byte(`{"prompt":"中文","workflow_parameters":{"seed":1125899906842624}}`), Defaults{ClientID: "fpl-test"})
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := p.Snapshot()
	if !strings.Contains(string(raw), "1125899906842624") {
		t.Fatal("seed precision lost")
	}
	restored, e := RestorePrepared(raw)
	if e != nil {
		t.Fatal(e)
	}
	again, _ := restored.Snapshot()
	if string(raw) != string(again) {
		t.Fatal("snapshot restoration changed normalized request")
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				copy, _ := p.Snapshot()
				copy[0] = 'x'
				if _, e := p.wire(nil); e != nil {
					t.Error(e)
				}
			}
		}()
	}
	wg.Wait()
	after, _ := p.Snapshot()
	if string(raw) != string(after) {
		t.Fatal("mutable prepared")
	}
	for _, v := range []any{p, Access{}, NewReferenceValue(ReferenceSlot{}, "", 0, "private-url"), Observation{data: observationData{ResultURL: "private-url", TaskID: "private-id", UploadName: "private-file"}}} {
		if b, e := json.Marshal(v); e == nil {
			t.Errorf("private JSON exported: %s", b)
		}
		for _, f := range []string{"%v", "%+v", "%#v", "%s"} {
			if strings.Contains(fmt.Sprintf(f, v), "private-url") || strings.Contains(fmt.Sprintf(f, v), "private-id") {
				t.Fatal("private fmt leak")
			}
		}
	}
}
func TestNumericMemoryBoundAndNoCredentialSnapshot(t *testing.T) {
	for _, v := range []string{"1e999999999", "1e-999999999", strings.Repeat("9", 10000)} {
		raw := []byte(`{"prompt":"x","workflow_parameters":{"megapixels":` + v + `}}`)
		if _, e := Prepare(Zealman, U17, raw, Defaults{ClientID: "fpl-test"}); e == nil {
			t.Fatal("accepted unsupported numeric expansion")
		}
	}
	p, e := Prepare(Zealman, U17, []byte(`{"prompt":"x","api_key":"fixture-private-key","input_snapshot":{"secret":"fixture-private-key"}}`), Defaults{ClientID: "fpl-test"})
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := p.Snapshot()
	if strings.Contains(string(raw), "fixture-private-key") {
		t.Fatal("extra input retained private credential alias")
	}
	for _, v := range []string{`{"prompt":"x","canvas_node_id":true}`, `{"prompt":"x","duration":null}`, `{"prompt":"x","workflow_parameters":{"unknown":null}}`} {
		if _, e := Prepare(AutoDL, "minimax_h3_lightx2v_no_pic", []byte(v), Defaults{}); e == nil {
			t.Fatal("invalid schema accepted")
		}
	}
}
func TestReferenceMetadataAndTemporaryDelivery(t *testing.T) {
	p, e := Prepare(AutoDL, "minimax_h3_zm_titi", []byte(`{"mode":"reference","reference_asset_ids":["image"],"video_asset_ids":["video"]}`), Defaults{})
	if e != nil {
		t.Fatal(e)
	}
	slots := p.References()
	refs := []ReferenceValue{NewReferenceValue(slots[0], "image/png", 1, "https://example.test/image"), NewReferenceValue(slots[1], "video/mp4", 1, "https://example.test/video")}
	if _, e = p.wire(refs); e != nil {
		t.Fatal(e)
	}
	cases := []ReferenceValue{NewReferenceValue(slots[0], "image/png", 1, "data:image/png;base64,AA=="), NewReferenceValue(slots[0], "image/png", 31<<20, "https://example.test/image"), NewReferenceValue(slots[0], "image/gif", 1, "https://example.test/image"), NewReferenceValue(slots[0], "image/png", 1, "https://user:secret@example.test/image"), NewReferenceValue(ReferenceSlot{"foreign", "image", ""}, "image/png", 1, "https://example.test/image")}
	for _, bad := range cases {
		if _, e = p.wire([]ReferenceValue{bad, refs[1]}); e == nil {
			t.Fatal("accepted unsafe reference")
		}
	}
	slots[0].ID = "changed"
	if p.References()[0].ID != "image" {
		t.Fatal("mutable slots")
	}
}
