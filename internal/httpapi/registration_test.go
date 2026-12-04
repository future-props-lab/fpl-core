package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
)

func TestInvitationHTTPManagementAndAtomicBrowserRegistration(t *testing.T) {
	b, _, owner := businessFixture(t)
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	b.Identity.Invitations = &identity.Invitations{Store: b.Identity.Store, Cipher: cipher}
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	b.Install(mux)
	handler := Boundary(b.Identity.Origin, mux)
	const base = "/v1/platform/registration-invite-codes"
	w := request(t, handler, "POST", base, `{"name":"Synthetic invitation","max_uses":1.0,"validity_days":7}`, &owner, b.Identity.Origin)
	if w.Code != 201 {
		t.Fatal("create invitation", w.Code, w.Body.String())
	}
	var created struct {
		Invite identity.Invitation `json:"invite"`
		Secret string              `json:"secret"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Secret == "" {
		t.Fatal(err)
	}
	path := base + "/" + created.Invite.ID
	if w := request(t, handler, "GET", base+"?status=active&page_size=1", "", &owner, ""); w.Code != 200 || strings.Contains(w.Body.String(), created.Secret) {
		t.Fatal("list exposed invitation", w.Code)
	}
	if w := request(t, handler, "GET", base+"?page_size=101", "", &owner, ""); w.Code != 422 {
		t.Fatal("page bound", w.Code)
	}
	if w := request(t, handler, "POST", path+"/secret", "", &owner, b.Identity.Origin); w.Code != 403 {
		t.Fatal("local recovery session revealed secret", w.Code)
	}
	body := `{"username":"Fresh.User","display_name":"","password":"synthetic-registration-password","email":"Synthetic@Example.invalid","invite_code":"` + created.Secret + `"}`
	if w := request(t, handler, "POST", "/v1/auth/register", body, nil, ""); w.Code != 403 {
		t.Fatal("registration accepted without browser origin", w.Code)
	}
	w = request(t, handler, "POST", "/v1/auth/register", body, nil, b.Identity.Origin)
	if w.Code != 201 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("register", w.Code, w.Body.String())
	}
	var registration struct {
		User struct {
			ID, Username string
			Name         string `json:"display_name"`
			Role         string `json:"platform_role"`
			Admin        bool   `json:"is_platform_admin"`
		} `json:"user"`
		Forced  bool   `json:"must_change_password"`
		Expires string `json:"session_expires_at"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &registration); err != nil {
		t.Fatal(err)
	}
	if registration.User.Username != "Fresh.User" || registration.User.Name != "Fresh.User" || registration.User.Role != "user" || registration.User.Admin || registration.Forced || registration.Expires == "" {
		t.Fatal("incorrect public registration identity")
	}
	var token, csrf string
	for _, cookie := range w.Result().Cookies() {
		switch cookie.Name {
		case "core_session":
			token = cookie.Value
		case "core_csrf":
			csrf = cookie.Value
		}
	}
	registered := identity.Credentials{Token: token, CSRF: csrf}
	if w := request(t, handler, "GET", "/v1/model-providers", "", &registered, ""); w.Code != 200 {
		t.Fatal("registered private storage unavailable", w.Code, w.Body.String())
	}
	if w := request(t, handler, "GET", base, "", &registered, ""); w.Code != 403 {
		t.Fatal("registered user obtained admin governance", w.Code)
	}
	if w := request(t, handler, "POST", "/v1/auth/register", strings.Replace(body, "Fresh.User", "Another.User", 1), nil, b.Identity.Origin); w.Code != 409 {
		t.Fatal("single use invitation reused", w.Code)
	}
	w = request(t, handler, "GET", path+"/redemptions", "", &owner, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Fresh.User") || strings.Contains(w.Body.String(), created.Secret) {
		t.Fatal("redemption projection", w.Code)
	}
	if w := request(t, handler, "PATCH", path, `{"expected_revision":0,"max_uses":2}`, &owner, b.Identity.Origin); w.Code != 409 {
		t.Fatal("stale pre-redemption revision accepted", w.Code)
	}
	if w := request(t, handler, "PATCH", path, `{"expected_revision":1,"max_uses":2}`, &owner, b.Identity.Origin); w.Code != 200 {
		t.Fatal("extend quota", w.Code, w.Body.String())
	}
	if w := request(t, handler, "POST", path+"/actions", `{"expected_revision":2,"action":"extend","days":2}`, &owner, b.Identity.Origin); w.Code != 200 {
		t.Fatal("extend expiry", w.Code)
	}
	if w := request(t, handler, "POST", path+"/actions", `{"expected_revision":3,"action":"reset_expiry"}`, &owner, b.Identity.Origin); w.Code != 200 {
		t.Fatal("reset expiry", w.Code)
	}
	if w := request(t, handler, "POST", path+"/actions", `{"expected_revision":4,"action":"delete"}`, &owner, b.Identity.Origin); w.Code != 200 {
		t.Fatal("soft delete", w.Code)
	}
	if w := request(t, handler, "GET", base+"?status=deleted", "", &owner, ""); w.Code != 200 || !strings.Contains(w.Body.String(), created.Invite.ID) {
		t.Fatal("deleted history", w.Code)
	}
	if w := request(t, handler, "GET", path+"/redemptions", "", &owner, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Fresh.User") {
		t.Fatal("redemptions disappeared after soft delete", w.Code)
	}
	// A fresh request using a service credential cannot enter governance.
	r := httptest.NewRequest("GET", b.Identity.Origin+base, nil)
	r.Header.Set("Authorization", "Bearer "+created.Secret)
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, r)
	if denied.Code != 401 {
		t.Fatal("invitation accepted as governance credential")
	}
	if _, err := b.Identity.Store.Session(context.Background(), token, "core"); err != nil {
		t.Fatal("new session missing", err)
	}
	if _, err := time.Parse(time.RFC3339, registration.Expires); err != nil {
		t.Fatal("session time", err)
	}
	compat := request(t, handler, "POST", "/v1/identity/invitations", `{}`, &owner, b.Identity.Origin)
	if compat.Code != 200 {
		t.Fatal("compat invitation factory", compat.Code, compat.Body.String())
	}
	var old struct {
		Code string `json:"invitation"`
	}
	if err := json.Unmarshal(compat.Body.Bytes(), &old); err != nil {
		t.Fatal(err)
	}
	compatBody := `{"username":"Compat.User","display_name":"Compatibility","password":"synthetic-compat-password","invitation":"` + old.Code + `"}`
	compat = request(t, handler, "POST", "/v1/identity/register", compatBody, nil, b.Identity.Origin)
	if compat.Code != 200 {
		t.Fatal("compat registration", compat.Code, compat.Body.String())
	}
	if len(compat.Result().Cookies()) != 2 {
		t.Fatal("compat registration did not publish session")
	}
	if w := request(t, handler, "POST", "/v1/identity/register", strings.Replace(compatBody, "Compat.User", "Compat.Second", 1), nil, b.Identity.Origin); w.Code != 409 {
		t.Fatal("compat invitation quota reused", w.Code)
	}
	canonical := request(t, handler, "GET", base+"?status=exhausted", "", &owner, "")
	if canonical.Code != 200 || !strings.Contains(canonical.Body.String(), "单次邀请") {
		t.Fatal("compat path did not use canonical invitation facts", canonical.Code)
	}
}
