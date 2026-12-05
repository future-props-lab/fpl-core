package integrationrun

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/integrations"
)

func TestExecuteOwnedPreservesWaitReceiptWhenCleanupAndSubsequentReadFail(t *testing.T) {
	m, tasks, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(context.Context, func(context.Context) error) (Observation, error) {
			return Observation{Dispatched: true, Complete: true, OK: true, Result: json.RawMessage(`{"confirmed":9007199254740993}`)}, nil
		}), nil
	})
	task, handle, err := m.Start(context.Background(), authority, request(id))
	if err != nil {
		t.Fatal(err)
	}
	actual := wait(t, handle)
	cleanupErr := errors.New("synthetic private journal cleanup failure")
	// Settle can return a committed Task together with a later journal-cleanup
	// error. Recreate that exact Wait payload without filesystem timing tricks.
	completed := &job{done: make(chan struct{}), result: actual, err: cleanupErr}
	close(completed.done)
	m.mu.Lock()
	m.entries[task.ID] = completed
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.entries, task.ID)
		m.mu.Unlock()
	}()
	var checks atomic.Int32
	authority.Authorize = func(context.Context) error {
		if checks.Add(1) == 2 {
			// The duplicate lookup succeeded; subsequent SQL reads now fail.
			return tasks.Close()
		}
		return nil
	}
	result, err := m.ExecuteOwned(context.Background(), authority, request(id))
	if !errors.Is(err, cleanupErr) || result.Status != "completed" || result.TaskID != task.ID || string(result.Result) != `{"confirmed":9007199254740993}` {
		t.Fatalf("known Wait receipt was discarded: result=%+v err=%v", result, err)
	}
}
