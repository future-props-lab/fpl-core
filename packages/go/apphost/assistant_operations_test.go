package apphost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func operationFixture(t *testing.T) (*http.ServeMux, Principal, *testAuthority) {
	t.Helper()
	authority := &testAuthority{}
	s, err := authority.Introspect(context.Background(), "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	p := Principal{Account: s.Account, OwnerID: s.Account.ID, Token: "synthetic-token", Actor: protocol.Actor{UserID: s.Account.ID, SessionID: &s.ID, Scopes: []string{"studio:read", "studio:private_read"}, AuthKind: "session", PlatformRole: "user"}, authority: authority}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/provider/projects", func(w http.ResponseWriter, r *http.Request) {
		owner, err := Current(r.Context())
		if err != nil {
			t.Fatal(err)
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("forwarded browser credentials into dispatch")
		}
		jsonio.Write(w, 200, map[string]any{"items": []any{map[string]string{"id": "owned", "owner": owner.OwnerID}}, "query": r.URL.Query().Get("query")})
	})
	mux.HandleFunc("GET /v1/provider/projects/{project}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("project") {
		case "foreign":
			fault.WriteProblem(w, r, fault.New(404, "not_found", "项目不存在"))
		case "large":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`"` + strings.Repeat("x", operationResultLimit) + `"`))
		case "revoked":
			authority.revoked = true
			jsonio.Write(w, 200, map[string]string{"private": "must-not-publish-after-revoke"})
		default:
			jsonio.Write(w, 200, map[string]string{"id": r.PathValue("project")})
		}
	})
	operations := []ReadOperation{{ID: "synthetic.list_projects", Resource: "synthetic", Path: "/v1/provider/projects", Summary: "Owned projects", Query: []string{"query"}}, {ID: "synthetic.get_project", Resource: "synthetic", Path: "/v1/provider/projects/{project_id}"}}
	if err = InstallAssistantOperations(mux, operations); err != nil {
		t.Fatal(err)
	}
	return mux, p, authority
}
func operationCall(mux *http.ServeMux, p *Principal, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:19363"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if p != nil {
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, *p))
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}
func TestRegisteredReadsUseActualProviderAndBoundedOriginalPrincipal(t *testing.T) {
	mux, p, _ := operationFixture(t)
	if w := operationCall(mux, nil, "GET", "/v1/amadeus/operations", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := operationCall(mux, &p, "GET", "/v1/amadeus/operations", "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var catalog struct {
		Items []OperationDescriptor `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &catalog); err != nil || len(catalog.Items) != 2 {
		t.Fatal(err)
	}
	w = operationCall(mux, &p, "POST", "/v1/amadeus/operations/read", `{"operation":"synthetic.list_projects","arguments":{"query":{"query":"中文 & private"}}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), p.OwnerID) || !strings.Contains(w.Body.String(), "中文") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = operationCall(mux, &p, "POST", "/v1/amadeus/operations/read", `{"operation":"synthetic.get_project","arguments":{"path_params":{"project_id":"with space 中"}}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "with space 中") {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, item := range []struct {
		id, code string
		status   int
	}{{"foreign", "not_found", 404}, {"large", "result_too_large", 422}, {"revoked", "core_identity_revoked", 401}} {
		w = operationCall(mux, &p, "POST", "/v1/amadeus/operations/read", `{"operation":"synthetic.get_project","arguments":{"path_params":{"project_id":"`+item.id+`"}}}`)
		if w.Code != item.status || !strings.Contains(w.Body.String(), item.code) || strings.Contains(w.Body.String(), "must-not-publish") {
			t.Fatal(item.id, w.Code, w.Body.String())
		}
	}
}
func TestReadOperationsRejectWritesTraversalAndCallerAuthority(t *testing.T) {
	mux, p, _ := operationFixture(t)
	for _, body := range []string{
		`{"operation":"synthetic.delete_project","arguments":{}}`,
		`{"operation":"other.get_project","arguments":{}}`,
		`{"operation":"synthetic.get_project","arguments":{"path_params":{"project_id":"../private"}}}`,
		`{"operation":"synthetic.get_project","arguments":{"path_params":{"project_id":".."}}}`,
		`{"operation":"synthetic.get_project","arguments":{"path_params":{"project_id":"x","owner":"foreign"}}}`,
		`{"operation":"synthetic.list_projects","arguments":{"query":{"owner":"foreign"}}}`,
		`{"operation":"synthetic.list_projects","arguments":{"body":{"delete":true}}}`,
		`{"operation":"synthetic.list_projects","arguments":{"method":"DELETE"}}`,
		`{"operation":"synthetic.list_projects","arguments":null}`,
		`{"operation":"synthetic.list_projects","arguments":{"query":null}}`,
		`{"operation":"synthetic.list_projects","arguments":{"path_params":null}}`,
	} {
		w := operationCall(mux, &p, "POST", "/v1/amadeus/operations/read", body)
		if w.Code != 422 {
			t.Fatal(body, w.Code, w.Body.String())
		}
	}
	denied := p
	denied.Actor.Scopes = []string{"studio:read"}
	if w := operationCall(mux, &denied, "GET", "/v1/amadeus/operations", ""); w.Code != 403 {
		t.Fatal("private reads admitted without private scope", w.Code)
	}
}
func TestReadCatalogCannotAdvertiseMissingRoutesAndRequiredQueryIsEnforced(t *testing.T) {
	for _, op := range []ReadOperation{{ID: "synthetic.get", Resource: "synthetic", Path: "/v1/missing"}, {ID: "synthetic.get", Resource: "foreign", Path: "/v1/provider"}, {ID: "synthetic.get", Resource: "synthetic", Path: "/v1/amadeus/operations"}} {
		mux := http.NewServeMux()
		if err := InstallAssistantOperations(mux, []ReadOperation{op}); err == nil {
			t.Fatal("unbacked or recursive operation advertised")
		}
	}
	mux, p, _ := operationFixture(t)
	op := ReadOperation{Path: "/v1/provider/projects", Query: []string{"knowledge_base_id"}, RequiredQuery: []string{"knowledge_base_id"}}
	if _, err := operationTarget(op, json.RawMessage(`{}`)); err == nil {
		t.Fatal("missing required query accepted")
	}
	if _, err := operationTarget(op, json.RawMessage(`{"query":{"knowledge_base_id":"owned"}}`)); err != nil {
		t.Fatal(err)
	}
	if w := operationCall(mux, &p, "GET", "/v1/amadeus/operations?resource=foreign", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatal("resource filter did not reflect actual declaration", w.Code)
	}
}
