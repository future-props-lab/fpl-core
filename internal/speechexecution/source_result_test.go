package speechexecution

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/future-props-lab/fpl-core/protocol"
)

func TestSourceExecuteResultEnvelope(t *testing.T) {
	raw, e := os.ReadFile("testdata/source_result.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Source  string `json:"source"`
		SHA     string `json:"source_sha256"`
		Vectors []struct {
			Model    string
			Metrics  json.RawMessage
			Resource protocol.Resource
			Output   json.RawMessage
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Vectors) != 3 {
		t.Fatal("invalid Source result vectors")
	}
	source, e := os.ReadFile("../../" + fixture.Source)
	if e != nil || digest(source) != fixture.SHA {
		t.Fatal("Source execute changed; regenerate result-envelope oracle")
	}
	for _, v := range fixture.Vectors {
		t.Run(v.Model, func(t *testing.T) {
			got, e := publicResult(v.Resource, v.Metrics)
			if e != nil {
				t.Fatal(e)
			}
			var actual, expected any
			if json.Unmarshal(got, &actual) != nil || json.Unmarshal(v.Output, &expected) != nil || !reflect.DeepEqual(actual, expected) {
				t.Fatal("Source resources/metrics envelope differs")
			}
		})
	}
}
