package assistant

import (
	_ "embed"
	"encoding/json"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
)

//go:embed contracts.json
var contractData []byte
var contracts = sync.OnceValue(func() *contract.Bundle {
	var current map[string]any
	if err := json.Unmarshal(contractData, &current); err != nil {
		panic(err)
	}
	definitions := current["$defs"].(map[string]any)
	for _, definition := range definitions {
		object, ok := definition.(map[string]any)
		if !ok {
			continue
		}
		properties, ok := object["properties"].(map[string]any)
		if !ok {
			continue
		}
		if field, ok := properties["agent_id"].(map[string]any); ok {
			if values, ok := field["enum"].([]any); ok {
				field["enum"] = append(values, "acp")
			}
		}
	}
	raw, err := json.Marshal(current)
	if err != nil {
		panic(err)
	}
	b, err := contract.New(raw)
	if err != nil {
		panic(err)
	}
	return b
})

func referenceOutput(raw json.RawMessage) (json.RawMessage, error) {
	var refs []json.RawMessage
	if err := json.Unmarshal(raw, &refs); err != nil {
		return nil, err
	}
	if refs == nil {
		refs = []json.RawMessage{}
	}
	for i, ref := range refs {
		v, err := contracts().Project("Reference", ref)
		if err != nil {
			return nil, err
		}
		refs[i] = v
	}
	return json.Marshal(refs)
}
