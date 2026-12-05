package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/client"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/imageprovider"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/protocol"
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
		if r.Method != "POST" || r.URL.Path != "/images/generations" || r.Header.Get("Authorization") != "Bearer synthetic-image-secret" {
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
	_, err = f.tenant.Catalog.Save(ctx, catalog.Document{Providers: []catalog.Provider{{ID: "native-image", Name: "Synthetic image", Kind: imageprovider.Kind, BaseURL: provider.URL, Enabled: true, Models: []catalog.Model{{ID: "native-image-model", Slug: imageprovider.SeedreamModel, Enabled: true, Capabilities: []string{"image_generation"}}}}}, Defaults: map[string]string{"image_generation": "native-image-model"}}, 0, "PROVIDER_native_image", &secret)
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
func TestNativeImageSDKStreamsOrderedReferencesAndPublishesOnce(t *testing.T) {
	var expectedReference string
	f := newNativeImageFixture(t, func(w http.ResponseWriter, r *http.Request, f *nativeImageFixture) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		var refs []string
		if json.Unmarshal(body["image"], &refs) != nil || len(refs) != 1 || refs[0] != expectedReference || string(body["size"]) != `"2048x2048"` || string(body["model"]) != `"`+imageprovider.SeedreamModel+`"` || string(body["watermark"]) != "true" || string(body["sequential_image_generation"]) != `"disabled"` {
			t.Error("native wire contract changed")
		}
		fmt.Fprintf(w, `{"data":[{"url":%q}]}`, f.uri)
	})
	reference, err := f.sdk.PutResource(context.Background(), f.session.Token, "reference.png", "image/png", f.original)
	if err != nil {
		t.Fatal(err)
	}
	expectedReference = f.uri
	f.input.ResourceIDs = []string{reference.ID}
	f.input.Parameters["reference_asset_id"] = reference.ID // union keeps one ordered reference
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			task, err := f.sdk.Submit(context.Background(), f.session.Token, f.input)
			if err != nil {
				t.Error(err)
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
			t.Fatal("concurrent same request minted another task")
		}
		id = next
	}
	private := f.settled(t, id, true)
	if private.Outcome.Status != "completed" || f.calls.Load() != 1 {
		t.Fatal("image not completed once", private.Status, f.calls.Load())
	}
	task, err := f.sdk.Task(context.Background(), f.session.Token, id)
	if err != nil {
		t.Fatal(err)
	}
	f.verifyOriginal(t, task, f.session.Token)
	if _, err = f.sdk.ReconcileTask(context.Background(), f.session.Token, id); err != nil {
		t.Fatal(err)
	}
	if f.calls.Load() != 1 {
		t.Fatal("known reconciliation resubmitted image")
	}
}

func TestNativeImageRejectsInvalidInputsBeforeAdmission(t *testing.T) {
	f := newNativeImageFixture(t, func(http.ResponseWriter, *http.Request, *nativeImageFixture) {
		t.Error("invalid input reached supplier")
	})
	foreign, err := f.tenant.Resources.Put(context.Background(), bytes.NewReader(f.original), "foreign.png", "image/png", "dsh-thought-workshop", "")
	if err != nil {
		t.Fatal(err)
	}
	cases := []map[string]any{{}, {"size": "1024x1024"}, {"size": "2048x2048", "seed": 1}, {"size": "2048x2048", "reference_asset_ids": []string{foreign.ID}}, {"size": "2048x2048", "reference_asset_ids": []string{"missing"}}}
	for i, params := range cases {
		input := f.input
		input.RequestID = fmt.Sprintf("invalid-%d", i)
		input.Parameters = params
		if _, err = f.sdk.Submit(context.Background(), f.session.Token, input); err == nil {
			t.Fatalf("invalid case %d admitted", i)
		}
	}
	rows, err := f.tenant.Store.Tasks(context.Background(), false)
	if err != nil || len(rows) != 0 || f.calls.Load() != 0 {
		t.Fatal("invalid image created task or supplier call", len(rows), err)
	}
}

