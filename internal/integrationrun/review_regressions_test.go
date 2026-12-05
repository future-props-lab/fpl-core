package integrationrun

import (
	"context"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func TestCloseCancelsBlockedAdmissionBeforeWaitingForManagerLock(t *testing.T) {
	m, _, _, _, id, authority := fixture(t, "http://127.0.0.1:1/unused")
	entered := make(chan struct{})
	m.deps.Admit = func(ctx context.Context, _ taskstore.Request, _ taskstore.IntegrationBinding) (taskstore.Task, *taskstore.OwnedIntegration, error) {
		close(entered)
		// A real admission can wait for an account gate or SQL. It must be
		// able to observe manager shutdown without needing the browser to close.
		<-ctx.Done()
		return taskstore.Task{}, nil, ctx.Err()
	}
	caller, browserCancel := context.WithCancel(context.Background())
	defer browserCancel()
	started := make(chan error, 1)
	go func() {
		_, _, err := m.Start(caller, authority, request(id))
		started <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("admission not entered")
	}
	closed := make(chan error, 1)
	go func() { closed <- m.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		// Release the independent caller context so a regression does not
		// strand a goroutine or hold the fixture's private account directory.
		browserCancel()
		<-started
		<-closed
		t.Fatal("Close could not cancel admission while Start held manager mutex")
	}
	if err := <-started; err == nil {
		t.Fatal("shutdown acknowledged a blocked admission")
	}
	if caller.Err() != nil {
		t.Fatal("manager shutdown changed the browser-owned context")
	}
}
