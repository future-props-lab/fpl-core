package assistantaction

import (
	"context"
	"errors"

	"github.com/future-props-lab/fpl-core/internal/assistant"
)

type pendingDelivery struct{ owned assistant.OwnedAction }

// Flush retries only local delivery of observations retained after an effect
// finished. It never calls an effect, Claims a new lease, or clears other errors.
// Call outside tenant/global locks during maintenance, readiness and stop.
func (m *Manager) Flush(ctx context.Context) error {
	m.mu.Lock()
	snapshot := make(map[key]*pendingDelivery, len(m.pending))
	for k, pending := range m.pending {
		snapshot[k] = pending
	}
	m.mu.Unlock()
	var problems []error
	for k, pending := range snapshot {
		if err := ctx.Err(); err != nil {
			problems = append(problems, err)
			break
		}
		if err := pending.owned.FlushOutcome(ctx); err != nil {
			problems = append(problems, err)
			continue
		}
		m.mu.Lock()
		if m.pending[k] == pending {
			delete(m.pending, k)
		}
		m.mu.Unlock()
	}
	return errors.Join(problems...)
}
