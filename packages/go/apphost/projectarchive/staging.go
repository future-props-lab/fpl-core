package projectarchive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// OpenFile validates a staged v1 archive and fingerprints the complete ZIP for
// import receipts. Both passes use the same descriptor, without moving its cursor.
func OpenFile(ctx context.Context, input *os.File, expected string) (*Archive, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	before, err := input.Stat()
	if err != nil {
		return nil, "", err
	}
	if !before.Mode().IsRegular() {
		return nil, "", invalid("项目快照不是普通文件")
	}
	archive, err := Open(ctx, input, before.Size(), expected, DefaultLimits())
	if err != nil {
		return nil, "", err
	}
	hash := sha256.New()
	size, err := io.Copy(hash, contextReader{ctx, io.NewSectionReader(input, 0, before.Size())})
	if err != nil {
		return nil, "", err
	}
	after, err := input.Stat()
	if err != nil {
		return nil, "", err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if size != before.Size() || after.Size() != size || !after.ModTime().Equal(before.ModTime()) {
		return nil, "", invalid("读取期间项目快照已变化")
	}
	return archive, hex.EncodeToString(hash.Sum(nil)), nil
}

// Asset returns the same immutable description used by Copy.
func (a *Archive) Asset(id string) (Asset, bool) {
	d, ok := a.descriptions[id]
	return d, ok
}

// StageAsset copies one member to an owner-only file and verifies its content.
// Discard it after the consuming service has finished reading it.
func (a *Archive) StageAsset(ctx context.Context, root, id string) (*os.File, error) {
	return Stage(ctx, root, func(dst io.Writer) error { return a.Copy(ctx, id, dst) })
}

// Stage writes an archive or member in a private directory without using a
// supplied filename. The caller owns the rewound file and must call Discard.
func Stage(ctx context.Context, root string, write func(io.Writer) error) (*os.File, error) {
	if write == nil {
		return nil, errors.New("项目快照暂存参数无效")
	}
	return stageFile(ctx, root, func(f *os.File) error {
		if err := write(f); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return f.Sync()
	})
}

// StageExport writes and syncs a v1 ZIP with the default limits, then asks
// the workshop to recheck access and revisions. The caller must Discard the
// rewound file after serving it. A failed check never transfers ownership.
func StageExport(ctx context.Context, root, app string, provenance, project json.RawMessage, sources []Source, confirm func() error) (*os.File, error) {
	if confirm == nil {
		return nil, errors.New("项目快照缺少导出复核")
	}
	return stageFile(ctx, root, func(f *os.File) error {
		if _, err := Export(ctx, f, app, provenance, project, sources, DefaultLimits()); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return confirm()
	})
}

func stageFile(ctx context.Context, root string, writeAndSync func(*os.File) error) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if root == "" {
		return nil, errors.New("项目快照暂存参数无效")
	}
	dir, err := privatefile.CheckRoot(root)
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, "snapshot-")
	if err != nil {
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			Discard(f)
		}
	}()
	if err := f.Chmod(0600); err != nil {
		return nil, err
	}
	if err := writeAndSync(f); err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ready = true
	return f, nil
}

// Discard closes and removes a temporary file owned by the caller.
func Discard(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}
