package videoresult

import (
	"context"
	"io"
	"os"
)

// RequireEmpty is read-only. Only this explicitly initialized root's own marker
// is empty; task receipts, media, incoming files and every unknown entry block
// account adoption. The caller retains its profile lifecycle/import gate across
// this check and adoption; this method does not create a new lifecycle lock.
func (s *Stager) RequireEmpty(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return problem("staging_empty_check_cancelled")
	}
	if e := s.checkRoot(); e != nil {
		return e
	}
	// Recheck the two independently held roots through their marker descriptors.
	marker, e := s.dir.Open(markerName, 4096)
	if e != nil {
		return problem("staging_root_changed")
	}
	defer marker.Close()
	left, e := marker.Stat()
	if e != nil {
		return problem("staging_root_changed")
	}
	other, e := s.root.Open(markerName)
	if e != nil {
		return problem("staging_root_changed")
	}
	right, statErr := other.Stat()
	other.Close()
	if statErr != nil || !os.SameFile(left, right) {
		return problem("staging_root_changed")
	}
	directory, e := s.root.Open(".")
	if e != nil {
		return problem("staging_root_unavailable")
	}
	defer directory.Close()
	info, e := directory.Stat()
	if e != nil || !os.SameFile(s.info, info) {
		return problem("staging_root_changed")
	}
	found := false
	for {
		if ctx.Err() != nil {
			return problem("staging_empty_check_cancelled")
		}
		entries, readErr := directory.ReadDir(2)
		for _, entry := range entries {
			if entry.Name() != markerName || entry.Type() != 0 || found {
				return problem("video_results_not_empty")
			}
			found = true
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return problem("staging_empty_check_unavailable")
		}
	}
	if !found {
		return problem("staging_root_changed")
	}
	if e = s.checkRoot(); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return problem("staging_empty_check_cancelled")
	}
	return nil
}
