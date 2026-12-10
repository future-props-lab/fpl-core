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
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestSetupBrowserApprovalAndProofOnlyHostExchange(t *testing.T) {
	i, _ := identityFixture(t)
	ctx := context.Background()
	srv := httptest.NewUnstartedServer(nil)
	i.Origin = "http://" + srv.Listener.Addr().String()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(dir, 0700)
	cipher, err := secrets.Initialize(dir)
	if err != nil {
		t.Fatal(err)
	}
	i.Setup = &identity.Setup{Store: i.Store, Cipher: cipher, Origin: i.Origin}
	mux := http.NewServeMux()
	i.Install(mux)
	srv.Config.Handler = Boundary(i.Origin, mux)
	srv.Start()
	defer srv.Close()
	owner, err := i.Store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	browser, err := i.Store.Issue(ctx, owner.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, credentials *identity.Credentials, csrf bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, i.Origin+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", i.Origin)
		if credentials != nil {
			r.AddCookie(&http.Cookie{Name: "core_session", Value: credentials.Token})
			if csrf {
				r.Header.Set("X-Core-CSRF", credentials.CSRF)
			}
		}
		w := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(w, r)
		return w
	}
	proof := strings.Repeat("synthetic-host-proof", 3)
	sum := sha256.Sum256([]byte(proof))
	q := protocol.SetupRequest{Profile: "Synthetic Host", Challenge: hex.EncodeToString(sum[:]), Applications: []protocol.SetupApplication{{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19363"}}}
	raw, _ := json.Marshal(q)
	w := call("POST", "/v1/setup/authorizations", string(raw), nil, false)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var created protocol.SetupCreated
	if err = json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	path := "/v1/setup/authorizations/" + created.ID
	if w = call("POST", path+"/approve", "", nil, false); w.Code != 401 {
		t.Fatal("anonymous approval", w.Code)
	}
	if w = call("POST", path+"/approve", "", &browser, false); w.Code != 403 {
		t.Fatal("approval without CSRF", w.Code)
	}
	for _, headers := range []struct{ origin, csrf string }{{"", browser.CSRF}, {"http://evil.invalid", browser.CSRF}, {i.Origin, "wrong-synthetic-csrf"}} {
		r := httptest.NewRequest("POST", i.Origin+path+"/approve", nil)
		r.AddCookie(&http.Cookie{Name: "core_session", Value: browser.Token})
		r.Header.Set("Origin", headers.origin)
		r.Header.Set("X-Core-CSRF", headers.csrf)
		denied := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(denied, r)
		if denied.Code != 403 {
			t.Fatal("setup approval accepted wrong origin or CSRF", denied.Code)
		}
	}
	w = call("POST", path+"/approve", "", &browser, true)
	if w.Code != 200 || strings.Contains(w.Body.String(), `"token"`) {
		t.Fatal("browser received installation secrets", w.Code, w.Body.String())
	}
	if w = call("GET", path, "", &browser, false); w.Code != 200 || strings.Contains(w.Body.String(), `"token"`) {
		t.Fatal("summary leaked credentials", w.Code)
	}
	body, _ := json.Marshal(map[string]string{"verifier": proof})
	if w = call("POST", path+"/exchange", string(body), &browser, true); w.Code != 403 {
		t.Fatal("browser cookie exchanged Host receipt", w.Code)
	}
	w = call("POST", path+"/exchange", string(body), nil, false)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
	var result protocol.SetupResult
	if err = json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	grant := result.Applications[q.Applications[0].ID]
	if grant.Client == nil {
		t.Fatal("missing original credential")
	}
	sdk, err := client.New(srv.URL, grant.Client.ID, grant.Client.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer sdk.CloseIdleConnections()
	binding, err := sdk.VerifyInstallation(ctx, grant.AccountID, grant.ApplicationOrigin, grant.Bridge.Token)
	if err != nil || binding.AccountID != owner.ID {
		t.Fatal(binding, err)
	}
	if _, err = sdk.VerifyInstallation(ctx, "another-account", grant.ApplicationOrigin, grant.Bridge.Token); err == nil {
		t.Fatal("installation proof crossed account")
	}
	if _, err = sdk.VerifyInstallation(ctx, grant.AccountID, grant.ApplicationOrigin, result.Bridge.Token); err == nil {
		t.Fatal("Core bridge became application install authority")
	}
	if err = i.Store.RevokeApplication(ctx, owner.ID, grant.Client.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = sdk.VerifyInstallation(ctx, grant.AccountID, grant.ApplicationOrigin, grant.Bridge.Token); err == nil {
		t.Fatal("revoked install verified")
	}
}
