package embedded

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// This exercises the actual browser prefix, host session boundary, public SDK,
// embedded task store and official model SDK together. No real model is called.
func TestStudioHTTPUsesEmbeddedSDKForTasksAndChunkedMedia(t *testing.T) {
	ctx := context.Background()
	cfg := config(t, "dsh-visual-workshop")
	provider := Provider{}
	grant, err := provider.Initialize(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := provider.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	login, err := runtime.Core.LocalDesktopSession(ctx, grant.Bridge.Token)
	if err != nil {
		t.Fatal(err)
	}
	session, err := runtime.Core.Introspect(ctx, login.Token)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte(strings.Repeat("s", 32))
	sum := hmac.New(sha256.New, secret)
	sum.Write([]byte(session.ID))
	csrf := hex.EncodeToString(sum.Sum(nil))
	host, err := apphost.New(apphost.Config{Origin: cfg.Origin, CoreOrigin: cfg.Origin, Core: runtime.Core, SessionSecret: secret})
	if err != nil {
		t.Fatal(err)
	}
	handler := host.Handler(http.NotFoundHandler())
	call := func(method, path string, body io.Reader, contentType string, signed, withCSRF bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, cfg.Origin+path, body)
		r.Header.Set("Origin", cfg.Origin)
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		if signed {
			r.AddCookie(&http.Cookie{Name: "dsh_visual_workshop_session", Value: login.Token})
		}
		if withCSRF {
			r.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/v1/core/tasks", nil, "", false, false); w.Code != 401 {
		t.Fatal("anonymous tasks", w.Code)
	}
	if w := call("POST", "/v1/core/tasks", strings.NewReader("{}"), "application/json", true, false); w.Code != 403 {
		t.Fatal("task CSRF bypass", w.Code)
	}
	var picture bytes.Buffer
	if err = png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	original := append(bytes.Clone(picture.Bytes()), bytes.Repeat([]byte{0}, 2<<20)...)
	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	part, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="reference.png"`}, "Content-Type": {"image/png"}})
	if err != nil {
		t.Fatal(err)
	}
	part.Write(original)
	form.Close()
	w := call("POST", "/v1/core/resources", bytes.NewReader(upload.Bytes()), form.FormDataContentType(), true, true)
	var resource protocol.Resource
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resource) != nil || resource.ByteSize != int64(len(original)) || resource.ApplicationID != cfg.ApplicationID {
		t.Fatal("chunk upload", w.Code, w.Body.String())
	}
	w = call("GET", "/v1/core/resources/"+resource.ID+"/content", nil, "", true, false)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), original) {
		t.Fatal("chunk download changed content", w.Code, w.Body.Len())
	}
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/images/edits" {
			t.Error("unexpected upstream path", r.URL.Path)
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if len(r.MultipartForm.Value["prompt"]) != 1 || r.FormValue("n") != "1" {
			t.Error("SDK changed multipart parameters", r.MultipartForm.Value)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(picture.Bytes())}}})
	}))
	defer upstream.Close()
	body, _ := json.Marshal(map[string]any{"expected_catalog_revision": 0, "name": "Synthetic", "kind": "openai", "base_url": upstream.URL + "/v1", "api_key": "synthetic-only"})
	if _, err = runtime.Core.MutateModelCatalog(ctx, login.Token, protocol.CatalogMutation{Entity: "provider", Action: "create", ID: "p-web", Input: body}); err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Core.MutateModelCatalog(ctx, login.Token, protocol.CatalogMutation{Entity: "model", Action: "create", ID: "m-web", Parent: "p-web", Input: json.RawMessage(`{"expected_catalog_revision":1,"slug":"image","label":"Image","enabled":true,"capabilities":["image_generation"]}`)}); err != nil {
		t.Fatal(err)
	}
	w = call("POST", "/v1/core/rpc", strings.NewReader(`{"method":"model.generation-options","params":{}}`), "application/json", true, true)
	var declarations protocol.GenerationOptions
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &declarations) != nil || len(declarations.Models) != 1 || declarations.Models[0].ID != "m-web" || calls.Load() != 0 || strings.Contains(w.Body.String(), "synthetic-only") || strings.Contains(w.Body.String(), upstream.URL) {
		t.Fatal("embedded model declarations should use the local catalog only", w.Code)
	}
	request := protocol.Execution{RequestID: "web-original", ApplicationID: "forged-app", Kind: "model", Capability: "image_generation", ConnectionID: "p-web", Model: "image", Prompt: "standard input", ResourceIDs: []string{resource.ID}, Parameters: map[string]any{"n": 1}, Tools: []json.RawMessage{json.RawMessage(`{"name":"forbidden"}`)}}
	raw, _ := json.Marshal(request)
	w = call("POST", "/v1/core/tasks", bytes.NewReader(raw), "application/json", true, true)
	var task protocol.Task
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &task) != nil {
		t.Fatal("submit route", w.Code, w.Body.String())
	}
	if task.Request.ApplicationID != cfg.ApplicationID || len(task.Request.Tools) != 0 {
		t.Fatal("browser chose application or tools")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w = call("GET", "/v1/core/tasks/"+task.ID, nil, "", true, false)
		if w.Code != 200 {
			t.Fatal("get task", w.Code, w.Body.String())
		}
		json.Unmarshal(w.Body.Bytes(), &task)
		if task.Status == "completed" || task.Status == "failed" || task.Status == "interrupted" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if task.Status != "completed" {
		t.Fatal("model did not complete", task.Status, task.Error)
	}
	var result struct {
		Resources []protocol.Resource `json:"resources"`
	}
	if json.Unmarshal(task.Result, &result) != nil || len(result.Resources) != 1 {
		t.Fatal("media result missing", string(task.Result))
	}
	w = call("GET", "/v1/core/resources/"+result.Resources[0].ID+"/content", nil, "", true, false)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), picture.Bytes()) {
		t.Fatal("output resource unavailable", w.Code)
	}
	w = call("GET", "/v1/core/tasks", nil, "", true, false)
	var history struct {
		Items []protocol.Task `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &history) != nil || len(history.Items) != 1 || history.Items[0].ID != task.ID {
		t.Fatal("history route", w.Code, w.Body.String())
	}
	w = call("POST", "/v1/core/tasks", bytes.NewReader(raw), "application/json", true, true)
	var replay protocol.Task
	json.Unmarshal(w.Body.Bytes(), &replay)
	if w.Code != 200 || replay.ID != task.ID || calls.Load() != 1 {
		t.Fatal("HTTP replay resubmitted upstream", w.Code, calls.Load())
	}
	for _, action := range []string{"reconcile", "cancel"} {
		w = call("POST", "/v1/core/tasks/"+task.ID+"/"+action, nil, "", true, true)
		if w.Code != 200 || calls.Load() != 1 {
			t.Fatal("settled task action reissued model", action, w.Code, calls.Load())
		}
	}
	w = call("GET", "/v1/core/tasks/"+task.ID+"/events", nil, "", true, false)
	var events struct {
		Items []protocol.TaskEvent `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &events) != nil || len(events.Items) == 0 {
		t.Fatal("task events unavailable", w.Code, w.Body.String())
	}
	w = call("GET", "/v1/core/tasks/"+task.ID+"/stream", nil, "", true, false)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(w.Body.String(), "event: settled") || !strings.Contains(w.Body.String(), task.ID) {
		t.Fatal("task stream unavailable", w.Code, w.Body.String())
	}
	if w = call("GET", "/v1/core/tasks/"+task.ID+"/events?after=-1", nil, "", true, false); w.Code != 422 {
		t.Fatal("invalid cursor admitted", w.Code)
	}
	if err = runtime.Core.Revoke(ctx, login.Token); err != nil {
		t.Fatal(err)
	}
	if w = call("GET", "/v1/core/resources/"+resource.ID+"/content", nil, "", true, false); w.Code != 401 {
		t.Fatal("revoked media response", w.Code)
	}
}
