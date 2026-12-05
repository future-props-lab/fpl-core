package migrationassets

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/google/uuid"
	"os"
	"testing"
)

func pendingInput(t *testing.T, s synthetic, d destination) (custody.ImportRequest, custody.Receipt) {
	t.Helper()
	receipt, e := d.archive.WriteAssets(background, s.plan)
	if e != nil {
		t.Fatal(e)
	}
	var b sourceimport.AssetsArchiveBinding
	s.plan.WithArchiveBinding(background, func(v sourceimport.AssetsArchiveBinding) error { b = v; return nil })
	target := newTarget(d.custody, b, receipt)
	bound, e := sourceimport.BindCustodyOriginals(background, s.plan, s.request)
	if e != nil {
		t.Fatal(e)
	}
	defer bound.Close()
	var r custody.ImportRequest
	e = bound.VisitCustodyInputs(background, 1<<30, func(in sourceimport.AssetsCustodyInput) error {
		if r.RequestID != "" {
			return nil
		}
		var e error
		r, _, e = target.request(in)
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
	prior, e := d.custody.Import(background, r, nil)
	if e == nil || prior.State != "admitted" {
		t.Fatal("synthetic pre-copy rejection", prior, e)
	}
	return r, prior
}
func TestExplicitAuditReadsNoOriginalAndContinuationPreservesFP(t *testing.T) {
	src := sourceFixture(t, false)
	dst := targets(t)
	r, prior := pendingInput(t, src, dst)
	path := src.originals[r.AssetID]
	if e := os.Rename(path, path+".held"); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(path+".held", path); e != nil {
		t.Fatal(e)
	}
	audit, result, e := dst.service.AuditUnprepared(background, src.plan, src.request, 1<<30, r.RequestID)
	if e != nil || audit.Fingerprint != prior.Fingerprint || !audit.OriginalNotPrepared || !result.Summary().ArchiveConfirmed || result.Summary().SubmittedOriginals != 0 {
		t.Fatal("audit read source original or changed binding", e)
	}
	if queryCount(t, dst.custodyRoot, "custody_unprepared_resumes") != 0 {
		t.Fatal("read-only audit minted intent")
	}
	if result, e = dst.service.Run(background, src.plan, src.request, 1<<30); e == nil || result.Summary().SubmittedOriginals != 0 {
		t.Fatal("ordinary copy adopted pending", e)
	}
	os.Remove(path)
	os.Rename(path+".held", path)
	result, e = dst.service.ResumeUnprepared(background, src.plan, src.request, 1<<30, r.RequestID)
	if e != nil || !result.Summary().OriginalsComplete || result.Summary().SubmittedOriginals != 2 {
		t.Fatal("continuation", result.Summary(), e)
	}
	actual, e := dst.custody.ImportStatus(background, r.Owner, r.RequestID)
	if e != nil || actual.Fingerprint != prior.Fingerprint || actual.State != "committed" {
		t.Fatal("old identity lost", e)
	}
	if queryCount(t, dst.custodyRoot, "custody_archive_only_blobs") != 1 {
		t.Fatal("same owner/SHA duplicated bytes")
	}
	result, e = dst.service.ResumeUnprepared(background, src.plan, src.request, 1<<30, r.RequestID)
	if e != nil || result.Summary().SubmittedOriginals != 0 || !result.Summary().OriginalsComplete {
		t.Fatal("idempotent continuation", e)
	}
}
func TestExplicitContinuationRejectsUnknownPlanOrLostLiveIntentBeforeSourceOpen(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "foreign-request", true: "lost-intent"}[lost], func(t *testing.T) {
			src := sourceFixture(t, false)
			dst := targets(t)
			r, _ := pendingInput(t, src, dst)
			request := uuid.NewString()
			if lost {
				p, e := dst.custody.AuditUnprepared(background, r.Owner, r.RequestID)
				if e != nil {
					t.Fatal(e)
				}
				_ = p
				request = r.RequestID
			}
			for _, path := range src.originals {
				os.Rename(path, path+".held")
				os.Symlink(path+".held", path)
			}
			result, e := dst.service.ResumeUnprepared(context.Background(), src.plan, src.request, 1<<30, request)
			if e == nil || result.Summary().SubmittedOriginals != 0 || queryCount(t, dst.custodyRoot, "visual_assets") != 0 {
				t.Fatal("foreign/unknown continuation copied", e)
			}
		})
	}
}
