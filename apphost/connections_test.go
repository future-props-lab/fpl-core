package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndependentApplicationConnectionKeepsTargetCredentialsPrivateScopeAndOriginalActor(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	a := &backgroundTestAuthority{}
	host, e := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if e != nil {
		t.Fatal(e)
	}
	var p Principal
	h := host.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { p, _ = Current(r.Context()) }))
	request := httptest.NewRequest("GET", "http://127.0.0.1:9363/v1/capture", nil)
	request.AddCookie(&http.Cookie{Name: host.prefix + "_session", Value: "synthetic-token"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	canonical := func(in ConnectionApproval) (ConnectionApproval, error) {
		if string(in.Scope) != `{"project_ids":["chosen"]}` {
			return in, connectionDenied()
		}
		return in, nil
	}
	connections, e := NewApplicationConnections(root, a.ApplicationID(), host.cfg.Origin, host.BackgroundJobs(), canonical)
	if e != nil {
		t.Fatal(e)
	}
	in := ConnectionApproval{Name: "explicit isolated connection", SourceApplication: "dsh-video-editor", SourceOrigin: "http://127.0.0.1:18590", SourceAccount: "different-source-account", Scope: json.RawMessage(`{"project_ids":["chosen"]}`)}
	out, e := connections.Approve(context.Background(), p, in)
	if e != nil {
		t.Fatal(e)
	}
	encoded, _ := json.Marshal(out)
	if strings.Contains(string(encoded), "synthetic-token") || strings.Contains(string(encoded), "authorization") {
		t.Fatal("account credential exported")
	}
	raw, e := os.ReadFile(filepath.Join(root, "go-connection-"+out.ID+".json"))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(raw), out.Credential) {
		t.Fatal("connection secret stored in receiver plaintext")
	}
	incoming := func() *http.Request {
		r := httptest.NewRequest("POST", host.cfg.Origin+"/_internal/v1/import", nil)
		r.Header.Set("Authorization", "Bearer "+out.Credential)
		r.Header.Set("X-FPL-Source-Account", in.SourceAccount)
		return r
	}
	actor, e := connections.Authenticate(incoming())
	if e != nil || actor.OwnerID != p.OwnerID || actor.SourceAccount == actor.OwnerID {
		t.Fatal("independent accounts were merged", actor, e)
	}
	for _, header := range []string{"Origin", "Cookie", "Sec-Fetch-Site"} {
		r := incoming()
		r.Header.Set(header, "untrusted")
		if _, e = connections.Authenticate(r); e == nil {
			t.Fatal("browser bypass", header)
		}
	}
	r := incoming()
	r.Header.Set("X-FPL-Source-Account", "another-source")
	if _, e = connections.Authenticate(r); e == nil {
		t.Fatal("source account changed")
	}
	r = incoming()
	r.Header.Set("Authorization", "Bearer "+out.Credential+"x")
	if _, e = connections.Authenticate(r); e == nil {
		t.Fatal("changed connection accepted")
	}
	reopened, e := NewApplicationConnections(root, a.ApplicationID(), host.cfg.Origin, host.BackgroundJobs(), canonical)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = reopened.Authenticate(incoming()); e != nil {
		t.Fatal("normal reopen changed grant", e)
	}
	peer := p
	peer.peer = &peerAuthorization{}
	if _, e = connections.Approve(context.Background(), peer, in); e == nil {
		t.Fatal("peer minted new connection")
	}
	if e = connections.Revoke(context.Background(), p, out.ID); e != nil {
		t.Fatal(e)
	}
	if e = actor.Refresh(context.Background()); e == nil {
		t.Fatal("late revoked connection remained active")
	}
	if _, e = reopened.Authenticate(incoming()); e == nil {
		t.Fatal("revocation lost on reopen")
	}
	out, e = connections.Approve(context.Background(), p, in)
	if e != nil {
		t.Fatal(e)
	}
	r = incoming()
	actor, e = connections.Authenticate(r)
	if e != nil {
		t.Fatal(e)
	}
	a.revoked = true
	if e = actor.Refresh(context.Background()); e == nil {
		t.Fatal("original account revocation ignored")
	}
}

func TestConnectedWritesRespectSaveBarrierAndBoundedStreamsWithoutEditorBypass(t *testing.T) {
	ctx := context.Background()
	actor := ConnectedAccount{Refresh: func(context.Context) error { return nil }}
	barrier := &EditorBarrier{state: editorState{Phase: "idle", Sessions: map[string]editorLease{}}}
	done, e := barrier.AdmitConnection(ctx, actor, false)
	if e != nil || barrier.inflight != 1 {
		t.Fatal(e)
	}
	barrier.state.Phase = "saving"
	if _, e = barrier.AdmitConnection(ctx, actor, false); e == nil {
		t.Fatal("connected writer bypassed save barrier")
	}
	read, e := barrier.AdmitConnection(ctx, actor, true)
	if e != nil {
		t.Fatal("readonly unknown status unavailable", e)
	}
	read()
	done()
	done()
	if barrier.inflight != 0 {
		t.Fatal("unbalanced connected request")
	}
	c := &ApplicationConnections{}
	one, e := c.AdmitIncoming(ctx)
	if e != nil {
		t.Fatal(e)
	}
	two, e := c.AdmitIncoming(ctx)
	if e != nil {
		t.Fatal(e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e = c.AdmitIncoming(cancelled); e == nil {
		t.Fatal("unbounded connected streams")
	}
	one()
	one()
	third, e := c.AdmitIncoming(ctx)
	if e != nil {
		t.Fatal(e)
	}
	third()
	two()
}

func TestConnectionApprovalNeedsActualBrowserCSRFAndNoExistingConnectionCanApprove(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	a := &backgroundTestAuthority{}
	host, e := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32))})
	if e != nil {
		t.Fatal(e)
	}
	c, e := NewApplicationConnections(root, a.ApplicationID(), host.cfg.Origin, host.BackgroundJobs(), func(in ConnectionApproval) (ConnectionApproval, error) { return in, nil })
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	c.Install(mux)
	h := host.Handler(mux)
	data := `{"name":"explicit","source_application":"dsh-video-editor","source_origin":"http://127.0.0.1:18590","source_account_id":"source","scope":{"project_ids":["chosen"]}}`
	call := func(auth, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", host.cfg.Origin+"/v1/app/connections", strings.NewReader(data))
		r.Header.Set("Origin", host.cfg.Origin)
		if auth {
			r.AddCookie(&http.Cookie{Name: host.prefix + "_session", Value: "synthetic-token"})
		}
		if csrf {
			sum := sha256.Sum256([]byte("synthetic-token"))
			r.Header.Set("X-CSRF-Token", host.csrf(hex.EncodeToString(sum[:])))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call(false, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call(true, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call(true, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
