package execution

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

// Coordinate shares the admission lock with Submit and fences queued claims in
// the store transaction. Cancelling a local worker never proves a remote result.
func (b *Broker) Coordinate(ctx context.Context, application, action, operation string) (taskstore.StopReceipt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	result, err := b.Store.Coordinate(ctx, application, action, operation)
	if err != nil || action != "stop" {
		return result, err
	}
	for id, cancel := range b.active {
		task, err := b.Store.Task(ctx, id)
		if err != nil {
			return result, err
		}
		if task.Request.ApplicationID == application {
			cancel()
			result.Blocked = append(result.Blocked, taskstore.Blocker{Kind: "local_worker_stopping", ID: id})
		}
	}
	return result, nil
}
