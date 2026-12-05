package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/integrations/toolapi"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestToolExecutionSnapshotKeepsPrivateFrozenSourceBytes(t *testing.T) {
	s, configuration, cipher := configurationFixture(t)
	ctx := context.Background()
	created, err := configuration.Mutate(ctx, "tool-apis", "create", "", json.RawMessage(`{"name":"Private tool","url":"http://127.0.0.1:1/unused","auth_kind":"bearer","secret":"synthetic-execution-secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	id := resultID(t, created)
	query := `{"object":{"z":9007199254740993,"a":1}}`
	if _, err = s.db.Exec("UPDATE integration_tool_apis SET query_template=? WHERE id=?", query, id); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.LoadExecution(ctx, "tool_api", id, "")
	if err != nil || snapshot.Tool == nil || string(snapshot.Tool.QueryTemplate) != query || snapshot.Revision != 0 || !snapshot.Enabled {
		t.Fatal("private snapshot mismatch", err)
	}
	secret, err := cipher.Decrypt(snapshot.SecretCiphertext)
	if err != nil || secret != "synthetic-execution-secret" || snapshot.SecretCiphertext == secret {
		t.Fatal("credential was not preserved encrypted", err)
	}
	if raw, err := json.Marshal(snapshot); err == nil || len(raw) > 0 {
		t.Fatal("private snapshot serialized")
	}
	request, err := toolapi.Prepare(*snapshot.Tool, secret, json.RawMessage(`{}`))
	if err != nil || !strings.Contains(request.URL, "9007199254740993") {
		t.Fatal("snapshot precision lost", err)
	}
	_, err = configuration.Mutate(ctx, "tool-apis", "update", id, json.RawMessage(`{"name":"Updated","url":"http://127.0.0.1:1/new","auth_kind":"bearer","expected_revision":0}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(snapshot.Tool.QueryTemplate) != query || snapshot.Name != "Private tool" {
		t.Fatal("existing snapshot was mutated by configuration update")
	}
	var conflict *fault.Error
	if err = s.CheckExecution(ctx, snapshot, true); !errors.As(err, &conflict) || conflict.Code != "revision_conflict" {
		t.Fatal("stale snapshot accepted", err)
	}
	if _, err = s.db.Exec("UPDATE integration_tool_apis SET owner_user_id='foreign' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if _, err = s.LoadExecution(ctx, "tool_api", id, ""); !errors.As(err, &conflict) || conflict.Status != 404 {
		t.Fatal("foreign snapshot was read", err)
	}
}

func TestMCPExecutionSnapshotRequiresOwnedCurrentDiscoveredTool(t *testing.T) {
	s, configuration, cipher := configurationFixture(t)
	ctx := context.Background()
	created, err := configuration.Mutate(ctx, "mcp", "create", "", json.RawMessage(`{"name":"Private MCP","transport":"stdio","command":"/bin/cat","arguments":["synthetic-argument"],"environment":{"FPL_SYNTHETIC":"synthetic-execution-secret"},"enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	id := resultID(t, created)
	schema := `{"type":"object","properties":{"id":{"type":"integer","minimum":9007199254740993}}}`
	if _, err = s.db.Exec(`INSERT INTO integration_mcp_tools(id,server_id,name,description,input_schema,updated_at) VALUES('synthetic-tool',?,'owned_tool','Owned',?,'2026-01-01 00:00:00')`, id, schema); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.LoadExecution(ctx, "mcp", id, "owned_tool")
	if err != nil || snapshot.MCP == nil || snapshot.MCP.Command != "/bin/cat" || len(snapshot.MCP.Arguments) != 1 || string(snapshot.ToolSchema) != schema {
		t.Fatal("MCP snapshot mismatch", err)
	}
	private, err := cipher.Decrypt(snapshot.EnvironmentCiphertext)
	if err != nil || !strings.Contains(private, "synthetic-execution-secret") {
		t.Fatal("MCP environment was lost", err)
	}
	if err = s.CheckExecution(ctx, snapshot, false); err != nil {
		t.Fatal("configuration validation cannot inspect disabled MCP", err)
	}
	var problem *fault.Error
	if err = s.CheckExecution(ctx, snapshot, true); !errors.As(err, &problem) || problem.Code != "integration_disabled" {
		t.Fatal("disabled MCP could execute", err)
	}
	if _, err = s.LoadExecution(ctx, "mcp", id, "missing_tool"); !errors.As(err, &problem) || problem.Status != 404 {
		t.Fatal("undiscovered tool accepted", err)
	}
	if _, err = s.LoadExecution(ctx, "unrecognized", id, ""); err == nil {
		t.Fatal("unknown execution kind accepted")
	}
}
