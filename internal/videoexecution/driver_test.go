package videoexecution

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/google/uuid"
)

// The sink is deliberately a local artifact fixture. Production HTTPS result
// download is exercised in videoprovider, not replaced by this protocol test.
type localResultSink struct {
	library *resources.Library
	calls   atomic.Int32
}

func (s *localResultSink) Materialize(ctx context.Context, id, app, url string, authorize func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	s.calls.Add(1)
	if err := authorize(ctx); err != nil {
		return protocol.Resource{}, err
	}
	if url != "https://media.example.invalid/generated.mp4" {
		return protocol.Resource{}, fmt.Errorf("unexpected synthetic result URL")
	}
	if err := observe(taskstore.ModelObservation{Private: json.RawMessage(`{"fixture":"local-resource-publication"}`)}); err != nil {
		return protocol.Resource{}, err
	}
	return s.library.Put(ctx, strings.NewReader("synthetic fixture artifact"), "generated.mp4", "video/mp4", app, uuid.NewSHA1(uuid.NameSpaceOID, []byte(id)).String())
}

type fixture struct {
	broker  *execution.Broker
	driver  *Driver
	store   *taskstore.Store
	library *resources.Library
	input   protocol.Execution
	sink    *localResultSink
	root    string
}

func videoFixture(t *testing.T, endpoint, kind, model string) *fixture {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := taskstore.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	library, err := resources.Initialize(root, store)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	c := catalog.Catalog{Store: store, Cipher: cipher}
	key := "synthetic-private-provider-key"
	_, err = c.Save(ctx, catalog.Document{Providers: []catalog.Provider{{ID: "video-test", Name: "Synthetic video", Kind: kind, BaseURL: endpoint, Enabled: true, Models: []catalog.Model{{ID: "video-model", Slug: model, Enabled: true, Capabilities: []string{"video_generation"}}}}}, Defaults: map[string]string{"video_generation": "video-model"}}, 0, "PROVIDER_video_test", &key)
	if err != nil {
		t.Fatal(err)
	}
	sink := &localResultSink{library: library}
	d := &Driver{Catalog: c, References: library, Results: sink, Transport: &http.Transport{Proxy: nil}, PollInterval: time.Millisecond}
	b := execution.New(store, c, d)
	t.Cleanup(func() { _ = b.Close(); _ = store.Close() })
	return &fixture{b, d, store, library, protocol.Execution{RequestID: "video-once", ApplicationID: "visual-workshop", Kind: "model", Capability: "video_generation", Prompt: "合成测试"}, sink, root}
}
func awaitModel(t *testing.T, store *taskstore.Store, id string) taskstore.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, err := store.Task(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if taskstore.Terminal(task.Status) {
			return task
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("video attempt did not settle")
	return taskstore.Task{}
}

func TestOwnedVideoSubmitPollAndResourcePublicationExecutesOnce(t *testing.T) {
	var posts, polls atomic.Int32
	var f *fixture
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "synthetic-private-provider-key" {
			t.Error("wrong source AutoDL auth header")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			posts.Add(1)
			rows, err := f.store.Tasks(context.Background(), true)
			if err != nil || len(rows) != 1 {
				t.Error("missing task before paid POST", err)
				return
			}
			evidence, err := f.store.ModelEvidence(context.Background(), rows[0].ID)
			if err != nil || len(evidence.Records()) != 2 {
				t.Error("paid POST preceded durable prepared/issue fence", err)
			}
			fmt.Fprint(w, `{"code":"success","data":{"task_id":"private-upstream-id"}}`)
			return
		}
		polls.Add(1)
		fmt.Fprint(w, `{"code":"success","data":{"status":"completed","results":[{"type":"video","url":"https://media.example.invalid/generated.mp4"}]}}`)
	}))
	defer server.Close()
	f = videoFixture(t, server.URL, videoprovider.AutoDL, "minimax_h3_lightx2v_no_pic")
	var wg sync.WaitGroup
	ids := make(chan string, 16)
	for range 16 {
		wg.Go(func() {
			task, err := f.broker.Submit(context.Background(), f.input)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- task.ID
		})
	}
	wg.Wait()
	close(ids)
	var id string
	for next := range ids {
		if id != "" && id != next {
			t.Fatal("duplicate task identities")
		}
		id = next
	}
	task := awaitModel(t, f.store, id)
	if task.Status != "completed" || task.Outcome == nil || posts.Load() != 1 || polls.Load() != 1 || f.sink.calls.Load() != 1 {
		t.Fatal("video was repeated or not confirmed", task.Status, posts.Load(), polls.Load())
	}
	if strings.Contains(string(task.Result), "private-upstream-id") {
		t.Fatal("provider observation leaked into public resource result")
	}
	evidence, err := f.store.ModelEvidence(context.Background(), id)
	if err != nil || len(evidence.Records()) < 5 {
		t.Fatal("positive observations not retained", err)
	}
	if blocks, err := f.broker.PauseAdmission(context.Background()); err != nil {
		t.Fatal(err)
	} else if len(blocks) > 0 {
		// Let the broker's completed worker retire, then probe once again.
		deadline := time.Now().Add(time.Second)
		for len(blocks) > 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			blocks, err = f.broker.PauseAdmission(context.Background())
		}
		if err != nil || len(blocks) > 0 {
			t.Fatal("confirmed task prevented stop", blocks, err)
		}
	}
}

