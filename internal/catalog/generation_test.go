package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestGenerationReferenceRulesMatchOwnedSourceFunction(t *testing.T) {
	raw, err := os.ReadFile("testdata/generation_rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		SHA   string `json:"source_sha256"`
		Cases []struct {
			Kind, Model string
			Rules       protocol.GenerationReferenceRules
		}
	}
	if json.Unmarshal(raw, &fixture) != nil || len(fixture.Cases) != 20 {
		t.Fatal("rule fixture")
	}
	source, err := os.ReadFile("../../maintenance/reference-python/dsh_core_worker/extracted/apps/model_service/providers/visual_reference_rules.py")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(source)
	if hex.EncodeToString(sum[:]) != fixture.SHA {
		t.Fatal("Source changed; regenerate pure rules")
	}
	for _, row := range fixture.Cases {
		if actual := generationReferenceRules(row.Kind, row.Model); actual != row.Rules {
			t.Fatal(row.Kind, row.Model, actual, row.Rules)
		}
	}
}
func TestGenerationPlanningMetadataIsScopedEnabledAndCredentialFree(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	secret := "private-not-for-planning"
	doc := Document{Providers: []Provider{{ID: "image", Name: "Image", Kind: "openai", Enabled: true, Models: []Model{{ID: "picture", Slug: "doubao-seedream-4-5-251128", Enabled: true, Capabilities: []string{"image_generation"}}}}}}
	if _, err := c.Save(ctx, doc, 0, "PROVIDER_image", &secret); err != nil {
		t.Fatal(err)
	}
	q := protocol.GenerationModelRequest{ModelID: "picture", Kind: "image"}
	result, err := c.GenerationModel(ctx, q)
	if err != nil || result.ProviderID != "image" || result.ProviderKind != "openai" || result.ModelSlug != doc.Providers[0].Models[0].Slug || result.TemporaryUploadConfigured {
		t.Fatal(result, err)
	}
	raw, _ := json.Marshal(result)
	var fields map[string]any
	json.Unmarshal(raw, &fields)
	if len(fields) != 7 {
		t.Fatal("unexpected planning fields", len(fields))
	}
	if _, err = c.GenerationModel(ctx, protocol.GenerationModelRequest{ModelID: "picture", Kind: "video"}); err == nil {
		t.Fatal("capability mismatch accepted")
	}
	if _, err = c.GenerationModel(ctx, protocol.GenerationModelRequest{ModelID: "picture", Kind: "audio"}); err == nil {
		t.Fatal("unimplemented audio accepted")
	}
	if other := fixture(t); other.Store != nil {
		if _, err = other.GenerationModel(ctx, q); err == nil {
			t.Fatal("foreign catalog model accepted")
		}
	}
	cfg, err := c.Store.Config(ctx, "settings", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Store.SaveConfigs(ctx, "settings", cfg.Revision, map[string]json.RawMessage{"settings": json.RawMessage(`{"temporary_upload_url":"https://temporary.example.invalid"}`)}); err != nil {
		t.Fatal(err)
	}
	if result, err = c.GenerationModel(ctx, q); err != nil || result.TemporaryUploadConfigured {
		t.Fatal(result, err)
	}
	doc.Providers[0].Models[0].Enabled = false
	if _, err = c.Save(ctx, doc, 1, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = c.GenerationModel(ctx, q); err == nil {
		t.Fatal("disabled model accepted")
	}
}

func TestGenerationOptionsOnlyJoinEnabledOwnedSupportedModels(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	doc := Document{Providers: []Provider{{ID: "images", Name: "Image source", Kind: "openai", Icon: "worldline", Enabled: true, Models: []Model{
		{ID: "image", Slug: "doubao-seedream-4-5-251128", Icon: "autodl", Enabled: true, Capabilities: []string{"image_generation"}},
		{ID: "unsupported", Slug: "unknown-image-model", Enabled: true, Capabilities: []string{"image_generation"}},
	}}, {ID: "workflow", Name: "Workflow source", Kind: "openai", Icon: "zealman", Enabled: true, Models: []Model{{ID: "video", Slug: "minimax_h3_zm_titim", Label: "Current workflow", Description: "Owned description", Enabled: true, Capabilities: []string{"video_generation"}}}}}}
	if _, err := c.Save(ctx, doc, 0, "", nil); err != nil {
		t.Fatal(err)
	}
	options, err := c.GenerationOptions(ctx)
	if err != nil || len(options.Models) != 3 || options.Models[0].ID != "image" || len(options.Models[0].Sizes) != 5 || options.Models[2].Label != "Current workflow" || options.Models[2].Description != "Owned description" || options.Models[0].Icon != "autodl" || options.Models[2].Icon != "zealman" {
		t.Fatal(options, err)
	}
	if _, err = c.GenerationModel(ctx, protocol.GenerationModelRequest{ModelID: "unsupported", Kind: "image"}); err != nil {
		t.Fatal("new compatible model could not be selected", err)
	}
	doc.Providers[1].Models[0].Enabled = false
	if _, err := c.Save(ctx, doc, 1, "", nil); err != nil {
		t.Fatal(err)
	}
	options, err = c.GenerationOptions(ctx)
	if err != nil || len(options.Models) != 2 {
		t.Fatal(options, err)
	}
	other, err := fixture(t).GenerationOptions(ctx)
	if err != nil || len(other.Models) != 0 {
		t.Fatal("foreign options crossed catalog", err)
	}
}
