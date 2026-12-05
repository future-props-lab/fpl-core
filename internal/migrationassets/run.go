// Package migrationassets composes private maintenance ports. It copies no
// account identity, creates no application grants and owns no activation gate.
package migrationassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/lockset"
	"github.com/future-props-lab/fpl-core/internal/sourcearchive"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Service struct {
	archive *sourcearchive.Store
	custody *custody.Store
	runs    lockset.Locker
}

func New(archive *sourcearchive.Store, originals *custody.Store) (*Service, error) {
	if archive == nil || originals == nil {
		return nil, invalid("迁入事实归档或原件端口缺失")
	}
	return &Service{archive: archive, custody: originals}, nil
}
func invalid(message string) error { return fault.New(409, "migration_assets_unconfirmed", message) }
func digest(raw []byte) string     { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

// Summary is reporting only, not evidence from which a live plan or grant can
// be reconstructed. OriginalsComplete is this owner's copy closure, never an
// account/business activation decision. Owner/source paths and asset IDs stay
// inside their existing private provider stores.
type Summary struct {
	OwnerSHA256           string `json:"owner_sha256"`
	PlanSHA256            string `json:"plan_sha256"`
	ArchiveKey            string `json:"archive_key"`
	ArchiveManifestSHA256 string `json:"archive_manifest_sha256"`
	ArchiveConfirmed      bool   `json:"archive_confirmed"`
	ExpectedOriginals     int    `json:"expected_originals"`
	ExistingOriginals     int    `json:"existing_originals"`
	SubmittedOriginals    int    `json:"submitted_originals"`
	LastReceiptState      string `json:"last_receipt_state,omitempty"`
	OwnerReceiptSHA256    string `json:"owner_receipt_sha256,omitempty"`
	OriginalsComplete     bool   `json:"originals_complete"`
}
type Result struct {
	summary Summary
	audit   *UnpreparedAudit
}

func (r Result) Summary() Summary { return r.summary }
func (r Result) Format(f fmt.State, _ rune) {
	io.WriteString(f, "migrationassets.Result(private copy closure)")
}
func (r Result) MarshalJSON() ([]byte, error) { return json.Marshal(r.summary) }

func matchArchive(receipt sourcearchive.Receipt, b sourceimport.AssetsArchiveBinding) bool {
	return receipt.Source == b.Source && receipt.Scope == sourceimport.AssetsArchiveScope && receipt.Tables == b.Tables && receipt.Rows == b.Rows && receipt.Key != "" && receipt.ManifestSHA256 != "" && receipt.FactsSHA256 != ""
}

// Run accepts only a live plan and its approved metadata request. It verifies the
// full global typed-facts archive BEFORE binding/copying any original. A prior
// target receipt is checked against the exact frozen input before source open.
// Maximum is an explicit maintenance limit; no ordinary 256MiB upload ceiling
// is applied. Resuming must use the same maximum because it is input-bound.
func (s *Service) Run(ctx context.Context, plan sourceimport.AssetsPlan, approved sourceimport.AssetsReadRequest, maximum int64) (Result, error) {
	return s.run(ctx, plan, approved, maximum, "", false)
}
func (s *Service) run(ctx context.Context, plan sourceimport.AssetsPlan, approved sourceimport.AssetsReadRequest, maximum int64, resumeID string, auditOnly bool) (result Result, resultErr error) {
	if s == nil || s.archive == nil || s.custody == nil || maximum <= 0 || maximum == math.MaxInt64 {
		return result, invalid("显式迁入端口或原件容量限制无效")
	}
	var binding sourceimport.AssetsArchiveBinding
	if e := plan.WithArchiveBinding(ctx, func(b sourceimport.AssetsArchiveBinding) error { binding = b; return nil }); e != nil {
		return result, e
	}
	release, e := s.runs.Acquire(ctx, binding.OriginOwnerID+"\x00"+binding.PlanSHA256)
	if e != nil {
		return result, e
	}
	defer release()
	expected := plan.Summary().Assets
	result.summary = Summary{OwnerSHA256: digest([]byte(binding.OriginOwnerID)), PlanSHA256: binding.PlanSHA256, ExpectedOriginals: expected}
	receipt, found, e := s.archive.LookupAssets(ctx, plan)
	if e != nil {
		return result, e
	}
	if !found {
		if auditOnly {
			return result, invalid("只读审计需要既有完整事实归档")
		}
		receipt, e = s.archive.WriteAssets(ctx, plan)
	}
	// Even a real receipt accompanying an error is not this call's successful
	// source-validation boundary. A later explicit run may query it instead.
	result.summary.ArchiveKey = receipt.Key
	result.summary.ArchiveManifestSHA256 = receipt.ManifestSHA256
	if e != nil {
		return result, e
	}
	verified, e := s.archive.Verify(ctx, receipt.Key)
	if e != nil {
		return result, e
	}
	if verified != receipt || !matchArchive(verified, binding) {
		return result, invalid("完整事实归档不匹配来源范围")
	}
	if e = plan.WithArchiveBinding(ctx, func(now sourceimport.AssetsArchiveBinding) error {
		if now != binding {
			return invalid("来源计划已变化")
		}
		return nil
	}); e != nil {
		return result, e
	}
	result.summary.ArchiveConfirmed = true
	bound, e := sourceimport.BindCustodyOriginals(ctx, plan, approved)
	if e != nil {
		return result, e
	}
	defer func() {
		resultErr = errors.Join(resultErr, bound.Close(), ctx.Err())
		if resultErr != nil {
			result.summary.OriginalsComplete = false
			result.summary.OwnerReceiptSHA256 = ""
		}
	}()
	target := newTarget(s.custody, binding, receipt)
	target.resumeID = resumeID
	defer func() { resultErr = errors.Join(resultErr, target.closeContinuation()) }()
	if resumeID != "" {
		preflight := newTarget(s.custody, binding, receipt)
		selected, preflightErr := preflightContinuation(ctx, bound, maximum, preflight, resumeID)
		if preflightErr != nil {
			return result, preflightErr
		}
		if auditOnly {
			r, _, err := target.request(selected)
			if err != nil {
				return result, err
			}
			report, err := s.custody.InspectUnprepared(ctx, r.Owner, r.RequestID)
			if err != nil {
				return result, err
			}
			result.audit = &UnpreparedAudit{report.Fingerprint, report.StageInventorySHA256, report.OriginalNotPrepared}
			return result, nil
		}
	}
	progress, e := bound.CopyCustodyOriginals(ctx, maximum, target)
	result.summary.ExistingOriginals = progress.Existing
	result.summary.SubmittedOriginals = progress.Submitted
	result.summary.LastReceiptState = progress.Last.State
	if e != nil {
		return result, e
	}
	if progress.Existing+progress.Submitted != expected || target.committed != expected {
		return result, invalid("账号原件回执数量未闭合")
	}
	verified, e = s.archive.Verify(ctx, receipt.Key)
	if e != nil {
		return result, e
	}
	if verified != receipt || !matchArchive(verified, binding) {
		return result, invalid("复制后的完整事实归档核验失败")
	}
	e = plan.WithArchiveBinding(ctx, func(now sourceimport.AssetsArchiveBinding) error {
		if now != binding {
			return invalid("复制后的来源计划已变化")
		}
		return nil
	})
	if e != nil {
		return result, e
	}
	if e = ctx.Err(); e != nil {
		return result, e
	}
	audit := newTarget(s.custody, binding, receipt)
	audit.noImport = true
	checked, e := bound.CopyCustodyOriginals(ctx, maximum, audit)
	if e != nil {
		return result, e
	}
	if checked.Submitted != 0 || checked.Existing != expected || audit.committed != expected || audit.receiptSHA() != target.receiptSHA() {
		return result, invalid("最终只读账号回执核对不一致")
	}
	if e = ctx.Err(); e != nil {
		return result, e
	}
	result.summary.OwnerReceiptSHA256 = audit.receiptSHA()
	result.summary.OriginalsComplete = true
	return result, nil
}
