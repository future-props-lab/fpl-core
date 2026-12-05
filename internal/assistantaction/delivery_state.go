package assistantaction

// PendingOutcomes counts observed effects still awaiting local delivery. It
// performs no storage/network work and is safe in readiness callbacks.
func (m *Manager) PendingOutcomes() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.pending) }
