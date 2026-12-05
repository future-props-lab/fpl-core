package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/secrets"
)

const legacyOwner = "11111111-1111-4111-8111-111111111111"
const legacyOther = "22222222-2222-4222-8222-222222222222"
const legacyProviderID = "12345678-abcd-4123-8123-123456789abc"
const legacyModelID = "33333333-3333-4333-8333-333333333333"
const legacySupplierID = "44444444-4444-4444-8444-444444444444"
const legacyDateValue = "2026-12-01 12:13:14.123456"

func legacyRaw(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func legacyTestCiphers(t *testing.T) (*secrets.Cipher, *secrets.Cipher) {
	t.Helper()
	source, err := secrets.DecodeKey("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	target, err := secrets.DecodeKey("Hx4dHBsaGRgXFhUUExIREA8ODQwLCgkIBwYFBAMCAQA=")
	if err != nil {
		t.Fatal(err)
	}
	return source, target
}
func legacyFixtureWire(t *testing.T) legacySnapshotWire {
	t.Helper()
	source, _ := legacyTestCiphers(t)
	cipher, err := source.Encrypt("合成凭据-secret")
	if err != nil {
		t.Fatal(err)
	}
	row := func(id, owner string) legacyCatalogRow {
		return legacyCatalogRow{ID: id, Owner: owner, Origin: "user", Order: 9007199254740993, CreatedAt: legacyDateValue, UpdatedAt: legacyDateValue}
	}
	return legacySnapshotWire{FormatVersion: 1, Source: LegacySourceEvidence{ManifestSHA256: strings.Repeat("a", 64), DatabaseSHA256: strings.Repeat("b", 64), IdentitySHA256: strings.Repeat("c", 64), SourceRevision: LegacyModelsSourceRevision, Service: "models", SchemaVersion: 22}, Ledger: LegacyModelsLedger(), Columns: LegacyModelsColumns(), Accounts: []string{legacyOwner, legacyOther},
		Suppliers: []json.RawMessage{legacyRaw(t, legacySupplier{legacyCatalogRow: row(legacySupplierID, legacyOwner), Name: "中文分组"})},
		Providers: []json.RawMessage{legacyRaw(t, legacyProvider{legacyCatalogRow: row(legacyProviderID, legacyOwner), Name: "原连接", SupplierID: pointer(legacySupplierID), Kind: "openai", BaseURL: "https://synthetic.invalid/v1", Ciphertext: cipher, Enabled: false}), legacyRaw(t, legacyProvider{legacyCatalogRow: row("55555555-5555-4555-8555-555555555555", legacyOther), Name: "其他账号", Kind: "openai", BaseURL: "https://other.invalid/v1", Ciphertext: "unselected-bad-ciphertext", Enabled: true})},
		Entries:   []json.RawMessage{legacyRaw(t, legacyEntry{legacyCatalogRow: row(legacyModelID, legacyOwner), ProviderID: legacyProviderID, Slug: "original-model", Label: "中文模型", Description: "原描述", Capabilities: []string{"chat"}, Categories: []string{"text_generation"}, Enabled: false})},
		States:    []json.RawMessage{legacyRaw(t, legacyCatalogState{Owner: legacyOwner, Revision: 9007199254740993, UpdatedAt: legacyDateValue})},
		Defaults:  []json.RawMessage{legacyRaw(t, legacyDefaults{Owner: legacyOwner, Models: map[string]string{"chat": legacyModelID}, Revision: 9007199254740994, CreatedAt: legacyDateValue, UpdatedAt: legacyDateValue})},
	}
}
func legacyPlanFixture(t *testing.T) (SourceSnapshot, *LegacyImportPlan) {
	t.Helper()
	wire := legacyFixtureWire(t)
	snapshot, err := DecodeLegacySnapshot(legacyRaw(t, wire))
	if err != nil {
		t.Fatal(err)
	}
	source, target := legacyTestCiphers(t)
	plan, err := PlanLegacyImport(context.Background(), snapshot, legacyOwner, source, target)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot, plan
}

func TestLegacyImportPreservesSourceIDsDefaultsDisabledAndExactNumbers(t *testing.T) {
	_, plan := legacyPlanFixture(t)
	doc, err := plan.Document()
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Providers) != 1 || doc.Providers[0].ID != legacyProviderID || doc.Providers[0].Enabled || doc.Providers[0].Models[0].ID != legacyModelID || doc.Providers[0].Models[0].Enabled || doc.Defaults["chat"] != legacyModelID {
		t.Fatal("source identities/default/disabled state changed")
	}
	if doc.Providers[0].BaseURL != "https://synthetic.invalid/v1" || doc.Providers[0].Models[0].Label != "中文模型" || string(doc.Providers[0].extra["sort_order"]) != "9007199254740993" {
		t.Fatal("protocol/Unicode/dynamic integer changed")
	}
	if plan.Summary().CatalogRevision != 9007199254740993 || plan.Summary().ExcludedProviders != 1 {
		t.Fatal("revision rounded or foreign rows included")
	}
	var frozen legacyImportPayload
	if err := json.Unmarshal(plan.payload, &frozen); err != nil {
		t.Fatal(err)
	}
	_, target := legacyTestCiphers(t)
	credentials := 0
	for _, config := range frozen.Configs {
		if config.ID == "defaults" && config.Revision != 9007199254740994 {
			t.Fatal("source defaults revision changed")
		}
		if strings.HasPrefix(config.ID, "credential:") {
			credentials++
			var encrypted string
			if json.Unmarshal(config.Value, &encrypted) != nil {
				t.Fatal("credential encoding")
			}
			plain, err := target.Decrypt(encrypted)
			if err != nil || plain != "合成凭据-secret" {
				t.Fatal("target key round trip", err)
			}
		}
	}
	if credentials != 1 || strings.Contains(string(plan.payload), "合成凭据-secret") || strings.Contains(string(plan.payload), "unselected-bad-ciphertext") || strings.Contains(string(plan.payload), "其他账号") {
		t.Fatal("credential/foreign account leaked")
	}
	doc.Providers[0].Name = "mutated"
	doc.Defaults["chat"] = "changed"
	again, _ := plan.Document()
	if again.Providers[0].Name != "原连接" || again.Defaults["chat"] != legacyModelID {
		t.Fatal("plan exposed mutable state")
	}
}

func TestLegacyImportStrictSnapshotAndCrossAccountBoundaries(t *testing.T) {
	for _, scenario := range []string{"ledger-checksum", "ledger-version", "ledger-missing", "columns", "unknown-top", "unknown-row", "null-enabled", "missing-field", "foreign-supplier", "foreign-model", "foreign-default", "duplicate-row", "unknown-account", "dynamic-overflow", "native-jobs"} {
		t.Run(scenario, func(t *testing.T) {
			wire := legacyFixtureWire(t)
			raw := legacyRaw(t, wire)
			switch scenario {
			case "ledger-checksum":
				wire.Ledger[0].Checksum = strings.Repeat("0", 64)
			case "ledger-version":
				wire.Source.SchemaVersion = 21
			case "ledger-missing":
				wire.Ledger = wire.Ledger[1:]
			case "columns":
				wire.Columns["model_providers"] = append(wire.Columns["model_providers"], "unproven_parameters")
			case "foreign-supplier":
				var row legacySupplier
				json.Unmarshal(wire.Suppliers[0], &row)
				row.Owner = legacyOther
				wire.Suppliers[0] = legacyRaw(t, row)
			case "foreign-model":
				var row legacyEntry
				json.Unmarshal(wire.Entries[0], &row)
				row.Owner = legacyOther
				wire.Entries[0] = legacyRaw(t, row)
			case "foreign-default":
				var row legacyDefaults
				json.Unmarshal(wire.Defaults[0], &row)
				row.Owner = legacyOther
				wire.Defaults[0] = legacyRaw(t, row)
			case "duplicate-row":
				wire.Providers = append(wire.Providers, wire.Providers[0])
			case "unknown-account":
				wire.Accounts = wire.Accounts[:1]
			case "unknown-row":
				var row map[string]json.RawMessage
				json.Unmarshal(wire.Providers[0], &row)
				row["future_option"] = json.RawMessage(`9007199254740993`)
				wire.Providers[0] = legacyRaw(t, row)
			case "missing-field":
				var row map[string]json.RawMessage
				json.Unmarshal(wire.Providers[0], &row)
				delete(row, "enabled")
				wire.Providers[0] = legacyRaw(t, row)
			case "null-enabled":
				var row map[string]json.RawMessage
				json.Unmarshal(wire.Providers[0], &row)
				row["enabled"] = json.RawMessage(`null`)
				wire.Providers[0] = legacyRaw(t, row)
			case "dynamic-overflow":
				wire.States[0] = json.RawMessage(strings.Replace(string(wire.States[0]), "9007199254740993", "9223372036854775808", 1))
			}
			raw = legacyRaw(t, wire)
			if scenario == "unknown-top" || scenario == "native-jobs" {
				var object map[string]json.RawMessage
				json.Unmarshal(raw, &object)
				key := "future"
				if scenario == "native-jobs" {
					key = "model_native_jobs"
				}
				object[key] = json.RawMessage(`[{"status":"unknown","execution_protocol":2}]`)
				raw = legacyRaw(t, object)
			}
			if _, err := DecodeLegacySnapshot(raw); err == nil {
				t.Fatal("invalid or unowned source accepted")
			}
		})
	}
	wire := legacyFixtureWire(t)
	raw := legacyRaw(t, wire)
	raw = []byte(strings.Replace(string(raw), `"enabled":false`, `"enabled":true,"enabled":false`, 1))
	if _, err := DecodeLegacySnapshot(raw); err == nil {
		t.Fatal("duplicate key accepted")
	}
}

type legacyBadDecryptor struct{}

func (legacyBadDecryptor) Decrypt(string) (string, error) {
	return "", fmt.Errorf("never-print-synthetic-key-or-ciphertext")
}
func TestLegacyImportWrongKeysAndErrorsNeverProducePlan(t *testing.T) {
	wire := legacyFixtureWire(t)
	snapshot, err := DecodeLegacySnapshot(legacyRaw(t, wire))
	if err != nil {
		t.Fatal(err)
	}
	source, target := legacyTestCiphers(t)
	for _, test := range []struct {
		source LegacyDecrypter
		target *secrets.Cipher
	}{{target, target}, {legacyBadDecryptor{}, target}, {source, nil}, {source, new(secrets.Cipher)}} {
		plan, err := PlanLegacyImport(context.Background(), snapshot, legacyOwner, test.source, test.target)
		if err == nil || plan != nil || strings.Contains(err.Error(), "never-print") || strings.Contains(err.Error(), "合成凭据") {
			t.Fatal("bad cipher accepted or error leaked")
		}
	}
	var provider legacyProvider
	json.Unmarshal(wire.Providers[0], &provider)
	provider.Ciphertext = "damaged-source-token"
	wire.Providers[0] = legacyRaw(t, provider)
	snapshot, err = DecodeLegacySnapshot(legacyRaw(t, wire))
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := PlanLegacyImport(context.Background(), snapshot, legacyOwner, source, target); err == nil || plan != nil {
		t.Fatal("corrupt token accepted")
	}
}

func TestLegacyImportPrivateFreezeAndNoPublicCredentialSerialization(t *testing.T) {
	snapshot, plan := legacyPlanFixture(t)
	if _, err := json.Marshal(snapshot); err == nil {
		t.Fatal("private source serialized")
	}
	for _, value := range []string{fmt.Sprint(snapshot), fmt.Sprintf("%#v", snapshot), fmt.Sprint(plan), fmt.Sprintf("%#v", plan)} {
		if strings.Contains(value, "ciphertext") || strings.Contains(value, "原连接") {
			t.Fatal("formatting exposed private data")
		}
	}
	public, err := json.Marshal(plan)
	if err != nil || strings.Contains(string(public), "原连接") || strings.Contains(string(public), legacyOwner) {
		t.Fatal("public summary exposed catalog")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	path := filepath.Join(root, "plan.json")
	if err := plan.WritePrivate(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private plan permissions", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || legacyHash(data) != plan.Summary().PlanSHA256 {
		t.Fatal("frozen digest", err)
	}
	if err := plan.WritePrivate(context.Background(), path); err == nil {
		t.Fatal("existing plan overwritten")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := plan.WritePrivate(ctx, filepath.Join(root, "cancelled.json")); err == nil {
		t.Fatal("cancelled plan published")
	}
	if _, err := os.Stat(filepath.Join(root, "cancelled.json")); !os.IsNotExist(err) {
		t.Fatal("cancelled output exists")
	}
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			for range 10 {
				_, _ = plan.Document()
				_ = plan.Summary()
			}
		})
	}
	group.Wait()
}

