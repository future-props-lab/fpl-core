package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestApprovedFileExecutesThroughBrowserAndScopedSDKOnlyOnce(t *testing.T) {
	b, _, _ := businessFixture(t)
	ctx := context.Background()
	user, err := b.Identity.Store.CreatePrepared(ctx, "action-user", "User", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	b.Actions = assistantaction.New()
	defer func() {
		if err := b.Actions.Close(); err != nil {
			t.Error(err)
		}
	}()
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	srv.Config.Handler = turnHandler(t, b)
	srv.Start()
	defer srv.Close()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:19389", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, user.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	browser, err := b.Identity.Store.Issue(ctx, user.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	tenant, _ := b.Tenants.Open(ctx, user)
	records, _ := assistantRecords(tenant)
	conversation, _ := records.Create(ctx)
	propose := protocol.AssistantRequest{ConversationID: conversation.ID, Input: json.RawMessage(`{"tool_name":"write_work_file","arguments":{"name":"approved.txt","content":"用户批准后的正文"}}`)}
	raw, err := sdk.Assistant(ctx, browser.Token, "assistant.propose", propose)
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		ID   string `json:"id"`
		Hash string `json:"arguments_sha256"`
	}
	json.Unmarshal(raw, &a)
	execute := protocol.AssistantRequest{ConversationID: conversation.ID, ActionID: a.ID}
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.execute", execute); err == nil {
		t.Fatal("unapproved effect executed")
	}
	approve := execute
	approve.Input, _ = json.Marshal(map[string]any{"approve": true, "arguments_sha256": a.Hash})
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.decide", approve); err != nil {
		t.Fatal(err)
	}
	plugin, err := b.Identity.Store.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.Assistant(ctx, plugin.Token, "assistant.execute", execute); err == nil {
		t.Fatal("plugin promoted to effect executor")
	}
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.execute", execute)
	if err != nil || !strings.Contains(string(raw), `"status":"completed"`) || !strings.Contains(string(raw), "approved.txt") {
		t.Fatal(string(raw), err)
	}
	files, err := records.FileList(ctx, conversation.ID)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.execute", execute); err == nil {
		t.Fatal("completed action replayed")
	}
	// Missing executors leave the approval intact rather than claiming success.
	propose.Input = json.RawMessage(`{"tool_name":"run_script","arguments":{"name":"script.py"}}`)
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.propose", propose)
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(raw, &a)
	execute.ActionID = a.ID
	approve = execute
	approve.Input, _ = json.Marshal(map[string]any{"approve": true, "arguments_sha256": a.Hash})
	sdk.Assistant(ctx, browser.Token, "assistant.decide", approve)
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.execute", execute); err == nil {
		t.Fatal("unimplemented script executor succeeded")
	}
	detail, _ := records.Detail(ctx, conversation.ID)
	if len(detail.Actions) != 2 || !strings.Contains(string(detail.Actions[1]), `"status":"approved"`) {
		t.Fatal(detail)
	}
}
