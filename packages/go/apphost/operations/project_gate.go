package operations

import (
	"context"
	"sync"
)

// ProjectWrites serializes a provider's reference preparations for the same
// owner's project, including retries after rollback. A store owns one zero
// value. Different projects can proceed independently.
type ProjectWrites struct {
	active sync.Map // [owner, project] -> completion channel
}

// Lock waits for the preceding change to finish. Hold the returned release
// function through both the transaction and delivery of its outcome.
func (w *ProjectWrites) Lock(ctx context.Context, owner, project string) (func(), error) {
	key := [2]string{owner, project}
	done := make(chan struct{})
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		prior, busy := w.active.LoadOrStore(key, done)
		if !busy {
			return sync.OnceFunc(func() {
				w.active.Delete(key)
				close(done)
			}), nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-prior.(chan struct{}):
		}
	}
}
