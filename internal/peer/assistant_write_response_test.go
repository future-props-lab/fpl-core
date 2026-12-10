package peer

import (
	"context"
	"encoding/json"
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
	"github.com/future-props-lab/fpl-core/internal/assistantaction"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type responseWriteExecutor struct {
	issuer  Issuer
	session identity.Session
}

func (p responseWriteExecutor) Available(context.Context, string) bool { return true }
func (p responseWriteExecutor) Execute(ctx context.Context, owned assistant.OwnedAction) (json.RawMessage, error) {
	return p.issuer.ExecuteAssistantOperation(ctx, p.session, owned)
}

func TestCommittedAssistantWriteWithoutVerifiableReplyRemainsUnknown(t *testing.T) {
	for _, mode := range []string{"oversize", "non-json", "implicit-200", "redirect", "server-error", "unstructured-client-error", "confirmed-cas"} {
		t.Run(mode, func(t *testing.T) {
			issuer, actor := issuerFixture(t)
			ctx := context.Background()
			credentials, err := issuer.Accounts.Issue(ctx, actor.UserID, "core", time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			session, err := issuer.Accounts.Session(ctx, credentials.Token, "core")
			if err != nil {
				t.Fatal(err)
			}
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err = os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			peers := apphost.NewPeerRoutes(root)
			mux := http.NewServeMux()
			var calls, committed atomic.Int32
			mux.HandleFunc("GET /v1/provider/projects/{project_id}", func(w http.ResponseWriter, r *http.Request) {
				jsonio.Write(w, 200, map[string]string{"id": r.PathValue("project_id")})
			})
			mux.HandleFunc("POST /v1/provider/projects", func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if mode == "confirmed-cas" {
					fault.Write(w, fault.New(409, "revision_conflict", "confirmed rejection"))
					return
				}
				committed.Add(1)
				switch mode {
				case "oversize":
					jsonio.Write(w, 200, map[string]string{"committed": "yes", "document": strings.Repeat("x", (1<<20)+1)})
				case "non-json":
					w.Header().Set("Content-Type", "text/plain")
					w.WriteHeader(200)
					w.Write([]byte("already committed"))
				case "implicit-200":
					return
				case "redirect":
					w.Header().Set("Location", "/v1/provider/projects/after-commit")
					w.WriteHeader(302)
				case "server-error":
					fault.Write(w, fault.New(503, "response_unavailable", "result unreadable after commit"))
				case "unstructured-client-error":
					w.Header().Set("Content-Type", "text/plain")
					w.WriteHeader(422)
					_, _ = w.Write([]byte("unverifiable reply after handling"))
				}
			})
			err = apphost.InstallAssistantCapabilities(mux, []apphost.ReadOperation{{ID: "video.project", Resource: "video", Path: "/v1/provider/projects/{project_id}", Project: true}}, []apphost.WriteOperation{{ID: "video.create_project", Resource: "video", Method: "POST", Path: "/v1/provider/projects", BodySchema: map[string]any{"type": "object"}}}, peers)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewUnstartedServer(nil)
			origin := "http://" + server.Listener.Addr().String()
			if err = issuer.Accounts.RemoveApplication(ctx, "dsh-video-editor"); err != nil {
				t.Fatal(err)
			}
			if _, err = issuer.Accounts.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: origin, Callback: "/apps/auth/callback"}, ""); err != nil {
				t.Fatal(err)
			}
			if err = issuer.Accounts.Grant(ctx, actor.UserID, "dsh-video-editor"); err != nil {
				t.Fatal(err)
			}
			host, err := apphost.New(apphost.Config{Origin: origin, CoreOrigin: "http://127.0.0.1:19310", Core: assistantPeerAuthority{issuer, "dsh-video-editor"}, SessionSecret: []byte(strings.Repeat("s", 32)), PeerRoutes: peers})
			if err != nil {
				t.Fatal(err)
			}
			server.Config.Handler = host.Handler(mux)
			server.Start()
			defer server.Close()
			assistantRoot, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			os.Chmod(assistantRoot, 0700)
			store, err := assistant.Create(ctx, assistantRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			records, err := store.Records(actor.UserID, actor.UserID)
			if err != nil {
				t.Fatal(err)
			}
			conversation, err := records.Create(ctx)
			if err != nil {
				t.Fatal(err)
			}
			proposal, err := records.Propose(ctx, conversation.ID, json.RawMessage(`{"tool_name":"fpl_operation:video.create_project","arguments":{"body":{"title":"approved"}}}`))
			if err != nil {
				t.Fatal(err)
			}
			var action struct {
				ID  string `json:"id"`
				SHA string `json:"arguments_sha256"`
			}
			if err = json.Unmarshal(proposal, &action); err != nil {
				t.Fatal(err)
			}
			decision, _ := json.Marshal(map[string]any{"approve": true, "arguments_sha256": action.SHA})
			if _, err = records.Decide(ctx, conversation.ID, action.ID, decision); err != nil {
				t.Fatal(err)
			}
			scope := assistantaction.Scope{AccountID: actor.UserID, Conversation: conversation.ID, Authorize: func(ctx context.Context) error {
				_, err := issuer.Accounts.Session(ctx, credentials.Token, "core")
				return err
			}, Operations: responseWriteExecutor{issuer, session}}
			scope.Claim = func(ctx context.Context, id string, available func(string) bool) (assistant.OwnedAction, json.RawMessage, error) {
				return records.WithAuthorization(scope.Authorize).ClaimApprovedAction(ctx, conversation.ID, id, "response-test-boot", available)
			}
			manager := assistantaction.New()
			defer manager.Close()
			raw, err := manager.Execute(ctx, scope, action.ID)
			if err != nil {
				t.Fatal("failed to retain observed outcome", err)
			}
			var settled struct {
				Status string `json:"status"`
				Result struct {
					Code string `json:"code"`
				} `json:"result"`
			}
			if err = json.Unmarshal(raw, &settled); err != nil {
				t.Fatal(err)
			}
			wanted, wantedCode := "unknown", "operation_unconfirmed"
			writes := int32(1)
			if mode == "confirmed-cas" {
				wanted, wantedCode, writes = "failed", "revision_conflict", 0
			}
			if settled.Status != wanted || settled.Result.Code != wantedCode || calls.Load() != 1 || committed.Load() != writes {
				t.Fatalf("post-handler result classification differs: action=%s handler=%d committed=%d", raw, calls.Load(), committed.Load())
			}
			if _, err = manager.Execute(ctx, scope, action.ID); err == nil || calls.Load() != 1 {
				t.Fatal("unknown/failed effect automatically replayed", calls.Load(), err)
			}
		})
	}
}
