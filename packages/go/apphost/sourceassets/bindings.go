// Adapted from Visual's verified original-import implementation; Core owns this shared component.
package sourceassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	coreoriginals "github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type SourceOriginalBindings struct {
	DB                   *sql.DB
	Application, Service string
}

// VerifyImportedOriginal checks the actual committed, immutable provider
// receipt. A locator, UUID, DTO or successful source validation alone is never
// proof of a committed Visual projection.
func (s SourceOriginalBindings) VerifyImportedOriginal(ctx context.Context, origin SourceOriginalImportOrigin, p coreoriginals.Projection) error {
	if s.DB == nil || !validApplication(s.Application) || !sourceOriginalOriginValid(origin) || p.Application != s.Application || p.ProviderReceiptSHA256 != origin.ProviderReceiptSHA256 || p.ManifestSHA256 != origin.ManifestSHA256 {
		return sourceOriginalConflict()
	}
	if err := assets.Check(ctx, s.DB); err != nil {
		return err
	}
	r, err := loadSourceOriginal(ctx, s.DB, p.Owner, p.AssetID)
	if err != nil {
		return err
	}
	if r == nil || r.Item.Binding.Application != s.Application || r.Origin != origin || r.Item.SourceAssetRowSHA256 != p.SourceAssetRowSHA256 || r.Item.SourcePlanSHA256 != p.PlanSHA256 || r.Item.Binding.SourceFingerprint != p.SourceFingerprint || r.Item.Binding.SHA256 != p.ContentSHA256 || r.Item.Binding.ByteSize != p.ByteSize {
		return sourceOriginalConflict()
	}
	return nil
}

var _ SourceBindings = SourceOriginalBindings{}

func sourceOriginalConflict() error {
	return fault.New(409, "source_original_binding_conflict", "迁入原件证据、投影或回执不一致")
}
func sourceOriginalDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// loadSourceOriginal uses an application's own Assets rows and receipt namespace.
// The existing generic resultAsset row decoder performs no generation I/O.
func loadSourceOriginal(ctx context.Context, q query, owner, id string) (*sourceOriginalReceipt, error) {
	var fingerprint, assetID, body string
	err := q.QueryRowContext(ctx, `SELECT fingerprint,asset_id,result FROM asset_upload_receipts WHERE owner_user_id=? AND id=?`, owner, sourceOriginalReceiptID(owner, id)).Scan(&fingerprint, &assetID, &body)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(body) > 4<<20 || sourceOriginalDigest([]byte(body)) != fingerprint || assetID != id {
		return nil, sourceOriginalConflict()
	}
	var receipt sourceOriginalReceipt
	decoder := json.NewDecoder(bytes.NewReader([]byte(body)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&receipt); err != nil {
		return nil, sourceOriginalConflict()
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return nil, sourceOriginalConflict()
	}
	raw, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(raw, []byte(body)) || receipt.Schema != 1 || receipt.Kind != sourceOriginalReceiptKind || !sourceOriginalOriginValid(receipt.Origin) || receipt.Item.Binding.Owner != owner || receipt.Item.Binding.AssetID != id || validateSourceOriginalItem(receipt.Item) != nil {
		return nil, sourceOriginalConflict()
	}
	current, err := resultAsset(ctx, q, owner, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sourceOriginalConflict()
	}
	if err != nil {
		return nil, err
	}
	// Project ownership selectors remain frozen; only display/revision/folder
	// are mutable application organization after the original import.
	expected := receipt.Item.Projection.Asset()
	if current.Revision < expected.Revision {
		return nil, sourceOriginalConflict()
	}
	current.DisplayName, current.Revision, current.FolderID, current.UpdatedAt = expected.DisplayName, expected.Revision, expected.FolderID, expected.UpdatedAt
	if current != expected {
		return nil, sourceOriginalConflict()
	}
	return &receipt, nil
}

func (s SourceOriginalBindings) LookupSourceOriginal(ctx context.Context, owner, id string) (Binding, error) {
	if s.DB == nil || !validApplication(s.Application) {
		return Binding{}, fault.New(503, "source_original_unavailable", "迁入原件绑定库未连接")
	}
	if err := assets.Check(ctx, s.DB); err != nil {
		return Binding{}, err
	}
	r, err := loadSourceOriginal(ctx, s.DB, owner, id)
	if err != nil {
		return Binding{}, err
	}
	if r == nil {
		return Binding{}, fault.New(404, "not_found", "本应用没有该已核迁入原件")
	}
	if r.Item.Binding.Application != s.Application {
		return Binding{}, sourceOriginalConflict()
	}
	return r.Item.Binding, nil
}

func sourceOriginalWriteOne(ctx context.Context, tx *sql.Tx, statement string, args ...any) error {
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sourceOriginalConflict()
	}
	return nil
}

