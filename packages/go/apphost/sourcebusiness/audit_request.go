package sourcebusiness

import (
	"io"
	"path/filepath"
	"regexp"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// AuditEvidence preserves the offline CLI's lower-case keys. FileEvidence is
// also used by other protocols with different JSON field names.
type AuditEvidence struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// AuditRequest contains private source locators. It must never be included in
// a public report. Reading a request does not verify its manifest or database.
type AuditRequest struct {
	SourceRevision string        `json:"source_revision"`
	SnapshotRoot   string        `json:"snapshot_root"`
	Manifest       AuditEvidence `json:"manifest"`
	Database       AuditEvidence `json:"database"`
	TempDir        string        `json:"temp_dir"`
	OwnerID        string        `json:"owner_id"`
	Output         string        `json:"output,omitempty"`
}

// Request selects the inputs for Reader.WithVerifiedDatabase. The caller
// still enforces business ownership and controls the optional output.
func (q AuditRequest) Request() Request {
	return Request{SnapshotRoot: q.SnapshotRoot, TempDir: q.TempDir, Manifest: FileEvidence(q.Manifest), Database: FileEvidence(q.Database)}
}

var auditOwner = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// ReadAuditRequest accepts only an absolute, canonical path in a private local
// directory. The provider supplies its pinned revision independently of the file.
// All failures return ErrUnverified without exposing private input or paths.
func ReadAuditRequest(path, expectedRevision string) (AuditRequest, error) {
	const limit = 32 << 10
	if expectedRevision == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return AuditRequest{}, ErrUnverified
	}
	parent := filepath.Dir(path)
	if _, err := privatefile.CheckRoot(parent); err != nil {
		return AuditRequest{}, ErrUnverified
	}
	dir, err := privatefile.OpenDirectory(filepath.Dir(parent), filepath.Base(parent), false)
	if err != nil {
		return AuditRequest{}, ErrUnverified
	}
	defer dir.Close()
	file, err := dir.Open(filepath.Base(path), limit)
	if err != nil {
		return AuditRequest{}, ErrUnverified
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Mode().Perm()&0077 != 0 {
		return AuditRequest{}, ErrUnverified
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(raw) > limit {
		return AuditRequest{}, ErrUnverified
	}
	var q AuditRequest
	if decodeStrict(raw, &q) != nil || q.SourceRevision != expectedRevision || !auditOwner.MatchString(q.OwnerID) {
		return AuditRequest{}, ErrUnverified
	}
	return q, nil
}
