package httpapi

import (
	"context"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (b Business) assistantBrowser(ctx context.Context, t *tenants.Tenant, s identity.Session) (assistant.Records, func(context.Context) error, error) {
	actor := protocol.Actor{UserID: s.AccountID, PlatformRole: s.Role, AuthKind: "session", SessionID: &s.Digest, Scopes: []string{"studio:private_read"}, Purpose: "studio"}
	authorize := func(ctx context.Context) error {
		if s.AccountID != t.AccountID {
			return fault.New(403, "forbidden", "助手账号已改变")
		}
		_, err := b.Identity.Store.BrowserActor(ctx, s.Audience, actor)
		return err
	}
	if err := authorize(ctx); err != nil {
		return assistant.Records{}, nil, err
	}
	records, err := assistantRecords(t)
	if err != nil {
		return assistant.Records{}, nil, err
	}
	return records.WithAuthorization(authorize).WithProjectReader(b.assistantProjectReader(s)), authorize, nil
}
func (b Business) assistantActionScope(t *tenants.Tenant, conversation string, session identity.Session, authorize func(context.Context) error) (assistantaction.Scope, error) {
	if b.Actions == nil {
		return assistantaction.Scope{}, fault.New(503, "action_unavailable", "审批操作执行器未连接")
	}
	scope := assistantaction.Scope{AccountID: t.AccountID, Conversation: conversation, Authorize: authorize, Operations: assistantOperationEffects{business: b, session: session}}
	scope.Integrations = newAssistantIntegrationEffects(t, session, authorize)
	if b.Agents != nil {
		scope.Scripts = b.Agents.Scripts()
	}
	scope.Claim = func(ctx context.Context, id string, available func(string) bool) (assistant.OwnedAction, json.RawMessage, error) {
		return b.Tenants.ClaimAssistantAction(ctx, t.AccountID, conversation, id, authorize, available)
	}
	return scope, nil
}
