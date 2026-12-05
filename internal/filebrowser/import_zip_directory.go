package filebrowser

import (
	"errors"
	"github.com/future-props-lab/fpl-core/internal/archiveio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"io"
)

func boundedImportDirectory(source io.ReaderAt, size int64) error {
	err := archiveio.CheckDirectory(source, size, ImportMaxEntries, 8<<20)
	if errors.Is(err, archiveio.ErrZIPDirectoryCapacity) {
		return fault.New(413, "import_capacity", "ZIP 目录超过条目或元数据容量限制")
	}
	if errors.Is(err, archiveio.ErrZIPDirectory) {
		return importInvalid()
	}
	return err
}
