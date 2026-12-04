// Package assistantturn owns live CLI turns. Records, deployment connections
// and application tools remain behind their respective provider ports.
package assistantturn

import (
	"context"
	"encoding/json"
	"io"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/protocol"
)

type Connection interface {
	Signature() string
	Recheck(context.Context, func(context.Context) error) error
	Execute(context.Context, string, []string, bool, codeagents.DialogueCallbacks, func(context.Context) error) (codeagents.DialogueOutcome, error)
}
type Resolve func(context.Context, codeagents.DialogueSelection, func(context.Context) error) (Connection, error)

// Scope is constructed by authenticated Go assembly, never decoded from JSON.
// Admit enters the account manager's short stop/admission gate after preparation.
type Scope struct {
	AccountID, Conversation string
	Records                 assistant.Records
	Authorize               func(context.Context) error
	Admit                   func(context.Context, json.RawMessage, string) (assistant.OwnedRun, protocol.AssistantRunDetail, error)
}

type Prepared struct {
	Skills       map[string]json.RawMessage
	MayWrite     bool
	Tool         func(context.Context, string, json.RawMessage) (codeagents.DialogueToolResult, error)
	SaveImage    func(context.Context, string, io.Reader, int64) (json.RawMessage, error)
	ImageReceipt func(context.Context, string) (json.RawMessage, error)
}
type Prepare func(context.Context, Scope, assistant.OwnedRun, protocol.AssistantRunDetail, protocol.AssistantRunInput) (Prepared, error)
