package catalog

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestStandardRetirementPreservesOriginalConfigAndCredentials(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	original := json.RawMessage(`{"providers":[{"id":"legacy","name":"Old","kind":"local_qwen_tts","enabled":true,"models":[{"id":"old-model","slug":"qwen3-tts-0.6b-base","enabled":true,"capabilities":["speech_synthesis"]}]}],"default_model_ids":{"speech_synthesis":"old-model"},"future":{"exact":9007199254740993}}`)
	if e := c.Store.SaveConfigs(ctx, "catalog", 0, map[string]json.RawMessage{"catalog": original, "connections": json.RawMessage(`[{"id":"legacy","kind":"local_qwen_tts","enabled":true}]`), "defaults": json.RawMessage(`{"speech_synthesis":{"kind":"local","connection_id":"legacy","model":"qwen3-tts-0.6b-base"}}`), "credential:retained": json.RawMessage(`"opaque-ciphertext"`)}); e != nil {
		t.Fatal(e)
	}
	if e := c.ArchiveStandardRetirement(ctx); e != nil {
		t.Fatal(e)
	}
	catalog, _ := c.Store.Config(ctx, "catalog", nil)
	if string(catalog.Value) != string(original) {
		t.Fatal("original catalog rewritten")
	}
	routes, _ := c.Store.Config(ctx, "connections", nil)
	defaults, _ := c.Store.Config(ctx, "defaults", nil)
	secret, _ := c.Store.Config(ctx, "credential:retained", nil)
	if string(routes.Value) != "[]" || string(defaults.Value) != "{}" || !strings.Contains(string(secret.Value), "opaque") {
		t.Fatal("routing or preservation changed")
	}
	view, e := c.View(ctx)
	if e != nil || view.Providers[0].Enabled || view.Providers[0].Models[0].Availability != "retired" || len(view.Defaults) != 0 {
		t.Fatal("retired projection active", e)
	}
	r := protocol.Execution{ConnectionID: "legacy", Model: "qwen3-tts-0.6b-base", Capability: "speech_synthesis"}
	if _, e = c.Resolve(ctx, &r); e == nil {
		t.Fatal("legacy admission allowed")
	}
	if e = c.ArchiveStandardRetirement(ctx); e != nil {
		t.Fatal("retirement not idempotent", e)
	}
}
