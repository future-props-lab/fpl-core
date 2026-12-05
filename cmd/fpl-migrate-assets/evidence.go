package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"golang.org/x/sys/unix"
)

const evidenceLimit = 64 << 10

// Evidence is an explicit maintenance input, not activation/HTTP authority.
// Parsing is case-sensitive, duplicate-rejecting and single-object throughout.
type evidence struct {
	Version int
	Owner   string
	Maximum int64
	Read    sourceimport.AssetsReadRequest
}

func object(raw []byte, fields ...string) (map[string]json.RawMessage, error) {
	return objectOptional(raw, fields, nil)
}
func objectOptional(raw []byte, fields, optional []string) (map[string]json.RawMessage, error) {
	if !utf8.Valid(raw) {
		return nil, fail("evidence_invalid")
	}
	allowed := map[string]bool{}
	for _, f := range fields {
		allowed[f] = true
	}
	for _, f := range optional {
		allowed[f] = true
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	start, e := d.Token()
	if e != nil || start != json.Delim('{') {
		return nil, fail("evidence_invalid")
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		key, e := d.Token()
		s, ok := key.(string)
		if e != nil || !ok || !allowed[s] || out[s] != nil {
			return nil, fail("evidence_invalid")
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, fail("evidence_invalid")
		}
		out[s] = value
	}
	end, e := d.Token()
	if e != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil, fail("evidence_invalid")
	}
	for _, required := range fields {
		if out[required] == nil {
			return nil, fail("evidence_invalid")
		}
	}
	return out, nil
}
func text(raw json.RawMessage) (string, error) {
	var s string
	if json.Unmarshal(raw, &s) != nil || s == "" || !utf8.ValidString(s) {
		return "", fail("evidence_invalid")
	}
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return "", fail("evidence_invalid")
		}
	}
	return s, nil
}
func integer(raw json.RawMessage) (int64, error) {
	var n int64
	if json.Unmarshal(raw, &n) != nil || n <= 0 || n == math.MaxInt64 {
		return 0, fail("evidence_invalid")
	}
	return n, nil
}
func validSHA(s string, n int) bool {
	raw, e := hex.DecodeString(s)
	return e == nil && len(raw) == n && hex.EncodeToString(raw) == s
}
func fileEvidence(raw []byte) (sourceimport.AssetsFileEvidence, error) {
	var f sourceimport.AssetsFileEvidence
	m, e := object(raw, "path", "bytes", "sha256")
	if e != nil {
		return f, e
	}
	f.Path, e = text(m["path"])
	if e != nil {
		return f, e
	}
	if e = absolute(f.Path); e != nil {
		return f, e
	}
	f.Bytes, e = integer(m["bytes"])
	if e != nil {
		return f, e
	}
	f.SHA256, e = text(m["sha256"])
	if e != nil || !validSHA(f.SHA256, 32) {
		return f, fail("evidence_invalid")
	}
	return f, nil
}
func decodeEvidence(raw []byte) (out evidence, err error) {
	m, e := object(raw, "version", "owner_id", "maximum_bytes", "read_request")
	if e != nil {
		return out, e
	}
	version, e := integer(m["version"])
	if e != nil || version != 1 {
		return out, fail("evidence_invalid")
	}
	out.Version = 1
	out.Owner, e = text(m["owner_id"])
	if e != nil || len(out.Owner) > 128 || filepath.Base(out.Owner) != out.Owner || out.Owner == "." || out.Owner == ".." {
		return out, fail("evidence_invalid")
	}
	out.Maximum, e = integer(m["maximum_bytes"])
	if e != nil {
		return out, e
	}
	r, e := objectOptional(m["read_request"], []string{"snapshot_root", "source_revision", "manifest", "identity", "assets", "temp_dir"}, []string{"original_mode_policy"})
	if e != nil {
		return out, e
	}
	if raw, exists := r["original_mode_policy"]; exists {
		var policy string
		if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &policy) != nil {
			return out, fail("evidence_invalid")
		}
		switch policy {
		case "", sourceimport.AssetsOriginalModeManifest, sourceimport.AssetsOriginalModeStripWriteBitsV1:
		default:
			return out, fail("evidence_invalid")
		}
		out.Read.OriginalModePolicy = policy
	}
	out.Read.SnapshotRoot, e = text(r["snapshot_root"])
	if e != nil {
		return out, e
	}
	out.Read.SourceRevision, e = text(r["source_revision"])
	if e != nil || out.Read.SourceRevision != sourceimport.AssetsSourceRevision {
		return out, fail("evidence_invalid")
	}
	out.Read.TempDir, e = text(r["temp_dir"])
	if e != nil {
		return out, e
	}
	out.Read.Manifest, e = fileEvidence(r["manifest"])
	if e != nil {
		return out, e
	}
	out.Read.Identity, e = fileEvidence(r["identity"])
	if e != nil {
		return out, e
	}
	out.Read.Assets, e = fileEvidence(r["assets"])
	if e != nil {
		return out, e
	}
	if out.Read.Manifest.Bytes > 64<<20 || out.Read.Identity.Bytes > 2<<30 || out.Read.Assets.Bytes > 2<<30 {
		return out, fail("evidence_invalid")
	}
	if e = existingDirectory(out.Read.SnapshotRoot, false); e != nil {
		return out, e
	}
	if e = existingDirectory(out.Read.TempDir, true); e != nil {
		return out, e
	}
	if overlap(out.Read.SnapshotRoot, out.Read.TempDir) {
		return out, fail("path_overlap")
	}
	for _, f := range []sourceimport.AssetsFileEvidence{out.Read.Manifest, out.Read.Identity, out.Read.Assets} {
		if e = existingPath(f.Path); e != nil {
			return out, e
		}
	}
	return out, nil
}

