package integrationrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
)

type prepareFunc func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error)

func (f prepareFunc) Prepare(ctx context.Context, s integrations.ExecutionSnapshot, r Request) (Invocation, error) {
	return f(ctx, s, r)
}

type invokeFunc func(context.Context, func(context.Context) error) (Observation, error)

func (f invokeFunc) Run(ctx context.Context, authorize func(context.Context) error) (Observation, error) {
	return f(ctx, authorize)
}
func (invokeFunc) RedactInput(raw json.RawMessage) (json.RawMessage, error) {
	return append(json.RawMessage(nil), raw...), nil
}

func TestCancelOnlyOwnsLiveAttemptAndPreservesActualPartial(t *testing.T) {
	m, tasks, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	entered := make(chan struct{})
	var count atomic.Int32
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(ctx context.Context, auth func(context.Context) error) (Observation, error) {
			if err := auth(ctx); err != nil {
				return Observation{}, err
			}
			count.Add(1)
			close(entered)
			<-ctx.Done()
			return Observation{Dispatched: true, Result: json.RawMessage(`{"actual_partial":9007199254740993}`)}, ctx.Err()
		}), nil
	})
	r := request(id)
	r.Input = json.RawMessage(`{}`)
	task, h, err := m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("driver did not start")
	}
	if _, err = m.Cancel(context.Background(), Authority{}, task.ID); err == nil {
		t.Fatal("missing original browser cancelled task")
	}
	if _, err = m.Cancel(context.Background(), authority, task.ID); err != nil {
		t.Fatal(err)
	}
	result := wait(t, h)
	if result.Task.Status != "cancelled" || result.Task.Outcome != nil || string(result.Task.Result) != `{"actual_partial":9007199254740993}` {
		t.Fatal(result.Task)
	}
	if _, err = m.Cancel(context.Background(), authority, task.ID); err == nil {
		t.Fatal("retired task regained cancellation capability")
	}
	if _, handle, err := m.Start(context.Background(), authority, r); err != nil || handle != nil || count.Load() != 1 {
		t.Fatal("unknown result re-executed", count.Load(), err)
	}
	report, err := tasks.IntegrationReport(context.Background(), task.ID)
	if err != nil || report.Phase != "observed" || len(report.Value) == 0 {
		t.Fatal("partial evidence not retained", err)
	}
	stop, err := tasks.Coordinate(context.Background(), "core", "stop", "synthetic-stop")
	if err != nil || len(stop.Blocked) != 1 {
		t.Fatal("unknown result did not block safe stop", stop, err)
	}
}

func TestManagerCloseWaitsForOwnedDriverCleanup(t *testing.T) {
	m, _, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	entered, cleaning, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(ctx context.Context, _ func(context.Context) error) (Observation, error) {
			close(entered)
			<-ctx.Done()
			close(cleaning)
			<-release // synthetic owned child has not been reaped yet
			return Observation{Dispatched: true}, ctx.Err()
		}), nil
	})
	_, h, err := m.Start(context.Background(), authority, request(id))
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	closed := make(chan error, 1)
	go func() { closed <- m.Close() }()
	<-cleaning
	select {
	case err := <-closed:
		t.Fatal("Close returned before owned cleanup", err)
	default:
	}
	close(release)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not join driver")
	}
	result := wait(t, h)
	if result.Task.Status != "interrupted" || result.Task.Outcome != nil {
		t.Fatal("shutdown fabricated a final outcome", result.Task)
	}
	if _, _, err = m.Start(context.Background(), authority, request(id)); err == nil {
		t.Fatal("closed manager admitted another request")
	}
}

func TestKnownValidationRevisionConflictIsNotRemoteUnknown(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		fmt.Fprint(w, "actual validation received")
	}))
	defer server.Close()
	m, tasks, _, config, id, authority := fixture(t, server.URL)
	r := request(id)
	r.Operation = "validate"
	task, h, err := m.Start(context.Background(), authority, r)
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	if _, err = config.Mutate(context.Background(), "tool-apis", "update", id, json.RawMessage(fmt.Sprintf(`{"name":"Updated","url":%q,"expected_revision":0}`, server.URL))); err != nil {
		t.Fatal(err)
	}
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := h.Wait(ctx)
	if err == nil || result.Task.Outcome == nil || result.Task.Outcome.Status != "failed" {
		t.Fatal("known CAS failure lost its final receipt", result, err)
	}
	stop, err := tasks.Coordinate(context.Background(), "core", "stop", "synthetic-stop")
	if err != nil || len(stop.Blocked) != 0 {
		t.Fatal("known failed validation treated as remote uncertainty", stop, err)
	}
	if err = m.Close(); err != nil {
		t.Fatal("ordinary CAS failure broke Core cleanup", err)
	}
	if _, err = m.Cancel(context.Background(), authority, task.ID); err == nil {
		t.Fatal("known validation re-adopted")
	}
}

func TestLateRevocationKeepsKnownRemoteFactWithoutFurtherCalls(t *testing.T) {
	m, _, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	var revoked atomic.Bool
	authority.Authorize = func(ctx context.Context) error {
		if revoked.Load() {
			return errors.New("synthetic revoked")
		}
		return ctx.Err()
	}
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(ctx context.Context, auth func(context.Context) error) (Observation, error) {
			if err := auth(ctx); err != nil {
				return Observation{}, err
			}
			revoked.Store(true)
			return Observation{Dispatched: true, Complete: true, OK: true, Result: json.RawMessage(`{"actual":true}`)}, auth(ctx)
		}), nil
	})
	_, h, err := m.Start(context.Background(), authority, request(id))
	if err != nil {
		t.Fatal(err)
	}
	result := wait(t, h)
	if result.Task.Status != "completed" || string(result.Task.Result) != `{"actual":true}` {
		t.Fatal("revocation erased an already confirmed remote result", result.Task)
	}
	if _, _, err = m.Start(context.Background(), authority, request(id)); err == nil {
		t.Fatal("revoked browser read or reissued original task")
	}
}