// ImportSourceOriginals is an explicit offline operation. DTOs/hashes authorize
// nothing: both trusted checks are required and run outside the SQL transaction.
// It copies no bytes, grants no account permission and activates no application.
func (s SourceOriginalBindings) ImportSourceOriginals(ctx context.Context, input SourceOriginalImport, checks SourceOriginalImportChecks) (SourceOriginalImportResult, error) {
	if s.DB == nil || !validApplication(s.Application) || checks.CheckStaging == nil || checks.VerifySource == nil {
		return SourceOriginalImportResult{}, fault.New(503, "source_original_verifier_missing", "离线迁入需要已核来源与暂存校验端口")
	}
	if !sourceOriginalOriginValid(input.Origin) || len(input.Items) == 0 || len(input.Items) > 512 {
		return SourceOriginalImportResult{}, sourceOriginalConflict()
	}
	var evidenceBytes int
	for _, item := range input.Items {
		if len(item.SourceRow) > 1<<20 {
			return SourceOriginalImportResult{}, sourceOriginalConflict()
		}
		evidenceBytes += len(item.SourceRow)
	}
	if evidenceBytes > 32<<20 {
		return SourceOriginalImportResult{}, sourceOriginalConflict()
	}
	if err := assets.Check(ctx, s.DB); err != nil {
		return SourceOriginalImportResult{}, err
	}
	// Freeze caller memory before asynchronous/source validation. JSON is only
	// our private transport; typed Source bytes remain byte-for-byte base64 data.
	raw, err := json.Marshal(input)
	if err != nil {
		return SourceOriginalImportResult{}, err
	}
	if len(raw) > 64<<20 {
		return SourceOriginalImportResult{}, sourceOriginalConflict()
	}
	var frozen SourceOriginalImport
	if json.Unmarshal(raw, &frozen) != nil {
		return SourceOriginalImportResult{}, sourceOriginalConflict()
	}
	if err = checks.CheckStaging(ctx, frozen.Origin); err != nil {
		return SourceOriginalImportResult{}, err
	}
	seen := map[string]bool{}
	owner, app := frozen.Items[0].Binding.Owner, frozen.Items[0].Binding.Application
	receipts := make([]sourceOriginalReceipt, 0, len(frozen.Items))
	for _, item := range frozen.Items {
		if validateSourceOriginalItem(item) != nil || item.Binding.Owner != owner || item.Binding.Application != app || app != s.Application || seen[item.Binding.AssetID] {
			return SourceOriginalImportResult{}, sourceOriginalConflict()
		}
		seen[item.Binding.AssetID] = true
		// Pass an isolated copy: trusted callbacks may inspect, never mutate the
		// pending transaction's actual candidate/typed Source evidence.
		inspect := item
		inspect.SourceRow = bytes.Clone(item.SourceRow)
		if err = checks.VerifySource(ctx, frozen.Origin, inspect); err != nil {
			return SourceOriginalImportResult{}, err
		}
		receipts = append(receipts, sourceOriginalReceipt{Schema: 1, Kind: sourceOriginalReceiptKind, Origin: frozen.Origin, Item: item})
	}
	if err = checks.CheckStaging(ctx, frozen.Origin); err != nil {
		return SourceOriginalImportResult{}, err
	}
	result := SourceOriginalImportResult{ReceiptIDs: []string{}}
	err = sqlite.Transaction(ctx, s.DB, func(tx *sql.Tx) error {
		for _, receipt := range receipts {
			b, a := receipt.Item.Binding, receipt.Item.Projection.Asset()
			body, e := json.Marshal(receipt)
			if e != nil {
				return e
			}
			id := sourceOriginalReceiptID(b.Owner, b.AssetID)
			prior, e := loadSourceOriginal(ctx, tx, b.Owner, b.AssetID)
			if e != nil {
				return e
			}
			if prior != nil {
				saved, _ := json.Marshal(prior)
				if !bytes.Equal(saved, body) {
					return sourceOriginalConflict()
				}
				result.Existing++
				result.ReceiptIDs = append(result.ReceiptIDs, id)
				continue
			}
			var exists bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM visual_assets WHERE id=?)`, b.AssetID).Scan(&exists); e != nil {
				return e
			}
			if exists {
				return sourceOriginalConflict()
			}
			if e = sourceOriginalWriteOne(ctx, tx, `INSERT INTO visual_assets(id,owner_user_id,original_filename,display_name,media_kind,mime_type,byte_size,revision,storage_key,storage_version,project_id,galgame_project_id,video_editor_project_id,motion_compositor_project_id,folder_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.OwnerID, a.OriginalFilename, a.DisplayName, a.Kind, a.MIMEType, a.ByteSize, a.Revision, a.StorageKey, a.StorageVersion, a.ProjectID, a.GalgameProjectID, a.VideoProjectID, a.MotionProjectID, a.FolderID, a.CreatedAt, a.UpdatedAt); e != nil {
				return e
			}
			if e = sourceOriginalWriteOne(ctx, tx, `INSERT INTO asset_upload_receipts(id,owner_user_id,fingerprint,asset_id,result,created_at) VALUES(?,?,?,?,?,?)`, id, b.Owner, sourceOriginalDigest(body), b.AssetID, string(body), stamp()); e != nil {
				return e
			}
			actual, e := resultAsset(ctx, tx, b.Owner, b.AssetID)
			if e != nil {
				return e
			}
			if actual != a {
				return sourceOriginalConflict()
			}
			written, e := loadSourceOriginal(ctx, tx, b.Owner, b.AssetID)
			if e != nil {
				return e
			}
			if written == nil {
				return sourceOriginalConflict()
			}
			readback, _ := json.Marshal(written)
			if !bytes.Equal(readback, body) {
				return sourceOriginalConflict()
			}
			result.Imported++
			result.ReceiptIDs = append(result.ReceiptIDs, id)
		}
		return nil
	})
	if err != nil {
		return SourceOriginalImportResult{}, err
	}
	return result, nil
}

// SourceOriginalPublication returns only the exact baseline binding derived
// from this provider's actual committed receipt and its current physical row.
func (s SourceOriginalBindings) SourceOriginalPublication(ctx context.Context, owner, id string) (coreoriginals.Projection, error) {
	if s.DB == nil || !validApplication(s.Application) {
		return coreoriginals.Projection{}, sourceOriginalConflict()
	}
	r, err := loadSourceOriginal(ctx, s.DB, owner, id)
	if err != nil {
		return coreoriginals.Projection{}, err
	}
	if r == nil || r.Item.SourcePlanSHA256 == "" || r.Item.Binding.Application != s.Application {
		return coreoriginals.Projection{}, sourceOriginalConflict()
	}
	b := r.Item.Binding
	return coreoriginals.Projection{Owner: owner, Application: b.Application, AssetID: id, ProviderReceiptSHA256: r.Origin.ProviderReceiptSHA256, PlanSHA256: r.Item.SourcePlanSHA256, ManifestSHA256: r.Origin.ManifestSHA256, SourceAssetRowSHA256: r.Item.SourceAssetRowSHA256, SourceFingerprint: b.SourceFingerprint, ContentSHA256: b.SHA256, ByteSize: b.ByteSize}, nil
}
