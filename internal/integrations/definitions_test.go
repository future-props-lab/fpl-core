package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type testCipher struct{}

func (testCipher) Encrypt(value string) (string, error) { return "synthetic-sealed:" + value, nil }
func TestToolConfigurationPreservesCredentialIntentAndDoesNoNetworkLookup(t *testing.T) {
	create, err := prepareChange("tool-apis", "create", "", json.RawMessage(`{"name":" Tool ","url":"http://127.0.0.1:1/not-contacted","secret":"synthetic-secret","auth_kind":"bearer","query_template":{"large":9007199254740993}}`), testCipher{})
	if err != nil {
		t.Fatal(err)
	}
	d := create.Tool
	if d.Name != "Tool" || d.SecretCiphertext == nil || !strings.Contains(*d.SecretCiphertext, "synthetic-secret") || d.QueryTemplate["large"] != json.Number("9007199254740993") {
		t.Fatal(d)
	}
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "sealed") {
		t.Fatal("private credential leaked through definition JSON")
	}
	update, err := prepareChange("tool-apis", "update", "old", json.RawMessage(`{"name":"Tool","url":"http://127.0.0.1:1/not-contacted","auth_kind":"bearer","expected_revision":4}`), testCipher{})
	if err != nil || update.Expected != 4 || update.Tool.SecretCiphertext != nil {
		t.Fatal(update, err)
	}
	clear, err := prepareChange("tool-apis", "update", "old", json.RawMessage(`{"name":"Tool","url":"http://127.0.0.1:1/not-contacted","auth_kind":"none","secret":"discarded","expected_revision":4}`), testCipher{})
	if err != nil || clear.Tool.SecretCiphertext == nil || *clear.Tool.SecretCiphertext != "" {
		t.Fatal(clear, err)
	}
}
func TestConfigurationRejectsUnsafeHeadersURLsAndInvalidParameterSchemas(t *testing.T) {
	for _, input := range []string{
		`{"name":"Tool","url":"http://user:password@localhost/"}`,
		`{"name":"Tool","url":"http://169.254.169.254/"}`,
		`{"name":"Tool","url":"http://localhost:0/"}`,
		`{"name":"Tool","url":"http://localhost/","auth_kind":"api_key","auth_header_name":"Host"}`,
		`{"name":"Tool","url":"http://localhost/","parameters_schema":{"type":"array"}}`,
		`{"name":"Tool","url":"http://localhost/","parameters_schema":{"type":"object","required":true}}`,
	} {
		if _, err := prepareChange("tool-apis", "create", "", json.RawMessage(input), testCipher{}); err == nil {
			t.Fatal("accepted", input)
		}
	}
	// Remote JSON Schema references remain opaque settings, matching check_schema;
	// validating this configuration must not fetch or execute that reference.
	if _, err := prepareChange("tool-apis", "create", "", json.RawMessage(`{"name":"Tool","url":"http://localhost/","parameters_schema":{"type":"object","properties":{"x":{"$ref":"https://example.invalid/schema"}}}}`), testCipher{}); err != nil {
		t.Fatal(err)
	}
}
func TestMCPTransportChangesClearOnlyOriginalIncompatibleCredentialKinds(t *testing.T) {
	stdio, err := prepareChange("mcp", "create", "", json.RawMessage(`{"name":"Local","transport":"stdio","command":" synthetic-never-started ","arguments":["--flag"],"bearer_token":"discarded","environment":{"KEY":"synthetic-env"},"headers":{"X-Local":"synthetic-header"}}`), testCipher{})
	if err != nil {
		t.Fatal(err)
	}
	d := stdio.MCP
	if d.Command != "synthetic-never-started" || d.URL != "" || d.BearerCiphertext == nil || *d.BearerCiphertext != "" || d.EnvironmentCiphertext == nil || len(d.EnvironmentKeys) != 1 {
		t.Fatal(d)
	}
	http, err := prepareChange("mcp", "update", "old", json.RawMessage(`{"name":"Remote","url":"http://127.0.0.1:1/mcp","command":"discarded","environment":{"NOT-VALID":"discarded"},"expected_revision":5}`), testCipher{})
	if err != nil {
		t.Fatal(err)
	}
	d = http.MCP
	if d.Command != "" || len(d.Arguments) != 0 || d.EnvironmentCiphertext == nil || *d.EnvironmentCiphertext != "" || d.HeadersCiphertext != nil || d.BearerCiphertext != nil {
		t.Fatal(d)
	}
}

type deniedRepository struct{ calls int }

func (r *deniedRepository) MutateIntegration(context.Context, Change) (map[string]any, error) {
	r.calls++
	return nil, nil
}
func TestConfigurationUsesInjectedAuthorizationBeforePersistence(t *testing.T) {
	r := &deniedRepository{}
	denied := errors.New("synthetic revoked scope")
	_, err := (Configuration{Repository: r, Cipher: testCipher{}, Authorize: func(context.Context) error { return denied }}).Mutate(context.Background(), "tool-apis", "create", "", json.RawMessage(`{"name":"Tool","url":"http://127.0.0.1:1/unused"}`))
	if !errors.Is(err, denied) || r.calls != 0 {
		t.Fatal("revoked write persisted", r.calls, err)
	}
}
