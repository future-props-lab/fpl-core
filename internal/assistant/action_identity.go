package assistant

// ID is the stable approved action identity, not its private execution lease.
func (o OwnedAction) ID() string { return o.id }
