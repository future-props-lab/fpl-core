package execution

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type testDriver struct {
	calls   atomic.Int32
	execute func(context.Context, Emit) (json.RawMessage, error)
}

func (*testDriver) Validate(protocol.Execution, catalog.Connection) error { return nil }
func (d *testDriver) Execute(ctx context.Context, _ protocol.Execution, _ catalog.Connection, emit Emit) (json.RawMessage, error) {
	d.calls.Add(1)
	return d.execute(ctx, emit)
}
func brokerFixture(t *testing.T, d Driver) (*Broker, protocol.Execution) {
	t.Helper()
	b, r, _ := brokerFixtureWithRoot(t, d)
	return b, r
}

func brokerFixtureWithRoot(t *testing.T, d Driver) (*Broker, protocol.Execution, string) {
	t.Helper()
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	store, err := taskstore.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	c := catalog.Catalog{Store: store, Cipher: cipher}
	_, err = c.Save(ctx, catalog.Document{Providers: []catalog.Provider{{ID: "p-test", Name: "Test", Kind: "openai", BaseURL: "https://example.invalid/v1", Enabled: true, Models: []catalog.Model{{ID: "model-test", Slug: "test", Enabled: true, Capabilities: []string{"chat"}}}}}, Defaults: map[string]string{"chat": "model-test"}}, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	b := New(store, c, d)
	t.Cleanup(func() { b.Close(); store.Close() })
	return b, protocol.Execution{ApplicationID: "core", RequestID: "once", SessionID: "chat"}, root
}
func awaitTerminal(t *testing.T, b *Broker, id string) taskstore.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v, err := b.Store.Task(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if taskstore.Terminal(v.Status) {
			return v
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("task did not settle")
	return taskstore.Task{}
}
func TestConcurrentAdmissionAndDefaultReplayExecuteOnce(t *testing.T) {
	d := &testDriver{execute: func(ctx context.Context, emit Emit) (json.RawMessage, error) {
		if err := emit("hello"); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"resources":[]}`), nil
	}}
	b, input := brokerFixture(t, d)
	var wg sync.WaitGroup
	ids := make(chan string, 24)
	for range 24 {
		wg.Go(func() {
			v, err := b.Submit(context.Background(), input)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- v.ID
		})
	}
	wg.Wait()
	close(ids)
	id := ""
	for next := range ids {
		if id != "" && next != id {
			t.Fatal("duplicate task receipts")
		}
		id = next
	}
	v := awaitTerminal(t, b, id)
	if v.Status != "completed" || v.Text != "hello" || d.calls.Load() != 1 {
		t.Fatal("not exactly one execution", v.Status, d.calls.Load())
	}
	doc, rev, err := b.Catalog.Saved(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	doc.Providers = nil
	doc.Defaults = nil
	if _, err := b.Catalog.Save(context.Background(), doc, rev, "", nil); err != nil {
		t.Fatal(err)
	}
	if replay, err := b.Submit(context.Background(), input); err != nil || replay.ID != id {
		t.Fatal("default change broke receipt replay", err)
	}
	input.Prompt = "different"
	if _, err := b.Submit(context.Background(), input); err == nil {
		t.Fatal("changed input replay accepted")
	}
}
func TestUnknownResultAndCancellationNeverReplay(t *testing.T) {
	d := &testDriver{execute: func(ctx context.Context, _ Emit) (json.RawMessage, error) {
		return nil, &OutcomeError{Code: "unknown_result", Message: "unknown", Uncertain: true}
	}}
	b, input := brokerFixture(t, d)
	v, err := b.Submit(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	v = awaitTerminal(t, b, v.ID)
	if v.Status != "interrupted" {
		t.Fatal("unknown result falsely settled", v.Status)
	}
	if _, err := b.Submit(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if d.calls.Load() != 1 {
		t.Fatal("unknown result reissued")
	}
	started := make(chan struct{})
	d.execute = func(ctx context.Context, _ Emit) (json.RawMessage, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	input.RequestID = "cancel"
	v, err = b.Submit(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	v, err = b.Cancel(context.Background(), v.ID)
	if err != nil || v.Status != "cancelled" || v.Error.Code != "remote_result_unconfirmed" {
		t.Fatal("cancellation lost uncertainty", err)
	}
	b.Close()
	v, _ = b.Store.Task(context.Background(), v.ID)
	if v.Status != "cancelled" {
		t.Fatal("late execution overwrote cancellation")
	}
}
