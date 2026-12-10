package filebrowser

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// Entry resolves the public library projection, including hidden-resource policy.
// Consumers do not infer visibility from the existence of an immutable blob.
func (s Service) Entry(ctx context.Context, id string) (protocol.LibraryEntry, error) {
	rows, err := s.Repository.FileBrowserEntries(ctx)
	if err != nil {
		return protocol.LibraryEntry{}, err
	}
	for _, row := range rows {
		if row.ID == id {
			return row, nil
		}
	}
	return protocol.LibraryEntry{}, fault.New(404, "not_found", "文件不存在")
}
