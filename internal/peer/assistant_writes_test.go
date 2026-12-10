package peer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func approvedOperation(t *testing.T, account, tool string, args json.RawMessage) (assistant.OwnedAction, assistant.Records, string) {
	t.Helper()
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	store, err := assistant.Create(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	records, _ := store.Records(account, account)
	c, err := records.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"tool_name": "fpl_operation:" + tool, "arguments": args})
	raw, err = records.Propose(ctx, c.ID, raw)
	if err != nil {
		t.Fatal(err)
	}
	var action struct {
		ID  string `json:"id"`
		SHA string `json:"arguments_sha256"`
	}
	json.Unmarshal(raw, &action)
	decision, _ := json.Marshal(map[string]any{"approve": true, "arguments_sha256": action.SHA})
	if _, err = records.Decide(ctx, c.ID, action.ID, decision); err != nil {
		t.Fatal(err)
	}
	owned, _, err := records.ClaimApprovedAction(ctx, c.ID, action.ID, "write-test", func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	return owned, records, c.ID
}
func TestAssistantWriteCapabilityRequiresPrivateApprovedOwnerAndFreshBrowser(t *testing.T) {
	i, actor := issuerFixture(t)
	ctx := context.Background()
	credentials, _ := i.Accounts.Issue(ctx, actor.UserID, "core", time.Hour)
	session, _ := i.Accounts.Session(ctx, credentials.Token, "core")
	owned, _, _ := approvedOperation(t, actor.UserID, "video.create_project", json.RawMessage(`{"body":{"title":"approved"}}`))
	receipt, body, err := i.issueAssistantWrite(ctx, session, owned)
	if err != nil {
		t.Fatal(err)
	}
	grant, _, err := i.Verify(ctx, "dsh-video-editor", receipt.Token)
	if err != nil {
		t.Fatal(err)
	}
	if grant.Path != protocol.AssistantOperationWritePath || grant.Purpose != protocol.AssistantOperationWritePurpose || grant.Method != "POST" || len(grant.Actor.Scopes) != 2 {
		t.Fatal(grant)
	}
	var call protocol.AssistantOperationExecution
	if json.Unmarshal(body, &call) != nil || call.Operation != "video.create_project" || call.RequestID == "" {
		t.Fatal(string(body))
	}
	for _, change := range []func(*Grant){
		func(g *Grant) { g.Path = "/v1/video-editor/projects" }, func(g *Grant) { g.Purpose = protocol.AssistantOperationsPurpose },
		func(g *Grant) { g.Actor.Scopes = []string{"studio:private_read"} }, func(g *Grant) { g.Actor.Scopes = append(g.Actor.Scopes, "admin") },
		func(g *Grant) { g.Method = "DELETE" }, func(g *Grant) { g.TargetService = "thought" },
		func(g *Grant) { g.Headers["X-FPL-Operation-ID"] = "forged" }, func(g *Grant) { g.Assertions[0].RequestSHA256 = nil },
	} {
		encoded, _ := json.Marshal(grant)
		var changed Grant
		json.Unmarshal(encoded, &changed)
		change(&changed)
		encoded, _ = json.Marshal(changed)
		token, _ := i.Cipher.Encrypt(string(encoded))
		if _, _, err = i.Verify(ctx, "dsh-video-editor", token); err == nil {
			t.Fatal("modified write grant accepted")
		}
	}
	request := peerRequest(actor)
	request.ParentGrant = &receipt.Token
	if _, err = i.Issue(ctx, request); err == nil {
		t.Fatal("write grant delegated")
	}
	if _, _, err = i.issueAssistantWrite(ctx, session, assistant.OwnedAction{}); err == nil {
		t.Fatal("zero private lease accepted")
	}
	wrong := session
	wrong.AccountID = "different-account"
	if _, _, err = i.issueAssistantWrite(ctx, wrong, owned); err == nil {
		t.Fatal("cross-account approved action used")
	}
	browser, _ := i.Accounts.Issue(ctx, actor.UserID, "dsh-video-editor", time.Hour)
	plugin, err := i.Accounts.DelegateApplication(ctx, "dsh-video-editor", browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	pluginSession, _ := i.Accounts.Session(ctx, plugin.Token, "dsh-video-editor")
	if _, _, err = i.issueAssistantWrite(ctx, pluginSession, owned); err == nil {
		t.Fatal("plugin borrowed write approval")
	}
	if err = i.Accounts.RevokeAll(ctx, actor.UserID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = i.Verify(ctx, "dsh-video-editor", receipt.Token); err == nil {
		t.Fatal("revoked write grant accepted")
	}
}
func TestActualAssistantWritePeerRoutesOnlyDeclaredBodyAndKeepsUncertainOutcome(t *testing.T) {
	for _, mode := range []string{"success", "bad-body", "revoked-after-commit", "lost-reply"} {
		t.Run(mode, func(t *testing.T) {
			i, actor := issuerFixture(t)
			ctx := context.Background()
			credentials, _ := i.Accounts.Issue(ctx, actor.UserID, "core", time.Hour)
			session, _ := i.Accounts.Session(ctx, credentials.Token, "core")
			args := json.RawMessage(`{"body":{"title":"批准写入"}}`)
			if mode == "bad-body" {
				args = json.RawMessage(`{"body":{},"url":"http://untrusted.invalid"}`)
			}
			owned, _, _ := approvedOperation(t, actor.UserID, "video.create_project", args)
			root, _ := filepath.EvalSymlinks(t.TempDir())
			os.Chmod(root, 0700)
			peers := apphost.NewPeerRoutes(root)
			mux := http.NewServeMux()
			var calls atomic.Int32
			mux.HandleFunc("GET /v1/provider/projects", func(w http.ResponseWriter, r *http.Request) { jsonio.Write(w, 200, map[string]any{"items": []any{}}) })
			mux.HandleFunc("GET /v1/provider/projects/{project_id}", func(w http.ResponseWriter, r *http.Request) {
				jsonio.Write(w, 200, map[string]string{"id": r.PathValue("project_id")})
			})
			mux.HandleFunc("POST /v1/provider/projects", func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				p, err := apphost.Current(r.Context())
				if err != nil || p.Account.ID != actor.UserID || p.OwnerID != actor.UserID || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Error("provider identity/header boundary", err)
				}
				request, err := owned.PreparedOperation(ctx, actor.UserID)
				if err != nil {
					t.Error(err)
				}
				if r.Header.Get("X-FPL-Operation-ID") != request.RequestID {
					t.Error("receipt not fixed by action")
				}
				var body map[string]string
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["title"] != "批准写入" {
					t.Error("body changed")
				}
				if mode == "revoked-after-commit" {
					if err = i.Accounts.RevokeApplication(ctx, actor.UserID, "dsh-video-editor"); err != nil {
						t.Error(err)
					}
				}
				jsonio.Write(w, 200, map[string]string{"id": request.RequestID, "title": body["title"]})
			})
			if err := apphost.InstallAssistantCapabilities(mux, []apphost.ReadOperation{{ID: "video.get_project", Resource: "video", Path: "/v1/provider/projects/{project_id}", Project: true}}, []apphost.WriteOperation{{ID: "video.create_project", Resource: "video", Method: "POST", Path: "/v1/provider/projects", BodySchema: map[string]any{"type": "object"}}}, peers); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewUnstartedServer(nil)
			origin := "http://" + srv.Listener.Addr().String()
			if err := i.Accounts.RemoveApplication(ctx, "dsh-video-editor"); err != nil {
				t.Fatal(err)
			}
			if _, err := i.Accounts.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: origin, Callback: "/apps/auth/callback"}, ""); err != nil {
				t.Fatal(err)
			}
			if err := i.Accounts.Grant(ctx, actor.UserID, "dsh-video-editor"); err != nil {
				t.Fatal(err)
			}
			host, err := apphost.New(apphost.Config{Origin: origin, CoreOrigin: "http://127.0.0.1:19310", Core: assistantPeerAuthority{i, "dsh-video-editor"}, SessionSecret: []byte(strings.Repeat("s", 32)), PeerRoutes: peers})
			if err != nil {
				t.Fatal(err)
			}
			handler := host.Handler(mux)
			srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode == "lost-reply" && r.Header.Get("X-Core-Peer-Path") == protocol.AssistantOperationWritePath {
					calls.Add(1)
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					conn.Close()
					return
				}
				handler.ServeHTTP(w, r)
			})
			srv.Start()
			defer srv.Close()
			catalog, err := i.AssistantOperations(ctx, session, "video")
			if err != nil || len(catalog) != 2 {
				t.Fatal("provider capabilities", catalog, err)
			}
			raw, err := i.ExecuteAssistantOperation(ctx, session, owned)
			switch mode {
			case "success":
				if err != nil || !strings.Contains(string(raw), "批准写入") || calls.Load() != 1 {
					t.Fatal(string(raw), calls.Load(), err)
				}
				if _, err = i.ReadAssistantOperation(ctx, session, protocol.AssistantOperationCall{Operation: "video.create_project", Arguments: args}); err == nil || calls.Load() != 1 {
					t.Fatal("read capability invoked write", calls.Load(), err)
				}
			case "bad-body":
				if err == nil || calls.Load() != 0 {
					t.Fatal("unchecked arguments dispatched", calls.Load(), err)
				}
			default:
				var problem *fault.Error
				if !errors.As(err, &problem) || problem.Code != "operation_unconfirmed" || calls.Load() != 1 {
					t.Fatal("lost commit must stay unknown/no retry", calls.Load(), err)
				}
			}
		})
	}
}
