package integrations

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/future-props-lab/fpl-core/internal/integrations/toolapi"
)

// ExecutionSnapshot is private input to the account-bound execution use case.
// Ciphertexts remain encrypted until a live operation is prepared, and neither
// credentials nor a full connection snapshot belong in public task history.
type ExecutionSnapshot struct {
	ID, Name, Kind        string
	Revision              int64
	Enabled               bool
	Tool                  *toolapi.Definition
	MCP                   *McpDefinition
	ToolName              string
	ToolSchema            json.RawMessage
	SecretCiphertext      string
	BearerCiphertext      string
	HeadersCiphertext     string
	EnvironmentCiphertext string
}

func (ExecutionSnapshot) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("私有集成执行快照不能序列化")
}

// ExecutionRepository reads only its bound account. No actor, account directory
// or connection credentials can be supplied through the operation payload.
type ExecutionRepository interface {
	LoadExecution(context.Context, string, string, string) (ExecutionSnapshot, error)
	CheckExecution(context.Context, ExecutionSnapshot, bool) error
}
