package videoexecution

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/google/uuid"
)

type localResultSink struct {
	library *resources.Library
	calls   atomic.Int32
}

func (s *localResultSink) Materialize(ctx context.Context, id, app, url string, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, error) {
	s.calls.Add(1)
	if e := auth(ctx); e != nil {
		return protocol.Resource{}, e
	}
	if url != "https://media.example.invalid/generated.mp4" {
		return protocol.Resource{}, fmt.Errorf("unexpected original URL")
	}
	return s.library.Put(ctx, strings.NewReader("original-artifact"), "generated.mp4", "video/mp4", app, uuid.NewSHA1(uuid.NameSpaceOID, []byte(id)).String())
}
func TestRetiredVideoOnlyQueriesOriginalReceipt(t *testing.T) {
	var posts, gets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			posts.Add(1)
			w.WriteHeader(500)
			return
		}
		gets.Add(1)
		if r.URL.Path != "/api/v1/comfyui/comfyui_workflow/result/original-job" {
			t.Error("queried another job")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"code":"success","data":{"status":"completed","results":[{"type":"video","url":"https://media.example.invalid/generated.mp4"}]}}`)
	}))
	defer server.Close()
	ctx := taskstore.WithCredential(context.Background(), "current-actor")
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	store, e := taskstore.Initialize(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	library, e := resources.Initialize(root, store)
	if e != nil {
		t.Fatal(e)
	}
	cipher, e := secrets.Initialize(root)
	if e != nil {
		t.Fatal(e)
	}
	c := catalog.Catalog{Store: store, Cipher: cipher}
	sink := &localResultSink{library: library}
	driver := &Driver{Catalog: c, Results: sink, Transport: http.DefaultTransport, PollInterval: time.Millisecond}
	broker := execution.New(store, c, &execution.StandardGate{Historical: driver})
	defer broker.Close()
	broker.AuthorizeCredential = func(context.Context, string) error { return nil }
	r := protocol.Execution{RequestID: "historical", ApplicationID: "core", Kind: "model", Capability: "video_generation", Model: "minimax_h3_lightx2v_no_pic", ConnectionID: "retired"}
	r.Normalize()
	connection, _ := json.Marshal(catalog.Connection{ID: "retired", Kind: videoprovider.AutoDL, BaseURL: server.URL})
	// Seed a factual issued historical snapshot, never an active submission.
	task, _, e := store.Admit(ctx, r, connection)
	if e != nil {
		t.Fatal(e)
	}
	task, e = store.Transition(ctx, task.ID, "queued", func(v *taskstore.Task) error { v.Status = "processing"; return nil })
	if e != nil {
		t.Fatal(e)
	}
	task, e = store.Transition(ctx, task.ID, "processing", func(v *taskstore.Task) error { v.Status = "interrupted"; v.ProviderTaskID = "original-job"; return nil })
	if e != nil {
		t.Fatal(e)
	}
	if _, e = broker.Reconcile(ctx, task.ID); e != nil {
		t.Fatal(e)
	}
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		task, e = store.Task(ctx, task.ID)
		if e != nil {
			t.Fatal(e)
		}
		if task.Outcome != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if (task.Outcome == nil || task.Outcome.Status != "completed") || posts.Load() != 0 || gets.Load() != 1 || sink.calls.Load() != 1 {
		t.Fatal("history query failed or submitted", task.Status, posts.Load(), gets.Load(), task.Error)
	}
	if e = driver.Validate(r, catalog.Connection{Kind: videoprovider.AutoDL}); e == nil {
		t.Fatal("retired active driver admitted request")
	}
	if _, e = driver.ExecuteObserved(ctx, r, catalog.Connection{Kind: videoprovider.AutoDL}, nil, nil); e == nil || posts.Load() != 0 {
		t.Fatal("retired driver executed")
	}
}
