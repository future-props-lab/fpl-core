// Package integrations owns configuration use cases, independent of HTTP,
// SQLite, credential encryption implementation and external tool execution.
package integrations

import (
	"context"
	_ "embed"
	"encoding/json"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

//go:embed mutation-schema.json
var mutationSchema []byte
var mutationContracts = sync.OnceValues(func() (*contract.Bundle, error) { return contract.New(mutationSchema) })

type ToolDefinition struct {
	Name             string         `json:"name"`
	Description      string         `json:"description"`
	Method           string         `json:"method"`
	URL              string         `json:"url"`
	AuthKind         string         `json:"auth_kind"`
	AuthHeaderName   string         `json:"auth_header_name"`
	ParametersSchema map[string]any `json:"parameters_schema"`
	QueryTemplate    map[string]any `json:"query_template"`
	BodyTemplate     any            `json:"body_template"`
	Tags             []string       `json:"tags"`
	Enabled          bool           `json:"enabled"`
	SensitiveResult  bool           `json:"sensitive_result"`
	SecretCiphertext *string        `json:"-"`
}
type McpDefinition struct {
	Name                  string   `json:"name"`
	Description           string   `json:"description"`
	Transport             string   `json:"transport"`
	URL                   string   `json:"url"`
	Command               string   `json:"command"`
	Arguments             []string `json:"arguments"`
	CWD                   string   `json:"cwd"`
	TimeoutMS             int64    `json:"timeout_ms"`
	Tags                  []string `json:"tags"`
	Enabled               bool     `json:"enabled"`
	SensitiveResult       bool     `json:"sensitive_result"`
	BearerCiphertext      *string  `json:"-"`
	HeadersCiphertext     *string  `json:"-"`
	EnvironmentCiphertext *string  `json:"-"`
	HeaderKeys            []string `json:"-"`
	EnvironmentKeys       []string `json:"-"`
}
type Change struct {
	Kind     string
	Action   string
	ID       string
	Expected int64
	Tool     *ToolDefinition
	MCP      *McpDefinition
	Skill    *SkillDefinition
}
type CredentialCipher interface{ Encrypt(string) (string, error) }
type WriteRepository interface {
	MutateIntegration(context.Context, Change) (map[string]any, error)
}
type Configuration struct {
	Repository WriteRepository
	Cipher     CredentialCipher
	Authorize  func(context.Context) error
}

func invalid() error {
	return fault.New(422, "invalid_integration", "集成配置不符合接口约定")
}
func (c Configuration) Mutate(ctx context.Context, kind, action, id string, raw json.RawMessage) (json.RawMessage, error) {
	change, err := prepareChange(kind, action, id, raw, c.Cipher)
	if err != nil {
		return nil, err
	}
	if c.Authorize != nil {
		if err = c.Authorize(ctx); err != nil {
			return nil, err
		}
	}
	out, err := c.Repository.MutateIntegration(ctx, change)
	if err != nil {
		return nil, err
	}
	if c.Authorize != nil {
		if err = c.Authorize(ctx); err != nil {
			return nil, err
		}
	}
	if action == "delete" {
		return json.RawMessage(`{"deleted":true}`), nil
	}
	model := map[string]string{"tool-apis": "ToolApiOut", "mcp": "McpOut", "skills": "SkillOut"}[kind]
	bundle, err := mutationContracts()
	if err != nil {
		return nil, err
	}
	value, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return bundle.Project(model, value)
}
func prepareChange(kind, action, id string, raw json.RawMessage, cipher CredentialCipher) (Change, error) {
	change := Change{Kind: kind, Action: action, ID: id}

	if (kind != "tool-apis" && kind != "mcp" && kind != "skills") || (action != "create" && action != "update" && action != "delete") || (action != "create" && (id == "" || len(id) > 200)) {
		return change, invalid()
	}
	if kind == "skills" && action == "create" {
		return change, invalid()
	}
	if action == "delete" {
		var value struct {
			Expected *int64 `json:"expected_revision"`
		}
		if json.Unmarshal(raw, &value) != nil || value.Expected == nil || *value.Expected < 0 {
			return change, invalid()
		}
		change.Expected = *value.Expected
		return change, nil
	}
	if kind == "skills" {
		return prepareSkill(change, raw)
	}
	if kind == "tool-apis" {
		return prepareTool(change, raw, cipher)
	}
	return prepareMCP(change, raw, cipher)
}
