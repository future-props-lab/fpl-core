package storage

import (
	"bytes"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Column names originate only from finite definition types, never user map keys.
// Public JSON fields are encoded once; encrypted values stay outside public DTOs.
func definitionColumns(change integrations.Change) (map[string]any, error) {
	var definition any
	jsonFields := []string{"tags"}
	if change.Kind == "tool-apis" && change.Tool != nil {
		definition = change.Tool
		jsonFields = append(jsonFields, "parameters_schema", "query_template", "body_template")
	} else if change.Kind == "mcp" && change.MCP != nil {
		definition = change.MCP
		jsonFields = append(jsonFields, "arguments")
	} else {
		return nil, fault.New(422, "invalid_integration", "集成配置类型无效")
	}
	raw, err := json.Marshal(definition)
	if err != nil {
		return nil, err
	}
	var values map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err = decoder.Decode(&values); err != nil {
		return nil, err
	}
	for _, key := range jsonFields {
		encoded, err := json.Marshal(values[key])
		if err != nil {
			return nil, err
		}
		values[key] = string(encoded)
	}
	secret := func(key string, value *string) {
		if value != nil {
			values[key] = *value
		}
	}
	if change.Tool != nil {
		secret("secret_ciphertext", change.Tool.SecretCiphertext)
	} else {
		d := change.MCP
		secret("bearer_ciphertext", d.BearerCiphertext)
		secret("headers_ciphertext", d.HeadersCiphertext)
		secret("environment_ciphertext", d.EnvironmentCiphertext)
		if d.HeadersCiphertext != nil {
			raw, _ := json.Marshal(d.HeaderKeys)
			values["header_keys"] = string(raw)
		}
		if d.EnvironmentCiphertext != nil {
			raw, _ := json.Marshal(d.EnvironmentKeys)
			values["environment_keys"] = string(raw)
		}
	}
	return values, nil
}
