package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func configurationFixture(t *testing.T) (*Store, integrations.Configuration, *secrets.Cipher) {
	t.Helper()
	root := integrationRoot(t)
	s, err := Create(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, integrations.Configuration{Repository: s, Cipher: cipher}, cipher
}
func resultID(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.ID == "" {
		t.Fatal(string(raw), err)
	}
	return out.ID
}
func TestToolConfigurationEncryptsPreservesClearsAndCASProtectsCredentials(t *testing.T) {
	s, c, cipher := configurationFixture(t)
	ctx := context.Background()
	out, err := c.Mutate(ctx, "tool-apis", "create", "", json.RawMessage(`{"name":"Owned","url":"http://127.0.0.1:1/unused","auth_kind":"bearer","secret":"synthetic-private-value"}`))
	if err != nil {
		t.Fatal(err)
	}
	id := resultID(t, out)
	if strings.Contains(string(out), "synthetic-private") || !strings.Contains(string(out), `"has_secret":true`) {
		t.Fatal("public credential leak", string(out))
	}
	var encoded string
	if err = s.db.QueryRow("SELECT secret_ciphertext FROM integration_tool_apis WHERE id=?", id).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
	plain, err := cipher.Decrypt(encoded)
	if err != nil || plain != "synthetic-private-value" || encoded == plain {
		t.Fatal("credential encryption failed", err)
	}
	_, err = c.Mutate(ctx, "tool-apis", "update", id, json.RawMessage(`{"name":"Updated","url":"http://127.0.0.1:1/unused","auth_kind":"bearer","expected_revision":0}`))
	if err != nil {
		t.Fatal(err)
	}
	var retained string
	s.db.QueryRow("SELECT secret_ciphertext FROM integration_tool_apis WHERE id=?", id).Scan(&retained)
	if retained != encoded {
		t.Fatal("blank edit erased or replaced credential")
	}
	var wg sync.WaitGroup
	var wins atomic.Int64
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Mutate(ctx, "tool-apis", "update", id, json.RawMessage(`{"name":"Updated","url":"http://127.0.0.1:1/unused","auth_kind":"none","expected_revision":1}`))
			if err == nil {
				wins.Add(1)
			} else {
				var p *fault.Error
				if !errors.As(err, &p) || p.Code != "revision_conflict" {
					t.Errorf("unexpected competing write: %v", err)
				} else if strings.Contains(string(p.Current), "private-value") {
					t.Error("conflict leaked private credential")
				}
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("CAS winners", wins.Load())
	}
	s.db.QueryRow("SELECT secret_ciphertext FROM integration_tool_apis WHERE id=?", id).Scan(&retained)
	if retained != "" {
		t.Fatal("explicit auth none did not clear secret")
	}
	if _, err = c.Mutate(ctx, "tool-apis", "create", "", json.RawMessage(`{"name":"Updated","url":"http://127.0.0.1:1/unused"}`)); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if _, err = c.Mutate(ctx, "tool-apis", "delete", id, json.RawMessage(`{"expected_revision":1}`)); err == nil {
		t.Fatal("stale delete accepted")
	}
	if _, err = c.Mutate(ctx, "tool-apis", "delete", id, json.RawMessage(`{"expected_revision":2}`)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Record(ctx, "tool-apis", id); err == nil {
		t.Fatal("deleted tool visible")
	}
}
func TestMCPConfigurationRetainsEncryptedFieldsAcrossCompatibleEditsAndTransportChanges(t *testing.T) {
	s, c, cipher := configurationFixture(t)
	ctx := context.Background()
	out, err := c.Mutate(ctx, "mcp", "create", "", json.RawMessage(`{"name":"MCP","url":"http://127.0.0.1:1/mcp","headers":{"X-Synthetic":"header-private"},"bearer_token":"bearer-private"}`))
	if err != nil {
		t.Fatal(err)
	}
	id := resultID(t, out)
	if strings.Contains(string(out), "private") {
		t.Fatal("MCP credential leaked", string(out))
	}
	if _, err = s.db.Exec(`INSERT INTO integration_mcp_tools(id,server_id,name,description,input_schema,updated_at) VALUES('retained-tool',?,'prior tool','prior description','{}','2026-01-01 00:00:00')`, id); err != nil {
		t.Fatal(err)
	}
	if tools, err := s.MCPTools(ctx, id); err != nil || len(tools) != 1 {
		t.Fatal("retained tool reads", tools, err)
	}
	out, err = c.Mutate(ctx, "mcp", "update", id, json.RawMessage(`{"name":"MCP","transport":"stdio","command":"never-executed","environment":{"SYNTHETIC":"env-private"},"expected_revision":0}`))
	if err != nil {
		t.Fatal(err)
	}
	if tools, err := s.MCPTools(ctx, id); err != nil || len(tools) != 0 {
		t.Fatal("changed MCP kept stale discovered tools", tools, err)
	}
	var bearer, headers, environment string
	if err = s.db.QueryRow("SELECT bearer_ciphertext,headers_ciphertext,environment_ciphertext FROM integration_mcp_servers WHERE id=?", id).Scan(&bearer, &headers, &environment); err != nil {
		t.Fatal(err)
	}
	if bearer != "" {
		t.Fatal("stdio switch retained incompatible bearer")
	}
	h, err := cipher.Decrypt(headers)
	if err != nil || !strings.Contains(h, "header-private") {
		t.Fatal("compatible headers lost", err)
	}
	e, err := cipher.Decrypt(environment)
	if err != nil || !strings.Contains(e, "env-private") {
		t.Fatal("environment not encrypted", err)
	}
	if strings.Contains(string(out), "env-private") || !strings.Contains(string(out), "SYNTHETIC") {
		t.Fatal("MCP public field projection", string(out))
	}
	_, other, _ := configurationFixture(t)
	if _, err = other.Mutate(ctx, "mcp", "update", id, json.RawMessage(`{"name":"Foreign","url":"http://127.0.0.1:1/mcp","expected_revision":1}`)); err == nil {
		t.Fatal("foreign account updated MCP")
	}
}
