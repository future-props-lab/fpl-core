package httpapi

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestLocalDesktopHTTPAndSDKPreserveOriginalScope(t *testing.T) {
	i, _ := identityFixture(t)
	ctx := context.Background()
	account, err := i.Store.Create(ctx, "original-desktop", "Original", "synthetic-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	bound := identity.LocalDesktopApplication{AccountID: account.ID, CoreOrigin: i.Origin, Application: identity.Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:9361", Callback: "/apps/auth/callback"}, ClientToken: strings.Repeat("s", 43), Bridge: protocol.InstallationBridge{ID: "synthetic-desktop", Token: strings.Repeat("b", 43)}}
	if _, err = i.Store.ConfigureLocal(ctx, bound); err != nil {
		t.Fatal(err)
	}
	checks := 0
	blocked := false
	i.LocalDesktop = &LocalDesktop{Applications: map[string]identity.LocalDesktopApplication{bound.Application.ID: bound}, CheckRuntime: func(context.Context) error {
		checks++
		if blocked {
			return fault.New(409, "source_import_pending", "synthetic unpublished source")
		}
		return nil
	}}
	mux := http.NewServeMux()
	i.Install(mux)
	body := `{"application_id":"dsh-visual-workshop","bridge_token":"` + bound.Bridge.Token + `"}`
	call := func(data, token string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", i.Origin+"/v1/identity/desktop-session", strings.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		Boundary(i.Origin, mux).ServeHTTP(w, r)
		return w
	}
	for _, headers := range []map[string]string{{"Origin": i.Origin}, {"Cookie": "core_session=synthetic"}, {"Sec-Fetch-Site": "same-origin"}} {
		if w := call(body, bound.ClientToken, headers); w.Code != 403 {
			t.Fatal("browser minted desktop session", w.Code)
		}
	}
	for _, data := range []string{strings.Replace(body, bound.Bridge.Token, "wrong", 1), strings.TrimSuffix(body, "}") + `,"account_id":"another"}`, `{"application_id":"dsh-visual-workshop","application_id":"dsh-video-editor","bridge_token":"wrong"}`} {
		if w := call(data, bound.ClientToken, nil); w.Code < 400 {
			t.Fatal("invalid desktop scope accepted")
		}
	}
	if w := call(body, "wrong", nil); w.Code < 400 {
		t.Fatal("wrong service accepted")
	}
	blocked = true
	if w := call(body, bound.ClientToken, nil); w.Code != 409 {
		t.Fatal("preparing root issued session", w.Code)
	}
	blocked = false
	w := call(body, bound.ClientToken, nil)
	if w.Code != 200 || len(w.Result().Cookies()) != 0 {
		t.Fatal("service issue", w.Code, w.Body.String())
	}
	var credentials identity.Credentials
	if json.Unmarshal(w.Body.Bytes(), &credentials) != nil {
		t.Fatal("credentials decode")
	}
	if _, err = i.Store.Session(ctx, credentials.Token, "core"); err == nil {
		t.Fatal("desktop session became Core session")
	}
	// The installed public SDK reaches the same endpoint, without a browser or
	// installation approval and without selecting any account in its request.
	server := httptest.NewServer(mux)
	defer server.Close()
	sdk, err := client.New(server.URL, bound.Application.ID, bound.ClientToken)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	c, err := sdk.LocalDesktopSession(ctx, bound.Bridge.Token)
	if err != nil || c.Account.ID != account.ID {
		t.Fatal("SDK local entry", err)
	}
	if checks < 4 {
		t.Fatal("runtime not rechecked after issue")
	}
	if err = i.Store.RevokeApplication(ctx, account.ID, bound.Application.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.LocalDesktopSession(ctx, bound.Bridge.Token); err == nil {
		t.Fatal("revoked installation still minted sessions")
	}
	if _, err = i.Store.Session(ctx, c.Token, bound.Application.ID); err == nil {
		t.Fatal("revoked app retained local session")
	}
}

func TestLocalDesktopHTTPRevokesSessionOnLateRuntimeFailure(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	store, err := identity.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	i := Identity{Store: store, Origin: "http://127.0.0.1:19310"}
	account, err := i.Store.Create(ctx, "original-late", "Original", "synthetic-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	bound := identity.LocalDesktopApplication{AccountID: account.ID, CoreOrigin: i.Origin, Application: identity.Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:9361", Callback: "/apps/auth/callback"}, ClientToken: strings.Repeat("s", 43), Bridge: protocol.InstallationBridge{ID: "synthetic-late", Token: strings.Repeat("b", 43)}}
	if _, err = i.Store.ConfigureLocal(ctx, bound); err != nil {
		t.Fatal(err)
	}
	n := 0
	i.LocalDesktop = &LocalDesktop{Applications: map[string]identity.LocalDesktopApplication{bound.Application.ID: bound}, CheckRuntime: func(context.Context) error {
		n++
		if n > 1 {
			return fault.New(409, "source_import_pending", "changed")
		}
		return nil
	}}
	mux := http.NewServeMux()
	i.Install(mux)
	r := httptest.NewRequest("POST", i.Origin+"/v1/identity/desktop-session", strings.NewReader(`{"application_id":"dsh-visual-workshop","bridge_token":"`+bound.Bridge.Token+`"}`))
	r.Header.Set("Authorization", "Bearer "+bound.ClientToken)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 409 || strings.Contains(w.Body.String(), `"token"`) {
		t.Fatal("unpublished session escaped", w.Code)
	}
	// Inspect the real persisted session table after the late check fails.
	// The service must not leave a minted session merely because HTTP hid it.
	db, err := sqlite.Open(ctx, filepath.Join(root, "identity.db"), true)
	if err != nil {
		t.Fatal(err)
	}
	var sessions int
	err = db.QueryRow("SELECT count(*) FROM account_session").Scan(&sessions)
	db.Close()
	if err != nil || sessions != 0 {
		t.Fatal("late failure leaked a persisted session", sessions, err)
	}
	c, err := i.Store.LocalDesktopSession(ctx, bound, bound.Application.ID, bound.ClientToken, bound.Bridge.Token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = i.Store.Session(ctx, c.Token, bound.Application.ID); err != nil {
		t.Fatal(err)
	}
}
