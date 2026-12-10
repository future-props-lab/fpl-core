package catalog

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/modelconfig"
)

func TestModelConfigExchangeOmitsKeysAndRemapsWithoutInheritingTargetSecret(t *testing.T) {
	ctx := context.Background()
	source, target := fixture(t), fixture(t)
	for _, c := range []Catalog{source, target} {
		if _, err := c.Mutate(ctx, "provider", "create", "p-shared", "", Mutation{Expected: pointer[int64](0), Name: pointer("Model config"), Kind: pointer("openai"), APIKey: pointer("synthetic-private-key")}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := source.Mutate(ctx, "model", "create", "original-model", "p-shared", Mutation{Expected: pointer[int64](1), Slug: pointer("example"), Label: pointer("Example"), Enabled: pointer(true), Capabilities: pointer([]string{"chat"}), Categories: pointer([]string{"text_generation"})}); err != nil {
		t.Fatal(err)
	}
	if _, err := source.SetDefaults(ctx, map[string]string{"chat": "original-model"}, pointer[int64](2)); err != nil {
		t.Fatal(err)
	}
	bundle, err := source.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := modelconfig.Encode(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "synthetic-private-key") || strings.Contains(string(raw), "credential_ref") || !bundle.Providers[0].RequiresCredentials {
		t.Fatal("export leaked or mislabelled secret")
	}
	decoded, err := modelconfig.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	result, err := target.Import(ctx, modelconfig.ImportRequest{Expected: pointer[int64](1), Mode: "merge", Document: decoded})
	if err != nil {
		t.Fatal(err)
	}
	newID := result.Mapping.Providers["p-shared"]
	if newID == "" || newID == "p-shared" {
		t.Fatal("import reused source id")
	}
	if secret, err := target.Secret(ctx, credentialReference(newID)); err != nil || secret != "" {
		t.Fatal("import inherited a target key", err)
	}
	if secret, err := target.Secret(ctx, credentialReference("p-shared")); err != nil || secret != "synthetic-private-key" {
		t.Fatal("existing key changed", err)
	}
	if result.Catalog.Defaults["chat"] != result.Mapping.Models["original-model"] {
		t.Fatal("default not remapped")
	}
	before, _ := target.View(ctx)
	if _, err = target.Import(ctx, modelconfig.ImportRequest{Expected: pointer[int64](1), Mode: "replace", Document: decoded}); err == nil {
		t.Fatal("stale overwrite")
	}
	after, _ := target.View(ctx)
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if string(a) != string(b) {
		t.Fatal("stale import partially wrote")
	}
	for _, poison := range []string{strings.Replace(string(raw), `"version": 1`, `"version": 2`, 1), strings.Replace(string(raw), `"format": "fpl-model-config"`, `"format": "fpl-model-config", "format":"fpl-model-config"`, 1), strings.Replace(string(raw), `"providers": [`, `"api_key":"secret", "providers": [`, 1), strings.Replace(string(raw), `https://api.openai.com/v1`, `https://models.invalid/v1?api_key=secret`, 1)} {
		if _, err = modelconfig.Decode([]byte(poison)); err == nil {
			t.Fatal("unsafe or ambiguous exchange accepted")
		}
	}
}
