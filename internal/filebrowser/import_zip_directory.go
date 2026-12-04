package filebrowser

import (
	"encoding/binary"
	"io"

	"github.com/future-props-lab/fpl-kit/fault"
)

// archive/zip tolerates a wrapped/misreported record count and allocates headers
// until the directory ends. Bound the actual directory before giving it a reader.
func boundedImportDirectory(source io.ReaderAt, size int64) error {
	if size < 22 {
		return importInvalid()
	}
	tailSize := min(size, int64(65535+22))
	tail := make([]byte, int(tailSize))
	if _, err := source.ReadAt(tail, size-tailSize); err != nil {
		return err
	}
	u16 := binary.LittleEndian.Uint16
	u32 := binary.LittleEndian.Uint32
	u64 := binary.LittleEndian.Uint64
	end := -1
	for i := len(tail) - 22; i >= 0; i-- {
		if u32(tail[i:]) == 0x06054b50 && i+22+int(u16(tail[i+20:])) == len(tail) {
			end = i
			break
		}
	}
	if end < 0 {
		return importInvalid()
	}
	record := tail[end:]
	endOffset := size - tailSize + int64(end)
	if u16(record[4:]) != 0 || u16(record[6:]) != 0 || u16(record[8:]) != u16(record[10:]) {
		return importInvalid()
	}
	count, dirSize, offset := uint64(u16(record[10:])), uint64(u32(record[12:])), uint64(u32(record[16:]))
	if count == 0xffff || dirSize == 0xffffffff || offset == 0xffffffff {
		if endOffset < 20 {
			return importInvalid()
		}
		locator := make([]byte, 20)
		if _, err := source.ReadAt(locator, endOffset-20); err != nil {
			return err
		}
		if u32(locator) != 0x07064b50 || u32(locator[4:]) != 0 || u32(locator[16:]) != 1 {
			return importInvalid()
		}
		at := u64(locator[8:])
		if at > uint64(endOffset-20) || uint64(endOffset-20)-at < 56 {
			return importInvalid()
		}
		large := make([]byte, 56)
		if _, err := source.ReadAt(large, int64(at)); err != nil {
			return err
		}
		if u32(large) != 0x06064b50 || u64(large[4:]) < 44 || u64(large[4:]) > uint64(endOffset-20)-at-12 || u32(large[16:]) != 0 || u32(large[20:]) != 0 || u64(large[24:]) != u64(large[32:]) {
			return importInvalid()
		}
		count, dirSize, offset = u64(large[32:]), u64(large[40:]), u64(large[48:])
		endOffset = int64(at)
	}
	if count > ImportMaxEntries || dirSize > 8<<20 {
		return fault.New(413, "import_capacity", "ZIP 目录超过 5000 项或元数据容量限制")
	}
	if dirSize > uint64(endOffset) || offset > uint64(size) {
		return importInvalid()
	}
	start := endOffset - int64(dirSize)
	// Match the standard reader's support for prefixes/offsets, but never allow
	// it to select a different unbounded directory than the one checked here.
	probe := make([]byte, 4)
	if offset < uint64(start) && int64(offset)+4 <= size {
		if _, err := source.ReadAt(probe, int64(offset)); err == nil && u32(probe) == 0x02014b50 {
			start = int64(offset)
		}
	}
	if start < 0 || dirSize > uint64(size-start) {
		return importInvalid()
	}
	var seen uint64
	position := start
	endPosition := start + int64(dirSize)
	header := make([]byte, 46)
	for position < endPosition {
		if endPosition-position < 46 {
			return importInvalid()
		}
		if _, err := source.ReadAt(header, position); err != nil {
			return err
		}
		if u32(header) != 0x02014b50 {
			return importInvalid()
		}
		seen++
		if seen > ImportMaxEntries {
			return fault.New(413, "import_capacity", "ZIP 实际条目超过 5000 项")
		}
		length := int64(46) + int64(u16(header[28:])) + int64(u16(header[30:])) + int64(u16(header[32:]))
		if length > endPosition-position {
			return importInvalid()
		}
		position += length
	}
	if seen != count {
		return importInvalid()
	}
	// A forged size cannot hide more headers immediately after the checked span.
	if position+4 <= size {
		if _, err := source.ReadAt(probe, position); err == nil && u32(probe) == 0x02014b50 {
			return importInvalid()
		}
	}
	return nil
}
