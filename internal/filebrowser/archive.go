package filebrowser

import (
	"context"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/internal/archiveio"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type ResourceCopier func(context.Context, protocol.Resource, io.Writer) error

// Library custody remains here; generic archive I/O sees only paths and hashes.
func BuildArchive(ctx context.Context, plan protocol.LibraryExportPlan, copyResource ResourceCopier) (*os.File, error) {
	if copyResource == nil {
		return nil, fault.New(413, "archive_capacity", "归档内容超出单次限制")
	}
	members := make([]archiveio.Member, 0, len(plan.Members))
	originals := map[string]protocol.Resource{}
	for _, entry := range plan.Members {
		member := archiveio.Member{Path: entry.Path, Directory: entry.Original == nil}
		if entry.Original != nil {
			if entry.ID != entry.Original.ID {
				return nil, fault.New(422, "archive_member_invalid", "归档原件回执无效")
			}
			member.Bytes = entry.Original.ByteSize
			member.SHA256 = entry.Original.SHA256
			originals[entry.Path] = *entry.Original
		}
		members = append(members, member)
	}
	return archiveio.Build(ctx, members, archiveio.Limits{Members: 5000, Bytes: 256 << 20, NameBytes: 1 << 20}, func(ctx context.Context, member archiveio.Member, out io.Writer) error {
		return copyResource(ctx, originals[member.Path], out)
	})
}
