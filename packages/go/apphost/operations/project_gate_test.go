package operations

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProjectWritesScopeAndCancellation(t *testing.T) {
	var writes ProjectWrites
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	release, err := writes.Lock(ctx, "owner", "first")
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"owner", "second"}, {"other", "first"}} {
		unlock, err := writes.Lock(ctx, pair[0], pair[1])
		if err != nil {
			t.Fatal("unrelated project was blocked", err)
		}
		unlock()
	}
	blocked, stop := context.WithCancel(ctx)
	waiting := make(chan error, 1)
	go func() {
		unlock, err := writes.Lock(blocked, "owner", "first")
		if err == nil {
			unlock()
		}
		waiting <- err
	}()
	stop()
	if err := <-waiting; !errors.Is(err, context.Canceled) {
		t.Fatal("waiting request ignored cancellation", err)
	}
	release()
	next, err := writes.Lock(ctx, "owner", "first")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, exists := writes.active.Load([2]string{"owner", "first"}); !exists {
		t.Fatal("late release retired the next write")
	}
	next()
	writes.active.Range(func(_, _ any) bool { t.Fatal("completed project was retained"); return false })
}

func TestProjectWritesSerializeDifferentRequests(t *testing.T) {
	var writes ProjectWrites
	var active atomic.Int32
	var group sync.WaitGroup
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	start := make(chan struct{})
	for range 32 {
		group.Go(func() {
			<-start
			unlock, err := writes.Lock(ctx, "owner", "project")
			if err != nil {
				t.Error(err)
				return
			}
			defer unlock()
			if active.Add(1) != 1 {
				t.Error("two writes held the same project")
			}
			defer active.Add(-1)
		})
	}
	close(start)
	group.Wait()
}
