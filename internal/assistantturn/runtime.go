package assistantturn

import (
	"context"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// NewRuntime is the production assembly: deployment remains with CodeAgents,
// durable state with Records, and per-request authority/tools with Scope.
func NewRuntime(runtime *codeagents.Runtime) *Manager {
	if runtime == nil {
		return New(nil, nil)
	}
	return New(func(ctx context.Context, choice codeagents.DialogueSelection, authorize func(context.Context) error) (Connection, error) {
		return runtime.ResolveDialogue(ctx, choice, authorize)
	}, func(ctx context.Context, scope Scope, owned assistant.OwnedRun, detail protocol.AssistantRunDetail, input protocol.AssistantRunInput) (Prepared, error) {
		return PrepareTools(ctx, scope, owned, detail, input, runtime.Images())
	})
}
