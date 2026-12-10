package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type nativeImageFixture struct {
	business Business
	tenant   *tenants.Tenant
	sdk      *client.Client
	app      identity.Registration
	session  identity.Credentials
	input    protocol.Execution
	original []byte
	uri      string
	calls    atomic.Int32
}

// These are real Core HTTP/SDK, identity, queue, resource and private staging
// stores. Only the supplier is a local synthetic endpoint; no model is invoked.
func newNativeImageFixture(t *testing.T, respond func(http.ResponseWriter, *http.Request, *nativeImageFixture)) *nativeImageFixture {
	t.Helper()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	f := &nativeImageFixture{original: encoded.Bytes()}
	f.uri = "data:image/png;base64," + base64.StdEncoding.EncodeToString(f.original)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.Method != "POST" || (r.URL.Path != "/images/generations" && r.URL.Path != "/images/edits") || r.Header.Get("Authorization") != "Bearer synthetic-image-secret" {
			t.Error("unexpected supplier request contract")
		}
		w.Header().Set("Content-Type", "application/json")
		respond(w, r, f)
	}))
	t.Cleanup(provider.Close)
	b, _, owner := businessFixture(t)
	f.business = b
	ctx := context.Background()
	server := httptest.NewUnstartedServer(nil)
	b.Identity.Origin = "http://" + server.Listener.Addr().String()
	mux := http.NewServeMux()
	b.Identity.Install(mux)
	hub := b.Install(mux)
	t.Cleanup(hub.Close)
	server.Config.Handler = Boundary(b.Identity.Origin, mux)
	server.Start()
	t.Cleanup(server.Close)
	app, err := b.Identity.Store.Register(ctx, identity.Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:33338", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Identity.Store.Grant(ctx, owner.Account.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	f.app = app
	f.session, err = b.Identity.Store.Issue(ctx, owner.Account.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f.tenant, err = b.Tenants.Open(ctx, owner.Account)
	if err != nil {
		t.Fatal(err)
	}
	secret := "synthetic-image-secret"
	_, err = f.tenant.Catalog.Save(ctx, catalog.Document{Providers: []catalog.Provider{{ID: "native-image", Name: "Synthetic image", Kind: "openai", BaseURL: provider.URL, Enabled: true, Models: []catalog.Model{{ID: "native-image-model", Slug: "any-new-image-model", Enabled: true, Capabilities: []string{"image_generation"}}}}}, Defaults: map[string]string{"image_generation": "native-image-model"}}, 0, "PROVIDER_native_image", &secret)
	if err != nil {
		t.Fatal(err)
	}
	f.sdk, err = client.New(server.URL, app.ID, app.Token)
	if err != nil {
		t.Fatal(err)
	}
	f.input = protocol.Execution{RequestID: "native-image-once", Capability: "image_generation", Prompt: "合成图像输入", Parameters: map[string]any{"size": "2048x2048"}}
	return f
}
func (f *nativeImageFixture) settled(t *testing.T, id string, known bool) taskstore.Task {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		task, err := f.tenant.Store.Task(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if known && task.Outcome != nil || !known && taskstore.Terminal(task.Status) {
			return task
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("native image did not settle")
	return taskstore.Task{}
}
func (f *nativeImageFixture) verifyOriginal(t *testing.T, task protocol.Task, token string) {
	t.Helper()
	var result struct {
		Resources []protocol.Resource `json:"resources"`
	}
	if json.Unmarshal(task.Result, &result) != nil || len(result.Resources) != 1 {
		t.Fatal("missing resource result")
	}
	resource := result.Resources[0]
	actual, err := f.sdk.ResourceBytes(context.Background(), token, resource, 1<<20)
	if err != nil || !bytes.Equal(actual, f.original) || resource.ApplicationID != f.app.ID || resource.Name != "generated.png" {
		t.Fatal("different original or resource owner/name", err)
	}
	public, _ := json.Marshal(task)
	for _, secret := range []string{f.uri, "synthetic-image-secret", f.session.Token} {
		if strings.Contains(string(public), secret) {
			t.Fatal("private image input escaped public task")
		}
	}
}
func TestStandardImageSDKMultipartReferenceAndPublicationOnce(t *testing.T) {
	f := newNativeImageFixture(t, func(w http.ResponseWriter, r *http.Request, f *nativeImageFixture) {
		if r.URL.Path != "/images/edits" {
			t.Error("reference did not use SDK edit endpoint")
		}
		if e := r.ParseMultipartForm(1 << 20); e != nil {
			t.Error(e)
		}
		if r.FormValue("model") != "any-new-image-model" || r.FormValue("size") != "2048x2048" {
			t.Error("SDK lost model parameters")
		}
		if len(r.MultipartForm.File["image[]"]) != 1 && len(r.MultipartForm.File["image"]) != 1 {
			t.Error("SDK lost image reference")
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"b64_json": base64.StdEncoding.EncodeToString(f.original)}}})
	})
	resource, e := f.sdk.PutResource(context.Background(), f.session.Token, "input.png", "image/png", f.original)
	if e != nil {
		t.Fatal(e)
	}
	f.input.ResourceIDs = []string{resource.ID}
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			task, e := f.sdk.Submit(context.Background(), f.session.Token, f.input)
			if e != nil {
				t.Error(e)
				return
			}
			ids <- task.ID
		})
	}
	wg.Wait()
	close(ids)
	id := ""
	for next := range ids {
		if id != "" && id != next {
			t.Fatal("duplicate task")
		}
		id = next
	}
	out := f.settled(t, id, true)
	if out.Status != "completed" || f.calls.Load() != 1 {
		t.Fatal(out.Status, out.Error, f.calls.Load())
	}
	task, e := f.sdk.Task(context.Background(), f.session.Token, id)
	if e != nil {
		t.Fatal(e)
	}
	f.verifyOriginal(t, task, f.session.Token)
	if _, e = f.sdk.ReconcileTask(context.Background(), f.session.Token, id); e != nil || f.calls.Load() != 1 {
		t.Fatal("replayed image", e)
	}
}
func TestStandardImageRejectsForeignResourceBeforeAdmission(t *testing.T) {
	f := newNativeImageFixture(t, func(http.ResponseWriter, *http.Request, *nativeImageFixture) {
		t.Error("invalid input reached upstream")
	})
	resource, e := f.tenant.Resources.Put(context.Background(), bytes.NewReader(f.original), "foreign.png", "image/png", "other-application", "")
	if e != nil {
		t.Fatal(e)
	}
	f.input.ResourceIDs = []string{resource.ID}
	if _, e = f.sdk.Submit(context.Background(), f.session.Token, f.input); e == nil {
		t.Fatal("foreign resource admitted")
	}
	rows, e := f.tenant.Store.Tasks(context.Background(), false)
	if e != nil || len(rows) != 0 || f.calls.Load() != 0 {
		t.Fatal("invalid input created task")
	}
}
func TestStandardImageRejectionAndUnknownResultNeverRetry(t *testing.T) {
	for _, status := range []int{400, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f := newNativeImageFixture(t, func(w http.ResponseWriter, r *http.Request, f *nativeImageFixture) {
				w.WriteHeader(status)
				fmt.Fprint(w, `{"error":{"message":"seconds must be 4 to 15; api_key=sk-PRIVATE-PROVIDER"}}`)
			})
			task, e := f.sdk.Submit(context.Background(), f.session.Token, f.input)
			if e != nil {
				t.Fatal(e)
			}
			out := f.settled(t, task.ID, false)
			want := "interrupted"
			if status == 400 {
				want = "failed"
			}
			if out.Status != want || f.calls.Load() != 1 {
				t.Fatal(out.Status, out.Error, f.calls.Load())
			}
			if _, e = f.sdk.Submit(context.Background(), f.session.Token, f.input); e != nil || f.calls.Load() != 1 {
				t.Fatal("unknown request replayed", e)
			}
			raw, _ := json.Marshal(out.Public())
			if bytes.Contains(raw, []byte("PRIVATE-PROVIDER")) || !bytes.Contains(raw, []byte("4 to 15")) {
				t.Fatal("private error leaked")
			}
		})
	}
}
func TestStandardGenerationPlanningAcceptsNewModelWithoutNativeRegistry(t *testing.T) {
	f := newNativeImageFixture(t, func(http.ResponseWriter, *http.Request, *nativeImageFixture) { t.Error("planning submitted request") })
	options, e := f.sdk.GenerationOptions(context.Background(), f.session.Token)
	if e != nil || len(options.Models) != 1 {
		t.Fatal(options, e)
	}
	selection, e := f.sdk.GenerationModel(context.Background(), f.session.Token, protocol.GenerationModelRequest{ModelID: "native-image-model", Kind: "image"})
	if e != nil || selection.ProviderKind != "openai" || selection.ModelSlug != "any-new-image-model" || f.calls.Load() != 0 {
		t.Fatal(selection, e)
	}
}
