package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func businessFixture(t *testing.T) (Business, http.Handler, identity.Credentials) {
	t.Helper()
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	for _, name := range []string{"identity", "accounts", "provisioning"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	accounts, err := identity.Initialize(ctx, filepath.Join(root, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { accounts.Close() })
	a, err := accounts.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tenants.InitializeProfile(ctx, root, a.ID); err != nil {
		t.Fatal(err)
	}
	manager, err := tenants.New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	manager.AuthorizeCredential = accounts.ModelTaskAuthorizer(nil)
	i := Identity{Store: accounts, Origin: "http://127.0.0.1:19310", PrepareAccount: manager.Prepare, CancelAccount: manager.Revoke}
	b := Business{Identity: i, Tenants: manager}
	mux := http.NewServeMux()
	i.Install(mux)
	hub := b.Install(mux)
	t.Cleanup(hub.Close)
	credentials, err := accounts.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return b, Boundary(i.Origin, mux), credentials
}

func TestCatalogHTTPAccountIsolationAndCredentialRedaction(t *testing.T) {
	b, handler, owner := businessFixture(t)
	if w := request(t, handler, "GET", "/v1/model-providers", "", nil, ""); w.Code != 401 {
		t.Fatal("unauthenticated catalog access", w.Code)
	}
	w := request(t, handler, "POST", "/v1/model-providers", `{"expected_catalog_revision":0,"name":"Synthetic","kind":"openai","api_key":"never-expose-synthetic-key"}`, &owner, b.Identity.Origin)
	if w.Code != 200 || strings.Contains(w.Body.String(), "never-expose") {
		t.Fatal("catalog create or credential redaction", w.Code)
	}
	var created struct {
		Provider struct {
			ID string `json:"id"`
		} `json:"provider"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	w = request(t, handler, "DELETE", "/v1/model-providers/"+created.Provider.ID+"?expected_catalog_revision=0", "", &owner, b.Identity.Origin)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"current"`) {
		t.Fatal("CAS conflict missing safe current catalog", w.Code)
	}
	a, err := b.Identity.Store.CreatePrepared(context.Background(), "ordinary", "Ordinary", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(context.Background(), a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w = request(t, handler, "GET", "/v1/model-providers", "", &other, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "Synthetic") {
		t.Fatal("catalog crossed account boundary", w.Code)
	}
	w = request(t, handler, "DELETE", "/v1/model-providers/"+created.Provider.ID+"?expected_catalog_revision=0", "", &other, b.Identity.Origin)
	if w.Code != 404 {
		t.Fatal("cross-account mutation accepted", w.Code)
	}
	w = request(t, handler, "DELETE", "/v1/model-providers/"+created.Provider.ID+"?expected_catalog_revision=1", "", &owner, b.Identity.Origin)
	if w.Code != 200 {
		t.Fatal("query revision DELETE contract", w.Code)
	}
}
func TestTaskHTTPHidesConnectionAndRejectsOtherAccount(t *testing.T) {
	b, handler, owner := businessFixture(t)
	ctx := context.Background()
	tenant, err := b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := tenant.Store.Admit(ctx, protocol.Execution{ApplicationID: "core", RequestID: "test", SessionID: "test"}, json.RawMessage(`{"credential_ref":"private-reference","payload":{"sensitive":"secret"}}`))
	if err != nil {
		t.Fatal(err)
	}
	w := request(t, handler, "GET", "/v1/tasks/"+task.ID, "", &owner, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "credential_ref") || strings.Contains(w.Body.String(), "sensitive") {
		t.Fatal("private task snapshot exposed", w.Code)
	}
	a, err := b.Identity.Store.CreatePrepared(ctx, "other-user", "Other", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/tasks/" + task.ID, "/v1/tasks/" + task.ID + "/events"} {
		w = request(t, handler, "GET", path, "", &other, "")
		if w.Code != 404 {
			t.Fatal("task crossed account boundary", w.Code)
		}
	}
	w = request(t, handler, "POST", "/v1/tasks/"+task.ID+"/cancel", "{}", &owner, b.Identity.Origin)
	if w.Code != 200 {
		t.Fatal("cancel queued task", w.Code)
	}
	w = request(t, handler, "GET", "/v1/tasks/"+task.ID+"/stream?after=0", "", &owner, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "event: settled") {
		t.Fatal("terminal SSE receipt", w.Code)
	}
}
