package catalog

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// Synthetic outputs from AST-extracted original supplier_out, _provider_out,
// _model_out and _default_categories. No old service or model is started.
// Source revision: ef9839797833729c62b7e01eadba1ae323ec03dd.
const legacySourceRuleVector = `{"suppliers":[{"id":"44444444-4444-4444-8444-444444444444","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"role_template","template_key":null,"sort_order":9007199254740993,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","name":"中文分组"}],"providers":[{"id":"12345678-abcd-4123-8123-123456789abc","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"user","template_key":null,"sort_order":9007199254740993,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","name":"原连接","supplier_id":"44444444-4444-4444-8444-444444444444","kind":"openai","base_url":"https://synthetic.invalid/v1","api_key_ciphertext":"","enabled":false},{"id":"22345678-abcd-4123-8123-123456789abc","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"role_template","template_key":null,"sort_order":-7,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","name":"较早连接","supplier_id":"44444444-4444-4444-8444-444444444444","kind":"openai","base_url":"https://synthetic.invalid/v1","api_key_ciphertext":"","enabled":true},{"id":"32345678-abcd-4123-8123-123456789abc","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"user","template_key":null,"sort_order":9007199254740992,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","name":"中间连接","supplier_id":"44444444-4444-4444-8444-444444444444","kind":"openai","base_url":"https://synthetic.invalid/v1","api_key_ciphertext":"","enabled":true}],"entries":[{"id":"60333333-3333-4333-8333-333333333333","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"role_template","template_key":null,"sort_order":9007199254740993,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","provider_id":"12345678-abcd-4123-8123-123456789abc","slug":"模型-0-0","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":true},{"id":"61333333-3333-4333-8333-333333333333","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"user","template_key":null,"sort_order":9007199254740992,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","provider_id":"12345678-abcd-4123-8123-123456789abc","slug":"模型-0-1","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":false},{"id":"70333333-3333-4333-8333-333333333333","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"role_template","template_key":null,"sort_order":9007199254740993,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","provider_id":"22345678-abcd-4123-8123-123456789abc","slug":"模型-1-0","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":true},{"id":"71333333-3333-4333-8333-333333333333","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"user","template_key":null,"sort_order":9007199254740992,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","provider_id":"22345678-abcd-4123-8123-123456789abc","slug":"模型-1-1","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":false},{"id":"80333333-3333-4333-8333-333333333333","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"role_template","template_key":null,"sort_order":9007199254740993,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","provider_id":"32345678-abcd-4123-8123-123456789abc","slug":"模型-2-0","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":true},{"id":"81333333-3333-4333-8333-333333333333","owner_user_id":"11111111-1111-4111-8111-111111111111","origin":"user","template_key":null,"sort_order":9007199254740992,"created_at":"2026-12-01 12:13:14.123456","updated_at":"2026-12-01 12:13:14.123456","provider_id":"32345678-abcd-4123-8123-123456789abc","slug":"模型-2-1","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":false}],"expected":{"suppliers":[{"id":"44444444-4444-4444-8444-444444444444","name":"中文分组","origin":"role_template","template_key":null,"managed_fields":["name"]}],"providers":[{"id":"22345678-abcd-4123-8123-123456789abc","supplier_id":"44444444-4444-4444-8444-444444444444","name":"较早连接","origin":"role_template","template_key":null,"managed_fields":["name","kind","base_url","api_key","supplier_id"],"kind":"openai","base_url":"https://synthetic.invalid/v1","enabled":true,"models":[{"id":"71333333-3333-4333-8333-333333333333","provider_id":"22345678-abcd-4123-8123-123456789abc","origin":"user","template_key":null,"managed_fields":[],"slug":"模型-1-1","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":false},{"id":"70333333-3333-4333-8333-333333333333","provider_id":"22345678-abcd-4123-8123-123456789abc","origin":"role_template","template_key":null,"managed_fields":["slug","label","description","capabilities","categories"],"slug":"模型-1-0","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":true}]},{"id":"32345678-abcd-4123-8123-123456789abc","supplier_id":"44444444-4444-4444-8444-444444444444","name":"中间连接","origin":"user","template_key":null,"managed_fields":[],"kind":"openai","base_url":"https://synthetic.invalid/v1","enabled":true,"models":[{"id":"81333333-3333-4333-8333-333333333333","provider_id":"32345678-abcd-4123-8123-123456789abc","origin":"user","template_key":null,"managed_fields":[],"slug":"模型-2-1","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":false},{"id":"80333333-3333-4333-8333-333333333333","provider_id":"32345678-abcd-4123-8123-123456789abc","origin":"role_template","template_key":null,"managed_fields":["slug","label","description","capabilities","categories"],"slug":"模型-2-0","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":true}]},{"id":"12345678-abcd-4123-8123-123456789abc","supplier_id":"44444444-4444-4444-8444-444444444444","name":"原连接","origin":"user","template_key":null,"managed_fields":[],"kind":"openai","base_url":"https://synthetic.invalid/v1","enabled":false,"models":[{"id":"61333333-3333-4333-8333-333333333333","provider_id":"12345678-abcd-4123-8123-123456789abc","origin":"user","template_key":null,"managed_fields":[],"slug":"模型-0-1","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":false},{"id":"60333333-3333-4333-8333-333333333333","provider_id":"12345678-abcd-4123-8123-123456789abc","origin":"role_template","template_key":null,"managed_fields":["slug","label","description","capabilities","categories"],"slug":"模型-0-0","label":"中文模型","description":"保留描述","capabilities":["chat","vision"],"categories":["text_generation"],"enabled":true}]}]}}`

func TestLegacyImportMatchesOriginalCatalogPureProjection(t *testing.T) {
	var fixture struct {
		Suppliers []json.RawMessage `json:"suppliers"`
		Providers []json.RawMessage `json:"providers"`
		Entries   []json.RawMessage `json:"entries"`
		Expected  map[string]any    `json:"expected"`
	}
	if err := json.Unmarshal([]byte(legacySourceRuleVector), &fixture); err != nil {
		t.Fatal(err)
	}
	wire := legacyFixtureWire(t)
	wire.Suppliers = fixture.Suppliers
	wire.Providers = fixture.Providers
	wire.Entries = fixture.Entries
	wire.Defaults = []json.RawMessage{}
	snapshot, err := DecodeLegacySnapshot(legacyRaw(t, wire))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanLegacyImport(context.Background(), snapshot, legacyOwner, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	document, err := plan.Document()
	if err != nil {
		t.Fatal(err)
	}
	var actual map[string]any
	if err := json.Unmarshal(legacyRaw(t, document), &actual); err != nil {
		t.Fatal(err)
	}
	var compare func(any, any)
	compare = func(expected, got any) {
		switch e := expected.(type) {
		case map[string]any:
			g, ok := got.(map[string]any)
			if !ok {
				t.Fatal("projection object missing")
			}
			for key, value := range e {
				compare(value, g[key])
			}
		case []any:
			g, ok := got.([]any)
			if !ok || len(g) != len(e) {
				t.Fatal("projection order/count differs")
			}
			for i, value := range e {
				compare(value, g[i])
			}
		default:
			if !reflect.DeepEqual(expected, got) {
				t.Fatal("source pure projection differs", expected, got)
			}
		}
	}
	compare(fixture.Expected, actual)
}
