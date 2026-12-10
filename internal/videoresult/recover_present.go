package videoresult

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"os"
)

// RecoverIfPresent returns found=false only for an exact absent main receipt.
// Invalid roots/bindings, partial, unreadable or corrupt receipts remain found
// blockers. It never grants permission to repeat a download or provider request.
func (s *Stager) RecoverIfPresent(ctx context.Context, task, application string, auth func(context.Context) error, observe func(taskstore.ModelObservation) error) (protocol.Resource, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e := s.checkRoot(); e != nil {
		return protocol.Resource{}, true, e
	}
	if !validTask(task) || !validApplication(application) || observe == nil {
		return protocol.Resource{}, true, problem("invalid_materialization_binding")
	}
	if e := authorize(ctx, auth); e != nil {
		return protocol.Resource{}, true, e
	}
	_, _, e := s.load(task, application)
	if os.IsNotExist(e) {
		return protocol.Resource{}, false, nil
	}
	if e != nil {
		return protocol.Resource{}, true, problem("staging_record_unavailable")
	}
	got, e := s.recover(ctx, task, application, auth, observe)
	return got, true, e
}
