package imageprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoresult"
	"github.com/google/uuid"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c, e := NewClient(server.URL+"/api/v3/", server.Client().Transport)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestEndpointSourcePolicyAndExplicitTransport(t *testing.T) {
	if _, e := NewClient("", nil); e == nil {
		t.Fatal("implicit transport allowed")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	c, e := NewClient("", transport)
	if e != nil || c.endpoint != DefaultBaseURL+"/images/generations" {
		t.Fatal("Ark default endpoint differs")
	}
	for _, value := range []string{"http://localhost:1234", "http://127.0.0.1:1234", "http://[::1]:1234", "https://10.0.0.2/api/v3", "https://ark.example/api/v3?project=x"} {
		if _, e := NewClient(value, transport); e != nil {
			t.Fatal("Source configured endpoint rejected")
		}
	}
	for _, value := range []string{"http://remote.example", "file:///tmp/private", "https://user:secret@ark.example", "https://"} {
		if _, e := NewClient(value, transport); e == nil {
			t.Fatal("unsafe endpoint accepted")
		}
	}
}
func TestActualSinglePOSTSourceWireAndPrivateURL(t *testing.T) {
	var calls atomic.Int32
	p, e := Prepare(SeedreamModel, []byte(`{"prompt":"中文人物","size":"2304x1728","reference_asset_ids":["first","second"],"watermark":false}`))
	if e != nil {
		t.Fatal(e)
	}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/v3/images/generations" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer synthetic-key" {
			t.Error("Source endpoint/auth mismatch")
		}
		raw, e := io.ReadAll(r.Body)
		if e != nil || int64(len(raw)) != r.ContentLength {
			t.Error("wrong Content-Length")
		}
		var wire map[string]any
		if json.Unmarshal(raw, &wire) != nil || wire["model"] != SeedreamModel || wire["prompt"] != "中文人物" || wire["response_format"] != "url" || wire["watermark"] != true || wire["sequential_image_generation"] != "disabled" {
			t.Error("wrong fixed body")
		}
		refs, _ := wire["image"].([]any)
		if len(refs) != 2 || refs[0] != "data:image/png;base64,QUJD" || refs[1] != refs[0] {
			t.Error("wrong image order/encoding")
		}
		io.WriteString(w, `{"data":[{"url":"https://cdn.example/signed?private=fixture"}],"usage":{"tokens":999999999999999999}}`)
	})
	o, e := c.Submit(context.Background(), access(), p, makeReferences(t, p, []byte("ABC")))
	if e != nil || o.State() != "completed" || !o.HasResultURL() || calls.Load() != 1 {
		t.Fatal("immediate result missing", e)
	}
	raw, e := o.PrivateJSON()
	if e != nil || !strings.Contains(string(raw), "cdn.example") || strings.Contains(string(raw), "provider_task_id") || strings.Contains(string(raw), "usage") {
		t.Fatal("invented receipt or lost private URL")
	}
	if _, e = json.Marshal(o); e == nil || strings.Contains(fmt.Sprintf("%+v", o), "signed") {
		t.Fatal("private result escaped")
	}
}
func TestHTTPUnknownNeverRetriesOrFollowsRedirect(t *testing.T) {
	for _, status := range []int{302, 400, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				w.Header().Set("Location", "https://must-not-follow.example")
				w.WriteHeader(status)
				io.WriteString(w, `{"data":[{"url":"https://cdn.example/result.png"}],"error":{"message":"synthetic-key"}}`)
			})
			o, e := c.Submit(context.Background(), access(), basic(t), nil)
			if calls.Load() != 1 {
				t.Fatal("retried POST")
			}
			if status == 302 {
				if e != nil || !o.HasResultURL() {
					t.Fatal("Source non-error redirect body rejected")
				}
			} else {
				if e == nil || o.HasResultURL() || strings.Contains(e.Error(), "synthetic-key") {
					t.Fatal("error became positive or leaked")
				}
			}
		})
	}
}
func TestResponseShapeAndLateAuth(t *testing.T) {
	for _, body := range []string{`{"data":[]}`, `{"data":[{"url":"https://a.example"},{"url":"https://b.example"}]}`, `{"data":[{}]}`, `{"data":[{"url":"data:image/png;base64,QUJD"}]}`, `{"data":[{"url":"https://a.example"}],"data":[]}`} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body); io.WriteString(w, body) })
		o, e := c.Submit(context.Background(), access(), basic(t), nil)
		if e == nil || o.HasResultURL() {
			t.Fatal("invalid/unbound-inline response accepted")
		}
	}
	var revoked atomic.Bool
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		revoked.Store(true)
		io.WriteString(w, `{"data":[{"url":"https://cdn.example/result.png"}]}`)
	})
	a := access()
	a.Authorize = func(context.Context) error {
		if revoked.Load() {
			return errors.New("late revoke")
		}
		return nil
	}
	o, e := c.Submit(context.Background(), a, basic(t), nil)
	if e == nil || !o.HasResultURL() {
		t.Fatal("late auth erased positive fact or published")
	}
}
func TestReferenceChangesAndAuthorizationStayUnknown(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"data":[{"url":"https://cdn.example/result.png"}]}`)
	})
	p, e := Prepare(SeedreamModel, []byte(`{"prompt":"ok","size":"2048x2048","reference_asset_ids":["ref"]}`))
	if e != nil {
		t.Fatal(e)
	}
	bad, e := NewReference(p.References()[0], "image/png", 3, sha([]byte("DEF")), func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("ABC")), nil })
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.Submit(context.Background(), access(), p, []Reference{bad})
	if e == nil || calls.Load() > 1 {
		t.Fatal("changed source retried or confirmed")
	}
	var deniedCalls atomic.Int32
	deniedClient := testClient(t, func(w http.ResponseWriter, r *http.Request) { deniedCalls.Add(1); io.Copy(io.Discard, r.Body) })
	a := access()
	a.Authorize = func(context.Context) error { return errors.New("denied") }
	if _, e = deniedClient.Submit(context.Background(), a, p, []Reference{bad}); e == nil || deniedCalls.Load() != 0 {
		t.Fatal("revoked request sent")
	}
}
func TestImageInlineUsesExistingActualStagerAndResourceLibrary(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	store, e := taskstore.Initialize(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	library, e := resources.Initialize(root, store)
	if e != nil {
		t.Fatal(e)
	}
	stager, e := videoresult.Initialize(filepath.Join(root, "results"), library)
	if e != nil {
		t.Fatal(e)
	}
	defer stager.Close()
	id := uuid.NewString()
	observe := func(o taskstore.ModelObservation) error {
		if len(o.Private) > 2<<20 || strings.Contains(string(o.Private), "data:") {
			t.Fatal("inline media persisted as JSON")
		}
		return nil
	}
	sink, e := stager.BindInline(context.Background(), id, "visual-workshop", allow, observe)
	if e != nil {
		t.Fatal(e)
	}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, `{"data":[{"url":"d\u0061ta:image/png;base64,QUJD"}]}`)
	})
	o, e := c.WithInlineSink(sink).Submit(context.Background(), access(), basic(t), nil)
	if e != nil {
		t.Fatal(e)
	}
	result, ok := o.InlineResult()
	if !ok {
		t.Fatal("no native inline result")
	}
	var summary providerresult.InlineSummary
	result.Use(func(r providerresult.InlineRetention) error { summary = r.Summary(); return nil })
	if summary.DecodedSHA256 != sha([]byte("ABC")) {
		t.Fatal("wrong retained bytes")
	}
	got, e := stager.MaterializeInline(context.Background(), id, "visual-workshop", result, allow, observe)
	if e != nil || got.MIMEType != "image/png" || got.ByteSize != 3 {
		t.Fatal("existing publisher rejected native Source inline", e)
	}
}
