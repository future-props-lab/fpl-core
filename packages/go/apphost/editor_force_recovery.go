package apphost

import (
	"context"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/daemon"
)

// A new, exclusively owned provider boot may release the old windows only
// after explicit force-stop consent. Task journals and unknown remote results
// remain with their providers; this never submits or repeats paid work.
func (b *EditorBarrier) recoverForcedStop(ctx context.Context, root string, id daemon.Identity) error {
	proof, err := daemon.PendingForcedStop(root, id)
	if err != nil || proof == nil {
		return err
	}
	if err := b.Resume(ctx); err != nil {
		return err
	}
	if err := b.DiscardSaves(ctx, "force-stop-"+proof.ID); err != nil {
		return err
	}
	if err := b.Resume(ctx); err != nil {
		return err
	}
	return daemon.CompleteForcedStop(root, id, proof)
}
