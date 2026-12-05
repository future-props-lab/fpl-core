package assets

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"testing"
)

type ownedProjectPolicy struct{}

func (ownedProjectPolicy) ResourceKinds() []string { return []string{"document"} }
func (p ownedProjectPolicy) Canonical(c ReferenceChange) (ReferenceChange, error) {
	return CanonicalBasicReference(c, p.ResourceKinds())
}
func (ownedProjectPolicy) Parse(raw json.RawMessage) (ReferenceChange, error) {
	return ParseBasicReference(raw)
}
func (ownedProjectPolicy) ValidateAsset(c ReferenceChange, a Asset) error {
	if a.ProjectID.Valid && a.ProjectID.String == c.ResourceID {
		return nil
	}
	return fault.New(422, "scope_mismatch", "需要本项目素材")
}
func TestProviderReferencePolicyOwnsKindsAndScopeWithoutWeakeningAccountBoundary(t *testing.T) {
	_, db, root := assetFixture(t)
	ctx := context.Background()
	policy := ownedProjectPolicy{}
	s, err := New(ctx, db, root, PolicyDeclaration{Service: "custom-provider", Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	input := ReferenceChange{RequestID: "new", Kind: "document", ResourceID: "project", Expected: -1, Assets: []string{"private"}}
	prepared, err := s.PrepareLibraryReferences(ctx, "owner", "custom-provider", input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "owner", "custom-provider", prepared.IntentID, 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitReferences(ctx, "other-owner", "custom-provider", prepared.IntentID, 0, false); err == nil {
		t.Fatal("foreign owner committed intent")
	}
	without, err := New(ctx, db, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := without.CommitReferences(ctx, "owner", "custom-provider", prepared.IntentID, 0, false); err == nil {
		t.Fatal("missing provider policy silently settled intent")
	}
	for _, variant := range []ReferenceChange{
		{RequestID: "foreign", Kind: "document", ResourceID: "project", Expected: 0, Assets: []string{"foreign"}},
		{RequestID: "wrong-project", Kind: "document", ResourceID: "other", Expected: -1, Assets: []string{"private"}},
		{RequestID: "wrong-kind", Kind: "admin", ResourceID: "project", Expected: 0, Assets: []string{}},
	} {
		if _, err := s.PrepareLibraryReferences(ctx, "owner", "custom-provider", variant); err == nil {
			t.Fatal("provider or account scope bypass", variant.RequestID)
		}
	}
	if _, err := New(ctx, db, root, PolicyDeclaration{Service: "thought", Policy: policy}); err == nil {
		t.Fatal("new policy overwrote legacy policy")
	}
}
