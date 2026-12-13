package assets

import (
	"context"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// ImportedStorageVersion is an explicit remote-original locator. It never falls
// back to a guessed local file, even when the origin is unavailable. The source
// import receipt must retain the original historical physical row separately.
const ImportedStorageVersion int64 = 3

// ImportedOriginals is supplied by the owning application, not discovered from
// a sibling database. OpenImported must verify the current user/app credential,
// exact immutable import binding and full original SHA/size, returning an owned
// private FD. It must not mint user credentials or accept raw paths as authority.
type ImportedOriginals interface {
	OpenImported(context.Context, Asset) (*os.File, error)
}

// HasImportedOriginals checks for explicit source locators on the owned store.
// Native-only libraries do not require an import cache during startup.
func (s *Store) HasImportedOriginals(ctx context.Context) (bool, error) {
	var imported bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM visual_assets WHERE storage_version=?)", ImportedStorageVersion).Scan(&imported)
	return imported, err
}

// WithImportedOriginals returns a configured view over the same owned component.
// Existing ordinary stores/readers are unchanged; upload serialization and local
// policies remain shared. Call during service assembly, before publishing it.
func (s *Store) WithImportedOriginals(source ImportedOriginals) (*Store, error) {
	if s == nil || source == nil {
		return nil, fault.New(503, "imported_original_unavailable", "迁入原件端口缺失")
	}
	copy := *s
	copy.imported = source
	return &copy, nil
}

func (s *Store) importedContent(ctx context.Context, expected Asset) (file *os.File, actual Asset, problem error) {
	if s.imported == nil {
		return nil, expected, fault.New(503, "imported_original_unavailable", "迁入原件端口尚未装配；没有读取替代文件")
	}
	if e := ctx.Err(); e != nil {
		return nil, expected, e
	}
	f, e := s.imported.OpenImported(ctx, expected)
	if e != nil {
		if f != nil {
			f.Close()
		}
		return nil, expected, e
	}
	if f == nil {
		return nil, expected, fault.New(503, "imported_original_unavailable", "迁入原件描述符未确认")
	}
	defer func() {
		if problem != nil {
			f.Close()
		}
	}()
	before, e := f.Stat()
	if e != nil {
		return nil, expected, e
	}
	if !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 || before.Size() != expected.ByteSize {
		return nil, expected, fault.New(422, "asset_integrity", "迁入原件描述符类型、权限或长度不符")
	}
	current, e := s.Describe(ctx, expected.OwnerID, expected.ID)
	if e != nil {
		return nil, expected, e
	}
	after, e := f.Stat()
	if e != nil {
		return nil, expected, e
	}
	if current != expected || !sameOriginalVersion(before, after) {
		return nil, expected, fault.New(422, "asset_integrity", "迁入原件或元数据在读取期间变化")
	}
	if e = ctx.Err(); e != nil {
		return nil, expected, e
	}
	if _, e = f.Seek(0, 0); e != nil {
		return nil, expected, e
	}
	return f, current, nil
}
