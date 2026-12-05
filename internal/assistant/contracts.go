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
	b, err := contract.New(contractData)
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
