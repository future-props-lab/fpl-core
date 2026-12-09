package catalog

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func pointer[T any](value T) *T { return &value }
func fixture(t *testing.T) Catalog {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	s, err := taskstore.Initialize(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	cipher, err := secrets.DecodeKey("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	return Catalog{Store: s, Cipher: cipher}
}
func TestCatalogCredentialAndDefaultsCommitAtomically(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	created, err := c.Mutate(ctx, "provider", "create", "", "", Mutation{Expected: pointer[int64](0), Name: pointer("Synthetic provider"), Kind: pointer("openai"), APIKey: pointer("synthetic-not-a-real-key")})
	if err != nil {
		t.Fatal(err)
	}
	p := created["provider"].(ProviderView)
	if !p.HasAPIKey || p.APIKeyHint != "已配置" {
		t.Fatal("missing configured hint")
	}
	view, err := c.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	public, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), "synthetic-not-a-real-key") {
		t.Fatal("plaintext credential exposed")
	}
	stored, err := c.Store.Config(ctx, "credential:"+credentialReference(p.ID), json.RawMessage(`null`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored.Value), "synthetic-not-a-real-key") {
		t.Fatal("plaintext credential persisted")
	}
	before, err := c.Secret(ctx, credentialReference(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	d, revision, err := c.Saved(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(d)
	if _, err := c.Store.SaveConfig(ctx, "catalog", raw, revision); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Save(ctx, d, revision, credentialReference(p.ID), pointer("another-synthetic-key")); err == nil {
		t.Fatal("stale catalog overwrote credentials")
	}
	after, err := c.Secret(ctx, credentialReference(p.ID))
	if err != nil || after != before {
		t.Fatal("failed CAS partially changed key", err)
	}
}
func TestModelValidationAndUnknownStoredFields(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	raw := json.RawMessage(`{"providers":[{"id":"p-example","name":"Example","kind":"openai","base_url":"https://models.invalid/v1","enabled":true,"supplier_id":null,"models":[],"origin":"user","managed_fields":[],"template_key":null,"migration_provenance":{"source":"synthetic"},"private_extension":"never-public"}],"suppliers":[],"default_model_ids":{},"future_setting":{"preserve":true}}`)
	if _, err := c.Store.SaveConfig(ctx, "catalog", raw, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Mutate(ctx, "provider", "update", "p-example", "", Mutation{Expected: pointer[int64](1), Name: pointer("Renamed")}); err != nil {
		t.Fatal(err)
	}
	saved, err := c.Store.Config(ctx, "catalog", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved.Value), "migration_provenance") || !strings.Contains(string(saved.Value), "future_setting") {
		t.Fatal("unknown old settings were lost")
	}
	view, err := c.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	public, _ := json.Marshal(view)
	if strings.Contains(string(public), "private_extension") {
		t.Fatal("unknown private field exposed")
	}
	if _, err := c.Mutate(ctx, "model", "create", "", "p-example", Mutation{Expected: pointer[int64](2), Slug: pointer("invalid"), Capabilities: pointer([]string{"voice"})}); err == nil {
		t.Fatal("incompatible capability accepted")
	}
	if _, err := c.Mutate(ctx, "model", "create", "", "p-example", Mutation{Expected: pointer[int64](2), Slug: pointer("chat"), Label: pointer("Chat"), Capabilities: pointer([]string{"chat"})}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Mutate(ctx, "model", "create", "", "p-example", Mutation{Expected: pointer[int64](3), Slug: pointer("chat")}); err == nil {
		t.Fatal("duplicate model slug accepted")
	}
}
func TestProviderURLPolicy(t *testing.T) {
	for _, u := range []string{"http://remote.invalid/v1", "https://secret@remote.invalid/v1", "file:///private/data"} {
		if _, err := NormalizeURL(u); err == nil {
			t.Fatal("unsafe provider URL accepted", u)
		}
	}
	for _, u := range []string{"http://127.0.0.1:11434/v1", "http://localhost:11434/v1", "https://models.invalid/v1"} {
		if _, err := NormalizeURL(u); err != nil {
			t.Fatal("valid provider URL rejected", u, err)
		}
	}
}
func TestIconRoundTripAndLimit(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	raw := json.RawMessage(`{"providers":[{"id":"p-icon","name":"Icon","kind":"openai","base_url":"https://models.invalid/v1","enabled":true,"supplier_id":null,"models":[],"origin":"user","managed_fields":[],"template_key":null}],"suppliers":[],"default_model_ids":{}}`)
	if _, err := c.Store.SaveConfig(ctx, "catalog", raw, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Mutate(ctx, "provider", "update", "p-icon", "", Mutation{Expected: pointer[int64](1), Icon: pointer("worldline")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Mutate(ctx, "model", "create", "", "p-icon", Mutation{Expected: pointer[int64](2), Slug: pointer("chat"), Label: pointer("Chat"), Capabilities: pointer([]string{"chat"}), Icon: pointer("openai")}); err != nil {
		t.Fatal(err)
	}
	view, err := c.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	provider := view.Providers[0]
	if provider.Icon != "worldline" {
		t.Fatalf("provider icon = %q", provider.Icon)
	}
	if len(provider.Models) != 1 || provider.Models[0].Icon != "openai" {
		t.Fatalf("model icon not saved: %+v", provider.Models)
	}
	modelID := provider.Models[0].ID
	if _, err := c.Mutate(ctx, "model", "update", modelID, "", Mutation{Expected: pointer[int64](3), Slug: pointer("chat"), Capabilities: pointer([]string{"chat"}), Icon: pointer("anthropic")}); err != nil {
		t.Fatal(err)
	}
	view, err = c.View(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if view.Providers[0].Models[0].Icon != "anthropic" {
		t.Fatal("model icon update lost")
	}
	oversized := strings.Repeat("x", maxIconBytes+1)
	if _, err := c.Mutate(ctx, "provider", "update", "p-icon", "", Mutation{Expected: pointer[int64](4), Icon: pointer(oversized)}); err == nil {
		t.Fatal("oversized provider icon accepted")
	}
	if _, err := c.Mutate(ctx, "model", "update", modelID, "", Mutation{Expected: pointer[int64](4), Slug: pointer("chat"), Capabilities: pointer([]string{"chat"}), Icon: pointer(oversized)}); err == nil {
		t.Fatal("oversized model icon accepted")
	}
}
