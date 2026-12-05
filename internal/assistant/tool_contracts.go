package assistant

import (
	_ "embed"
	"encoding/json"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

//go:embed tool-contracts.json
var toolContractsData []byte

//go:embed tool-descriptors.json
var toolDescriptorsData []byte

var toolContracts = sync.OnceValue(func() *contract.Bundle {
	b, err := contract.New(toolContractsData)
	if err != nil {
		panic(err)
	}
	return b
})

// DialogueToolCatalog returns detached provider-owned definitions, not mutable
// shared objects and not an authority to call arbitrary Core RPC methods.
func DialogueToolCatalog() []json.RawMessage {
	var out []json.RawMessage
	if err := json.Unmarshal(toolDescriptorsData, &out); err != nil {
		panic(err)
	}
	return out
}

func ValidateDialogueTool(name string, args json.RawMessage) error {
	if err := toolContracts().Validate(name, args); err != nil {
		return fault.New(422, "invalid_arguments", "工具参数与契约不匹配")
	}
	return nil
}
