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

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type backgroundTestAuthority struct {
	pluginTestAuthority
	onRead func()
}

func (a *backgroundTestAuthority) Introspect(ctx context.Context, token string) (client.Session, error) {
	s, err := a.pluginTestAuthority.Introspect(ctx, token)
	if err != nil {
		return s, err
	}
	s.Kind = "browser"
	if strings.HasPrefix(token, "independent-plugin-core-session-") {
		s.Kind = "plugin"
	}
	s.Audience = a.ApplicationID()
	if a.onRead != nil {
		f := a.onRead
		a.onRead = nil
		f()
	}
	return s, nil
}
func TestBackgroundJobsKeepBrowserAndPluginActorsAndFreshPairing(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	authority := &backgroundTestAuthority{}
	access, err := NewPluginAccess(root, authority.ApplicationID(), "http://127.0.0.1:9363")
	if err != nil {
		t.Fatal(err)
	}
	host, err := New(Config{Origin: access.origin, CoreOrigin: "http://127.0.0.1:19310", Core: authority, Plugin: access, SessionSecret: []byte(strings.Repeat("s", 32))})
	if err != nil {
		t.Fatal(err)
	}
	var captured Principal
	handler := host.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, err = Current(r.Context())
		if err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(200)
	}))
	csrfSum := sha256.Sum256([]byte("synthetic-token"))
	csrf := host.csrf(hex.EncodeToString(csrfSum[:]))
	call := func(path, body, local string, browser bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", access.origin+path, strings.NewReader(body))
		if browser {
			r.Header.Set("Origin", access.origin)
			r.Header.Set("X-CSRF-Token", csrf)
			r.AddCookie(&http.Cookie{Name: host.prefix + "_session", Value: "synthetic-token"})
		} else {
			r.Header.Set("Authorization", "Bearer "+local)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	pair := func(readonly bool) string {
		body := `{}`
		if readonly {
			body = `{"read_only":true}`
		}
		if w := call("/v1/app/plugin", body, "", true); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		raw, err := os.ReadFile(filepath.Join(root, "plugin.json"))
		if err != nil {
			t.Fatal(err)
		}
		var config map[string]string
		if json.Unmarshal(raw, &config) != nil {
			t.Fatal("plugin config")
		}
		return config["token"]
	}
	jobs := &BackgroundJobs{core: authority, plugin: access}
	ctx := context.Background()
	if w := call("/v1/thought-workshop/jobs", `{}`, "", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	browser, err := captured.CaptureBackgroundJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = browser.Refresh(ctx, jobs, captured.Token); err != nil {
		t.Fatal(err)
	}
	local := pair(false)
	if w := call("/v1/thought-workshop/jobs", `{}`, local, false); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	plugin := captured
	proof, err := plugin.CaptureBackgroundJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := proof.PrivateJSON()
	if err != nil || strings.Contains(string(raw), plugin.Token) || strings.Contains(string(raw), local) {
		t.Fatal("credential in private identity", err)
	}
	if _, err = json.Marshal(proof); err == nil {
		t.Fatal("private binding serialized as public DTO")
	}
	restored, err := RestoreBackgroundJobAuthorization(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = restored.Refresh(ctx, jobs, plugin.Token); err != nil {
		t.Fatal(err)
	}
	if err = restored.Refresh(ctx, jobs, "synthetic-token"); err == nil {
		t.Fatal("plugin job switched to browser")
	}
	if err = restored.Refresh(ctx, &BackgroundJobs{core: authority}, plugin.Token); err == nil {
		t.Fatal("plugin job lost local pairing boundary")
	}
	authority.onRead = func() {
		record, e := access.read()
		if e != nil {
			t.Fatal(e)
		}
		record.ReadOnly = true
		if e = privatefile.JSON(filepath.Join(root, "go-plugin.json"), record); e != nil {
			t.Fatal(e)
		}
	}
	if err = restored.Refresh(ctx, jobs, plugin.Token); err == nil {
		t.Fatal("late readonly change allowed job")
	}
	pair(false)
	if err = restored.Refresh(ctx, jobs, plugin.Token); err == nil {
		t.Fatal("rotated pairing reused old job actor")
	}
	local = pair(true)
	r := httptest.NewRequest("GET", access.origin+"/v1/thought-workshop/projects", nil)
	r.Header.Set("Authorization", "Bearer "+local)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, err = captured.CaptureBackgroundJob(ctx); err == nil {
		t.Fatal("readonly plugin created write job")
	}
	peer := plugin
	peer.peer = &peerAuthorization{}
	if _, err = peer.CaptureBackgroundJob(ctx); err == nil {
		t.Fatal("peer grant created unrelated background job")
	}
	fake := plugin
	fake.plugin = nil
	fake.Actor = protocol.Actor{AuthKind: "management_api_key", Scopes: []string{"studio:write"}}
	if _, err = fake.CaptureBackgroundJob(ctx); err == nil {
		t.Fatal("unclassified key created job")
	}
	authority.revoked = true
	if err = browser.Refresh(ctx, jobs, "synthetic-token"); err == nil {
		t.Fatal("revoked browser retained job authority")
	}
}
