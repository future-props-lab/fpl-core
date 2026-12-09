package generationcatalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMaintainedSourceGenerationOptionsAndImmutableCopies(t *testing.T) {
	var fixture struct {
		Python, Pydantic string
		Sources          map[string]string `json:"source_sha256"`
		Generator        string            `json:"generator_sha256"`
		Templates        map[string]map[string][]json.RawMessage
	}
	if json.Unmarshal(source, &fixture) != nil || fixture.Python != "3.13.15" || fixture.Pydantic != "2.14.4" {
		t.Fatal("source template identity")
	}
	for path, want := range fixture.Sources {
		data, err := os.ReadFile(filepath.Join("../..", path))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != want {
			t.Fatal("source declaration changed", path)
		}
	}
	data, err := os.ReadFile("../../scripts/extract-go-generation-options.py")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != fixture.Generator {
		t.Fatal("generator changed")
	}
	count := 0
	for kind, models := range fixture.Templates {
		for slug, states := range models {
			count++
			for i, want := range states {
				result, ok, err := Template(kind, slug, i == 1)
				if err != nil || !ok {
					t.Fatal(kind, slug, err)
				}
				raw, _ := json.Marshal(result)
				var got map[string]json.RawMessage
				var expected map[string]json.RawMessage
				json.Unmarshal(raw, &got)
				json.Unmarshal(want, &expected)
				for _, key := range []string{"id", "provider_id", "provider_name", "provider_kind", "slug", "label", "description", "icon"} {
					delete(got, key)
				}
				// JSON object ordering is not a wire semantic. Numeric token spelling in
				// the source capability payload remains exact in each RawMessage.
				for key, value := range expected {
					if !bytes.Equal(bytes.TrimSpace(value), bytes.TrimSpace(got[key])) {
						var a, b any
						decoder := json.NewDecoder(bytes.NewReader(value))
						decoder.UseNumber()
						decoder.Decode(&a)
						decoder = json.NewDecoder(bytes.NewReader(got[key]))
						decoder.UseNumber()
						decoder.Decode(&b)
						if !reflect.DeepEqual(a, b) {
							t.Fatal(kind, slug, key)
						}
					}
				}
				if len(got) != len(expected) {
					t.Fatal("unexpected option properties")
				}
				if len(result.Sizes) > 0 {
					result.Sizes[0] = "foreign"
				}
				if len(result.VideoCapabilities) > 0 {
					result.VideoCapabilities[0] = '!'
				}
				again, _, err := Template(kind, slug, i == 1)
				if err != nil || len(again.VideoCapabilities) > 0 && again.VideoCapabilities[0] == '!' || len(again.Sizes) > 0 && again.Sizes[0] == "foreign" {
					t.Fatal("caller mutation changed shared declarations")
				}
			}
		}
	}
	if count != 18 {
		t.Fatal("native source model count", count)
	}
	if _, ok, err := Template("senseaudio_image", "retired", false); err != nil || ok {
		t.Fatal("retired protocol became native")
	}
	if _, ok, err := Template("volcengine_video", "doubao-seedance-2-0-260128", false); err != nil || ok {
		t.Fatal("unimplemented driver advertised")
	}
}
