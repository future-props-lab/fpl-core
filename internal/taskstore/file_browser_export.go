package taskstore

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"slices"
)

func (s *Store) FileBrowserExportEntries(ctx context.Context) ([]protocol.LibraryEntry, error) {
	rows, err := s.FileBrowserEntries(ctx)
	if err != nil {
		return nil, err
	}
	slices.Reverse(rows)
	return rows, nil
}
