package apphost

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func TestAssistantProjectAccessDelegatesToOwnerRouteAndReturnsOnlyFact(t *testing.T) {
	for _, name := range []string{"owned", "large", "foreign", "late-revoke", "wrong-purpose", "generic-peer"} {
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			os.Chmod(root, 0700)
			path := protocol.AssistantProjectPath + "thought/" + name
			digest := sha256.Sum256(nil)
			sid := "original-browser"
			g := protocol.PeerGrant{Purpose: protocol.AssistantProjectPurpose, Source: "core", Target: "dsh-thought-workshop", TargetService: "thought", Actor: protocol.Actor{UserID: "canonical-id", PlatformRole: "user", AuthKind: "session", SessionID: &sid, Scopes: []string{"studio:private_read"}, Purpose: "studio"}, Method: "GET", Path: path, BodySHA256: hex.EncodeToString(digest[:]), Assertions: []protocol.ComponentAssertion{{Name: "x-fpl-context", Service: protocol.AssistantProjectPurpose, Method: "GET", Path: path}}}
			if name == "wrong-purpose" {
				g.Purpose = "other"
			}
			if name == "generic-peer" {
				g.Source = "dsh-visual-workshop"
			}
			a := &peerTestAuthority{grant: g, account: protocol.Account{ID: "canonical-id", Role: "user", Active: true}}
			peers := NewPeerRoutes(root)
			mux := http.NewServeMux()
			calls := 0
			mux.HandleFunc("GET /v1/provider/projects/{project_id}", func(w http.ResponseWriter, r *http.Request) {
				calls++
				p, err := Current(r.Context())
				if err != nil || p.OwnerID != "legacy-owner" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Fatal("provider did not receive scoped principal", p, err)
				}
				if name == "foreign" {
					fault.WriteProblem(w, r, fault.New(404, "not_found", "missing"))
					return
				}
				if name == "late-revoke" {
					a.rejectAt = a.verifies + 1
				}
				jsonio.Write(w, 200, map[string]string{"private": strings.Repeat("secret", 300000)})
			})
			if err = InstallAssistantOperations(mux, []ReadOperation{{ID: "thought.knowledge_base", Resource: "thought", Path: "/v1/provider/projects/{project_id}", Project: true}}, peers); err != nil {
				t.Fatal(err)
			}
			host, err := New(Config{Origin: "http://127.0.0.1:9361", CoreOrigin: "http://127.0.0.1:19310", Core: a, SessionSecret: []byte(strings.Repeat("s", 32)), OwnerAliases: map[string]string{"canonical-id": "legacy-owner"}, PeerRoutes: peers})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("POST", "http://127.0.0.1:9361/__core_peer", http.NoBody)
			r.Header.Set("Authorization", "Bearer synthetic-peer-grant")
			r.Header.Set("X-Core-Peer-Path", path)
			w := httptest.NewRecorder()
			host.Handler(mux).ServeHTTP(w, r)
			expected := 200
			if name == "foreign" {
				expected = 404
			}
			if name == "late-revoke" {
				expected = 401
			}
			if name == "wrong-purpose" || name == "generic-peer" {
				expected = 403
			}
			if w.Code != expected || strings.Contains(w.Body.String(), "secret") {
				t.Fatal(w.Code, w.Body.String())
			}
			if expected == 200 && strings.TrimSpace(w.Body.String()) != `{"allowed":true}` {
				t.Fatal("non-fact response", w.Body.String())
			}
			if (name == "wrong-purpose" || name == "generic-peer") && calls != 0 {
				t.Fatal("unauthorized read reached business owner")
			}
		})
	}
}
