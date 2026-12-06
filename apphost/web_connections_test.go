package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackagedWebRootRoutesConnectedInternalV1ThroughActualHTTPAuthority(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	web := t.TempDir()
	if e := os.WriteFile(filepath.Join(web, "index.html"), []byte("<p>packaged-spa-marker</p>"), 0600); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	authority := &backgroundTestAuthority{}
	host, e := New(Config{Origin: origin, CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("s", 32))})
	if e != nil {
		t.Fatal(e)
	}
	links, e := NewApplicationConnections(root, authority.ApplicationID(), origin, host.BackgroundJobs(), func(in ConnectionApproval) (ConnectionApproval, error) { return in, nil })
	if e != nil {
		t.Fatal(e)
	}
	mux := http.NewServeMux()
	links.Install(mux)
	mux.HandleFunc("GET /_internal/v1/video-segment-targets", func(w http.ResponseWriter, r *http.Request) {
		a, e := links.Authenticate(r)
		if e != nil {
			endpoint(func(http.ResponseWriter, *http.Request) error { return e })(w, r)
			return
		}
		if a.SourceAccount != "different-source" {
			t.Fatal("source identity changed")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"items":[]}`)
	})
	handler, e := applicationWebHandler(web, host.Handler(mux))
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = handler
	server.Start()
	defer server.Close()
	client := server.Client()
	body := `{"name":"explicit","source_application":"dsh-video-editor","source_origin":"http://127.0.0.1:18594","source_account_id":"different-source","scope":{"purpose":"test","project_ids":["selected"]}}`
	r, _ := http.NewRequest("POST", origin+"/v1/app/connections", strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: host.prefix + "_session", Value: "synthetic-token"})
	sum := sha256.Sum256([]byte("synthetic-token"))
	r.Header.Set("X-CSRF-Token", host.csrf(hex.EncodeToString(sum[:])))
	response, e := client.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal(response.StatusCode, string(raw))
	}
	var grant ConnectionReceipt
	if e = json.Unmarshal(raw, &grant); e != nil {
		t.Fatal(e)
	}
	request := func(path string, authorized bool) (int, string) {
		r, _ := http.NewRequestWithContext(context.Background(), "GET", origin+path, nil)
		if authorized {
			r.Header.Set("Authorization", "Bearer "+grant.Credential)
			r.Header.Set("X-FPL-Source-Account", grant.SourceAccount)
		}
		out, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer out.Body.Close()
		body, _ := io.ReadAll(out.Body)
		return out.StatusCode, string(body)
	}
	code, data := request("/_internal/v1/video-segment-targets", false)
	if code != 403 || strings.Contains(data, "packaged-spa-marker") {
		t.Fatal("static gate bypassed connection auth", code, data)
	}
	code, data = request("/_internal/v1/video-segment-targets", true)
	if code != 200 || data != `{"items":[]}` {
		t.Fatal("internal provider response replaced by SPA", code, data)
	}
	for _, p := range []string{"/_internal/v1/not-declared", "/_internal/v2/video-segment-targets", "/_internal/private", "/_internal"} {
		code, data = request(p, true)
		if code != 404 || strings.Contains(data, "packaged-spa-marker") {
			t.Fatal("unknown private prefix exposed", p, code, data)
		}
	}
	code, data = request("/apps/synthetic-project", false)
	if code != 200 || !strings.Contains(data, "packaged-spa-marker") {
		t.Fatal("normal SPA route lost", code, data)
	}
}
