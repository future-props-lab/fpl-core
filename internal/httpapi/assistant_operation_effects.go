package httpapi

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type assistantOperationEffects struct {
	business Business
	session  identity.Session
}

func (p assistantOperationEffects) Available(ctx context.Context, tool string) bool {
	if p.business.Identity.Peers == nil || !strings.HasPrefix(tool, "fpl_operation:") {
		return false
	}
	id := strings.TrimPrefix(tool, "fpl_operation:")
	parts := strings.SplitN(id, ".", 2)
	if len(parts) != 2 {
		return false
	}
	operations, err := p.business.Identity.Peers.AssistantOperations(ctx, p.session, parts[0])
	if err != nil {
		return false
	}
	for _, operation := range operations {
		if operation.ID == id && operation.Method != "GET" {
			return true
		}
	}
	return false
}
func (p assistantOperationEffects) Execute(ctx context.Context, owned assistant.OwnedAction) (json.RawMessage, error) {
	if p.business.Identity.Peers == nil {
		return nil, fault.New(503, "action_unavailable", "提供方业务执行端口未连接")
	}
	return p.business.Identity.Peers.ExecuteAssistantOperation(ctx, p.session, owned)
}
