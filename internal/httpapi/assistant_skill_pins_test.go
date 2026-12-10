package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/codeagents"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestAssistantPinsActualUploadedSkillThroughHTTPAndSDK(t *testing.T) {
	b, _, owner := businessFixture(t)
	ctx := context.Background()
	var selected string
	b.Turns = turnManager(t, func(ctx context.Context, cb codeagents.DialogueCallbacks, _ func(context.Context) error) (codeagents.DialogueOutcome, error) {
		args, _ := json.Marshal(map[string]string{"id": selected})
		out, err := cb.Tool(ctx, "skill", args)
		if err != nil {
			return codeagents.DialogueOutcome{}, err
		}
		var snapshot struct{ Version, Content string }
		if err = json.Unmarshal(out.Result, &snapshot); err != nil {
			return codeagents.DialogueOutcome{}, err
		}
		if snapshot.Version != "v1" || !strings.Contains(snapshot.Content, "Read proof") {
			t.Error("runtime did not use conversation pin", string(out.Result))
		}
		args, _ = json.Marshal(map[string]string{"id": selected, "version": "v1", "path": "docs/说明.txt"})
		out, err = cb.Tool(ctx, "skill", args)
		if err == nil && !strings.Contains(string(out.Result), "真实上传正文") {
			t.Error("tool read wrong version", string(out.Result))
		}
		return codeagents.DialogueOutcome{Status: "completed"}, err
	})
	srv := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + srv.Listener.Addr().String()
	srv.Config.Handler = turnHandler(t, b)
	srv.Start()
	defer srv.Close()
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:19388", Callback: "/apps/auth/callback"}, "")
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
	sdk, err := client.New(srv.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	body, media := nativeSkillForm(t, "")
	created, err := sdk.UploadSkill(ctx, browser.Token, "", media, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var skill struct{ ID string }
	if json.Unmarshal(created, &skill) != nil || skill.ID == "" {
		t.Fatal(string(created))
	}
	selected = skill.ID
	tenant, _ := b.Tenants.Open(ctx, owner.Account)
	records, _ := assistantRecords(tenant)
	conversation, _ := records.Create(ctx)
	path := "/v1/amadeus/conversations/" + conversation.ID + "/skills/" + skill.ID
	call := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, b.Identity.Origin+path, nil)
		r.AddCookie(&http.Cookie{Name: "core_session", Value: owner.Token})
		if method != "GET" {
			r.Header.Set("Origin", b.Identity.Origin)
			r.Header.Set("X-Core-CSRF", owner.CSRF)
		}
		w := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(w, r)
		return w
	}

	w := call("POST", path+"/load")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"version":"v1"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	body, media = nativeSkillForm(t, "0")
	if _, err = sdk.UploadSkill(ctx, browser.Token, skill.ID, media, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	_, err = sdk.MutateIntegration(ctx, browser.Token, protocol.IntegrationMutation{Kind: "skills", Action: "update", ID: skill.ID, Input: json.RawMessage(`{"expected_revision":1,"enabled":true,"default_version":"v2"}`)})
	if err != nil {
		t.Fatal(err)
	}
	q := protocol.AssistantRequest{ConversationID: conversation.ID, SkillID: skill.ID}
	raw, err := sdk.Assistant(ctx, browser.Token, "assistant.skill-load", q)
	if err != nil || !strings.Contains(string(raw), `"version":"v1"`) {
		t.Fatal("cached pin changed with default", string(raw), err)
	}
	q.SkillVersion = "v1"
	q.RelativePath = "docs/说明.txt"
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.skill-file", q)
	if err != nil || !strings.Contains(string(raw), "真实上传正文") {
		t.Fatal(string(raw), err)
	}
	if w = call("GET", path+"/v1/files/docs/说明.txt"); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	plugin, err := b.Identity.Store.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.Assistant(ctx, plugin.Token, "assistant.skill-file", q); err == nil {
		t.Fatal("plugin promoted to conversation pin reader")
	}
	q.Input, _ = json.Marshal(map[string]any{"agent_id": "claude-code", "codex_image_generation": false, "capabilities": []string{"skill:" + skill.ID}})
	raw, err = sdk.Assistant(ctx, browser.Token, "assistant.start", q)
	if err != nil {
		t.Fatal(err)
	}
	run := turnID(t, raw)
	awaitTurn(t, records, conversation.ID, run, "completed")
	if err = b.Identity.Store.RevokeApplication(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.Assistant(ctx, browser.Token, "assistant.skill-file", q); err == nil {
		t.Fatal("revoked app read cached Skill")
	}
}
