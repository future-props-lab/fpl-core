package assets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func TestProviderFileSourceDigestAndReceiptWire(t *testing.T) {
	raw, e := os.ReadFile("testdata/provider_file_source_vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Hashes  map[string]string `json:"source_sha256"`
		Vectors []struct {
			Change  json.RawMessage
			Digest  string
			Receipt map[string]json.RawMessage `json:"receipt_fields"`
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Vectors) != 5 || len(fixture.Hashes) != 3 {
		t.Fatal("missing Source vectors")
	}
	for _, v := range fixture.Vectors {
		c, e := (fileFixturePolicy{}).Parse(v.Change)
		if e != nil {
			t.Fatal(e)
		}
		c, e = (fileFixturePolicy{}).Canonical(c)
		if e != nil {
			t.Fatal(e)
		}
		digest, e := c.Digest()
		if e != nil || digest != v.Digest {
			t.Fatalf("Source digest differs: %s %s %v", digest, v.Digest, e)
		}
		// Restore the Source prepared receipt, including render_id:null, and prove
		// it still hashes to the original signed request (exclude_none=True).
		receipt := ReferenceReceipt{IntentID: "intent", State: "prepared", Revision: 1, ProviderFields: v.Receipt}
		encoded, e := json.Marshal(receipt)
		if e != nil {
			t.Fatal(e)
		}
		var replay ReferenceReceipt
		if json.Unmarshal(encoded, &replay) != nil {
			t.Fatal("receipt read")
		}
		c.ProviderFields = replay.ProviderFields
		same, e := c.Digest()
		if e != nil || same != digest {
			t.Fatal("receipt null broke historical signed digest")
		}
		for key, value := range v.Receipt {
			if bytes.Contains(value, []byte(`"render_id": null`)) || bytes.Contains(value, []byte(`"render_id":null`)) {
				if !bytes.Contains(encoded, []byte(`"render_id":null`)) {
					t.Fatal("null omitted from receipt", key)
				}
			}
		}
	}
}
func TestProviderFieldsDeepCopyLimitsAndLegacyDigest(t *testing.T) {
	c := fileFixtureChange("clone", "file-name", 4)
	canonical, e := CanonicalProviderFileReference(c, fixtureFileKeys)
	if e != nil {
		t.Fatal(e)
	}
	before, _ := canonical.Digest()
	c.ProviderFields["video_file_rename"][0] = '!'
	after, _ := canonical.Digest()
	if before != after {
		t.Fatal("caller changed canonical byte slice")
	}
	for _, fields := range [][]string{nil, {"request_id"}, {"state"}, {"video_file_rename", "video_file_rename"}} {
		if _, e := ParseProviderFileReference([]byte(`{}`), fields); e == nil {
			t.Fatal("invalid policy declaration accepted")
		}
	}
	if _, e := ParseProviderFileReference([]byte(`{"unknown":null}`), fixtureFileKeys); e == nil {
		t.Fatal("unknown null extension swallowed")
	}
	// Compare the exact old struct representation, without introducing any new
	// JSON wrapper, null field or digest normalization for legacy/Galgame calls.
	type oldChange struct {
		RequestID    string               `json:"request_id"`
		Kind         string               `json:"resource_kind"`
		ResourceID   string               `json:"resource_id"`
		Expected     int64                `json:"expected_resource_revision"`
		Assets       []string             `json:"asset_ids"`
		FileMutation *GalgameFileMutation `json:"galgame_file_mutation,omitempty"`
	}
	for _, mutation := range []*GalgameFileMutation{nil, {ProjectID: "p"}, {ProjectID: "p", DisplayName: ptrFileName("中文")}} {
		current := ReferenceChange{RequestID: "legacy", Kind: "file-name", ResourceID: "file", Expected: 9, Assets: []string{}, FileMutation: mutation}
		old := oldChange{current.RequestID, current.Kind, current.ResourceID, current.Expected, current.Assets, mutation}
		wire, _ := jsonio.PythonJSONASCIICompact(old)
		sum := sha256.Sum256(wire)
		got, e := current.Digest()
		if e != nil || got != hex.EncodeToString(sum[:]) {
			t.Fatal("legacy/Galgame digest changed")
		}
		expected, _ := json.Marshal(old)
		actual, _ := json.Marshal(current)
		if !bytes.Equal(expected, actual) {
			t.Fatal("legacy JSON changed")
		}
	}
}
func ptrFileName(s string) *string { return &s }