func TestNativeImagePositiveResponseLossAndRevocationOnlyRecoverOriginal(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(fmt.Sprint(revoke), func(t *testing.T) {
			f := newNativeImageFixture(t, func(w http.ResponseWriter, r *http.Request, f *nativeImageFixture) {
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					t.Error(err)
				}
				raw := fmt.Sprintf(`{"data":[{"url":%q}]}`, f.uri)
				if revoke {
					// Hold only the JSON suffix until the private stager has
					// retained the complete candidate. Revoke before protocol
					// selection/final auth, not before the body can be read.
					fmt.Fprintf(w, `{"data":[{"url":%q`, f.uri)
					w.(http.Flusher).Flush()
					complete := false
					deadline := time.Now().Add(5 * time.Second)
					for time.Now().Before(deadline) {
						rows, err := f.tenant.Store.Tasks(context.Background(), true)
						if err == nil && len(rows) == 1 {
							evidence, err := f.tenant.Store.ModelEvidence(context.Background(), rows[0].ID)
							if err == nil {
								for _, record := range evidence.Records() {
									if bytes.Contains(record.Private, []byte(`"video_inline_candidate"`)) && bytes.Contains(record.Private, []byte(`"complete":true`)) {
										complete = true
									}
								}
							}
						}
						if complete {
							break
						}
						time.Sleep(time.Millisecond)
					}
					if !complete {
						t.Error("complete private candidate was not retained before revocation")
					}
					if err := f.business.Identity.Store.Revoke(context.Background(), f.session.Token); err != nil {
						t.Error(err)
					}
					fmt.Fprint(w, `}]}`)
				} else {
					w.Header().Set("Content-Length", fmt.Sprint(len(raw)+100))
					fmt.Fprint(w, raw)
				}
			})
			task, err := f.sdk.Submit(context.Background(), f.session.Token, f.input)
			if err != nil {
				t.Fatal(err)
			}
			unknown := f.settled(t, task.ID, false)
			if unknown.Outcome != nil || unknown.Status != "interrupted" || !unknown.Public().CanResume || f.calls.Load() != 1 {
				t.Fatal("uncertain image was finalized or lost its positive result", unknown.Status)
			}
			resources, err := f.tenant.Store.Resources(context.Background())
			if err != nil || len(resources) != 0 {
				t.Fatal("unknown image prematurely published", err)
			}
			token := f.session.Token
			if revoke {
				if _, err = f.sdk.ReconcileTask(context.Background(), token, task.ID); err == nil {
					t.Fatal("revoked actor could reconcile")
				}
				fresh, err := f.business.Identity.Store.Issue(context.Background(), f.session.Account.ID, f.app.ID, time.Hour)
				if err != nil {
					t.Fatal(err)
				}
				token = fresh.Token
			}
			if retry, err := f.sdk.Submit(context.Background(), token, f.input); err != nil || retry.ID != task.ID {
				t.Fatal("retry lost original unknown", err)
			}
			if _, err = f.sdk.ReconcileTask(context.Background(), token, task.ID); err != nil {
				t.Fatal(err)
			}
			confirmed := f.settled(t, task.ID, true)
			if confirmed.Outcome.Status != "completed" || f.calls.Load() != 1 {
				t.Fatal("recovery failed or resubmitted", confirmed.Status, f.calls.Load())
			}
			actual, err := f.sdk.Task(context.Background(), token, task.ID)
			if err != nil {
				t.Fatal(err)
			}
			f.verifyOriginal(t, actual, token)
		})
	}
}

