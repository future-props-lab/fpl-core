package taskstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// Resource contents use native immutable SHA names, never a historical path.
// Every selected row requires a complete verified file before SQL is published.
func (s *Store) copyWorkspaceResources(ctx context.Context, source *Store, p workspaceImportPlan) error {
	if len(p.Target.Resources) == 0 {
		return nil
	}
	from, err := privatefile.OpenDirectory(source.root, "artifacts", false)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := privatefile.OpenDirectory(s.root, "artifacts", false)
	if err != nil {
		return err
	}
	defer to.Close()
	seen := map[string]bool{}
	for _, row := range p.Target.Resources {
		var r protocol.Resource
		if json.Unmarshal([]byte(row.Value), &r) != nil || r.ID != row.ID || !sourceConfigSHA(r.SHA256) || r.ByteSize < 0 || r.ByteSize > 256<<20 {
			return workspaceSnapshotConflict()
		}
		if seen[r.SHA256] {
			continue
		}
		seen[r.SHA256] = true
		file, err := from.Open(r.SHA256, 256<<20)
		if err != nil {
			return err
		}
		before, err := file.Stat()
		if err != nil {
			file.Close()
			return err
		}
		if before.Size() != r.ByteSize {
			file.Close()
			return workspaceSnapshotConflict()
		}
		hash := sha256.New()
		reader := &workspaceContentReader{ctx: ctx, reader: io.TeeReader(file, hash)}
		_, err = to.Replace(ctx, r.SHA256, reader, r.ByteSize, func(prior *os.File) error {
			after, e := file.Stat()
			if e != nil {
				return e
			}
			current, e := os.Lstat(filepath.Join(source.root, "artifacts", r.SHA256))
			if e != nil {
				return e
			}
			if !os.SameFile(before, after) || !os.SameFile(after, current) || after.Size() != before.Size() || after.ModTime() != before.ModTime() || reader.n != r.ByteSize || hex.EncodeToString(hash.Sum(nil)) != r.SHA256 {
				return workspaceSnapshotConflict()
			}
			if prior != nil {
				h := sha256.New()
				n, e := io.Copy(h, prior)
				if e != nil {
					return e
				}
				if n != r.ByteSize || hex.EncodeToString(h.Sum(nil)) != r.SHA256 {
					return workspaceSnapshotConflict()
				}
			}
			return ctx.Err()
		})
		file.Close()
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

type workspaceContentReader struct {
	ctx    context.Context
	reader io.Reader
	n      int64
}

func (r *workspaceContentReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	r.n += int64(n)
	return n, err
}
