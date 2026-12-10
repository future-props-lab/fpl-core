package assistant

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"strings"
)

// PreparedOperation can only originate from the current private approved-action
// lease. Its fixed ID is also the provider's transactional idempotency key.
func (o OwnedAction) PreparedOperation(ctx context.Context, account string) (protocol.AssistantOperationExecution, error) {
	if account == "" || account != o.records.owner || account != o.records.user {
		return protocol.AssistantOperationExecution{}, fault.New(403, "forbidden", "批准操作账号不一致")
	}
	if err := o.CheckRunning(ctx); err != nil {
		return protocol.AssistantOperationExecution{}, err
	}
	if !strings.HasPrefix(o.tool, "fpl_operation:") {
		return protocol.AssistantOperationExecution{}, fault.New(422, "unsupported_tool", "操作不是提供方业务写入")
	}
	return protocol.AssistantOperationExecution{RequestID: o.id, Operation: strings.TrimPrefix(o.tool, "fpl_operation:"), Arguments: o.Arguments()}, nil
}
