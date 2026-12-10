package assets

import (
	"context"
	"os"
)

// PrepareQuarantinedOriginal preserves opaque historical bytes exactly. It is a
// maintenance-only storage primitive, never an upload/preview capability. The
// owning custody component must prohibit projections and live reads for opaque
// records. Original user filename/MIME belong to its immutable source facts.
// All placements are forbidden; the physical record is fixed to private .bin.
// Hash, size, FD version, offset, marker and unknown-outcome rules are identical
// to PrepareOriginal. No source format is parsed, transformed or executed.
func (s *Store) PrepareQuarantinedOriginal(ctx context.Context, request OriginalRequest, source *os.File) (*PreparedOriginal, error) {
	return s.prepareOriginal(ctx, request, source, true)
}