func TestSubmitResponseLossAndLateRevocationPreserveFactsWithoutPollOrReplay(t *testing.T) {
	for _, lateRevoke := range []bool{false, true} {
		t.Run(fmt.Sprint(lateRevoke), func(t *testing.T) {
			var posts, polls atomic.Int32
			var revoked atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" {
					polls.Add(1)
					t.Error("uncertain submit was followed by another I/O")
					return
				}
				posts.Add(1)
				raw := `{"code":"success","data":{"task_id":"positive-private-id"}}`
				w.Header().Set("Content-Type", "application/json")
				if lateRevoke {
					revoked.Store(true)
				} else {
					w.Header().Set("Content-Length", fmt.Sprint(len(raw)+100))
				}
				fmt.Fprint(w, raw)
			}))
			defer server.Close()
			f := videoFixture(t, server.URL, videoprovider.AutoDL, "minimax_h3_lightx2v_no_pic")
			f.broker.AuthorizeCredential = func(context.Context, string) error {
				if revoked.Load() {
					return fmt.Errorf("synthetic revoked")
				}
				return nil
			}
			ctx := taskstore.WithCredential(context.Background(), "synthetic-browser-digest")
			task, err := f.broker.Submit(ctx, f.input)
			if err != nil {
				t.Fatal(err)
			}
			task = awaitModel(t, f.store, task.ID)
			if task.Status != "interrupted" || task.Outcome != nil || posts.Load() != 1 || polls.Load() != 0 || f.sink.calls.Load() != 0 {
				t.Fatal("unknown became confirmed or continued", task.Status, posts.Load(), polls.Load())
			}
			evidence, err := f.store.ModelEvidence(context.Background(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, record := range evidence.Records() {
				if strings.Contains(string(record.Private), "positive-private-id") {
					found = true
				}
			}
			if !found {
				t.Fatal("positive fact was erased by response/auth error")
			}
			revoked.Store(false)
			if _, err = f.broker.Submit(ctx, f.input); err != nil {
				t.Fatal(err)
			}
			if posts.Load() != 1 {
				t.Fatal("idempotent retry repeated paid POST")
			}
			if blocks, err := f.broker.PauseAdmission(context.Background()); err != nil || len(blocks) == 0 {
				t.Fatal("unknown was allowed normal stop", err)
			}
		})
	}
}

func TestVideoInputScopeAndTemporaryUploadAreCheckedBeforeAdmission(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); t.Error("invalid input reached provider") }))
	defer server.Close()
	f := videoFixture(t, server.URL, videoprovider.AutoDL, "minimax_h3_lightx2v_v5")
	resource, err := f.library.Put(context.Background(), strings.NewReader("synthetic reference"), "reference.png", "image/png", "another-workshop", "")
	if err != nil {
		t.Fatal(err)
	}
	f.input.ResourceIDs = []string{resource.ID}
	f.input.Parameters = map[string]any{"mode": "reference"}
	if _, err = f.broker.Submit(context.Background(), f.input); err == nil {
		t.Fatal("foreign application reference accepted")
	}
	if rows, err := f.store.Tasks(context.Background(), false); err != nil || len(rows) != 0 {
		t.Fatal("invalid references created a task", err)
	}
	f.input.ResourceIDs = nil
	f.input.Parameters = nil
	f.input.Model = "minimax_h3_zm_titi"
	f.input.ConnectionID = "video-test"
	if err = f.driver.Validate(f.input, catalog.Connection{Kind: videoprovider.AutoDL, BaseURL: server.URL}); err == nil {
		t.Fatal("missing temporary service silently bypassed")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid request dispatched")
	}
}

