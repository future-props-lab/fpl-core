package apphost

import (
	"encoding/json"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
)

func TestReadOperationMetadataPublishesActualStructuralArguments(t *testing.T) {
	op := ReadOperation{Path: "/v1/provider/{project_id}", Query: []string{"knowledge_base_id", "page"}, RequiredQuery: []string{"knowledge_base_id"}}
	raw, err := json.Marshal(map[string]any{"$defs": map[string]any{"read": readOperationSchema(op)}})
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := contract.New(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		raw   string
		valid bool
	}{
		{`{"path_params":{"project_id":"中文"},"query":{"knowledge_base_id":"owned","page":1}}`, true},
		{`{"path_params":{"project_id":"p"},"query":{"knowledge_base_id":null},"body":null}`, true},
		{`{}`, false},
		{`{"path_params":{"project_id":".."},"query":{"knowledge_base_id":"owned"}}`, false},
		{`{"path_params":{"project_id":"with/slash"},"query":{"knowledge_base_id":"owned"}}`, false},
		{`{"path_params":{"project_id":"p"},"query":{"knowledge_base_id":"owned","owner":"forged"}}`, false},
		{`{"path_params":{"project_id":"p"},"query":{"knowledge_base_id":"owned"},"body":{"write":true}}`, false},
	} {
		err := bundle.Validate("read", json.RawMessage(row.raw))
		if (err == nil) != row.valid {
			t.Fatal(row.raw, err)
		}
	}
}
