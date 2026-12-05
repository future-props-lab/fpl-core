package migrationassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"os"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/sourcearchive"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

// target is never exposed as an upload endpoint. Only Run's actual live-plan
// iterator invokes it; it keeps origin/archive binding independent of payloads.
type target struct {
	store     *custody.Store
	binding   sourceimport.AssetsArchiveBinding
	receipts  hash.Hash
	leaves    [][32]byte
	noImport  bool
	committed int
	resumeID  string
	permit    *custody.UnpreparedPermit
}

func hashPart(h hash.Hash, value []byte) {
	var size [8]byte
	binary.LittleEndian.PutUint64(size[:], uint64(len(value)))
	h.Write(size[:])
	h.Write(value)
}
func newTarget(store *custody.Store, b sourceimport.AssetsArchiveBinding, a sourcearchive.Receipt) *target {
	t := &target{store: store, binding: b, receipts: sha256.New()}
	hashPart(t.receipts, []byte("migration-assets-owner-receipts-v1"))
	hashPart(t.receipts, []byte(b.OriginOwnerID))
	hashPart(t.receipts, []byte(b.PlanSHA256))
	hashPart(t.receipts, []byte(a.Key))
	hashPart(t.receipts, []byte(a.ManifestSHA256))
	return t
}
func (t *target) request(in sourceimport.AssetsCustodyInput) (custody.ImportRequest, string, error) {
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("fpl-custody-import-v1\x00"+t.binding.PlanSHA256+"\x00"+t.binding.OriginOwnerID+"\x00"+in.AssetID)).String()
	if in.OwnerID != t.binding.OriginOwnerID || in.Source != t.binding.Source || in.PlanSHA256 != t.binding.PlanSHA256 || in.RequestID != id || in.Disposition != "quarantined" {
		return custody.ImportRequest{}, "", invalid("原件输入与可信计划来源不一致")
	}
	r := custody.ImportRequest{Owner: in.OwnerID, RequestID: in.RequestID, AssetID: in.AssetID, Filename: in.Filename, MIME: in.MIME, SHA256: in.SHA256, ByteSize: in.ByteSize, MaxBytes: in.MaxBytes, Disposition: custody.Quarantined, RawPlacement: in.RawPlacement, RawHistory: in.RawHistory, Source: custody.SourceEvidence{Revision: in.Source.Revision, ManifestSHA256: in.Source.ManifestSHA256, IdentitySHA256: in.Source.IdentitySHA256, AssetsSHA256: in.Source.AssetsSHA256, AssetRowSHA256: in.AssetRowSHA256, PlacementSHA256: digest(in.RawPlacement), HistorySHA256: digest(in.RawHistory)}}
	// Import.freeze validates/clones but does not normalize these fields. This is
	// precisely the same complete canonical request which its receipt fingerprints.
	raw, e := json.Marshal(r)
	if e != nil {
		return r, "", e
	}
	return r, digest(raw), nil
}
func (t *target) check(in sourceimport.AssetsCustodyInput, expected string, r custody.Receipt) error {
	if r.Owner != in.OwnerID || r.RequestID != in.RequestID || r.AssetID != in.AssetID || r.Fingerprint != expected || !r.MigrationHold {
		return invalid("已存在的迁入回执与完整原输入不符")
	}
	switch r.State {
	case "admitted", "prepared", "rolled_back":
		return nil
	case "committed":
		if r.Blob != (custody.Blob{Owner: in.OwnerID, SHA256: in.SHA256, ByteSize: in.ByteSize}) {
			return invalid("已确认原件回执的完整字节绑定不符")
		}
		return nil
	}
	return invalid("原件回执状态未知")
}
func (t *target) record(r custody.Receipt) {
	if r.State == "committed" {
		raw, _ := json.Marshal(r)
		t.leaves = append(t.leaves, sha256.Sum256(raw))
		t.committed++
	}
}
func (t *target) receiptSHA() string {
	slices.SortFunc(t.leaves, func(a, b [32]byte) int { return bytes.Compare(a[:], b[:]) })
	h := sha256.New()
	hashPart(h, t.receipts.Sum(nil))
	for _, leaf := range t.leaves {
		hashPart(h, leaf[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}
func (t *target) LookupCustody(ctx context.Context, in sourceimport.AssetsCustodyInput) (sourceimport.AssetsCustodyReceipt, bool, error) {
	_, fp, e := t.request(in)
	if e != nil {
		return sourceimport.AssetsCustodyReceipt{}, false, e
	}
	r, e := t.store.ImportStatus(ctx, in.OwnerID, in.RequestID)
	var problem *fault.Error
	if errors.As(e, &problem) && problem.Status == 404 && problem.Code == "not_found" {
		if t.noImport {
			return sourceimport.AssetsCustodyReceipt{}, false, invalid("最终核对缺少原件回执，未重开来源")
		}
		return sourceimport.AssetsCustodyReceipt{}, false, nil
	}
	receipt := sourceimport.AssetsCustodyReceipt{RequestID: r.RequestID, AssetID: r.AssetID, State: r.State}
	if e != nil {
		return receipt, r.RequestID != "", e
	}
	if e = t.check(in, fp, r); e != nil {
		return receipt, true, e
	}
	t.record(r)
	return receipt, true, nil
}
func (t *target) ImportCustody(ctx context.Context, in sourceimport.AssetsCustodyInput, file *os.File) (sourceimport.AssetsCustodyReceipt, error) {
	if t.noImport {
		return sourceimport.AssetsCustodyReceipt{}, invalid("最终核对不允许复制原件")
	}
	request, fp, e := t.request(in)
	if e != nil {
		return sourceimport.AssetsCustodyReceipt{}, e
	}
	var r custody.Receipt
	if t.permit != nil && in.RequestID == t.resumeID {
		r, e = t.store.ResumeUnprepared(ctx, t.permit, request, file)
	} else {
		r, e = t.store.ImportQuarantined(ctx, request, file)
	}
	receipt := sourceimport.AssetsCustodyReceipt{RequestID: r.RequestID, AssetID: r.AssetID, State: r.State}
	if e == nil || r.RequestID != "" {
		e = errors.Join(e, t.check(in, fp, r))
		if e == nil {
			t.record(r)
		}
	}
	return receipt, e
}

func (t *target) ContinueCustody(ctx context.Context, in sourceimport.AssetsCustodyInput, prior sourceimport.AssetsCustodyReceipt) (bool, error) {
	if t.noImport || t.resumeID == "" || in.RequestID != t.resumeID || prior.State != "admitted" || t.permit != nil {
		return false, nil
	}
	request, fp, e := t.request(in)
	if e != nil {
		return false, e
	}
	p, e := t.store.AuditUnprepared(ctx, request.Owner, request.RequestID)
	if e != nil {
		return false, e
	}
	if p.Fingerprint() != fp {
		return false, errors.Join(invalid("审计续接输入绑定不符"), p.Close())
	}
	t.permit = p
	return true, nil
}
func (t *target) closeContinuation() error {
	if t.permit != nil {
		return t.permit.Close()
	}
	return nil
}
