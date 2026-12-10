package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func bridgePair(t *testing.T, b Business, handler http.Handler, owner identity.Credentials) identity.BridgePair {
	t.Helper()
	w := request(t, handler, "POST", "/v1/bridges", `{"name":"Synthetic actual socket"}`, &owner, b.Identity.Origin)
	if w.Code != 200 {
		t.Fatal("pair", w.Code, w.Body.String())
	}
	var pair identity.BridgePair
	if err := json.Unmarshal(w.Body.Bytes(), &pair); err != nil || pair.Token == "" {
		t.Fatal("pair receipt", err)
	}
	return pair
}
func bridgeCall(t *testing.T, c *websocket.Conn, method string, params any) map[string]json.RawMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "synthetic-request", "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatal("write", err)
	}
	_, response, err := c.Read(ctx)
	if err != nil {
		t.Fatal("read", err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(response, &body); err != nil {
		t.Fatal(err)
	}
	return body
}
func expectBridgeResult(t *testing.T, body map[string]json.RawMessage) json.RawMessage {
	t.Helper()
	if _, exists := body["error"]; exists {
		t.Fatal("RPC error", string(body["error"]))
	}
	return body["result"]
}
func expectBridgeError(t *testing.T, body map[string]json.RawMessage, code string) {
	t.Helper()
	var e struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(body["error"], &e) != nil || e.Code != code {
		t.Fatal("wrong RPC error", string(body["error"]))
	}
}

func TestNativeBridgeSocketCatalogScopesRevocationAndDetach(t *testing.T) {
	b, handler, owner := businessFixture(t)
	pair := bridgePair(t, b, handler, owner)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The fixture's boundary has a fixed port. Keep its Host contract while
		// the test's actual listener uses a private ephemeral port.
		r.Host = "127.0.0.1:19310"
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/v1/bridge"
	dial := func(token string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(context.Background(), url, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}}})
	}
	if c, response, err := dial(owner.Token); err == nil || response.StatusCode != 401 {
		if c != nil {
			c.CloseNow()
		}
		t.Fatal("browser token authenticated bridge")
	}
	conn, _, err := dial(pair.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if duplicate, response, err := dial(pair.Token); err == nil || response.StatusCode != 409 {
		if duplicate != nil {
			duplicate.CloseNow()
		}
		t.Fatal("duplicate socket accepted")
	}
	hello := expectBridgeResult(t, bridgeCall(t, conn, "hello", map[string]any{"protocol": 1}))
	if !strings.Contains(string(hello), pair.ID) || !strings.Contains(string(hello), "application-catalog") {
		t.Fatal("hello contract")
	}
	expectBridgeError(t, bridgeCall(t, conn, "hello", map[string]any{"protocol": 2}), "protocol_version")
	expectBridgeError(t, bridgeCall(t, conn, "model.options", map[string]any{"application_id": "dsh-test"}), "application_unregistered")
	expectBridgeResult(t, bridgeCall(t, conn, "applications.sync", map[string]any{"applications": []any{map[string]any{"id": "dsh-test", "name": "Synthetic app", "dashboard": map[string]any{"url": "http://127.0.0.1:19311/apps/test"}, "tools": []any{}}}}))
	expectBridgeResult(t, bridgeCall(t, conn, "model.options", map[string]any{"application_id": "dsh-test"}))
	list := request(t, handler, "GET", "/v1/applications", "", &owner, "")
	if list.Code != 200 || !strings.Contains(list.Body.String(), "b-"+pair.ID+"-dsh-test") || !strings.Contains(list.Body.String(), `"status":"ready"`) {
		t.Fatal("live application list", list.Code, list.Body.String())
	}
	expectBridgeResult(t, bridgeCall(t, conn, "models.publish", map[string]any{"providers": []any{map[string]any{"id": "synthetic-model", "name": "Synthetic model", "models": []any{}}}}))
	capabilities := expectBridgeResult(t, bridgeCall(t, conn, "capabilities", map[string]any{}))
	if !strings.Contains(string(capabilities), "harness:"+pair.ID+":synthetic-model") || strings.Contains(string(capabilities), "credential_ref") {
		t.Fatal("capability scope/redaction")
	}
	tenant, err := b.Tenants.Open(context.Background(), owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	otherTask, _, err := tenant.Store.Admit(context.Background(), protocol.Execution{ApplicationID: "b-0000000000000000-dsh-test", RequestID: "synthetic-other", SessionID: "synthetic"}, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	expectBridgeError(t, bridgeCall(t, conn, "task.get", map[string]any{"id": otherTask.ID}), "not_found")
	resource, err := tenant.Resources.Put(context.Background(), strings.NewReader("other"), "other.txt", "text/plain", "dsh-another-app", "")
	if err != nil {
		t.Fatal(err)
	}
	expectBridgeError(t, bridgeCall(t, conn, "resource.read", map[string]any{"id": resource.ID}), "not_found")
	put := expectBridgeResult(t, bridgeCall(t, conn, "resource.put", map[string]any{"application_id": "dsh-test", "name": "synthetic.txt", "mime_type": "text/plain", "data_base64": "aGVsbG8="}))
	var uploaded protocol.Resource
	if err := json.Unmarshal(put, &uploaded); err != nil || uploaded.ApplicationID != "b-"+pair.ID+"-dsh-test" {
		t.Fatal("resource scope", err)
	}
	expectBridgeResult(t, bridgeCall(t, conn, "resource.read", map[string]any{"id": uploaded.ID}))
	begin := expectBridgeResult(t, bridgeCall(t, conn, "resource.upload.begin", map[string]any{"application_id": "dsh-test", "name": "chunked.txt", "mime_type": "text/plain", "byte_size": 5}))
	var upload struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(begin, &upload) != nil || upload.ID == "" {
		t.Fatal("upload receipt")
	}
	expectBridgeResult(t, bridgeCall(t, conn, "resource.upload.append", map[string]any{"id": upload.ID, "offset": 0, "data_base64": "aGVsbG8="}))
	finished := expectBridgeResult(t, bridgeCall(t, conn, "resource.upload.finish", map[string]any{"id": upload.ID}))
	if !strings.Contains(string(finished), "b-"+pair.ID+"-dsh-test") {
		t.Fatal("upload authority changed")
	}
	expectBridgeResult(t, bridgeCall(t, conn, "resource.upload.status", map[string]any{"id": upload.ID}))
	foreignUpload, err := tenant.Resources.Begin(context.Background(), "private.txt", "text/plain", "dsh-private", 1)
	if err != nil {
		t.Fatal(err)
	}
	expectBridgeError(t, bridgeCall(t, conn, "resource.upload.status", map[string]any{"id": foreignUpload.ID}), "not_found")
	expectBridgeError(t, bridgeCall(t, conn, "model.catalog.mutate", map[string]any{}), "forbidden")
	w := request(t, handler, "DELETE", "/v1/bridges/"+pair.ID, "", &owner, b.Identity.Origin)
	if w.Code != 200 {
		t.Fatal("revoke", w.Code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("revoked socket kept open")
	}
	if c, response, err := dial(pair.Token); err == nil || response.StatusCode != 401 {
		if c != nil {
			c.CloseNow()
		}
		t.Fatal("revoked bridge reconnected")
	}
	// Closing the socket does not close the provider or remove durable resources.
	if _, err := tenant.Store.Resource(context.Background(), uploaded.ID); err != nil {
		t.Fatal("detach removed persisted result", err)
	}
}

func TestBridgePairingRequiresBrowserCSRFAndIsolatesAccounts(t *testing.T) {
	b, handler, owner := businessFixture(t)
	if w := request(t, handler, "POST", "/v1/bridges", `{"name":"Unsafe"}`, &owner, ""); w.Code != 403 {
		t.Fatal("missing origin accepted", w.Code)
	}
	broken := owner
	broken.CSRF = "wrong"
	if w := request(t, handler, "POST", "/v1/bridges", `{"name":"Unsafe"}`, &broken, b.Identity.Origin); w.Code != 403 {
		t.Fatal("CSRF bypass")
	}
	pair := bridgePair(t, b, handler, owner)
	account, err := b.Identity.Store.CreatePrepared(context.Background(), "other.bridge", "Other", "synthetic-password-123", "user", "", b.Tenants.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Identity.Store.Issue(context.Background(), account.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	w := request(t, handler, "GET", "/v1/bridges", "", &other, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), pair.ID) {
		t.Fatal("bridge list crossed accounts")
	}
	w = request(t, handler, "DELETE", "/v1/bridges/"+pair.ID, "", &other, b.Identity.Origin)
	if w.Code != 404 {
		t.Fatal("another account revoked bridge")
	}
	w = request(t, handler, "GET", "/v1/bridges", "", &owner, "")
	if strings.Contains(w.Body.String(), pair.Token) || strings.Contains(w.Body.String(), "digest") {
		t.Fatal("list exposed bridge token")
	}
}
