package assets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

// OriginalStageAbsence is maintenance evidence, not a writer lease. Callers must
// separately exclude all writers for the owner/hash while auditing and using it.
// Any malformed/unknown marker, or this request/hash's retained stage, blocks.
func (s *Store) OriginalStageAbsence(ctx context.Context, owner, request, sha string) (string, error) {
	if s == nil || s.db == nil || !segment(owner) || request == "" || len(sha) != 64 {
		return "", originalStageProblem("original_stage_unconfirmed", "原件审计范围无效")
	}
	first, err := s.originalStageInventory(ctx, owner, request, sha)
	if err != nil {
		return "", err
	}
	second, err := s.originalStageInventory(ctx, owner, request, sha)
	if err != nil {
		return "", err
	}
	if first != second {
		return "", originalStageProblem("original_stage_unconfirmed", "原件审计期间证据变化")
	}
	return first, ctx.Err()
}
func (s *Store) originalStageInventory(ctx context.Context, owner, request, sha string) (string, error) {
	dir, err := privatefile.OpenDirectory(s.root, originalStageDirectory, false)
	if errors.Is(err, os.ErrNotExist) {
		sum := sha256.Sum256([]byte("original-stage-absence-v1\n"))
		return hex.EncodeToString(sum[:]), ctx.Err()
	}
	if err != nil {
		return "", err
	}
	defer dir.Close()
	names, err := dir.Names()
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	hash := sha256.New()
	hash.Write([]byte("original-stage-absence-v1\n"))
	for _, name := range names {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		id, e := uuid.Parse(strings.TrimSuffix(name, ".json"))
		if e != nil || id.String()+".json" != name {
			return "", originalStageProblem("original_stage_unconfirmed", "原件准备目录有未知证据")
		}
		file, e := dir.Open(name, originalMarkerLimit)
		if e != nil {
			return "", e
		}
		before, e := file.Stat()
		if e != nil {
			file.Close()
			return "", e
		}
		raw, e := io.ReadAll(io.LimitReader(file, originalMarkerLimit+1))
		after, statErr := file.Stat()
		closeErr := file.Close()
		if e != nil || statErr != nil || closeErr != nil || len(raw) > originalMarkerLimit || before.Mode().Perm()&0077 != 0 || !sameOriginalVersion(before, after) {
			return "", originalStageProblem("original_stage_unconfirmed", "原件准备证据读取未确认")
		}
		var m originalStageMarker
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		decodeErr := d.Decode(&m)
		if decodeErr != nil || d.Decode(new(any)) != io.EOF || m.Schema != 1 || m.Lease != name || (m.State != "preparing" && m.State != "prepared") || !segment(m.Owner) || m.RequestID == "" || m.StorageVersion != 2 || m.ByteSize <= 0 || len(m.SHA256) != 64 || m.AssetID == "" || !segment(m.StorageKey) {
			return "", originalStageProblem("original_stage_unconfirmed", "原件准备证据类型或绑定无效")
		}
		var canonical bytes.Buffer
		encoder := json.NewEncoder(&canonical)
		encoder.SetEscapeHTML(false)
		if encoder.Encode(m) != nil || !bytes.Equal(canonical.Bytes(), raw) {
			return "", originalStageProblem("original_stage_unconfirmed", "原件准备证据不是已知规范版本")
		}
		assetID, assetErr := uuid.Parse(m.AssetID)
		digestBytes, digestErr := hex.DecodeString(m.SHA256)
		if assetErr != nil || assetID.String() != m.AssetID || digestErr != nil || len(digestBytes) != sha256.Size || strings.ToLower(m.SHA256) != m.SHA256 {
			return "", originalStageProblem("original_stage_unconfirmed", "原件准备证据标识或摘要无效")
		}
		if m.Owner == owner && (m.RequestID == request || m.SHA256 == sha) {
			return "", originalStageProblem("original_stage_unconfirmed", "该请求或摘要已有未确认原件准备")
		}
		hash.Write([]byte(name))
		hash.Write([]byte{0})
		hash.Write(raw)
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