func TestNativeImageConfirmedHTTPRejectionDiffersFromTruncatedResponse(t *testing.T) {
	cases := []struct {
		status            int
		truncated, revoke bool
	}{{400, false, false}, {401, false, false}, {429, false, false}, {500, false, false}, {400, true, false}, {400, false, true}}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%d/truncated=%v/revoked=%v", tc.status, tc.truncated, tc.revoke), func(t *testing.T) {
			f := newNativeImageFixture(t, func(w http.ResponseWriter, r *http.Request, f *nativeImageFixture) {
				io.Copy(io.Discard, r.Body)
				raw := `{"error":{"message":"private synthetic supplier failure"}}`
				if tc.truncated {
					w.Header().Set("Content-Length", fmt.Sprint(len(raw)+100))
				}
				if tc.revoke {
					if err := f.business.Identity.Store.Revoke(context.Background(), f.session.Token); err != nil {
						t.Error(err)
					}
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, raw)
			})
			task, err := f.sdk.Submit(context.Background(), f.session.Token, f.input)
			if err != nil {
				t.Fatal(err)
			}
			settled := f.settled(t, task.ID, false)
			if tc.truncated {
				if settled.Outcome != nil || settled.Status != "interrupted" {
					t.Fatal("truncated rejection became a confirmed failure", settled.Status)
				}
				if blockers, err := f.tenant.Execution.PauseAdmission(context.Background()); err != nil || len(blockers) == 0 {
					t.Fatal("unknown rejection no longer blocks normal stop", err)
				}
				if err := f.tenant.Execution.ResumeAdmission(context.Background()); err != nil {
					t.Fatal(err)
				}
			} else {
				if settled.Outcome == nil || settled.Outcome.Status != "failed" || settled.Outcome.Error == nil || settled.Outcome.Error.Code != "generation_rejected" {
					t.Fatal("complete supplier rejection remained unknown", settled.Status)
				}
			}
			if !tc.revoke {
				if repeated, err := f.sdk.Submit(context.Background(), f.session.Token, f.input); err != nil || repeated.ID != task.ID {
					t.Fatal("failed request lost immutable original", err)
				}
				if !tc.truncated {
					if _, err = f.sdk.ReconcileTask(context.Background(), f.session.Token, task.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
			if f.calls.Load() != 1 {
				t.Fatal("rejection retry repeated a paid POST")
			}
			public, _ := json.Marshal(settled.Public())
			if bytes.Contains(public, []byte("private synthetic supplier failure")) {
				t.Fatal("private supplier body escaped")
			}
		})
	}
}

func TestNativeGenerationPlanningSDKDoesNotSubmitOrExposeSupplierCredentials(t *testing.T) {
	f := newNativeImageFixture(t, func(http.ResponseWriter, *http.Request, *nativeImageFixture) {
		t.Error("planning sent supplier request")
	})
	q := protocol.GenerationModelRequest{ModelID: "native-image-model", Kind: "image"}
	options, err := f.sdk.GenerationOptions(context.Background(), f.session.Token)
	if err != nil || len(options.Models) != 1 || options.Models[0].ID != "native-image-model" || len(options.Models[0].Sizes) != 5 {
		t.Fatal("native planning options", err)
	}
	selection, err := f.sdk.GenerationModel(context.Background(), f.session.Token, q)
	if err != nil || selection.ProviderKind != "volcengine_image" || selection.ModelSlug != imageprovider.SeedreamModel || !selection.ReferenceRules.FrameConstraints {
		t.Fatal(selection, err)
	}
	raw, _ := json.Marshal(selection)
	if bytes.Contains(raw, []byte("synthetic-image-secret")) || bytes.Contains(raw, []byte("base_url")) || bytes.Contains(raw, []byte("credential")) {
		t.Fatal("planning metadata leaked supplier access")
	}
	tasks, err := f.tenant.Store.Tasks(context.Background(), false)
	if err != nil || len(tasks) != 0 || f.calls.Load() != 0 {
		t.Fatal("planning admitted an execution", err)
	}
	f.tenant.Catalog.Native = func(ctx context.Context) ([]catalog.Provider, error) {
		return nil, f.business.Identity.Store.Revoke(ctx, f.session.Token)
	}
	if _, err = f.sdk.GenerationModel(context.Background(), f.session.Token, q); err == nil {
		t.Fatal("late revocation still returned planning metadata")
	}
	if _, err = f.sdk.GenerationOptions(context.Background(), f.session.Token); err == nil {
		t.Fatal("revoked actor read generation options")
	}

}
