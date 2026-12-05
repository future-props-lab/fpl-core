package catalog

import (
	"context"
	"testing"

	"github.com/future-props-lab/fpl-core/protocol"
)

func TestLocalDefinitionResolutionDoesNotBorrowDefaultOrSupplierCredential(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	doc := Document{Providers: []Provider{{ID: "qwen", Name: "Qwen", Kind: "local_qwen_tts", Enabled: true, Models: []Model{{ID: "qwen-small", Slug: "qwen3-tts-0.6b-base", Enabled: true, Capabilities: []string{"speech_synthesis"}}}}, {ID: "zonos", Name: "Zonos", Kind: "local_zonos_tts", Enabled: true, Models: []Model{{ID: "zonos-mini", Slug: "zonos3-mini", Enabled: true, Capabilities: []string{"speech_synthesis"}}}}}, Defaults: map[string]string{"speech_synthesis": "qwen-small"}}
	if _, err := c.Save(ctx, doc, 0, "", nil); err != nil {
		t.Fatal(err)
	}
	q := protocol.Execution{Kind: "local", Capability: "speech_synthesis", Model: "zonos3-mini"}
	connection, err := c.Resolve(ctx, &q)
	if err != nil || connection.ID != "zonos" || connection.Kind != "local_zonos_tts" || connection.CredentialRef != "" || q.Model != "zonos3-mini" {
		t.Fatal(connection, q, err)
	}
	q.ConnectionID = "qwen"
	q.Model = "qwen3-tts-0.6b-base"
	if connection, err = c.Resolve(ctx, &q); err != nil || connection.CredentialRef != "" {
		t.Fatal(connection, err)
	}
	q.ConnectionID = ""
	q.Model = "missing-definition"
	if _, err = c.Resolve(ctx, &q); err == nil {
		t.Fatal("missing definition fell back to another model")
	}
	doc.Providers[1].Enabled = false
	if _, err = c.Save(ctx, doc, 1, "", nil); err != nil {
		t.Fatal(err)
	}
	q.ConnectionID = ""
	q.Model = "zonos3-mini"
	if _, err = c.Resolve(ctx, &q); err == nil {
		t.Fatal("disabled definition fell back to another model")
	}
	doc.Providers[1].Enabled = true
	duplicate := doc.Providers[1]
	duplicate.ID = "another-zonos"
	duplicate.Models = []Model{{ID: "another-mini", Slug: "zonos3-mini", Enabled: true, Capabilities: []string{"speech_synthesis"}}}
	doc.Providers = append(doc.Providers, duplicate)
	if _, err = c.Save(ctx, doc, 2, "", nil); err != nil {
		t.Fatal(err)
	}
	q.ConnectionID = ""
	if _, err = c.Resolve(ctx, &q); err == nil {
		t.Fatal("ambiguous definition selected arbitrarily")
	}
	if q.ConnectionID != "" {
		t.Fatal("failed resolution mutated a retry into an explicit selection")
	}
	if _, err = c.Resolve(ctx, &q); err == nil {
		t.Fatal("same ambiguous request bypassed the guard on retry")
	}

}
