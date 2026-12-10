package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/assistantturn"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type turnConnection struct {
	execute func(context.Context, codeagents.DialogueCallbacks, func(context.Context) error) (codeagents.DialogueOutcome, error)
}

func (turnConnection) Signature() string { return strings.Repeat("a", 64) }
func (turnConnection) Recheck(ctx context.Context, check func(context.Context) error) error {
	return check(ctx)
}
func (c turnConnection) Execute(ctx context.Context, _ string, _ []string, _ bool, cb codeagents.DialogueCallbacks, check func(context.Context) error) (codeagents.DialogueOutcome, error) {
	return c.execute(ctx, cb, check)
}
func turnManager(t *testing.T, execute func(context.Context, codeagents.DialogueCallbacks, func(context.Context) error) (codeagents.DialogueOutcome, error)) *assistantturn.Manager {
	t.Helper()
	m := assistantturn.New(func(context.Context, codeagents.DialogueSelection, func(context.Context) error) (assistantturn.Connection, error) {
		return turnConnection{execute: execute}, nil
	}, func(ctx context.Context, scope assistantturn.Scope, owned assistant.OwnedRun, detail protocol.AssistantRunDetail, input protocol.AssistantRunInput) (assistantturn.Prepared, error) {
		return assistantturn.PrepareTools(ctx, scope, owned, detail, input, nil)
	})
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	return m
}
func turnHandler(t *testing.T, b Business) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	t.Cleanup(hub.Close)
	return Boundary(b.Identity.Origin, mux)
}
func turnID(t *testing.T, raw []byte) string {
	t.Helper()
	var d protocol.AssistantRunDetail
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	var run struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(d.Run, &run); err != nil || run.ID == "" {
		t.Fatal(string(raw), err)
	}
	return run.ID
}
func awaitTurn(t *testing.T, records assistant.Records, conversation, id, status string) protocol.AssistantRunDetail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d, err := records.Run(context.Background(), conversation, id)
		if err != nil {
			t.Fatal(err)
		}
		var run struct {
			Status string `json:"status"`
		}
		json.Unmarshal(d.Run, &run)
		if run.Status == status {
			return d
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("turn did not become %s", status)
	return protocol.AssistantRunDetail{}
}
func TestAssistantHTTPRunUsesOrdinaryBrowserAndPersistsNativeCallbacks(t *testing.T) {
	b, _, _ := businessFixture(t)
	ctx := context.Background()
	a, err := b.Identity.Store.CreatePrepared(ctx, "turn-user", "Ordinary", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	creds, err := b.Identity.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := b.Tenants.Open(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	records, err := assistantRecords(tenant)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := records.Create(ctx)
	b.Turns = turnManager(t, func(ctx context.Context, cb codeagents.DialogueCallbacks, check func(context.Context) error) (codeagents.DialogueOutcome, error) {
		out, err := cb.Tool(ctx, "files", json.RawMessage(`{}`))
		if err != nil || !json.Valid(out.Result) {
			return codeagents.DialogueOutcome{}, fmt.Errorf("file tool: %v", err)
		}
		err = cb.Event(ctx, json.RawMessage(`{"kind":"assistant_delta","payload":{"text":"原生回调正文"},"idempotency_key":"one"}`))
		return codeagents.DialogueOutcome{Status: "completed"}, err
	})
	h := turnHandler(t, b)
	path := "/v1/amadeus/conversations/" + c.ID + "/runs"
	if w := request(t, h, "POST", path, `{"agent_id":"claude-code"}`, &creds, ""); w.Code != 403 {
		t.Fatal("missing CSRF", w.Code, w.Body.String())
	}
	w := request(t, h, "POST", path, `{"agent_id":"claude-code","codex_image_generation":false}`, &creds, b.Identity.Origin)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	id := turnID(t, w.Body.Bytes())
	awaitTurn(t, records, c.ID, id, "completed")
	detail, err := records.Detail(ctx, c.ID)
	if err != nil || len(detail.Messages) != 1 || detail.Messages[0].Content != "原生回调正文" {
		t.Fatal(detail, err)
	}
	other, err := b.Identity.Store.Issue(ctx, creds.Account.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Revoke(ctx, other.Token); err != nil {
		t.Fatal(err)
	}
	if w = request(t, h, "POST", path, `{"agent_id":"claude-code"}`, &other, b.Identity.Origin); w.Code != 401 {
		t.Fatal("revoked browser started turn", w.Code)
	}
}
func TestAssistantSDKCancelReapsChildAndRejectsPluginProvenance(t *testing.T) {
	b, _, owner := businessFixture(t)
	ctx := context.Background()
	entered := make(chan struct{}, 1)
	reaped := make(chan struct{}, 1)
	b.Turns = turnManager(t, func(ctx context.Context, cb codeagents.DialogueCallbacks, check func(context.Context) error) (codeagents.DialogueOutcome, error) {
		entered <- struct{}{}
		<-ctx.Done()
		reaped <- struct{}{}
		return codeagents.DialogueOutcome{}, ctx.Err()
	})
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	srv.Config.Handler = turnHandler(t, b)
	srv.Start()
	defer srv.Close()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19387", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	browser, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := b.Identity.Store.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	tenant, _ := b.Tenants.Open(ctx, owner.Account)
	records, _ := assistantRecords(tenant)
	c, _ := records.Create(ctx)
	q := protocol.AssistantRequest{ConversationID: c.ID, Input: json.RawMessage(`{"agent_id":"claude-code","codex_image_generation":false}`)}
	if _, err = sdk.Assistant(ctx, plugin.Token, "assistant.start", q); err == nil {
		t.Fatal("plugin provenance executed native CLI")
	}
	raw, err := sdk.Assistant(ctx, browser.Token, "assistant.start", q)
	if err != nil {
		t.Fatal(err)
	}
	id := turnID(t, raw)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no child")
	}
	cancel := protocol.AssistantRequest{ConversationID: c.ID, RunID: id}
	if _, err = sdk.Assistant(ctx, plugin.Token, "assistant.cancel", cancel); err == nil {
		t.Fatal("plugin cancelled browser CLI")
	}
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.cancel", cancel); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reaped:
	case <-time.After(5 * time.Second):
		t.Fatal("child not reaped")
	}
	awaitTurn(t, records, c.ID, id, "cancelled")
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.cancel", cancel); err != nil {
		t.Fatal("terminal cancellation not reconcilable", err)
	}
	if err = b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.start", q); err == nil {
		t.Fatal("revoked application started turn")
	}
}

