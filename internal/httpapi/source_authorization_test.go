package httpapi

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

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestSourceAuthorizationHTTPAllowsOnlyOriginalLoginAndInstallation(t *testing.T) {
	i, _ := identityFixture(t)
	ctx := context.Background()
	owner, err := i.Store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = i.Store.ResetPassword(ctx, owner.ID, "synthetic-original-password-123"); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cipher, err := secrets.Initialize(dir)
	if err != nil {
		t.Fatal(err)
	}
	i.Setup = &identity.Setup{Store: i.Store, Cipher: cipher, Origin: i.Origin}
	preparing := true
	webCalls := 0
	assembly := SourceAuthorization{Identity: i, CheckPreparing: func(context.Context) error {
		if !preparing {
			return fault.New(409, "source_import_invalid", "synthetic changed gate")
		}
		return nil
	}, Web: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { webCalls++; w.Write([]byte("synthetic page")) })}
	h := Boundary(i.Origin, assembly.Handler())
	call := func(method, path, body string, c *identity.Credentials) *httptest.ResponseRecorder {
		return request(t, h, method, path, body, c, i.Origin)
	}
	w := call("POST", "/v1/identity/login", `{"username":"`+owner.Username+`","password":"synthetic-original-password-123"}`, nil)
	if w.Code != 200 {
		t.Fatal("original login", w.Code, w.Body.String())
	}
	var browser identity.Credentials
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "core_session" {
			browser.Token = cookie.Value
		}
		if cookie.Name == "core_csrf" {
			browser.CSRF = cookie.Value
		}
	}
	if browser.Token == "" || browser.CSRF == "" {
		t.Fatal("missing browser credentials")
	}
	if w = call("GET", "/v1/identity/me", "", &browser); w.Code != 200 {
		t.Fatal(w.Code)
	}
	// Identity.Install contains all these endpoints. The assembly must prevent
	// even a valid owner session (and inherited AllowLocalSession=true) using them.
	for _, op := range []struct{ method, path string }{
		{"POST", "/v1/session/local"}, {"POST", "/v1/auth/bootstrap"},
		{"GET", "/v1/identity/accounts"}, {"POST", "/v1/identity/accounts"},
		{"POST", "/v1/identity/register"}, {"POST", "/v1/identity/invitations"},
		{"POST", "/v1/identity/applications"}, {"GET", "/v1/identity/authorize"},
		{"POST", "/v1/identity/exchange"}, {"POST", "/v1/tasks"},
		{"GET", "/v1/assets"}, {"GET", "/v1/models"}, {"GET", "/__lifecycle/status"},
		{"GET", "/accounts"}, {"POST", "/setup/authorize"},
	} {
		if w = call(op.method, op.path, "{}", &browser); w.Code != 409 || !strings.Contains(w.Body.String(), "source_import_pending") {
			t.Fatal("business/control route escaped whitelist", op, w.Code, w.Body.String())
		}
	}
	proof := strings.Repeat("synthetic-host-proof", 3)
	sum := sha256.Sum256([]byte(proof))
	q := protocol.SetupRequest{Profile: "Synthetic stopped import", Challenge: hex.EncodeToString(sum[:]), ExpectedAccount: &owner.ID,
		Applications: []protocol.SetupApplication{{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:19361", ExpectedAccount: &owner.ID}}}
	raw, _ := json.Marshal(q)
	if w = call("POST", "/v1/setup/authorizations", string(raw), &browser); w.Code != 403 {
		t.Fatal("browser created host request", w.Code)
	}
	w = call("POST", "/v1/setup/authorizations", string(raw), nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var created protocol.SetupCreated
	if err = json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	path := "/v1/setup/authorizations/" + created.ID
	if w = call("POST", path+"/approve", "", nil); w.Code != 401 {
		t.Fatal("anonymous approval", w.Code)
	}
	wrong := browser
	wrong.CSRF = "wrong"
	if w = call("POST", path+"/approve", "", &wrong); w.Code != 403 {
		t.Fatal("wrong CSRF", w.Code)
	}
	if w = request(t, h, "POST", path+"/approve", "", &browser, "http://evil.invalid"); w.Code != 403 {
		t.Fatal("cross-origin approval", w.Code)
	}
	for _, op := range []struct{ method, path string }{{"GET", path}, {"POST", path + "/approve"}} {
		if w = call(op.method, op.path, "", &browser); w.Code != 200 || strings.Contains(w.Body.String(), `"token"`) {
			t.Fatal("browser approval/summary", w.Code, w.Body.String())
		}
	}
	if w = call("POST", path+"/exchange", `{"verifier":"`+proof+`"}`, &browser); w.Code != 403 {
		t.Fatal("browser claimed host result", w.Code)
	}
	if w = call("POST", path+"/exchange", `{"verifier":"`+strings.Repeat("wrong", 12)+`"}`, nil); w.Code != 401 {
		t.Fatal("wrong proof", w.Code)
	}
	w = call("POST", path+"/exchange", `{"verifier":"`+proof+`"}`, nil)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
	var result protocol.SetupResult
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	grant := result.Applications["dsh-visual-workshop"]
	if grant.Client == nil || grant.AccountID != owner.ID {
		t.Fatal("original account not retained")
	}
	installation, _ := json.Marshal(protocol.InstallationProof{ApplicationID: grant.Client.ID, AccountID: owner.ID, ApplicationOrigin: grant.ApplicationOrigin, BridgeToken: grant.Bridge.Token})
	r := httptest.NewRequest("POST", i.Origin+"/v1/identity/installation", strings.NewReader(string(installation)))
	r.Header.Set("Authorization", "Bearer "+grant.Client.Token)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal("provider installation verification", w.Code, w.Body.String())
	}
	if err = i.Store.RevokeApplication(ctx, owner.ID, grant.Client.ID); err != nil {
		t.Fatal(err)
	}
	if w = call("POST", path+"/exchange", `{"verifier":"`+proof+`"}`, nil); w.Code < 400 {
		t.Fatal("revoked result recovered")
	}
	for _, path := range []string{"/", "/auth/login", "/setup/authorize?request_id=" + created.ID, "/assets/main.js"} {
		if w = call("GET", path, "", nil); w.Code != 200 {
			t.Fatal("authorization page unavailable", path, w.Code)
		}
	}
	if webCalls != 4 {
		t.Fatal("unexpected web access", webCalls)
	}
	w = call("GET", "/ready", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"business_available":false`) || strings.Contains(w.Body.String(), `"ready":true`) {
		t.Fatal("business readiness published", w.Body.String())
	}
	preparing = false
	for _, path := range []string{"/v1/identity/me", path, "/ready", "/assets/main.js"} {
		if w = call("GET", path, "", &browser); w.Code != 409 || !strings.Contains(w.Body.String(), "source_import_invalid") {
			t.Fatal("changed gate accepted", path, w.Code)
		}
	}
	assembly.CheckPreparing = nil
	if w = request(t, assembly.Handler(), "GET", "/ready", "", nil, i.Origin); w.Code != 503 {
		t.Fatal("missing gate accepted")
	}
}
