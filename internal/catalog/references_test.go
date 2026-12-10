package catalog

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"testing"
)

func TestPortableModelReferencePreservesDisabledHintButBindsOnlyUniqueEnabledModel(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	document := Document{Providers: []Provider{{ID: "provider", Name: "Generated", Kind: "openai", Enabled: false, Models: []Model{{ID: "model", ProviderID: "provider", Slug: "generated-asr", Label: "Generated", Enabled: true, Capabilities: []string{"speech_recognition"}}}}}}
	if _, err := c.Save(ctx, document, 0, "", nil); err != nil {
		t.Fatal(err)
	}
	reference, err := c.ModelReference(ctx, "model")
	if err != nil || reference == nil || reference.Kind != "openai" || reference.Model != "generated-asr" {
		t.Fatal("disabled model hint was erased", err)
	}
	if id, err := c.ResolveModelReference(ctx, *reference); err != nil || id != nil {
		t.Fatal("disabled provider was bound", err)
	}
	document.Providers[0].Enabled = true
	if _, err := c.Save(ctx, document, 1, "", nil); err != nil {
		t.Fatal(err)
	}
	if id, err := c.ResolveModelReference(ctx, *reference); err != nil || id == nil || *id != "model" {
		t.Fatal("unique model did not bind", err)
	}
	document.Providers = append(document.Providers, Provider{ID: "other", Name: "Other", Kind: "openai", Enabled: true, Models: []Model{{ID: "other-model", ProviderID: "other", Slug: "generated-asr", Label: "Generated", Enabled: true, Capabilities: []string{"speech_recognition"}}}})
	if _, err := c.Save(ctx, document, 2, "", nil); err != nil {
		t.Fatal(err)
	}
	if id, err := c.ResolveModelReference(ctx, protocol.ModelReference{Kind: "openai", Model: "generated-asr"}); err != nil || id != nil {
		t.Fatal("ambiguous provider silently selected", err)
	}
}
