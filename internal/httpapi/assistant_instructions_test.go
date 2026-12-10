package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestAssistantInstructionBrowserAndSDKUseLiveOwnedRun(t *testing.T) {
	b, _, owner := businessFixture(t)
	ctx := context.Background()
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	defer hub.Close()
	srv.Config.Handler = Boundary(b.Identity.Origin, mux)
	srv.Start()
	defer srv.Close()
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	records, err := tenant.Assistant.Records(owner.Account.ID, owner.Account.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := records.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owned, run, err := records.AdmitOwnedRun(ctx, c.ID, json.RawMessage(`{"agent_id":"codex"}`), strings.Repeat("a", 64), tenant.AssistantBoot)
	if err != nil {
		t.Fatal(err)
	}
	var runID struct {
		ID string `json:"id"`
	}
	json.Unmarshal(run.Run, &runID)
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19372", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	session, err := b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	request := protocol.AssistantRequest{ConversationID: c.ID, RunID: runID.ID, Input: json.RawMessage(`{"request_id":"http-extra","expected_revision":0,"text":"真实SDK补充"}`)}
	if _, err = sdk.Assistant(ctx, session.Token, "assistant.instruction", request); err == nil {
		t.Fatal("SDK fabricated live readiness")
	}
	if _, err = owned.ClaimInstruction(ctx, true); err != nil {
		t.Fatal(err)
	}
	path := "/v1/amadeus/conversations/" + c.ID + "/runs/" + runID.ID + "/instructions"
	for _, origin := range []string{"", "http://wrong-origin.invalid"} {
		r := httptest.NewRequest("POST", b.Identity.Origin+path, strings.NewReader(string(request.Input)))
		r.AddCookie(&http.Cookie{Name: "core_session", Value: owner.Token})
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Core-CSRF", owner.CSRF)
		w := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("instruction CSRF", w.Code, w.Body.String())
		}
	}
	value, err := sdk.Assistant(ctx, session.Token, "assistant.instruction", request)
	if err != nil || !strings.Contains(string(value), "真实SDK补充") {
		t.Fatal(string(value), err)
	}
	claim, err := owned.ClaimInstruction(ctx, true)
	if err != nil || len(claim) == 0 {
		t.Fatal(err)
	}
	var receipt map[string]json.RawMessage
	json.Unmarshal(claim, &receipt)
	delete(receipt, "text")
	receipt["status"] = json.RawMessage(`"accepted"`)
	raw, _ := json.Marshal(receipt)
	if err = owned.SettleInstruction(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if _, err = owned.Finish(ctx, "completed", nil); err != nil {
		t.Fatal(err)
	}
	value, err = sdk.Assistant(ctx, session.Token, "assistant.instruction", request)
	if err != nil || !strings.Contains(string(value), `"status":"accepted"`) {
		t.Fatal("lost SDK reconciliation", string(value), err)
	}
	if err = b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.Assistant(ctx, session.Token, "assistant.instruction", request); err == nil {
		t.Fatal("revoked SDK admitted instruction")
	}
}
