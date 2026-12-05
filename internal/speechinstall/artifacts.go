package speechinstall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/internal/localspeech"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const maxArtifactBytes int64 = 8 << 30
const maxArchiveBytes int64 = 256 << 20

// ArtifactSource transfers ownership of a read-only FD. The fixed requested
// tuple comes from MaintenanceContract, never from a public path or URL input.
type ArtifactSource interface {
	Open(context.Context, localspeech.Artifact) (*os.File, error)
}
type Bundle struct {
	path   string
	root   *os.Root
	dir    *privatefile.Directory
	info   os.FileInfo
	closed atomic.Bool
	once   sync.Once
	err    error
}

func (*Bundle) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private approved artifact bundle>") }
func (*Bundle) MarshalJSON() ([]byte, error) { return nil, problem("private_install_bundle") }

// OpenBundle reads pre-existing files named by their complete lower-case SHA.
// No path from the manifest is joined to this root; no file is downloaded.
func OpenBundle(path string) (*Bundle, error) {
	actual, e := privatefile.CheckRoot(path)
	if e != nil || actual != path {
		return nil, problem("install_bundle_invalid")
	}
	root, e := os.OpenRoot(path)
	if e != nil {
		return nil, problem("install_bundle_invalid")
	}
	dir, e := privatefile.OpenDirectory(filepath.Dir(path), filepath.Base(path), false)
	if e != nil {
		root.Close()
		return nil, problem("install_bundle_invalid")
	}
	info, e := root.Stat(".")
	if e != nil {
		root.Close()
		dir.Close()
		return nil, problem("install_bundle_invalid")
	}
	return &Bundle{path: path, root: root, dir: dir, info: info}, nil
}
func (b *Bundle) Close() error {
	if b == nil {
		return nil
	}
	b.once.Do(func() {
		b.closed.Store(true)
		var a, c error
		if b.dir != nil {
			a = b.dir.Close()
		}
		if b.root != nil {
			c = b.root.Close()
		}
		b.err = errors.Join(a, c)
	})
	return b.err
}
func (b *Bundle) Open(ctx context.Context, a localspeech.Artifact) (*os.File, error) {
	if b == nil || b.closed.Load() || b.root == nil || b.dir == nil || ctx.Err() != nil || !validSHA(a.SHA256) || a.Size < 0 || a.Size > maxArtifactBytes {
		return nil, problem("install_bundle_unavailable")
	}
	actual, e := privatefile.CheckRoot(b.path)
	named, ne := os.Lstat(b.path)
	held, he := b.root.Stat(".")
	if e != nil || ne != nil || he != nil || actual != b.path || !os.SameFile(named, b.info) || !os.SameFile(held, b.info) {
		return nil, problem("install_bundle_changed")
	}
	f, e := b.dir.Open(a.SHA256, a.Size)
	if e != nil {
		return nil, problem("install_artifact_missing")
	}
	info, e := f.Stat()
	other, oe := b.root.Lstat(a.SHA256)
	if e != nil || oe != nil || info.Size() != a.Size || !os.SameFile(info, other) || other.Mode()&os.ModeSymlink != 0 {
		f.Close()
		return nil, problem("install_artifact_changed")
	}
	return f, nil
}

type artifactRecord struct {
	Version     int                  `json:"version"`
	OperationID string               `json:"operation_id"`
	Role        string               `json:"role"`
	Artifact    localspeech.Artifact `json:"artifact"`
	Token       string               `json:"token"`
	Phase       string               `json:"phase"`
}
type VerifiedArtifact struct {
	operation *Operation
	record    artifactRecord
	recordRaw []byte
	file      *os.File
	info      os.FileInfo
	closed    atomic.Bool
	once      sync.Once
	err       error
}

func (*VerifiedArtifact) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private verified installation artifact>")
}
func (*VerifiedArtifact) MarshalJSON() ([]byte, error) {
	return nil, problem("private_install_artifact")
}
func (a *VerifiedArtifact) Close() error {
	if a == nil {
		return nil
	}
	a.once.Do(func() {
		a.closed.Store(true)
		if a.file != nil {
			a.err = a.file.Close()
		}
	})
	return a.err
}
func (o *Operation) artifact(role string) (localspeech.Artifact, error) {
	var a localspeech.Artifact
	switch role {
	case "python":
		a = o.contract.PythonArchive
	case "uv":
		a = o.contract.UVArchive
	case "source":
		a = o.contract.OfficialSource
	default:
		if !strings.HasPrefix(role, "weight:") || o.record.Request.Action != "install" {
			return a, problem("install_artifact_role_invalid")
		}
		for _, candidate := range o.contract.Definition.Weights {
			if "weight:"+candidate.Path == role {
				a = candidate
				break
			}
		}
	}
	if o.record.Request.Action == "uninstall" || !validSHA(a.SHA256) || a.Size <= 0 || a.Size > maxArtifactBytes || a.URL == "" || !strings.HasPrefix(a.URL, "https://") {
		return a, problem("install_artifact_role_invalid")
	}
	if !strings.HasPrefix(role, "weight:") && a.Size > maxArchiveBytes {
		return a, problem("install_archive_capacity")
	}
	return a, nil
}

