package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type peerTestAuthority struct {
	testAuthority
	grant    protocol.PeerGrant
	account  protocol.Account
	verifies int
	rejectAt int
	changeAt int
}

func (a *peerTestAuthority) VerifyPeer(_ context.Context, token string) (protocol.PeerGrant, protocol.Account, error) {
	a.verifies++
	if token != "synthetic-peer-grant" || a.rejectAt > 0 && a.verifies >= a.rejectAt {
		return protocol.PeerGrant{}, protocol.Account{}, &client.Error{Status: 401, Code: "unauthorized", Detail: "交接已撤销"}
	}
	grant := a.grant
	if a.changeAt > 0 && a.verifies >= a.changeAt {
		grant.Source = "dsh-video-editor"
	}
	return grant, a.account, nil
}
func TestExplicitPeerSurfaceScopeIntegrityAndFreshAuthorization(t *testing.T) {
	const route = "/_internal/v1/annotation/project-one"
	for _, name := range []string{"success", "origin", "empty-origin", "cookie", "bad-token", "changed-path", "changed-body", "excess-body", "oversize-before-read", "unknown-route", "browser-route", "component", "caller", "primary-missing", "duplicate-primary", "account", "target", "scope-refresh", "revoke-after-spool", "revoke-before-handler", "revoke-in-handler", "alias-collision", "alias-unavailable", "unsafe-path"} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			checksum := sha256.Sum256([]byte("body"))
			sid := "source-session"
			grant := protocol.PeerGrant{Source: "dsh-galgame-workshop", Target: "dsh-thought-workshop", TargetService: "thought", Actor: protocol.Actor{UserID: "canonical-id", PlatformRole: "user", AuthKind: "session", Scopes: []string{"studio:private_read"}, SessionID: &sid, Purpose: "studio", Local: true}, Method: "GET", Path: route, BodySHA256: hex.EncodeToString(checksum[:]), ID: "grant-one", Expires: time.Now().Add(time.Minute).Unix(), Assertions: []protocol.ComponentAssertion{{Name: "x-fpl-context", Service: "annotation", Method: "GET", Path: route}}, Headers: map[string]string{"accept": "application/json"}}
			authority := &peerTestAuthority{grant: grant, account: protocol.Account{ID: "canonical-id", Active: true, Role: "user"}}
			peers := NewPeerRoutes(root)
			calls := 0
			peers.Handle("GET", "/_internal/v1/annotation/{project}", "annotation", []string{"dsh-galgame-workshop"}, 4, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				principal, err := Current(r.Context())
				if err != nil {
					t.Fatal(err)
				}
				if principal.OwnerID != "legacy-owner" || principal.Actor.Local || principal.Token != "" || r.PathValue("project") != "project-one" || r.Header.Get("Authorization") != "" || r.Header.Get("Accept") != "application/json" {
					t.Fatal("peer identity, route or headers escaped boundary")
				}
				detached, ok := PeerGrant(r.Context())
				if !ok {
					t.Fatal("missing peer grant")
				}
				*detached.Actor.SessionID = "mutated"
				detached.Actor.Scopes[0] = "changed"
				detached.Headers["accept"] = "changed"
				detached.Assertions[0].Path = "changed"
				if err := principal.Refresh(r.Context()); err != nil {
					fault.WriteProblem(w, r, err)
					return
				}
				content, _ := io.ReadAll(r.Body)
				fmt.Fprint(w, string(content))
			}))
			host, err := New(Config{Origin: "http://127.0.0.1:9361", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("s", 32)), OwnerAliases: map[string]string{"canonical-id": "legacy-owner"}, PeerRoutes: peers})
			if err != nil {
				t.Fatal(err)
			}
			body := io.Reader(strings.NewReader("body"))
			length := int64(4)
			expected, callsExpected := 200, 1
			targetPath := route
			headers := map[string]string{"Authorization": "Bearer synthetic-peer-grant"}
			switch name {
			case "origin":
				headers["Origin"] = "http://127.0.0.1:9361"
				expected = 403
				callsExpected = 0
			case "empty-origin":
				headers["Origin"] = ""
				expected = 403
				callsExpected = 0
			case "cookie":
				headers["Cookie"] = "session=synthetic"
				expected = 403
				callsExpected = 0
			case "bad-token":
				headers["Authorization"] = "Bearer wrong"
				expected = 401
				callsExpected = 0
			case "changed-path":
				targetPath += "-changed"
				expected = 403
				callsExpected = 0
			case "changed-body":
				body = strings.NewReader("evil")
				expected = 403
				callsExpected = 0
			case "excess-body":
				body = strings.NewReader("bodyx")
				expected = 403
				callsExpected = 0
			case "oversize-before-read":
				body = panicPeerReader{}
				length = 5
				expected = 413
				callsExpected = 0
			case "unknown-route":
				authority.grant.Path = "/_internal/v1/missing"
				targetPath = authority.grant.Path
				expected = 404
				callsExpected = 0
			case "browser-route":
				authority.grant.Path = "/v1/private"
				targetPath = authority.grant.Path
				expected = 404
				callsExpected = 0
			case "component":
				authority.grant.Assertions[0].Service = "assets"
				expected = 403
				callsExpected = 0
			case "caller":
				authority.grant.Source = "dsh-video-editor"
				expected = 403
				callsExpected = 0
			case "primary-missing":
				authority.grant.Assertions = nil
				expected = 403
				callsExpected = 0
			case "duplicate-primary":
				authority.grant.Assertions = append(authority.grant.Assertions, authority.grant.Assertions[0])
				expected = 403
				callsExpected = 0
			case "account":
				authority.account.ID = "other"
				expected = 403
				callsExpected = 0
			case "target":
				authority.grant.Target = "dsh-video-editor"
				expected = 403
				callsExpected = 0
			case "scope-refresh":
				authority.changeAt = 2
				expected = 401
				callsExpected = 0
			case "revoke-after-spool":
				authority.rejectAt = 2
				expected = 401
				callsExpected = 0
			case "revoke-before-handler":
				authority.rejectAt = 3
				expected = 401
				callsExpected = 0
			case "revoke-in-handler":
				authority.rejectAt = 4
				expected = 401
			case "alias-collision":
				authority.profiles = map[string]client.DirectoryAccount{"legacy-owner": {ID: "legacy-owner", Active: false}}
				expected = 409
				callsExpected = 0
			case "alias-unavailable":
				authority.directoryUnavailable = true
				expected = 503
				callsExpected = 0
			case "unsafe-path":
				authority.grant.Path = "/_internal/v1/annotation/../project-one"
				targetPath = authority.grant.Path
				expected = 403
				callsExpected = 0
			}
			request := httptest.NewRequest("POST", "http://127.0.0.1:9361/__core_peer", body)
			request.ContentLength = length
			for key, value := range headers {
				request.Header.Set(key, value)
			}
			request.Header.Set("X-Core-Peer-Path", targetPath)
			response := httptest.NewRecorder()
			host.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("peer forwarded to browser business surface") })).ServeHTTP(response, request)
			if response.Code != expected || calls != callsExpected {
				t.Fatalf("status=%d expected=%d calls=%d expected=%d body=%s", response.Code, expected, calls, callsExpected, response.Body.String())
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatal("peer spool retained", err)
			}
			if expected == 200 && response.Body.String() != "body" {
				t.Fatal("peer body changed")
			}
		})
	}
}

type panicPeerReader struct{}

func (panicPeerReader) Read([]byte) (int, error) { panic("oversize peer body was read") }

func TestOrdinaryBrowserPrincipalHasNoPeerGrant(t *testing.T) {
	if _, ok := PeerGrant(context.Background()); ok {
		t.Fatal("peer identity fabricated")
	}
}
