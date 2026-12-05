package sourcevalue

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// Expected values were produced by the pinned Pydantic TypeAdapters, not
// another Go formatter. No Core runtime, workshop, account or service is used.
func TestPinnedSourceScalarVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/typed_primitive_vectors.json")
	if err != nil {
		t.Fatal(err)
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
	if json.Unmarshal(raw, &fixture) != nil || fixture.Python != "3.13.15" || fixture.Pydantic != "2.14.4" || len(fixture.Lock) != 64 || len(fixture.Cases) != 278 {
		t.Fatal("source fixture identity")
	}
	for i, c := range fixture.Cases {
		t.Run(fmt.Sprintf("%s/%d", c.Kind, i), func(t *testing.T) {
			d := json.NewDecoder(bytes.NewBufferString(c.Input))
			d.UseNumber()
			var value any
			if d.Decode(&value) != nil {
				t.Fatal("fixture input")
			}
			var out any
			var ok bool
			switch c.Kind {
			case "int":
				out, ok = Integer(value)
			case "float":
				out, ok = Float(value)
			case "bool":
				out, ok = Bool(value)
			default:
				t.Fatal("unknown scalar")
			}
			if ok != c.Accepted {
				t.Fatalf("acceptance mismatch for %s", c.Input)
			}
			if ok {
				actual, err := json.Marshal(out)
				if err != nil || string(actual) != c.Output {
					t.Fatalf("source result mismatch: %s versus %s (%v)", actual, c.Output, err)
				}
			}
		})
	}
}
