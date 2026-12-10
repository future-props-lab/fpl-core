package catalog

import (
	"context"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestLocalDefinitionResolutionDoesNotBorrowDefaultOrSupplierCredential(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	doc := Document{Providers: []Provider{{ID: "qwen", Name: "Qwen", Kind: "local_qwen_tts", Enabled: true, Models: []Model{{ID: "qwen-small", Slug: "qwen3-tts-0.6b-base", Enabled: true, Capabilities: []string{"speech_synthesis"}}}}, {ID: "zonos", Name: "Zonos", Kind: "local_zonos_tts", Enabled: true, Models: []Model{{ID: "zonos-mini", Slug: "zonos3-mini", Enabled: true, Capabilities: []string{"speech_synthesis"}}}}}, Defaults: map[string]string{"speech_synthesis": "qwen-small"}}
	if _, err := c.Save(ctx, doc, 0, "", nil); err != nil {
		t.Fatal(err)
	}
	for _, connection := range []string{"", "qwen", "zonos"} {
		q := protocol.Execution{Kind: "local", Capability: "speech_synthesis", Model: "zonos3-mini", ConnectionID: connection}
		if _, err := c.Resolve(ctx, &q); err == nil {
			t.Fatal("retired local model admitted", connection)
		}
	}
	view, err := c.View(ctx)
	if err != nil || len(view.Defaults) != 0 {
		t.Fatal("retired default remained active", err)
	}
	for _, p := range view.Providers {
		if p.Enabled {
			t.Fatal("retired provider active")
		}
	}
}
