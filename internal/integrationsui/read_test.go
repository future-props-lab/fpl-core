package integrationsui

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"testing"
)

type alternateRepository struct{ rows Records }

func (r *alternateRepository) IntegrationRecords(context.Context, string) (Records, error) {
	return r.rows, nil
}
func (r *alternateRepository) IntegrationValidationAttempts(context.Context, int) (protocol.ValidationAttempts, error) {
	return protocol.ValidationAttempts{Items: []protocol.ValidationAttempt{}}, nil
}
func TestCatalogProjectionDoesNotMutateReplaceableRepository(t *testing.T) {
	var item map[string]any
	if err := json.Unmarshal([]byte(`{"id":"tool","name":"Test","description":"","method":"GET","url":"https://example.invalid","auth_kind":"none","auth_header_name":"","has_secret":false,"secret_hint":"","parameters_schema":{},"query_template":{},"body_template":null,"tags":[],"enabled":true,"sensitive_result":true,"status":"failed","status_message":"PRIVATE","last_checked_at":null,"revision":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`), &item); err != nil {
		t.Fatal(err)
	}
	r := &alternateRepository{Records{Items: []map[string]any{item}, Recent: []map[string]any{}}}
	if _, err := (Service{Repository: r}).Catalog(context.Background(), "tool-apis"); err != nil {
		t.Fatal(err)
	}
	if item["status_message"] != "PRIVATE" || r.rows.Items[0]["status_message"] != "PRIVATE" {
		t.Fatal("projection changed source state")
	}
}