func TestZealmanReferenceUploadAndFrozenSeedUseOriginalProtocol(t *testing.T) {
	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	var uploads, submits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-private-provider-key" {
			t.Error("wrong source ZEALMAN auth")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/comfy/upload/file":
			uploads.Add(1)
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			defer file.Close()
			raw, err := io.ReadAll(file)
			if err != nil || !bytes.Equal(raw, imageBytes.Bytes()) || !strings.HasPrefix(header.Filename, "fpl-") || strings.Contains(header.Filename, "source-name") {
				t.Error("reference bytes/name contract changed", err)
			}
			fmt.Fprint(w, `{"name":"remote.png","subfolder":"inputs"}`)
		case "/api/workflow/generate":
			submits.Add(1)
			var body struct {
				Workflow string                     `json:"workflow_id"`
				Input    map[string]json.RawMessage `json:"input_values"`
				ClientID string                     `json:"client_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.Workflow != videoprovider.U06 || string(body.Input["seed"]) != "0" || string(body.Input["ref_image_0"]) != `"inputs/remote.png"` || !strings.HasPrefix(body.ClientID, "fpl-") {
				t.Error("frozen workflow/upload values changed")
			}
			fmt.Fprint(w, `{"prompt_id":"private-zealman-id"}`)
		case "/api/workflow/result":
			fmt.Fprint(w, `{"outputs":[{"type":"video","url":"https://media.example.invalid/generated.mp4"}]}`)
		default:
			t.Error("unexpected query chain", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	f := videoFixture(t, server.URL, videoprovider.Zealman, videoprovider.U06)
	resource, err := f.library.Put(context.Background(), bytes.NewReader(imageBytes.Bytes()), "source-name.png", "image/png", "core", "")
	if err != nil {
		t.Fatal(err)
	}
	f.input.ResourceIDs = []string{resource.ID}
	f.input.Parameters = map[string]any{"mode": "reference", "workflow_parameters": map[string]any{"seed": json.Number("0")}}
	task, err := f.broker.Submit(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	task = awaitModel(t, f.store, task.ID)
	if task.Status != "completed" || uploads.Load() != 1 || submits.Load() != 1 {
		t.Fatal("ZEALMAN attempt failed or repeated", task.Status, uploads.Load(), submits.Load())
	}
	evidence, err := f.store.ModelEvidence(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, record := range evidence.Records() {
		if strings.Contains(string(record.Private), `"stage":"prepared"`) && strings.Contains(string(record.Private), `"seed":0`) {
			found = true
		}
	}
	if !found {
		t.Fatal("seed was not frozen before upload")
	}
}

func TestCancellingVideoStopsLocalWaitWithoutClaimingRemoteCancellation(t *testing.T) {
	var posts atomic.Int32
	polling := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			posts.Add(1)
			fmt.Fprint(w, `{"code":"success","data":{"task_id":"still-remote"}}`)
			return
		}
		close(polling)
		<-r.Context().Done()
	}))
	defer server.Close()
	f := videoFixture(t, server.URL, videoprovider.AutoDL, "minimax_h3_lightx2v_no_pic")
	task, err := f.broker.Submit(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-polling:
	case <-time.After(5 * time.Second):
		t.Fatal("provider poll did not begin")
	}
	if _, err = f.broker.Cancel(context.Background(), task.ID); err != nil {
		t.Fatal(err)
	}
	if err = f.broker.Close(); err != nil {
		t.Fatal(err)
	}
	task, err = f.store.Task(context.Background(), task.ID)
	if err != nil || task.Status != "cancelled" || task.Outcome != nil || posts.Load() != 1 || f.sink.calls.Load() != 0 {
		t.Fatal("local cancel was called a remote acknowledgement", task.Status, err)
	}
	evidence, err := f.store.ModelEvidence(context.Background(), task.ID)
	if err != nil || len(evidence.Records()) < 3 {
		t.Fatal("cancelled attempt lost received task ID", err)
	}
}

func TestRevocationBeforeFirstPollDoesNotConfirmRemoteFailure(t *testing.T) {
	var submitted atomic.Bool
	var postSubmitChecks, posts, gets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			gets.Add(1)
			t.Error("revoked query reached supplier")
			return
		}
		posts.Add(1)
		submitted.Store(true)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"code":"success","data":{"task_id":"already-running-remotely"}}`)
	}))
	defer server.Close()
	f := videoFixture(t, server.URL, videoprovider.AutoDL, "minimax_h3_lightx2v_no_pic")
	f.broker.AuthorizeCredential = func(context.Context, string) error {
		// Allow the submit response's final fresh check, then revoke before the
		// first GET. Its no-I/O failure is not a remote generation rejection.
		if submitted.Load() && postSubmitChecks.Add(1) > 1 {
			return fmt.Errorf("synthetic revoked before poll")
		}
		return nil
	}
	task, err := f.broker.Submit(taskstore.WithCredential(context.Background(), "synthetic-original-session"), f.input)
	if err != nil {
		t.Fatal(err)
	}
	task = awaitModel(t, f.store, task.ID)
	if task.Outcome != nil || task.Status != "interrupted" || posts.Load() != 1 || gets.Load() != 0 {
		t.Fatal("query authorization failure became a remote failure", task.Status, posts.Load(), gets.Load())
	}
	if !task.Public().CanResume {
		t.Fatal("positive private task evidence did not expose the safe reconciliation hint")
	}
}