func TestHistoricalTurnIsRefusedBeforeExecutorOrToolPreparation(t *testing.T) {
	b, _, _ := businessFixture(t)
	ctx := context.Background()
	a, e := b.Identity.Store.CreatePrepared(ctx, "history-user", "History", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if e != nil {
		t.Fatal(e)
	}
	creds, e := b.Identity.Store.Issue(ctx, a.ID, "core", time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	tenant, e := b.Tenants.Open(ctx, a)
	if e != nil {
		t.Fatal(e)
	}
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	source, e := assistant.Create(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	defer source.Close()
	records, e := source.Records(a.ID, a.ID)
	if e != nil {
		t.Fatal(e)
	}
	conversation, e := records.Create(ctx)
	if e != nil {
		t.Fatal(e)
	}
	snapshot, e := assistant.ReadNativeHistory(ctx, root, a.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = tenant.Assistant.ImportHistory(ctx, []*assistant.HistorySnapshot{snapshot}, strings.Repeat("b", 64), a.ID); e != nil {
		t.Fatal(e)
	}
	// No executor is installed. The historical fence must win over a 503 or
	// any tool/runtime preparation, and preserve the original conversation.
	b.Turns = nil
	h := turnHandler(t, b)
	for _, suffix := range []string{"/runs", "/runs/old/cancel", "/actions/old/execute", "/skills/old/load"} {
		w := request(t, h, "POST", "/v1/amadeus/conversations/"+conversation.ID+suffix, `{}`, &creds, b.Identity.Origin)
		if w.Code != 409 || !strings.Contains(w.Body.String(), "historical_readonly") {
			t.Fatal(suffix, w.Code, w.Body.String())
		}
	}
}
