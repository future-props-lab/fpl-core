package main

import (
	"context"
	"sync"
	"time"
)

type actionDelivery interface{ Flush(context.Context) error }

// Only local result delivery runs here. Failure remains in the manager's
// pending count/readiness; the next tick cannot issue or replay an effect.
func runActionDelivery(ctx context.Context, actions actionDelivery, period time.Duration) func() {
	maintenance, cancel := context.WithCancel(ctx)
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		for {
			select {
			case <-maintenance.Done():
				return
			case <-ticker.C:
				attempt, stop := context.WithTimeout(maintenance, 2*time.Second)
				_ = actions.Flush(attempt)
				stop()
			}
		}
	}()
	return func() { cancel(); group.Wait() }
}