func TestLegacyCanonicalProviderIDCanReadEditAndSave(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	doc := Document{Providers: []Provider{{ID: legacyProviderID, Name: "原连接", Kind: "openai", BaseURL: "https://synthetic.invalid/v1", Enabled: true, Models: []Model{{ID: legacyModelID, ProviderID: legacyProviderID, Slug: "old-model", Enabled: true, Capabilities: []string{"chat"}, Categories: []string{"text_generation"}}}}}, Suppliers: []Supplier{}, Defaults: map[string]string{"chat": legacyModelID}}
	// Seed an old catalog as imported state, then exercise the ordinary edit path.
	if _, err := c.Store.SaveConfig(ctx, "catalog", legacyRaw(t, doc), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Mutate(ctx, "provider", "update", legacyProviderID, "", Mutation{Expected: pointer[int64](1), Name: pointer("改名连接")}); err != nil {
		t.Fatal("legacy provider cannot edit", err)
	}
	if _, err := c.Mutate(ctx, "model", "update", legacyModelID, legacyProviderID, Mutation{Expected: pointer[int64](2), Slug: pointer("old-model"), Label: pointer("改名模型"), Capabilities: pointer([]string{"chat"})}); err != nil {
		t.Fatal("legacy model cannot edit", err)
	}
	saved, rev, err := c.Saved(ctx)
	if err != nil || rev != 3 || saved.Providers[0].ID != legacyProviderID || saved.Providers[0].Models[0].ID != legacyModelID || saved.Defaults["chat"] != legacyModelID {
		t.Fatal("edit changed historical identifiers", err)
	}
	for _, id := range []string{"123", "1abc", strings.ToUpper(legacyProviderID), strings.ReplaceAll(legacyProviderID, "-", ""), "{" + legacyProviderID + "}", "urn:uuid:" + legacyProviderID, legacyProviderID + "/child", "../unsafe"} {
		copy := doc
		copy.Providers = append([]Provider(nil), doc.Providers...)
		copy.Providers[0].ID = id
		if _, err := c.Save(ctx, copy, rev, "", nil); err == nil {
			t.Fatal("new unsafe or noncanonical ID accepted", id)
		}
	}
	for _, id := range []string{"p-existing", "Existing_1", legacyProviderID} {
		copy := doc
		copy.Providers = append([]Provider(nil), doc.Providers...)
		copy.Providers[0].ID = id
		view, err := c.Save(ctx, copy, rev, "", nil)
		if err != nil {
			t.Fatal("existing safe ID stopped working", err)
		}
		rev = view.Revision
	}
}
