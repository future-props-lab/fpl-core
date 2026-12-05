package integrationrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func fixture(t *testing.T, url string) (*Manager, *taskstore.Store, *storage.Store, integrations.Configuration, string, Authority) {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tasks", "integrations"} {
		if err = os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	tasks, err := taskstore.Initialize(ctx, filepath.Join(root, "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tasks.Close() })
	repo, err := storage.Create(ctx, filepath.Join(root, "integrations"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	config := integrations.Configuration{Repository: repo, Cipher: cipher}
	body, _ := json.Marshal(map[string]any{"name": "Synthetic", "method": "POST", "url": url, "auth_kind": "bearer", "secret": "synthetic-private-credential", "body_template": "{{ input }}", "parameters_schema": map[string]any{"type": "object"}})
	created, err := config.Mutate(ctx, "tool-apis", "create", "", body)
	if err != nil {
		t.Fatal(err)
	}
	var item struct{ ID string }
	if err = json.Unmarshal(created, &item); err != nil {
		t.Fatal(err)
	}
	m := New(Dependencies{Tasks: tasks, Repository: repo, Preparer: Native{Cipher: cipher}, Admit: tasks.BeginIntegration})
	t.Cleanup(func() { _ = m.Close() })
	return m, tasks, repo, config, item.ID, Authority{CredentialID: "synthetic-browser", Authorize: func(ctx context.Context) error { return ctx.Err() }}
}

func request(id string) Request {
	return Request{RequestID: "synthetic-invocation", Kind: "tool_api", ResourceID: id, Operation: "call", Input: json.RawMessage(`{"input":{"id":9007199254740993,"scale":1.0,"private":"synthetic-private-credential"}}`)}
}

func wait(t *testing.T, h *Handle) Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := h.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestBrowserDisconnectDoesNotCancelAdmittedHTTPAndRetryDoesNotReissue(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Header.Get("Authorization") != "Bearer synthetic-private-credential" {
			t.Error("private credential not sent to declared endpoint")
		}
		close(entered)
		<-release
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":9007199254740993,"scale":1.0,"echo":"synthetic-private-credential"}`)
	}))
	defer server.Close()
	m, tasks, _, config, id, authority := fixture(t, server.URL)
	ctx, cancel := context.WithCancel(context.Background())
	task, handle, err := m.Start(ctx, authority, request(id))
	if err != nil || handle == nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP not entered")
	}
	cancel()
	if _, err = handle.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("browser wait did not stop", err)
	}
	close(release)
	result := wait(t, handle)
	if result.Task.Status != "completed" || count.Load() != 1 || !strings.Contains(string(result.Task.Result), "9007199254740993") || strings.Contains(string(result.Task.Result), "synthetic-private-credential") {
		t.Fatal(result.Task, count.Load())
	}
	stored, err := tasks.Task(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	public, _ := json.Marshal(stored.Public())
	if strings.Contains(string(public), "synthetic-private-credential") || !strings.Contains(string(public), `"scale":1.0`) {
		t.Fatal("private credential leaked or numeric input changed", string(public))
	}
	// Retrying a known request reads its original receipt even after deletion.
	if _, err = config.Mutate(context.Background(), "tool-apis", "delete", id, json.RawMessage(`{"expected_revision":0}`)); err != nil {
		t.Fatal(err)
	}
	retried, h, err := m.Start(context.Background(), authority, request(id))
	if err != nil || retried.ID != task.ID || h != nil || count.Load() != 1 {
		t.Fatal("known request was replayed", retried, err)
	}
	changed := request(id)
	changed.Input = json.RawMessage(`{"input":{"id":9007199254740992}}`)
	if _, _, err = m.Start(context.Background(), authority, changed); err == nil {
		t.Fatal("different large input reused old receipt")
	}
}

func TestConcurrentAdmissionOnlyCallsHTTPOnce(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, "actual response")
	}))
	defer server.Close()
	m, _, _, _, id, authority := fixture(t, server.URL)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, h, err := m.Start(context.Background(), authority, request(id))
			if err != nil {
				t.Error(err)
				return
			}
			if h != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if _, err = h.Wait(ctx); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate HTTP calls", calls.Load())
	}
}

func TestValidationDoesNotExposeWirePreviewInTaskHistory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "actual validation preview") }))
	defer server.Close()
	m, tasks, repo, config, id, authority := fixture(t, server.URL)
	if _, err := config.Mutate(context.Background(), "tool-apis", "update", id, json.RawMessage(fmt.Sprintf(`{"name":"Synthetic","url":%q,"enabled":false,"sensitive_result":true,"expected_revision":0}`, server.URL))); err != nil {
		t.Fatal(err)
	}
	r := request(id)
	r.Operation = "validate"
	task, h, err := m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	result := wait(t, h)
	if !strings.Contains(string(result.Validation), "actual validation preview") || !strings.Contains(string(result.Validation), "敏感工具验证完成") {
		t.Fatal("source validation contract changed", string(result.Validation))
	}
	stored, err := tasks.Task(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(stored.Public())
	if strings.Contains(string(raw), "actual validation preview") || strings.Contains(string(raw), "synthetic-private-credential") {
		t.Fatal("validation preview leaked into public history", string(raw))
	}
	row, err := repo.Record(context.Background(), "tool-apis", id)
	if err != nil || row["enabled"] != false || row["status"] != "healthy" || row["revision"] != int64(1) {
		t.Fatal(row, err)
	}
}
