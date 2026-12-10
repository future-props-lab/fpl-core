package assets

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestScopedSelectedReferencesRequireExplicitPolicyAndBindScope(t *testing.T) {
	metadata, carried := []string{"original"}, []string{}
	c := ReferenceChange{RequestID: "request", Kind: "operation", ResourceID: "operation-one", ScopeID: "project", Expected: -1, Assets: metadata, MetadataAssets: &metadata, CarriedAssets: &carried}
	if _, err := CanonicalSelectedReference(c, []string{"operation"}); err == nil {
		t.Fatal("ordinary selected policy admitted scope extension")
	}
	if _, err := c.Canonical("presentation"); err == nil {
		t.Fatal("legacy policy admitted scope extension")
	}
	canonical, err := CanonicalScopedSelectedReference(c, []string{"operation"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseSelectedReference(raw); err == nil {
		t.Fatal("ordinary parser admitted scope extension")
	}
	restored, err := ParseScopedSelectedReference(raw)
	if err != nil || restored.ScopeID != "project" || restored.ResourceID != "operation-one" {
		t.Fatal("scope conflated with retention identity", err)
	}
	a, _ := canonical.Digest()
	b, _ := restored.Digest()
	if a != b {
		t.Fatal("durable scope digest changed")
	}
	restored.ScopeID = "other-project"
	b, _ = restored.Digest()
	if a == b {
		t.Fatal("scope not bound by intent digest")
	}
	for _, scope := range []string{"", "../escape", "with/slash"} {
		c.ScopeID = scope
		if _, err := CanonicalScopedSelectedReference(c, []string{"operation"}); err == nil {
			t.Fatal("invalid scoped identity accepted")
		}
	}
	c.ScopeID = ""
	raw, err = json.Marshal(c)
	if err != nil || bytes.Contains(raw, []byte("scope_id")) {
		t.Fatal("absent extension changed legacy serialized bytes", err)
	}
	c.ProviderFields = map[string]json.RawMessage{"scope_id": json.RawMessage(`{}`)}
	if _, err := json.Marshal(c); err == nil {
		t.Fatal("provider extension shadowed scope field")
	}
}
