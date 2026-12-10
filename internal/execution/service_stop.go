package execution

import (
	"context"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// PauseAdmission shares Submit's lock. A service-stop probe cannot race a new
// paid admission or schedule an old queued request while checking receipts.
// Existing workers remain running; no cancellation or replay occurs here.
func (b *Broker) PauseAdmission(ctx context.Context) ([]protocol.LifecycleBlocker, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.quiescing = true
	rows, err := b.Store.Tasks(ctx, true)
	if err != nil {
		return nil, err
	}
	out := []protocol.LifecycleBlocker{}
	unknown, err := b.Store.ControllerBlockers(ctx)
	if err != nil {
		return nil, err
	}
	out = append(out, unknown...)
	observations, err := b.Store.VerifiedWorkspaceObservations(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if observations[row.ID] {
			continue
		}
		out = append(out, protocol.LifecycleBlocker{Kind: "core_task_" + row.Status, ID: row.ID})
	}
	for id := range b.active {
		out = append(out, protocol.LifecycleBlocker{Kind: "core_worker_settling", ID: id})
	}
	for id := range b.pending {
		out = append(out, protocol.LifecycleBlocker{Kind: "core_outcome_pending", ID: id})
	}
	return out, nil
}
func (b *Broker) ResumeAdmission(ctx context.Context) error {
	b.mu.Lock()
	b.quiescing = false
	b.mu.Unlock()
	return b.ResumeNativeQueue(ctx)
}
