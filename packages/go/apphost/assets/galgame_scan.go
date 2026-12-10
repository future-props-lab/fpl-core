package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediatools"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type scanReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r scanReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// InspectGalgameOriginals reads only this owner's project originals. It neither
// creates metadata nor changes a file, and keeps at most one source FD open.
func (s *Store) InspectGalgameOriginals(ctx context.Context, owner, project string, tools mediatools.Tools) ([]GalgameFile, error) {
	select {
	case s.uploadGate <- struct{}{}:
		defer func() { <-s.uploadGate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	originals, err := s.StoryFiles(ctx, owner, project, nil)
	if err != nil {
		return nil, err
	}
	out := make([]GalgameFile, 0, len(originals))
	for _, a := range originals {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := GalgameFile{Description: a.Description(), DisplayName: a.DisplayName, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
		probe, err := s.inspectGalgameOriginal(ctx, owner, project, a, tools)
		if err != nil {
			return nil, err
		}
		row.Inspection = probe
		row.Exists = probe != nil
		out = append(out, row)
	}
	return out, nil
}
func (s *Store) inspectGalgameOriginal(ctx context.Context, owner, project string, a Asset, tools mediatools.Tools) (*GalgameInspection, error) {
	f, current, err := s.Content(ctx, owner, a.ID)
	if err != nil {
		var public *fault.Error
		if os.IsNotExist(err) || (errors.As(err, &public) && (public.Code == "asset_integrity" || public.Code == "not_found")) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	if !current.GalgameProjectID.Valid || current.GalgameProjectID.String != project || current.ProjectID.Valid || current.VideoProjectID.Valid || current.MotionProjectID.Valid {
		return nil, fault.New(404, "not_found", "工程素材不存在")
	}
	if current.Revision != a.Revision || current.StorageKey != a.StorageKey || current.ByteSize != a.ByteSize {
		return nil, fault.New(409, "asset_scan_changed", "原件在扫描前已变化")
	}
	before, err := f.Stat()
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	buffer := make([]byte, 128<<10)
	n, err := io.CopyBuffer(hash, scanReader{ctx, io.NewSectionReader(f, 0, a.ByteSize)}, buffer)
	if err != nil {
		return nil, err
	}
	if n != a.ByteSize {
		return nil, fault.New(409, "asset_scan_changed", "原件在扫描中已变化")
	}
	inspection, err := tools.Inspect(ctx, f, a.Kind)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || before.Mode() != after.Mode() {
		return nil, fault.New(409, "asset_scan_changed", "原件在扫描中已变化")
	}
	return &GalgameInspection{SHA: hex.EncodeToString(hash.Sum(nil)), Inspection: inspection}, nil
}
