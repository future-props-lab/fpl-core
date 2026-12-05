package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type controlledDelivery struct {
	entered chan struct{}
	exited  atomic.Bool
}

func (d *controlledDelivery) Flush(ctx context.Context) error {
	select {
	case d.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	d.exited.Store(true)
	return ctx.Err()
}
func TestActionDeliveryMaintenanceCancelsAndJoinsItsLocalAttempt(t *testing.T) {
	delivery := &controlledDelivery{entered: make(chan struct{}, 1)}
	stop := runActionDelivery(context.Background(), delivery, time.Millisecond)
	defer stop()
	select {
	case <-delivery.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("maintenance did not attempt local delivery")
	}
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("maintenance left an account-storage operation running")
	}
	if !delivery.exited.Load() {
		t.Fatal("stop returned before local attempt retired")
	}
}
