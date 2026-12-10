package providerresult

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
)

func TestPinnedSourceTypedPrimitiveVectors(t *testing.T) {
	raw, e := os.ReadFile("testdata/typed_primitive_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Python, Pydantic string
		Lock             string `json:"lock_sha256"`
		Cases            []struct {
			Kind     string
			Input    string `json:"input_json"`
			Accepted bool
			Output   string `json:"output_json"`
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || fixture.Python != "3.13.15" || fixture.Pydantic != "2.14.4" || len(fixture.Cases) != 278 {
		t.Fatal("pinned primitive fixture")
	}
	lock, e := os.ReadFile("../../maintenance/reference-python/uv.lock")
	if e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(lock)
	if hex.EncodeToString(sum[:]) != fixture.Lock {
		t.Fatal("source dependency lock changed; regenerate and review typed vectors")
	}
	for i, c := range fixture.Cases {
		t.Run(fmt.Sprintf("%s/%d", c.Kind, i), func(t *testing.T) {
			d := json.NewDecoder(bytes.NewBufferString(c.Input))
			d.UseNumber()
			var v any
			if d.Decode(&v) != nil {
				t.Fatal("fixture input")
			}
			var out any
			var ok bool
			switch c.Kind {
			case "int":
				out, ok = SourceInteger(v)
			case "float":
				out, ok = SourceFloat(v)
			case "bool":
				out, ok = sourceBool(v)
			default:
				t.Fatal("fixture kind")
			}
			if ok != c.Accepted {
				t.Fatalf("acceptance differs for %s: Go=%v Source=%v", c.Input, ok, c.Accepted)
			}
			if ok {
				actual, e := json.Marshal(out)
				if e != nil || string(actual) != c.Output {
					t.Fatalf("typed result differs for %s: Go=%s Source=%s err=%v", c.Input, actual, c.Output, e)
				}
			}
		})
	}
}

func TestOnlyDeclaredFieldsNormalizeWithoutDefaultOrDynamicLoss(t *testing.T) {
	original := []byte(`{"duration":"5.0","expected_canvas_revision":9007199254740993,"watermark":"off","workflow_parameters":{"megapixels":1.0000000000000001,"upscale_factor":"1.5","width":null},"dynamic":{"numeric":1.0000000000000001,"integer":9007199254740993,"string":"5e0","flag":"yes"}}`)
	before := append([]byte(nil), original...)
	d := json.NewDecoder(bytes.NewReader(original))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil {
		t.Fatal("input")
	}
	dynamic, _ := json.Marshal(m["dynamic"])
	if !NormalizeGenerationNumbers(m, true) {
		t.Fatal("typed input rejected")
	}
	if m["duration"] != json.Number("5") || m["expected_canvas_revision"] != json.Number("9007199254740993") || m["watermark"] != false {
		t.Fatal("known field conversion")
	}
	p := m["workflow_parameters"].(map[string]any)
	if p["megapixels"] != json.Number("1.0") || p["upscale_factor"] != json.Number("1.5") {
		t.Fatal("known floats")
	}
	if v, exists := p["width"]; !exists || v != nil {
		t.Fatal("null was changed")
	}
	if _, exists := m["generate_audio"]; exists {
		t.Fatal("absent field defaulted")
	}
	if _, exists := p["seed"]; exists {
		t.Fatal("absent seed defaulted")
	}
	after, _ := json.Marshal(m["dynamic"])
	if !bytes.Equal(dynamic, after) || !bytes.Equal(original, before) {
		t.Fatal("dynamic JSON or original task bytes changed")
	}
	empty := map[string]any{}
	if !NormalizeGenerationNumbers(empty, true) || !reflect.DeepEqual(empty, map[string]any{}) {
		t.Fatal("empty object mutated")
	}
}
