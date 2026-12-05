package videoexecution

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/execution"
	"github.com/future-props-lab/fpl-core/internal/resources"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/videoprovider"
)

func TestExplicitVideoReconciliationAfterRestartNeverSubmitsAgain(t *testing.T) {
	var posts, polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			posts.Add(1)
			raw := `{"code":"success","data":{"task_id":"saved-original-id"}}`
			w.Header().Set("Content-Length", fmt.Sprint(len(raw)+100))
			fmt.Fprint(w, raw)
			return
		}
		polls.Add(1)
		if r.URL.Path != "/api/v1/comfyui/comfyui_workflow/result/saved-original-id" {
			t.Error("queried a different provider task")
		}
		fmt.Fprint(w, `{"code":"success","data":{"status":"completed","results":[{"type":"video","url":"https://media.example.invalid/generated.mp4"}]}}`)
	}))
	defer server.Close()
	f := videoFixture(t, server.URL, videoprovider.AutoDL, "minimax_h3_lightx2v_no_pic")
	f.broker.AuthorizeCredential = func(context.Context, string) error { return nil }
	task, err := f.broker.Submit(taskstore.WithCredential(context.Background(), "original-browser"), f.input)
	if err != nil {
		t.Fatal(err)
	}
	task = awaitModel(t, f.store, task.ID)
	if task.Outcome != nil || polls.Load() != 0 {
		t.Fatal("unknown submission was considered confirmed")
	}
	if err = f.broker.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := taskstore.Open(context.Background(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	library, err := resources.Open(f.root, store)
	if err != nil {
		t.Fatal(err)
	}
	c := f.driver.Catalog
	c.Store = store
	sink := &localResultSink{library: library}
	driver := *f.driver
	driver.Catalog = c
	driver.References = library
	driver.Results = sink
	b := execution.New(store, c, &driver)
	defer b.Close()
	b.AuthorizeCredential = func(ctx context.Context, id string) error {
		if id != "fresh-browser" {
			return fmt.Errorf("original credential has expired")
		}
		return nil
	}
	if err = b.ResumeNativeQueue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 || polls.Load() != 0 {
		t.Fatal("startup replayed or queried without explicit request")
	}
	if _, err = b.Reconcile(context.Background(), task.ID); err == nil {
		t.Fatal("unauthenticated reconciliation allowed")
	}
	ctx := taskstore.WithCredential(context.Background(), "fresh-browser")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := b.Reconcile(ctx, task.ID); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		current, err := store.Task(context.Background(), task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.Outcome != nil {
			if current.Outcome.Status != "completed" || current.CredentialID != "original-browser" {
				t.Fatal("reconciliation changed original identity or lost confirmation")
			}
			if posts.Load() != 1 || polls.Load() != 1 || sink.calls.Load() != 1 {
				t.Fatal("reconciliation repeated submission/query/publication", posts.Load(), polls.Load(), sink.calls.Load())
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("original task did not receive confirmed result")
}

func TestUnknownSubmissionWithoutProviderIdentityCannotBeReplayedByReconcile(t *testing.T) {
	var posts, polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
			fmt.Fprint(w, `{"code":"success","data":{}}`)
		} else {
			polls.Add(1)
			t.Error("invented a query identity")
		}
	}))
	defer server.Close()
	f := videoFixture(t, server.URL, videoprovider.AutoDL, "minimax_h3_lightx2v_no_pic")
	f.broker.AuthorizeCredential = func(context.Context, string) error { return nil }
	task, err := f.broker.Submit(context.Background(), f.input)
	if err != nil {
		t.Fatal(err)
	}
	task = awaitModel(t, f.store, task.ID)
	if err = f.broker.Close(); err != nil {
		t.Fatal(err)
	}
	b := execution.New(f.store, f.driver.Catalog, f.driver)
	defer b.Close()
	b.AuthorizeCredential = func(context.Context, string) error { return nil }
	if _, err = b.Reconcile(taskstore.WithCredential(context.Background(), "fresh-browser"), task.ID); err != nil {
		t.Fatal(err)
	}
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	current, err := f.store.Task(context.Background(), task.ID)
	if err != nil || current.Outcome != nil || posts.Load() != 1 || polls.Load() != 0 || f.sink.calls.Load() != 0 {
		t.Fatal("missing identity became a new paid request", err)
	}
}
