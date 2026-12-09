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

func TestValidationReportsFieldPathsWithoutPrivateValues(t *testing.T) {
	bundle, err := New([]byte(`{"$defs":{"Request":{"type":"object","properties":{"duration":{"type":"integer","minimum":4},"workflow":{"anyOf":[{"type":"object","properties":{"seed":{"type":"integer"}}},{"type":"null"}]}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{`{"duration":2}`, `{"workflow":{"seed":"private-value-must-not-leak"}}`} {
		_, err := bundle.Normalize("Request", []byte(input))
		if err == nil || !strings.Contains(err.Error(), "Request") || strings.Contains(err.Error(), "private-value") {
			t.Fatal(err)
		}
		want := "/duration"
		if strings.Contains(input, "workflow") {
			want = "/workflow/seed"
		}
		if !strings.Contains(err.Error(), want) {
			t.Fatal("missing field location", err)
		}
	}
}

func TestValidationExplainsConstraintsWithoutRejectedContent(t *testing.T) {
	b, err := New([]byte(`{"$defs":{"Input":{"type":"object","properties":{"duration":{"type":"integer","minimum":4,"maximum":15},"prompt":{"type":"string","maxLength":4},"images":{"type":"array","maxItems":2},"ratio":{"enum":["16:9","9:16"]},"seed":{"type":"integer"}},"required":["duration"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ raw, want string }{{`{"duration":2}`, "不能小于4"}, {`{"duration":16}`, "不能大于15"}, {`{"duration":6,"prompt":"private-prompt"}`, "最多允许4个字符"}, {`{"duration":6,"images":[1,2,3]}`, "最多允许2项"}, {`{"duration":6,"ratio":"private-value"}`, "16:9、9:16"}, {`{"duration":6,"seed":"private-key"}`, "应为整数"}, {`{}`, "缺少必填字段：duration"}} {
		_, err := b.Normalize("Input", []byte(tc.raw))
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-") {
			t.Fatal(tc.raw, err)
		}
	}
}
