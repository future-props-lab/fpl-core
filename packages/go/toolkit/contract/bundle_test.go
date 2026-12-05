package contract

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestDefaultsAreDetachedAndDiscriminatedWithoutExecutingProviders(t *testing.T) {
	bundle, err := New([]byte(`{"$defs":{"Document":{"type":"object","additionalProperties":false,"properties":{"elements":{"type":"array","default":[],"items":{"oneOf":[{"$ref":"#/$defs/Text"},{"$ref":"#/$defs/Image"}]}},"revision":{"type":"integer","minimum":0,"default":0}}},"Text":{"type":"object","additionalProperties":false,"properties":{"kind":{"const":"text"},"text":{"type":"string","default":""}},"required":["kind"]},"Image":{"type":"object","additionalProperties":false,"properties":{"kind":{"const":"image"},"asset_id":{"type":"string","minLength":1}},"required":["kind","asset_id"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"elements":[{"kind":"text"},{"kind":"image","asset_id":"asset"}]}`)
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			normalized, err := bundle.Normalize("Document", raw)
			if err != nil {
				t.Error(err)
				return
			}
			var result struct {
				Revision int              `json:"revision"`
				Elements []map[string]any `json:"elements"`
			}
			if err := json.Unmarshal(normalized, &result); err != nil {
				t.Error(err)
				return
			}
			if result.Elements[0]["text"] != "" || result.Elements[1]["asset_id"] != "asset" {
				t.Error(string(normalized))
			}
		})
	}
	group.Wait()
	if strings.Contains(string(raw), `"text":""`) {
		t.Fatal("caller changed")
	}
	for _, input := range []string{`{"elements":[{"kind":"image"}]}`, `{"revision":-1}`, `{"elements":[{"kind":"unknown"}]}`, `{"unexpected":"private-value-must-not-leak"}`} {
		if _, err := bundle.Normalize("Document", []byte(input)); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatal("validation or error privacy changed", err)
		}
	}
}
func TestBundleRejectsFileAndNetworkSchemaReferences(t *testing.T) {
	for _, ref := range []string{"file:///private/credentials.json", "https://example.test/untrusted.json"} {
		schema := `{"$defs":{"Unsafe":{"$ref":"` + ref + `"}}}`
		if _, err := New([]byte(schema)); err == nil {
			t.Fatal("external contract loaded")
		}
	}
}
func TestReceiptSerializationPreservesDeclaredFloatFieldsAndFreeJSONNumbers(t *testing.T) {
	bundle, err := New([]byte(`{"$defs":{"Receipt":{"type":"object","properties":{"typed":{"type":"number","default":1},"free":{"type":"object","additionalProperties":true}},"required":["free"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := bundle.NormalizePython("Receipt", []byte(`{"free":{"original":1,"fraction":1.0}}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"free":{"fraction":1.0,"original":1},"typed":1.0}` {
		t.Fatal("legacy numeric receipt representation changed", string(raw))
	}
}

func TestPythonIntegerFieldsAndSmartNumericUnionsKeepTheirDeclaredRepresentation(t *testing.T) {
	bundle, err := New([]byte(`{"x-fpl-python-numeric-types":true,"$defs":{"Typed":{"type":"object","properties":{"revision":{"type":"integer"},"value":{"anyOf":[{"type":"string"},{"type":"integer"},{"type":"number"},{"type":"boolean"}]},"free":{"type":"object","additionalProperties":true}},"required":["revision","value"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct{ raw, expected string }{
		{`{"revision":1.0,"value":1.0,"free":{"preserve":1.0}}`, `{"free":{"preserve":1.0},"revision":1,"value":1.0}`},
		{`{"revision":1e0,"value":1e0}`, `{"revision":1,"value":1.0}`},
		{`{"revision":9007199254740993,"value":9007199254740993}`, `{"revision":9007199254740993,"value":9007199254740993}`},
		{`{"revision":0,"value":false}`, `{"revision":0,"value":false}`},
		{`{"revision":0,"value":"1.0"}`, `{"revision":0,"value":"1.0"}`},
	} {
		value, err := bundle.NormalizePython("Typed", []byte(sample.raw))
		if err != nil || string(value) != sample.expected {
			t.Fatal("typed numeric normalization", string(value), err)
		}
	}
}