// readPrivate reads one regular owner-only file through a held directory and
// NOFOLLOW descriptor. All ancestors must already be canonical, not symlinks.
func readPrivate(ctx context.Context, path string, limit int64) ([]byte, error) {
	if e := absolute(path); e != nil {
		return nil, e
	}
	parent := filepath.Dir(path)
	if e := existingDirectory(parent, true); e != nil {
		return nil, e
	}
	before, e := os.Stat(parent)
	if e != nil {
		return nil, fail("private_file_invalid")
	}
	root, e := os.OpenRoot(parent)
	if e != nil {
		return nil, fail("private_file_invalid")
	}
	defer root.Close()
	held, e := root.Stat(".")
	if e != nil || !os.SameFile(before, held) {
		return nil, fail("private_file_invalid")
	}
	f, e := root.OpenFile(filepath.Base(path), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, fail("private_file_invalid")
	}
	defer f.Close()
	var version unix.Stat_t
	if unix.Fstat(int(f.Fd()), &version) != nil || version.Mode&unix.S_IFMT != unix.S_IFREG || version.Mode&0777 != 0600 || version.Size <= 0 || version.Size > limit {
		return nil, fail("private_file_invalid")
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	raw, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(raw)) != version.Size || int64(len(raw)) > limit {
		return nil, fail("private_file_invalid")
	}
	var after unix.Stat_t
	now, se := root.Lstat(filepath.Base(path))
	parentNow, pe := os.Lstat(parent)
	info, ie := f.Stat()
	if unix.Fstat(int(f.Fd()), &after) != nil || !sameVersion(version, after) || se != nil || ie != nil || !os.SameFile(info, now) || pe != nil || !os.SameFile(before, parentNow) {
		return nil, fail("private_file_invalid")
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	return raw, nil
}
func sameVersion(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}
func readEvidence(ctx context.Context, path string) (evidence, error) {
	raw, e := readPrivate(ctx, path, evidenceLimit)
	if e != nil {
		return evidence{}, e
	}
	out, e := decodeEvidence(raw)
	if e != nil {
		return out, e
	}
	if inside(out.Read.SnapshotRoot, path) {
		return out, fail("path_overlap")
	}
	return out, nil
}