// StageArtifact never adopts a prior partial/complete file and never truncates
// one. A verified capability may accompany a late observation/authority error;
// that positive file fact does not grant execution or publication authority.
func (o *Operation) StageArtifact(ctx context.Context, role string, source ArtifactSource, scope Scope) (*VerifiedArtifact, error) {
	if o == nil || source == nil {
		return nil, problem("install_artifact_source_required")
	}
	if e := o.enter(ctx); e != nil {
		return nil, e
	}
	defer func() { <-o.serial }()
	if e := check(ctx, scope); e != nil {
		return nil, e
	}
	if e := o.check(); e != nil {
		return nil, e
	}
	a, e := o.artifact(role)
	if e != nil {
		return nil, e
	}
	input, e := source.Open(ctx, a)
	if input != nil {
		defer input.Close()
	}
	if e != nil || input == nil {
		return nil, problem("install_artifact_missing")
	}
	before, e := input.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() != a.Size {
		return nil, problem("install_artifact_invalid")
	}
	if e = check(ctx, scope); e != nil {
		return nil, e
	}
	if e = o.check(); e != nil {
		return nil, e
	}
	token := "artifact-" + sha([]byte(role))
	output, e := o.root.OpenFile(token, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, problem("install_artifact_exists")
	}
	defer output.Close()
	digest, e := copyHash(ctx, io.NewSectionReader(input, 0, a.Size), output, a.Size, scope)
	after, se := input.Stat()
	if e != nil || se != nil || !sameVersion(before, after) || digest != a.SHA256 {
		return nil, problem("install_artifact_integrity")
	}
	if e = output.Sync(); e != nil {
		return nil, problem("install_artifact_unconfirmed")
	}
	if e = output.Close(); e != nil {
		return nil, problem("install_artifact_unconfirmed")
	}
	if e = o.check(); e != nil {
		return nil, e
	}
	record := artifactRecord{1, o.record.OperationID, role, a, token, "verified"}
	raw, _ := json.Marshal(record)
	if e = exclusive(o.root, token+".json", raw); e != nil {
		return nil, problem("install_artifact_receipt_unconfirmed")
	}
	f, e := o.dir.Open(token, a.Size)
	if e != nil {
		return nil, problem("install_artifact_unconfirmed")
	}
	info, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, problem("install_artifact_unconfirmed")
	}
	cap := &VerifiedArtifact{operation: o, record: record, recordRaw: raw, file: f, info: info}
	if e = cap.check(); e != nil {
		cap.Close()
		return nil, e
	}
	observation := Observation{OperationID: o.record.OperationID, RequestSHA256: o.record.RequestSHA256, ContractSHA256: o.record.ContractSHA256, Phase: "artifact_verified", ArtifactSHA256: a.SHA256, Bytes: a.Size}
	if e = scope.Observe(observation); e != nil {
		return cap, problem("install_observation_unconfirmed")
	}
	if e = check(ctx, scope); e != nil {
		return cap, e
	}
	return cap, nil
}
func (a *VerifiedArtifact) check() error {
	if a == nil || a.closed.Load() || a.file == nil || a.operation == nil {
		return problem("install_artifact_closed")
	}
	if e := a.operation.check(); e != nil {
		return e
	}
	named, e := a.operation.root.Lstat(a.record.Token)
	held, he := a.file.Stat()
	if e != nil || he != nil || !sameVersion(named, a.info) || !sameVersion(held, a.info) {
		return problem("install_artifact_changed")
	}
	raw, e := read(a.operation.dir, a.record.Token+".json")
	if e != nil || !bytes.Equal(raw, a.recordRaw) {
		return problem("install_artifact_receipt_changed")
	}
	return nil
}
func copyHash(ctx context.Context, input io.Reader, output io.Writer, size int64, scope Scope) (string, error) {
	h := sha256.New()
	buf := make([]byte, 256<<10)
	var total int64
	for total < size {
		if e := check(ctx, scope); e != nil {
			return "", e
		}
		n, e := input.Read(buf[:min(int64(len(buf)), size-total)])
		if n > 0 {
			w, we := output.Write(buf[:n])
			if we != nil || w != n {
				return "", problem("install_file_write_unconfirmed")
			}
			h.Write(buf[:n])
			total += int64(n)
		}
		if e != nil && !(e == io.EOF && total == size) || n == 0 && e == nil {
			return "", problem("install_file_read_unconfirmed")
		}
	}
	if e := check(ctx, scope); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
