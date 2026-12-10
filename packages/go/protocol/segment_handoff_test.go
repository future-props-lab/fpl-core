package protocol

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSegmentHandoffDigestsMatchSourcePydanticFieldOrderNullsAndUnicode(t *testing.T) {
	raw, e := os.ReadFile("testdata/segment-handoff-source.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases []struct {
		Scope       SegmentHandoff  `json:"scope"`
		JSON        string          `json:"scope_json"`
		SHA         string          `json:"scope_sha256"`
		Manifest    SegmentManifest `json:"manifest"`
		ManifestSHA string          `json:"manifest_sha256"`
	}
	if e = json.Unmarshal(raw, &cases); e != nil {
		t.Fatal(e)
	}
	for _, c := range cases {
		encoded, e := orderedSegmentJSON(c.Scope)
		if e != nil || string(encoded) != c.JSON {
			t.Fatal("wire bytes changed", string(encoded), c.JSON, e)
		}
		d, e := c.Scope.Digest()
		if e != nil || d != c.SHA {
			t.Fatal(d, c.SHA, e)
		}
		d, e = c.Manifest.Digest()
		if e != nil || d != c.ManifestSHA {
			t.Fatal("manifest None/order mismatch", d, c.ManifestSHA, e)
		}
	}
}
