package toolapi

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type closedSchemaLoader struct{}

func (closedSchemaLoader) Load(string) (any, error) {
	return nil, fmt.Errorf("输入校验不加载外部 Schema")
}

// ValidateInput is shared by Tool API templates and retained MCP tool schemas.
// Compiling a schema never loads a URL or a host file.
func ValidateInput(schemaRaw, inputRaw json.RawMessage) error {
	if len(schemaRaw) > 1<<20 || len(inputRaw) > 1<<20 {
		return invalidInput()
	}
	input, err := decodeValue(inputRaw)
	if err != nil {
		return invalidInput()
	}
	if _, ok := input.(object); !ok {
		return invalidInput()
	}
	schemaValue, err := decodeValue(schemaRaw)
	if err != nil {
		return invalidInput()
	}
	if _, ok := schemaValue.(object); !ok {
		return invalidInput()
	}
	var schema, plain any
	decoder := json.NewDecoder(bytes.NewReader(schemaRaw))
	decoder.UseNumber()
	if decoder.Decode(&schema) != nil {
		return invalidInput()
	}
	decoder = json.NewDecoder(bytes.NewReader(inputRaw))
	decoder.UseNumber()
	if decoder.Decode(&plain) != nil {
		return invalidInput()
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseLoader(closedSchemaLoader{})
	const schemaURL = "urn:fpl:integration:input"
	if compiler.AddResource(schemaURL, schema) != nil {
		return invalidInput()
	}
	compiled, err := compiler.Compile(schemaURL)
	if err != nil || compiled.Validate(plain) != nil {
		return invalidInput()
	}
	return nil
}
