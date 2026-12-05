package integrationrun

import "context"

// CancelOwnedForRevocation is a provider-owned account/credential control port,
// not a browser endpoint. It can stop only this manager's live private attempt.
// Imported, retired or unknown task IDs return owned=false without mutation;
// a task marker never grants process ownership. Call it outside the parent
// account admission gate, and never construct a fake browser Authority.
func (m *Manager) CancelOwnedForRevocation(ctx context.Context, id string) (owned bool, err error) {
	m.mu.Lock()
	entry := m.entries[id]
	m.mu.Unlock()
	if entry == nil {
		return false, nil
	}
	_, err = entry.owned.Cancel(ctx)
	// Even if recording the cancellation failed, this is still our own
	// invocation. Stop further I/O and let its independent receipt path retain
	// actual partial/unknown results instead of continuing under revocation.
	entry.cancel()
	return true, err
}
