package lockset

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDifferentKeysProceedAndCanceledWaitersDoNotConsumeOwnership(t *testing.T) {
	var locks Locker
	release, err := locks.Acquire(context.Background(), "first")
	if err != nil {
		t.Fatal(err)
	}
	other, err := locks.Acquire(context.Background(), "other")
	if err != nil {
		t.Fatal(err)
	}
	other()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err = locks.Acquire(ctx, "first"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("held key was acquired", err)
	}
	release()
	release()
	next, err := locks.Acquire(context.Background(), "first")
	if err != nil {
		t.Fatal(err)
	}
	next()
	if len(locks.entries) != 0 {
		t.Fatal("retired key entries leaked")
	}
}
