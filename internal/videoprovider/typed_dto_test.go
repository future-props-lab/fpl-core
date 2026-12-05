package videoprovider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/imageprovider"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSourceTypedDTOEntryVectors(t *testing.T) {
	raw, e := os.ReadFile("testdata/typed_dto_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var source struct {
		Source map[string]string `json:"source_sha256"`
		Cases  []struct {
			Label, Kind, Model string
			Input              string `json:"input_json"`
			SourceAccepted     bool   `json:"source_accepted"`
			SourceWire         string `json:"source_wire_json"`
		}
	}
	if json.Unmarshal(raw, &source) != nil {
		t.Fatal("source fixture")
	}
	if len(source.Cases) != 55 {
		t.Fatal("focused DTO fixture count changed; review scope")
	}
	for path, want := range source.Source {
		raw, e := os.ReadFile(filepath.Join("../..", path))
		if e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != want {
			t.Fatal("source changed; regenerate and review typed DTO vectors")
		}
	}
	out := []map[string]any{}
	seed := uint64(42)
	canonical := func(raw []byte) string {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var value any
		if d.Decode(&value) != nil {
			return "invalid"
		}
		encoded, _ := json.Marshal(value)
		return string(encoded)
	}
	for _, c := range source.Cases {
		row := map[string]any{"label": c.Label, "source_accepted": c.SourceAccepted, "go_accepted": false}
		var wire []byte
		if c.Kind == "volcengine_image" {
			p, e := imageprovider.Prepare(c.Model, []byte(c.Input))
			if e == nil {
				client, e := imageprovider.NewClient("https://synthetic.invalid", roundTripFunc(func(r *http.Request) (*http.Response, error) {
					wire, _ = io.ReadAll(r.Body)
					return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(`{"data":[{"url":"https://synthetic.invalid/image.png"}]}`))}, nil
				}))
				if e != nil {
					t.Fatal(e)
				}
				_, e = client.Submit(context.Background(), imageprovider.Access{Authorize: func(context.Context) error { return nil }, ResolveCredential: func(context.Context) (string, error) { return "synthetic", nil }}, p, nil)
				row["go_accepted"] = e == nil
			}
		} else {
			p, e := Prepare(c.Kind, c.Model, []byte(c.Input), Defaults{Seed: &seed, ClientID: "fpl-dto-probe"})
			if e == nil {
				body, e := p.wire(nil)
				if e == nil {
					wire, _ = json.Marshal(body)
					row["go_accepted"] = true
				}
			}
		}
		if len(wire) > 0 {
			row["go_wire_json"] = string(wire)
		}
		row["acceptance_matches"] = row["go_accepted"] == c.SourceAccepted
		if row["go_accepted"] == true && c.SourceAccepted {
			row["wire_matches"] = canonical(wire) == canonical([]byte(c.SourceWire))
		}
		if row["acceptance_matches"] != true {
			t.Errorf("%s: typed DTO acceptance differs: Source=%v Go=%v", c.Label, c.SourceAccepted, row["go_accepted"])
		}
		if matched, exists := row["wire_matches"]; exists && matched != true {
			t.Errorf("%s: typed DTO wire differs: Source=%s Go=%s", c.Label, c.SourceWire, wire)
		}
		out = append(out, row)
	}

	t.Logf("read-only DTO boundary probe cases=%d", len(out))
}

func TestFrozenVersionOneSnapshotsDoNotReenterDTOConversion(t *testing.T) {
	cases := []struct{ kind, model, payload string }{
		{AutoDL, "minimax_h3_lightx2v_no_pic", `{"prompt":"x","duration":5.0,"workflow_parameters":{"seed":42.0}}`},
		{Zealman, U06, `{"prompt":"x","duration":5.0,"workflow_parameters":{"width":1344.0,"height":768,"seed":42.0}}`},
		{Zealman, U17, `{"prompt":"x","duration":5.0,"workflow_parameters":{"megapixels":1.0000000000000001,"upscale_factor":2}}`},
	}
	for _, c := range cases {
		payload, e := decodeObject([]byte(c.payload), 1<<20)
		if e != nil {
			t.Fatal(e)
		}
		p, e := prepareWorkflow(c.kind, c.model, payload, Defaults{ClientID: "fpl-frozen"})
		if e != nil {
			t.Fatal(e)
		}
		before, e := p.Snapshot()
		if e != nil {
			t.Fatal(e)
		}
		wireBefore, e := p.wire(nil)
		if e != nil {
			t.Fatal(e)
		}
		wb, _ := json.Marshal(wireBefore)
		restored, e := RestorePrepared(before)
		if e != nil {
			t.Fatal(e)
		}
		after, e := restored.Snapshot()
		if e != nil {
			t.Fatal(e)
		}
		wireAfter, e := restored.wire(nil)
		if e != nil {
			t.Fatal(e)
		}
		wa, _ := json.Marshal(wireAfter)
		if !bytes.Equal(before, after) || !bytes.Equal(wb, wa) {
			t.Fatal("frozen workflow reinterpreted by new DTO coercion")
		}
	}
}

func TestFrozenSnapshotCanvasBindingRemainsValidated(t *testing.T) {
	seed := uint64(42)
	p, e := Prepare(AutoDL, "minimax_h3_lightx2v_no_pic", []byte(`{"prompt":"x"}`), Defaults{Seed: &seed})
	if e != nil {
		t.Fatal(e)
	}
	base, e := p.Snapshot()
	if e != nil {
		t.Fatal(e)
	}
	for _, c := range []struct{ node, revision any }{
		{nil, "invalid"}, {"node", nil}, {"node", "5"}, {"node", true}, {"node", json.Number("1.5")}, {"node", json.Number("-1")}, {"node", json.Number("9007199254740993.1")},
	} {
		m, e := decodeObject(base, 2<<20)
		if e != nil {
			t.Fatal(e)
		}
		payload := m["payload"].(map[string]any)
		payload["canvas_node_id"] = c.node
		payload["expected_canvas_revision"] = c.revision
		raw, _ := json.Marshal(m)
		if _, e = RestorePrepared(raw); e == nil {
			t.Fatal("malformed frozen canvas binding accepted")
		}
	}
	for _, revision := range []string{"5.0", "9007199254740993", "9999999999999999999999999999999999999999"} {
		original := []byte(`{"prompt":"x","canvas_node_id":"node","expected_canvas_revision":` + revision + `}`)
		saved := append([]byte(nil), original...)
		p, e := Prepare(AutoDL, "minimax_h3_lightx2v_no_pic", original, Defaults{Seed: &seed})
		if e != nil {
			t.Fatal(e)
		}
		snapshot, e := p.Snapshot()
		if e != nil {
			t.Fatal(e)
		}
		q, e := RestorePrepared(snapshot)
		if e != nil {
			t.Fatal(e)
		}
		again, _ := q.Snapshot()
		if !bytes.Equal(snapshot, again) || !bytes.Equal(original, saved) {
			t.Fatal("revision or original request changed during restoration")
		}
	}
}
