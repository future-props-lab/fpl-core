// Adapted from Visual's verified original-import implementation; Core owns this shared component.
package sourceassets

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"

	"github.com/google/uuid"
)

// SourceOriginalAssetSnapshot retains all physical/placement fields hidden by
// assets.Asset's public JSON. The exact typed Source row is retained separately.
type SourceOriginalAssetSnapshot struct {
	ID, OwnerID, OriginalFilename, DisplayName, Kind, MIMEType             string
	ByteSize, Revision                                                     int64
	StorageKey                                                             string
	StorageVersion                                                         int64
	ProjectID, GalgameProjectID, VideoProjectID, MotionProjectID, FolderID sql.NullString
	CreatedAt, UpdatedAt                                                   string
}

func SnapshotSourceOriginal(a assets.Asset) SourceOriginalAssetSnapshot {
	return SourceOriginalAssetSnapshot{a.ID, a.OwnerID, a.OriginalFilename, a.DisplayName, a.Kind, a.MIMEType, a.ByteSize, a.Revision, a.StorageKey, a.StorageVersion, a.ProjectID, a.GalgameProjectID, a.VideoProjectID, a.MotionProjectID, a.FolderID, a.CreatedAt, a.UpdatedAt}
}
func (a SourceOriginalAssetSnapshot) Asset() assets.Asset {
	return assets.Asset{ID: a.ID, OwnerID: a.OwnerID, OriginalFilename: a.OriginalFilename, DisplayName: a.DisplayName, Kind: a.Kind, MIMEType: a.MIMEType, ByteSize: a.ByteSize, Revision: a.Revision, StorageKey: a.StorageKey, StorageVersion: a.StorageVersion, ProjectID: a.ProjectID, GalgameProjectID: a.GalgameProjectID, VideoProjectID: a.VideoProjectID, MotionProjectID: a.MotionProjectID, FolderID: a.FolderID, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
}

type SourceOriginalImportOrigin struct{ ManifestSHA256, ProviderReceiptSHA256, TargetInstance string }
type SourceOriginalImportItem struct {
	// SourceRow is the complete typed Source envelope, byte-for-byte preserved.
	// Its source SHA is NOT SHA(SourceRow): only trusted VerifySource interprets
	// and verifies the provider's RowID/Cells digest and custody evidence.
	SourceRow            []byte
	SourceAssetRowSHA256 string
	SourcePlanSHA256     string `json:",omitempty"`
	Original             SourceOriginalAssetSnapshot
	Projection           SourceOriginalAssetSnapshot
	Binding              Binding
}
type SourceOriginalImport struct {
	Origin SourceOriginalImportOrigin
	Items  []SourceOriginalImportItem
}
type SourceOriginalImportChecks struct {
	CheckStaging func(context.Context, SourceOriginalImportOrigin) error
	VerifySource func(context.Context, SourceOriginalImportOrigin, SourceOriginalImportItem) error
}
type SourceOriginalImportResult struct {
	Imported, Existing int
	ReceiptIDs         []string
}

const sourceOriginalReceiptKind = "fpl-source-original-binding-v1"

type sourceOriginalReceipt struct {
	Schema int
	Kind   string
	Origin SourceOriginalImportOrigin
	Item   SourceOriginalImportItem
}

func sourceOriginalReceiptID(owner, id string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(sourceOriginalReceiptKind+"\x00"+owner+"\x00"+id)).String()
}
func sourceOriginalHashValid(s string) bool {
	return len(s) == 64 && s == strings.ToLower(s) && strings.Trim(s, "0123456789abcdef") == ""
}
func sourceOriginalOriginValid(o SourceOriginalImportOrigin) bool {
	return sourceOriginalHashValid(o.ManifestSHA256) && sourceOriginalHashValid(o.ProviderReceiptSHA256) && o.TargetInstance != "" && len(o.TargetInstance) <= 128 && utf8.ValidString(o.TargetInstance) && !strings.ContainsAny(o.TargetInstance, "\x00\r\n/\\")
}

func validateSourceOriginalItem(item SourceOriginalImportItem) error {
	b, p, original := item.Binding, item.Projection, item.Original
	if len(item.SourceRow) == 0 || len(item.SourceRow) > 1<<20 || !json.Valid(item.SourceRow) || !strings.HasPrefix(strings.TrimSpace(string(item.SourceRow)), "{") || !sourceOriginalHashValid(item.SourceAssetRowSHA256) || (item.SourcePlanSHA256 != "" && !sourceOriginalHashValid(item.SourcePlanSHA256)) ||
		b.Schema != 1 || b.Owner == "" || b.Owner != p.OwnerID || b.AssetID != p.ID || !validApplication(b.Application) || !sourceOriginalHashValid(b.SourceFingerprint) || b.Locator != "source-"+b.SourceFingerprint || !sourceOriginalHashValid(b.SHA256) ||
		p.StorageVersion != assets.ImportedStorageVersion || p.StorageKey != b.Locator || p.OriginalFilename != b.Filename || p.Kind != b.Kind || p.Kind == "" || p.MIMEType != b.MIME || p.ByteSize != b.ByteSize || p.Revision < 0 || p.CreatedAt == "" || p.UpdatedAt == "" ||
		original.ID != b.AssetID || original.OwnerID != b.Owner || original.OriginalFilename != b.Filename || original.ByteSize != b.ByteSize || original.StorageKey == "" || (original.StorageVersion != 1 && original.StorageVersion != 2) {
		return sourceOriginalConflict()
	}
	for _, v := range []sql.NullString{p.ProjectID, p.GalgameProjectID, p.VideoProjectID, p.MotionProjectID, p.FolderID, original.ProjectID, original.GalgameProjectID, original.VideoProjectID, original.MotionProjectID, original.FolderID} {
		if !v.Valid && v.String != "" {
			return sourceOriginalConflict()
		}
	}
	m := protocol.SourceOriginal{Schema: 1, AssetID: b.AssetID, ApplicationID: b.Application, Filename: b.Filename, MIME: b.MIME, ByteSize: b.ByteSize, SHA256: b.SHA256, ResourceKind: protocol.SourceOriginalKind, Mode: "historical"}
	if m.Validate(b.Application, b.AssetID, math.MaxInt64-1) != nil {
		return sourceOriginalConflict()
	}
	return nil
}
