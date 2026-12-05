package httpapi

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/assistantturn"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/peer"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
)

func assistantTurnMethod(method string) bool {
	return method == "assistant.start" || method == "assistant.cancel" || method == "assistant.skill-load" || method == "assistant.skill-file"
}

// The background worker retains an opaque session digest, never the incoming
// HTTP request, bearer token, CSRF proof or request cancellation context.
func (b Business) assistantTurn(ctx context.Context, t *tenants.Tenant, s identity.Session, method string, q protocol.AssistantRequest) (any, error) {
	actor := protocol.Actor{UserID: s.AccountID, PlatformRole: s.Role, AuthKind: "session", SessionID: &s.Digest, Scopes: []string{"studio:private_read"}, Purpose: "studio"}
	authorize := func(ctx context.Context) error {
		if s.AccountID != t.AccountID {
			return fault.New(403, "forbidden", "助手账号已改变")
		}
		_, err := b.Identity.Store.BrowserActor(ctx, s.Audience, actor)
		return err
	}
	if err := authorize(ctx); err != nil {
		return nil, err
	}
	records, err := assistantRecords(t)
	if err != nil {
		return nil, err
	}
	records = records.WithAuthorization(authorize).WithProjectReader(b.assistantProjectReader(s))
	pins := conversationSkills{records: records, conversation: q.ConversationID, source: integrationSkills{store: t.Integrations, authorize: authorize}}
	if method == "assistant.skill-load" {
		return pins.Load(ctx, q.SkillID)
	}
	if method == "assistant.skill-file" {
		return pins.Read(ctx, q.SkillID, q.SkillVersion, q.RelativePath)
	}
	if b.Turns == nil {
		return nil, fault.New(503, "assistant_executor_unavailable", "助手执行器未连接")
	}

	if method == "assistant.cancel" {
		return b.Turns.Cancel(ctx, t.AccountID, q.ConversationID, q.RunID, records, authorize)
	}
	scope := assistantturn.Scope{AccountID: t.AccountID, Conversation: q.ConversationID, Records: records, Authorize: authorize, MayWrite: true, Skills: pins, Operations: assistantOperations{business: b, session: s}}
	if t.Integrations != nil {
		scope.Integrations = t.Integrations
	}
	scope.Admit = func(ctx context.Context, raw json.RawMessage, signature string) (assistant.OwnedRun, protocol.AssistantRunDetail, error) {
		return b.Tenants.AdmitAssistant(ctx, t.AccountID, q.ConversationID, raw, signature, authorize)
	}
	return b.Turns.Start(ctx, scope, q.Input)
}

type assistantOperations struct {
	business Business
	session  identity.Session
}

func (p assistantOperations) Catalog(ctx context.Context, resource string) ([]protocol.AssistantOperationDescriptor, error) {
	issuer := p.business.Identity.Peers
	if issuer == nil {
		return nil, fault.New(503, "operation_catalog_unavailable", "业务读取目录端口未连接")
	}
	if resource != "" {
		return issuer.AssistantOperations(ctx, p.session, resource)
	}
	apps, err := p.business.Identity.Store.Applications(ctx, p.session.AccountID)
	if err != nil {
		return nil, err
	}
	targets := map[string]bool{}
	for _, app := range apps {
		targets[app.ID] = true
	}
	resources := []string{}
	for key, target := range peer.Services {
		if targets[target] {
			resources = append(resources, key)
		}
	}
	sort.Strings(resources)
	out := []protocol.AssistantOperationDescriptor{}
	for _, key := range resources {
		items, err := issuer.AssistantOperations(ctx, p.session, key)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}
func (p assistantOperations) Read(ctx context.Context, call protocol.AssistantOperationCall) (protocol.AssistantOperationResult, error) {
	if p.business.Identity.Peers == nil {
		return protocol.AssistantOperationResult{}, fault.New(503, "operation_catalog_unavailable", "业务读取目录端口未连接")
	}
	return p.business.Identity.Peers.ReadAssistantOperation(ctx, p.session, call)
}
