package integrationrun

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
)

type ownedReply struct {
	result ExecutionResult
	err    error
}

func receiveOwned(t *testing.T, replies <-chan ownedReply) ownedReply {
	t.Helper()
	select {
	case reply := <-replies:
		return reply
	case <-time.After(5 * time.Second):
		t.Fatal("owned execution did not finish")
		return ownedReply{}
	}
}

func TestExecuteOwnedCancellationJoinsDriverAndPreservesPartialWithoutReplay(t *testing.T) {
	m, _, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	entered, cleaning, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(ctx context.Context, _ func(context.Context) error) (Observation, error) {
			calls.Add(1)
			close(entered)
			<-ctx.Done()
			close(cleaning)
			<-release
			return Observation{Dispatched: true, Result: json.RawMessage(`{"actual_partial":9007199254740993}`)}, ctx.Err()
		}), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	replies := make(chan ownedReply, 1)
	go func() { result, err := m.ExecuteOwned(ctx, authority, request(id)); replies <- ownedReply{result, err} }()
	<-entered
	cancel()
	<-cleaning
	select {
	case reply := <-replies:
		t.Fatal("returned before owned cleanup", reply)
	default:
	}
	close(release)
	reply := receiveOwned(t, replies)
	if reply.err != nil || reply.result.Status != "unknown" || string(reply.result.Result) != `{"actual_partial":9007199254740993}` || reply.result.TaskID == "" {
		t.Fatal(reply)
	}
	repeated, err := m.ExecuteOwned(context.Background(), authority, request(id))
	if err != nil || repeated.Status != "unknown" || repeated.TaskID != reply.result.TaskID || string(repeated.Result) != string(reply.result.Result) || calls.Load() != 1 {
		t.Fatal("unknown invocation replayed or lost partial", repeated, err, calls.Load())
	}
}

func TestExecuteOwnedDuplicateCancellationCannotCancelOriginalInvocation(t *testing.T) {
	m, _, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	entered, release, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(ctx context.Context, _ func(context.Context) error) (Observation, error) {
			calls.Add(1)
			close(entered)
			select {
			case <-ctx.Done():
				close(cancelled)
				return Observation{Dispatched: true}, ctx.Err()
			case <-release:
				return Observation{Dispatched: true, Complete: true, OK: true, Result: json.RawMessage(`{"actual":true}`)}, nil
			}
		}), nil
	})
	task, h, err := m.Start(context.Background(), authority, request(id))
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := make(chan struct{})
	var checks atomic.Int32
	duplicateAuthority := authority
	duplicateAuthority.Authorize = func(context.Context) error {
		if checks.Add(1) == 2 {
			close(observed)
		}
		return nil
	}
	replies := make(chan ownedReply, 1)
	go func() {
		result, err := m.ExecuteOwned(ctx, duplicateAuthority, request(id))
		replies <- ownedReply{result, err}
	}()
	<-observed
	cancel()
	reply := receiveOwned(t, replies)
	if !errors.Is(reply.err, context.Canceled) || reply.result.Status != "unknown" || reply.result.TaskID != task.ID {
		t.Fatal(reply)
	}
	select {
	case <-cancelled:
		t.Fatal("duplicate caller cancelled original driver")
	default:
	}
	close(release)
	actual := wait(t, h)
	if actual.Task.Outcome == nil || actual.Task.Outcome.Status != "completed" || calls.Load() != 1 {
		t.Fatal(actual, calls.Load())
	}
	repeated, err := m.ExecuteOwned(context.Background(), authority, request(id))
	if err != nil || repeated.Status != "completed" || string(repeated.Result) != `{"actual":true}` || calls.Load() != 1 {
		t.Fatal(repeated, err, calls.Load())
	}
}

func TestExecuteOwnedCancellationDoesNotEraseConfirmedResult(t *testing.T) {
	m, _, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	entered := make(chan struct{})
	m.deps.Preparer = prepareFunc(func(context.Context, integrations.ExecutionSnapshot, Request) (Invocation, error) {
		return invokeFunc(func(ctx context.Context, _ func(context.Context) error) (Observation, error) {
			close(entered)
			<-ctx.Done()
			return Observation{Dispatched: true, Complete: true, OK: true, Result: json.RawMessage(`{"confirmed":9007199254740993}`)}, ctx.Err()
		}), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	replies := make(chan ownedReply, 1)
	go func() { result, err := m.ExecuteOwned(ctx, authority, request(id)); replies <- ownedReply{result, err} }()
	<-entered
	cancel()
	reply := receiveOwned(t, replies)
	if reply.err != nil || reply.result.Status != "completed" || string(reply.result.Result) != `{"confirmed":9007199254740993}` {
		t.Fatal("cancel erased known acknowledgement", reply)
	}
	r := request(id)
	r.Operation = "validate"
	if _, err := m.ExecuteOwned(context.Background(), authority, r); err == nil {
		t.Fatal("approval port accepted validation instead of explicit call")
	}
}
