package integrations

import (
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"strings"
	"sync"
)

type noSchemaLoader struct{}

func (noSchemaLoader) Load(string) (any, error) {
	return nil, fmt.Errorf("配置校验不加载外部 Schema")
}

var parameterMeta = sync.OnceValues(func() (*jsonschema.Schema, error) {
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(noSchemaLoader{})
	return compiler.Compile("https://json-schema.org/draft/2020-12/schema")
})

func prepareTool(change Change, raw json.RawMessage, cipher CredentialCipher) (Change, error) {
	var input struct {
		ToolDefinition
		Secret      string `json:"secret"`
		ClearSecret bool   `json:"clear_secret"`
		Expected    int64  `json:"expected_revision"`
	}
	model := "ToolApiCreateIn"
	if change.Action == "update" {
		model = "ToolApiUpdateIn"
	}
	if err := normalizeBody(model, raw, &input); err != nil {
		return change, err
	}
	d := input.ToolDefinition
	d.Name = textutil.Trim(d.Name)
	d.Description = textutil.Trim(d.Description)
	d.AuthHeaderName = textutil.Trim(d.AuthHeaderName)
	if d.Name == "" {
		return change, invalid()
	}
	var err error
	d.URL, err = normalizeURL(d.URL)
	if err != nil {
		return change, err
	}
	if d.AuthKind == "api_key" && !validHeader(d.AuthHeaderName) {
		return change, invalid()
	}
	if d.AuthKind == "none" {
		input.Secret = ""
		input.ClearSecret = true
	}
	if d.AuthKind != "api_key" {
		d.AuthHeaderName = ""
	}
	if strings.ContainsAny(input.Secret, "\r\n") {
		return change, invalid()
	}
	if d.ParametersSchema["type"] != "object" {
		return change, invalid()
	}
	meta, err := parameterMeta()
	if err != nil {
		return change, err
	}
	if err = meta.Validate(d.ParametersSchema); err != nil {
		return change, invalid()
	}
	d.Tags = cleanTags(d.Tags)
	d.SecretCiphertext, err = encrypted(cipher, input.Secret, input.ClearSecret, change.Action == "create")
	if err != nil {
		return change, err
	}
	change.Tool = &d
	change.Expected = input.Expected
	return change, nil
}
