package sourceimport

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/google/uuid"
)

func splitCustodyRelative(s string) []string { return strings.Split(s, "/") }

// CopyCustodyOriginals is explicit maintenance execution. Every prior receipt
// is checked before opening an original, including unknown/failed outcomes.
// It does not activate an account, grant scope or claim that history is archived.
func (s AssetsCustodySource) CopyCustodyOriginals(ctx context.Context, maximum int64, target AssetsCustodyTarget) (progress AssetsCustodyProgress, resultErr error) {
	if s.state == nil || target == nil || maximum <= 0 || maximum == math.MaxInt64 {
		return progress, assetsInvalid()
	}
	v := s.state
	v.mu.RLock()
	defer v.mu.RUnlock()
	d := v.plan.state.snapshot.disk
	d.mu.RLock()
	defer d.mu.RUnlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(v.ctx, cancel)
	defer stop()
	verify := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if v.verify() != nil || d.verify() != nil {
			return assetsInvalid()
		}
		return nil
	}
	if err := verify(); err != nil {
		return progress, err
	}
	planned := map[string]assetsCandidate{}
	for _, c := range v.plan.state.candidates {
		planned[c.AssetID] = c
	}
	err := v.plan.state.snapshot.eachFact(ctx, "visual_assets", func(f assetsFact) error {
		if f.text("owner_user_id") != v.plan.state.owner {
			return nil
		}
		if err := verify(); err != nil {
			return err
		}
		input, relative, e, err := v.plan.custodyInputMode(f, planned, maximum, v.modePolicy)
		if err != nil {
			return err
		}
		receipt, found, err := target.LookupCustody(ctx, input)
		if found {
			progress.Last = receipt
		}
		if err != nil {
			return err
		}
		if err = verify(); err != nil {
			return err
		}
		if found {
			if !custodyReceiptMatches(input, receipt) {
				return assetsInvalid()
			}
			progress.Existing++
			if receipt.State == "committed" {
				return nil
			}
			continuation, ok := target.(AssetsCustodyContinuation)
			if !ok || receipt.State != "admitted" {
				return ErrAssetsCustodyPending
			}
			allow, err := continuation.ContinueCustody(ctx, input, receipt)
			if err != nil {
				return err
			}
			if !allow {
				return ErrAssetsCustodyPending
			}
			// Only an explicit live continuation changes this prior receipt
			// from an observed existing item to a submitted copy in this call.
			progress.Existing--
		}
		held, err := v.openOriginal(relative, e)
		if err != nil {
			return err
		}
		defer held.Close()
		if err = hashCustodyFD(ctx, held.file, e.Bytes, e.SHA256); err != nil {
			return err
		}
		if held.verify() != nil {
			return assetsInvalid()
		}
		if err = verify(); err != nil {
			return err
		}
		receipt, err = target.ImportCustody(ctx, input, held.file)
		progress.Last = receipt
		progress.Submitted++
		// A returned real/unknown result always survives late source drift/errors.
		if (err == nil || receipt.RequestID != "") && !custodyReceiptMatches(input, receipt) {
			err = errors.Join(err, assetsInvalid())
		}
		if err == nil && receipt.State != "committed" {
			err = ErrAssetsCustodyPending
		}
		if held.verify() != nil {
			err = errors.Join(err, assetsInvalid())
		}
		err = errors.Join(err, verify())
		return err
	})
	if err != nil {
		return progress, err
	}
	return progress, verify()
}
func custodyReceiptMatches(r AssetsCustodyInput, receipt AssetsCustodyReceipt) bool {
	if receipt.RequestID != r.RequestID || receipt.AssetID != r.AssetID {
		return false
	}
	switch receipt.State {
	case "admitted", "prepared", "committed", "rolled_back":
		return true
	}
	return false
}
func (p AssetsPlan) custodyInput(f assetsFact, planned map[string]assetsCandidate, maximum int64) (AssetsCustodyInput, string, assetsManifestEntry, error) {
	return p.custodyInputMode(f, planned, maximum, "")
}
func (p AssetsPlan) custodyInputMode(f assetsFact, planned map[string]assetsCandidate, maximum int64, modePolicy string) (AssetsCustodyInput, string, assetsManifestEntry, error) {
	var input AssetsCustodyInput
	empty := assetsManifestEntry{}
	id := f.text("id")
	candidate, ok := planned[id]
	if !ok {
		return input, "", empty, assetsInvalid()
	}
	relative, err := assetsOriginalRelative(f)
	if err != nil || relative != candidate.File {
		return input, "", empty, assetsInvalid()
	}
	entry, ok := p.state.snapshot.files[relative]
	size, sizeOK := f.Cells["byte_size"].integer()
	if !ok || !sizeOK || size <= 0 || size > maximum || entry.Bytes != size || !credentialsDigest(entry.SHA256) || assetsPathLinked(relative, p.state.snapshot.symlinks) {
		return input, "", empty, assetsInvalid()
	}
	filename, nameOK := f.Cells["original_filename"].text()
	mime, mimeOK := f.Cells["mime_type"].text()
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id || !nameOK || filename == "" || !mimeOK || mime == "" {
		return input, "", empty, assetsInvalid()
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return input, "", empty, assetsInvalid()
	}
	placement := map[string]assetsCell{}
	for _, column := range []string{"project_id", "galgame_project_id", "video_editor_project_id", "motion_compositor_project_id", "folder_id", "storage_version", "storage_key"} {
		placement[column] = f.Cells[column]
	}
	rawPlacement, err := json.Marshal(placement)
	if err != nil {
		return input, "", empty, assetsInvalid()
	}
	// This is an immutable reference to the separate complete typed-facts archive,
	// not a claim that opaque history has become current or has been delivered.
	history, err := json.Marshal(struct {
		Format, PlanSHA256 string
		Source             AssetsSourceFingerprint
		AssetRow           json.RawMessage
		OriginalModePolicy string `json:",omitempty"`
	}{"source-assets-custody-evidence-v1", p.state.summary.PlanSHA256, p.state.source, raw, modePolicy})
	if err != nil || len(history) > 16<<20 {
		return input, "", empty, assetsInvalid()
	}
	request := uuid.NewSHA1(uuid.NameSpaceURL, []byte("fpl-custody-import-v1\x00"+p.state.summary.PlanSHA256+"\x00"+p.state.owner+"\x00"+id)).String()
	input = AssetsCustodyInput{Source: p.state.source, PlanSHA256: p.state.summary.PlanSHA256, OwnerID: p.state.owner, RequestID: request, AssetID: id, Filename: filename, MIME: mime, SHA256: entry.SHA256, AssetRowSHA256: f.SHA256, ByteSize: size, MaxBytes: maximum, Disposition: "quarantined", RawAsset: raw, RawPlacement: rawPlacement, RawHistory: history}
	return input, relative, entry, nil
}
