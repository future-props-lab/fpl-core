package videoprovider

// DefaultSeedRange reports the exact source interval for a missing seed. The
// caller draws once, persists Prepared.Snapshot, and never draws during retry.
// required=false means this workflow has no seed parameter (including U17).
func DefaultSeedRange(kind, model string) (minimum, maximum uint64, required bool, err error) {
	switch kind {
	case AutoDL:
		profile, ok := autoWorkflow(model)
		if !ok {
			return 0, 0, false, fault("unsupported_workflow", false, false)
		}
		if profile.seedMin < 0 {
			return 0, 0, false, nil
		}
		return uint64(profile.seedMin), 999999999999999, true, nil
	case Zealman:
		switch model {
		case U17:
			return 0, 0, false, nil
		case U06:
			return 0, 1 << 50, true, nil
		default:
			return 0, 0, false, fault("unsupported_workflow", false, false)
		}
	default:
		return 0, 0, false, fault("unsupported_protocol", false, false)
	}
}
