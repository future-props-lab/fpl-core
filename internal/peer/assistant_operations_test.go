package peer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type assistantPeerAuthority struct {
	i   Issuer
	app string
}

func (a assistantPeerAuthority) ApplicationID() string { return a.app }
func (a assistantPeerAuthority) Exchange(context.Context, string) (client.Credentials, error) {
	return client.Credentials{}, fmt.Errorf("unexpected browser exchange")
}
func (a assistantPeerAuthority) Introspect(context.Context, string) (client.Session, error) {
	return client.Session{}, fmt.Errorf("unexpected browser token forwarded")
}
func (a assistantPeerAuthority) Revoke(context.Context, string) error {
	return fmt.Errorf("unexpected browser revoke")
}
func (a assistantPeerAuthority) VerifyPeer(ctx context.Context, token string) (protocol.PeerGrant, protocol.Account, error) {
	return a.i.Verify(ctx, a.app, token)
}

func TestAssistantOperationGrantIsBrowserBoundFiniteAndNonDelegable(t *testing.T) {
	i, actor := issuerFixture(t)
	ctx := context.Background()
	credentials, _ := i.Accounts.Issue(ctx, actor.UserID, "core", time.Hour)
	session, _ := i.Accounts.Session(ctx, credentials.Token, "core")
	call := protocol.AssistantOperationCall{Operation: "video.list_projects", Arguments: json.RawMessage(`{}`)}
	receipt, body, err := i.IssueAssistantOperation(ctx, session, "video", &call)
	if err != nil || len(body) == 0 {
		t.Fatal(err)
	}
	grant, _, err := i.Verify(ctx, "dsh-video-editor", receipt.Token)
	if err != nil {
		t.Fatal(err)
	}
	if grant.Method != "POST" || grant.Path != protocol.AssistantOperationReadPath || grant.Actor.Local || len(grant.Actor.Scopes) != 1 {
		t.Fatal(grant)
	}
	for _, change := range []func(*Grant){
		func(g *Grant) { g.Path = "/v1/video-editor/projects" },
		func(g *Grant) { g.Method = "DELETE" },
		func(g *Grant) { g.TargetService = "thought" },
		func(g *Grant) { g.Assertions[0].RequestSHA256 = nil },
		func(g *Grant) { g.Headers["Authorization"] = "forbidden" },
		func(g *Grant) { g.Actor.Scopes = append(g.Actor.Scopes, "studio:write") },
		func(g *Grant) { g.Actor.Local = true },
	} {
		encoded, _ := json.Marshal(grant)
		var bad Grant
		json.Unmarshal(encoded, &bad)
		change(&bad)
		encoded, _ = json.Marshal(bad)
		sealed, _ := i.Cipher.Encrypt(string(encoded))
		if _, _, err = i.Verify(ctx, "dsh-video-editor", sealed); err == nil {
			t.Fatal("modified assistant read grant accepted")
		}
	}
	request := peerRequest(actor)
	request.ParentGrant = &receipt.Token
	if _, err = i.Issue(ctx, request); err == nil {
		t.Fatal("assistant read delegated to a general peer capability")
	}
	browser, _ := i.Accounts.Issue(ctx, actor.UserID, "dsh-visual-workshop", time.Hour)
	plugin, err := i.Accounts.DelegateApplication(ctx, "dsh-visual-workshop", browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	pluginSession, _ := i.Accounts.Session(ctx, plugin.Token, "dsh-visual-workshop")
	if _, _, err = i.IssueAssistantOperation(ctx, pluginSession, "video", &call); err == nil {
		t.Fatal("plugin borrowed browser read authority")
	}
	bad := call
	bad.Operation = "thought.knowledge_bases"
	if _, _, err = i.IssueAssistantOperation(ctx, session, "video", &bad); err == nil {
		t.Fatal("call escaped target service")
	}
	if err = i.Accounts.RevokeAll(ctx, actor.UserID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = i.Verify(ctx, "dsh-video-editor", receipt.Token); err == nil {
		t.Fatal("browser revocation ignored")
	}
}

func TestActualAssistantReadPeerUsesProviderRouteAndRechecksLateRevocation(t *testing.T) {
	i, actor := issuerFixture(t)
	ctx := context.Background()
	credentials, _ := i.Accounts.Issue(ctx, actor.UserID, "core", time.Hour)
	session, _ := i.Accounts.Session(ctx, credentials.Token, "core")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	peers := apphost.NewPeerRoutes(root)
	mux := http.NewServeMux()
	var calls atomic.Int32
	var revoke atomic.Bool
	mux.HandleFunc("GET /v1/provider/projects/{project_id}", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		principal, err := apphost.Current(r.Context())
		if err != nil || principal.OwnerID != actor.UserID || principal.Actor.Local || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("provider identity was changed", err)
		}
		if revoke.Load() {
			if err := i.Accounts.RevokeApplication(r.Context(), actor.UserID, "dsh-video-editor"); err != nil {
				t.Error(err)
			}
		}
		jsonio.Write(w, 200, map[string]string{"id": r.PathValue("project_id"), "title": "真实提供方读取"})
	})
	if err = apphost.InstallAssistantOperations(mux, []apphost.ReadOperation{{ID: "video.project", Resource: "video", Path: "/v1/provider/projects/{project_id}", Project: true}}, peers); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	origin := "http://" + srv.Listener.Addr().String()
	if err = i.Accounts.RemoveApplication(ctx, "dsh-video-editor"); err != nil {
		t.Fatal(err)
	}
	if _, err = i.Accounts.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: origin, Callback: "/apps/auth/callback"}, ""); err != nil {
		t.Fatal(err)
	}
	if err = i.Accounts.Grant(ctx, actor.UserID, "dsh-video-editor"); err != nil {
		t.Fatal(err)
	}
	host, err := apphost.New(apphost.Config{Origin: origin, CoreOrigin: "http://127.0.0.1:19310", Core: assistantPeerAuthority{i, "dsh-video-editor"}, SessionSecret: []byte(strings.Repeat("s", 32)), PeerRoutes: peers})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = host.Handler(mux)
	srv.Start()
	defer srv.Close()
	catalog, err := i.AssistantOperations(ctx, session, "video")
	if err != nil || len(catalog) != 1 || len(catalog[0].RequestSchema) == 0 || calls.Load() != 0 {
		t.Fatal("actual provider catalog", catalog, calls.Load(), err)
	}
	call := protocol.AssistantOperationCall{Operation: "video.project", Arguments: json.RawMessage(`{"path_params":{"project_id":"owned 中文"}}`)}
	result, err := i.ReadAssistantOperation(ctx, session, call)
	if err != nil || result.Status != 200 || !strings.Contains(string(result.Result), "真实提供方读取") || !strings.Contains(string(result.Result), "owned 中文") {
		t.Fatal(result, err)
	}
	call.Arguments = json.RawMessage(`{"path_params":{"project_id":"owned"},"owner":"forged"}`)
	if _, err = i.ReadAssistantOperation(ctx, session, call); err == nil || calls.Load() != 1 {
		t.Fatal("unregistered arguments reached provider", calls.Load(), err)
	}
	revoke.Store(true)
	call.Arguments = json.RawMessage(`{"path_params":{"project_id":"owned"}}`)
	if _, err = i.ReadAssistantOperation(ctx, session, call); err == nil {
		t.Fatal("late revoked content returned")
	}
}
