package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/integrationrun"
	"github.com/future-props-lab/fpl-core/internal/integrations"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type integrationEffectRunnerFunc func(context.Context, integrationrun.Authority, integrationrun.Request) (integrationrun.ExecutionResult, error)

func (f integrationEffectRunnerFunc) ExecuteOwned(ctx context.Context, a integrationrun.Authority, r integrationrun.Request) (integrationrun.ExecutionResult, error) {
	return f(ctx, a, r)
}

func integrationEffectRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	return root
}
func integrationEffectAction(t *testing.T, tool, arguments string) (assistant.Records, string, string) {
	t.Helper()
	store, err := assistant.Create(context.Background(), integrationEffectRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	records, err := store.Records("owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := records.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	proposal, _ := json.Marshal(map[string]any{"tool_name": tool, "arguments": json.RawMessage(arguments)})
	raw, err := records.Propose(context.Background(), conversation.ID, proposal)
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		ID  string `json:"id"`
		SHA string `json:"arguments_sha256"`
	}
	if err = json.Unmarshal(raw, &action); err != nil {
		t.Fatal(err)
	}
	decision, _ := json.Marshal(map[string]any{"approve": true, "arguments_sha256": action.SHA})
	if _, err = records.Decide(context.Background(), conversation.ID, action.ID, decision); err != nil {
		t.Fatal(err)
	}
	return records, conversation.ID, action.ID
}
func claimIntegrationEffect(t *testing.T, tool, arguments string) assistant.OwnedAction {
	t.Helper()
	r, c, id := integrationEffectAction(t, tool, arguments)
	owned, _, err := r.ClaimApprovedAction(context.Background(), c, id, "synthetic-boot", func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if owned.ID() != id {
		t.Fatal("private claim changed the approved action identity")
	}
	return owned
}
func integrationEffectAdapter(runner assistantIntegrationRunner, authorize func(context.Context) error) assistantIntegrationEffects {
	return assistantIntegrationEffects{account: "owner", session: identity.Session{Kind: "browser", AccountID: "owner", Audience: "dsh-video-editor", Digest: "synthetic-browser-digest"}, runner: runner, authorize: authorize}
}
func integrationEffectCode(err error) string {
	var p *fault.Error
	if errors.As(err, &p) {
		return p.Code
	}
	return ""
}

func TestAssistantIntegrationSourceAndToolAvailabilityDoesNotExecute(t *testing.T) {
	var auth, executed atomic.Int32
	runner := integrationEffectRunnerFunc(func(context.Context, integrationrun.Authority, integrationrun.Request) (integrationrun.ExecutionResult, error) {
		executed.Add(1)
		return integrationrun.ExecutionResult{}, nil
	})
	base := integrationEffectAdapter(runner, func(context.Context) error { auth.Add(1); return nil })
	for _, tool := range []string{"tool_api:resource", "mcp:server:namespace:tool"} {
		if !base.Available(context.Background(), tool) {
			t.Fatal("declared tool unavailable", tool)
		}
	}
	for _, tool := range []string{"toolapi:resource", "tool_api:", "tool_api:id:extra", "mcp:server", "mcp::tool", "mcp:server:", "tool_api:with space", "mcp:server:bad\nname"} {
		if base.Available(context.Background(), tool) {
			t.Fatal("malformed tool available", tool)
		}
	}
	for _, change := range []func(*assistantIntegrationEffects){
		func(p *assistantIntegrationEffects) { p.session.Kind = "plugin" },
		func(p *assistantIntegrationEffects) { p.session.Kind = "unclassified" },
		func(p *assistantIntegrationEffects) { p.session.AccountID = "foreign" },
		func(p *assistantIntegrationEffects) { p.session.Digest = "" },
		func(p *assistantIntegrationEffects) { p.session.Audience = "" },
		func(p *assistantIntegrationEffects) { p.session.MustChangePassword = true },
		func(p *assistantIntegrationEffects) { p.runner = nil },
		func(p *assistantIntegrationEffects) { p.authorize = nil },
	} {
		p := base
		change(&p)
		if p.Available(context.Background(), "tool_api:resource") {
			t.Fatal("invalid source gained execution availability")
		}
	}
	if executed.Load() != 0 || auth.Load() != 2 {
		t.Fatal("availability executed work or checked invalid source", executed.Load(), auth.Load())
	}
	if newAssistantIntegrationEffects(nil, base.session, base.authorize).Available(context.Background(), "tool_api:resource") {
		t.Fatal("nil tenant available")
	}
	if newAssistantIntegrationEffects(&tenants.Tenant{AccountID: "owner"}, base.session, base.authorize).Available(context.Background(), "tool_api:resource") {
		t.Fatal("uninstalled executor available")
	}
}

func TestAssistantIntegrationMapsStableActionAndExactApprovalThroughSourceContract(t *testing.T) {
	for _, revision := range []string{"1", "1.0", `"1"`} {
		t.Run(revision, func(t *testing.T) {
			owned := claimIntegrationEffect(t, "mcp:server:namespace:tool", `{"revision":`+revision+`,"input":{"id":9007199254740993,"whole":1.0,"nested":{"n":-9007199254740993}}}`)
			var calls int
			adapter := integrationEffectAdapter(integrationEffectRunnerFunc(func(ctx context.Context, authority integrationrun.Authority, request integrationrun.Request) (integrationrun.ExecutionResult, error) {
				calls++
				if authority.CredentialID != "synthetic-browser-digest" || authority.Authorize(ctx) != nil {
					t.Fatal("lost original live authority")
				}
				if request.RequestID != owned.ID() || request.Kind != "mcp" || request.Operation != "call" || request.ResourceID != "server" || request.ToolName != "namespace:tool" || request.ExpectedRevision != 1 {
					t.Fatal("changed approved routing/revision", request)
				}
				if !bytes.Contains(request.Input, []byte(`9007199254740993`)) || !bytes.Contains(request.Input, []byte(`1.0`)) {
					t.Fatal("rounded approved input", string(request.Input))
				}
				return integrationrun.ExecutionResult{Status: "completed", TaskID: "actual-task", Result: json.RawMessage(`{"id":9007199254740993,"whole":1.0}`)}, errors.New("synthetic cleanup failure")
			}), func(context.Context) error { return nil })
			for range 2 {
				body, status, err := adapter.Execute(context.Background(), owned)
				if err != nil || status != "completed" || !bytes.Contains(body, []byte(`"task_id":"actual-task"`)) || !bytes.Contains(body, []byte(`9007199254740993`)) || !bytes.Contains(body, []byte(`1.0`)) {
					t.Fatal(string(body), status, err)
				}
			}
			if calls != 2 {
				t.Fatal("adapter replaced stable-ID receipt query")
			}
		})
	}
}

func TestAssistantIntegrationRejectsMissingRevisionAndPayloadIdentity(t *testing.T) {
	for _, arguments := range []string{`{"input":{}}`, `{"revision":null,"input":{}}`, `{"revision":-1,"input":{}}`, `{"revision":0,"input":[]}`, `{"revision":0,"input":{},"account_id":"foreign"}`, `{"revision":0,"input":{},"request_id":"replacement"}`} {
		t.Run(arguments, func(t *testing.T) {
			owned := claimIntegrationEffect(t, "tool_api:resource", arguments)
			var calls int
			adapter := integrationEffectAdapter(integrationEffectRunnerFunc(func(context.Context, integrationrun.Authority, integrationrun.Request) (integrationrun.ExecutionResult, error) {
				calls++
				return integrationrun.ExecutionResult{}, nil
			}), func(context.Context) error { return nil })
			_, status, err := adapter.Execute(context.Background(), owned)
			if err == nil || status != "failed" || calls != 0 {
				t.Fatal("invalid approval reached executor", status, err, calls)
			}
		})
	}
}

func TestAssistantIntegrationUnconfirmedPartialAndRevocationNeverBecomeFailed(t *testing.T) {
	for _, when := range []string{"before", "after", "confirmed-after"} {
		t.Run(when, func(t *testing.T) {
			owned := claimIntegrationEffect(t, "tool_api:resource", `{"revision":0,"input":{}}`)
			var revoked atomic.Bool
			var calls int
			if when == "before" {
				revoked.Store(true)
			}
			adapter := integrationEffectAdapter(integrationEffectRunnerFunc(func(ctx context.Context, authority integrationrun.Authority, request integrationrun.Request) (integrationrun.ExecutionResult, error) {
				calls++
				if err := authority.Authorize(ctx); err != nil {
					t.Fatal(err)
				}
				revoked.Store(true)
				if err := authority.Authorize(ctx); err == nil {
					t.Fatal("late revocation missing from invocation guard")
				}
				status := "unknown"
				if when == "confirmed-after" {
					status = "completed"
				}
				return integrationrun.ExecutionResult{Status: status, TaskID: "actual-task", Result: json.RawMessage(`{"partial":9007199254740993,"whole":1.0}`)}, errors.New("must not expose private transport material")
			}), func(context.Context) error {
				if revoked.Load() {
					return fault.New(403, "revoked", "synthetic revoked")
				}
				return nil
			})
			body, status, err := adapter.Execute(context.Background(), owned)
			if when == "confirmed-after" {
				if err != nil || status != "completed" {
					t.Fatal("late revocation erased actual confirmation", status, err)
				}
			} else if status != "unknown" || integrationEffectCode(err) != "operation_unconfirmed" {
				t.Fatal(status, err)
			}
			if when == "before" {
				if calls != 0 {
					t.Fatal("revoked source executed")
				}
				return
			}
			if !bytes.Contains(body, []byte(`"task_id":"actual-task"`)) || !bytes.Contains(body, []byte(`9007199254740993`)) || !bytes.Contains(body, []byte(`1.0`)) || bytes.Contains(body, []byte("private transport")) {
				t.Fatal("lost exact safe observation", string(body))
			}
		})
	}
}

func TestAssistantIntegrationConfirmedFailureSurvivesCleanupAndRetiredClaimCannotExecute(t *testing.T) {
	owned := claimIntegrationEffect(t, "tool_api:resource", `{"revision":0,"input":{}}`)
	var calls int
	adapter := integrationEffectAdapter(integrationEffectRunnerFunc(func(context.Context, integrationrun.Authority, integrationrun.Request) (integrationrun.ExecutionResult, error) {
		calls++
		return integrationrun.ExecutionResult{Status: "failed", TaskID: "actual-task", Error: &protocol.TaskError{Code: "confirmed_rejection", Message: "actual rejection"}, Result: json.RawMessage(`{"actual":9007199254740993}`)}, errors.New("cleanup")
	}), func(context.Context) error { return nil })
	body, status, err := adapter.Execute(context.Background(), owned)
	if err != nil || status != "failed" || !bytes.Contains(body, []byte("confirmed_rejection")) {
		t.Fatal(string(body), status, err)
	}
	if _, err = owned.Finish(context.Background(), status, body); err != nil {
		t.Fatal(err)
	}
	if _, status, err = adapter.Execute(context.Background(), owned); status != "unknown" || integrationEffectCode(err) != "operation_unconfirmed" || calls != 1 {
		t.Fatal("retired claim reexecuted", status, err, calls)
	}
}

func TestAssistantIntegrationActualActionManagerCallsLocalHTTPOnce(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Contains(body, []byte(`9007199254740993`)) || !bytes.Contains(body, []byte(`1.0`)) {
			t.Error("approved exact bytes lost", string(body), err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"actual":9007199254740993,"whole":1.0}`)
	}))
	defer server.Close()
	ctx := context.Background()
	tasks, err := taskstore.Initialize(ctx, integrationEffectRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tasks.Close() })
	repository, err := integrationstorage.Create(ctx, integrationEffectRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repository.Close() })
	cipher, err := secrets.Initialize(integrationEffectRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	configuration := integrations.Configuration{Repository: repository, Cipher: cipher}
	configurationBody, _ := json.Marshal(map[string]any{"name": "Synthetic approved local HTTP", "method": "POST", "url": server.URL, "body_template": "{{ input }}", "parameters_schema": map[string]any{"type": "object"}})
	created, err := configuration.Mutate(ctx, "tool-apis", "create", "", configurationBody)
	if err != nil {
		t.Fatal(err)
	}
	var connection struct {
		ID string `json:"id"`
	}
	if err = json.Unmarshal(created, &connection); err != nil || connection.ID == "" {
		t.Fatal(string(created), err)
	}
	jobs := integrationrun.New(integrationrun.Dependencies{Tasks: tasks, Repository: repository, Preparer: integrationrun.Native{Cipher: cipher}, Admit: tasks.BeginIntegration})
	t.Cleanup(func() { _ = jobs.Close() })
	r, conversation, id := integrationEffectAction(t, "tool_api:"+connection.ID, `{"revision":0,"input":{"input":{"id":9007199254740993,"whole":1.0}}}`)
	authorize := func(ctx context.Context) error { return ctx.Err() }
	session := identity.Session{Kind: "browser", AccountID: "owner", Audience: "core", Digest: "synthetic-approved-browser"}
	adapter := newAssistantIntegrationEffects(&tenants.Tenant{AccountID: "owner", IntegrationJobs: jobs}, session, authorize)
	scope := assistantaction.Scope{AccountID: "owner", Conversation: conversation, Authorize: authorize, Integrations: adapter, Claim: func(ctx context.Context, action string, available func(string) bool) (assistant.OwnedAction, json.RawMessage, error) {
		return r.ClaimApprovedAction(ctx, conversation, action, "actual-manager-boot", available)
	}}
	manager := assistantaction.New()
	defer manager.Close()
	actual, err := manager.Execute(ctx, scope, id)
	if err != nil || !bytes.Contains(actual, []byte(`"status":"completed"`)) || !bytes.Contains(actual, []byte(`9007199254740993`)) || !bytes.Contains(actual, []byte(`1.0`)) {
		t.Fatal("real action did not retain local HTTP outcome", string(actual), err)
	}
	task, err := tasks.Find(ctx, "core", "", id)
	if err != nil || task.Request.RequestID != id || task.Outcome == nil || task.Outcome.Status != "completed" || task.CredentialID != session.Digest {
		t.Fatal("stable approved action did not bind original integration receipt", task.ID, err)
	}
	if _, err = manager.Execute(ctx, scope, id); err == nil {
		t.Fatal("completed approval obtained another claim")
	}
	if calls.Load() != 1 {
		t.Fatal("approved HTTP call repeated", calls.Load())
	}
	if strings.Contains(string(actual), session.Digest) {
		t.Fatal("session digest exposed in action result")
	}
}
