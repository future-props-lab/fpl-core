package migrationassets

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/google/uuid"
)

// This narrow 17-column adapter mirrors assetsScanFacts' exact typed-cell hash.
// Its source helper is private; tests compare a real Source reader/Run envelope.
// It is not another all-table source reader. Unknown facts stay in the archive.
type metadataCell struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (c *metadataCell) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 || fields["type"] == nil || fields["value"] == nil || bytes.Equal(bytes.TrimSpace(fields["type"]), []byte("null")) || bytes.Equal(bytes.TrimSpace(fields["value"]), []byte("null")) {
		return ErrMetadata
	}
	type plain metadataCell
	var decoded plain
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&decoded) != nil {
		return ErrMetadata
	}
	*c = metadataCell(decoded)
	return nil
}

type metadataRow struct {
	RowID  *int64                  `json:"rowid,omitempty"`
	Table  string                  `json:"table"`
	Cells  map[string]metadataCell `json:"cells"`
	SHA256 string                  `json:"sha256"`
}
type metadataHistory struct {
	Format, PlanSHA256 string
	Source             sourceimport.AssetsSourceFingerprint
	AssetRow           json.RawMessage
	OriginalModePolicy string `json:",omitempty"`
}

var metadataColumns = []string{"id", "owner_user_id", "project_id", "galgame_project_id", "video_editor_project_id", "motion_compositor_project_id", "folder_id", "original_filename", "display_name", "storage_key", "storage_version", "media_kind", "mime_type", "byte_size", "revision", "created_at", "updated_at"}
var metadataPlacement = []string{"project_id", "galgame_project_id", "video_editor_project_id", "motion_compositor_project_id", "folder_id", "storage_version", "storage_key"}

func metadataSHA(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func metadataUUID(s string) bool { u, e := uuid.Parse(s); return e == nil && u.String() == s }

// Source Assets uses safe path segments for owner/project/folder, not UUID
// coercion. InspectAlias independently enforces custody's owner length <=128.
func metadataSegment(s string) bool {
	return len(s) <= 4096 && utf8.ValidString(s) && s != "" && s != "." && s != ".." && path.Clean(s) == s && !strings.ContainsAny(s, "/\\\x00")
}
func metadataOwner(s string) bool { return len(s) <= 128 && metadataSegment(s) }
func (c metadataCell) text() (string, error) {
	if c.Type != "text" {
		return "", ErrMetadata
	}
	b, e := base64.StdEncoding.Strict().DecodeString(c.Value)
	if e != nil || !utf8.Valid(b) || base64.StdEncoding.EncodeToString(b) != c.Value {
		return "", ErrMetadata
	}
	return string(b), nil
}
func (c metadataCell) integer() (int64, error) {
	if c.Type != "integer" {
		return 0, ErrMetadata
	}
	n, e := strconv.ParseInt(c.Value, 10, 64)
	if e != nil || strconv.FormatInt(n, 10) != c.Value {
		return 0, ErrMetadata
	}
	return n, nil
}
func (c metadataCell) nullable() (sql.NullString, error) {
	if c.Type == "null" && c.Value == "" {
		return sql.NullString{}, nil
	}
	s, e := c.text()
	if e != nil || !metadataSegment(s) {
		return sql.NullString{}, ErrMetadata
	}
	return sql.NullString{String: s, Valid: true}, nil
}

func metadataAlias(alias custody.Alias, owner, id string) (assets.Asset, []byte, MetadataEvidence, error) {
	fail := func() (assets.Asset, []byte, MetadataEvidence, error) {
		return assets.Asset{}, nil, MetadataEvidence{}, ErrMetadata
	}
	if alias.Owner != owner || alias.ID != id || alias.Blob.Owner != owner || alias.Source.Revision != sourceimport.AssetsSourceRevision || alias.Blob.ByteSize <= 0 || alias.Blob.ByteSize >= math.MaxInt64 || !metadataSHA(alias.Blob.SHA256) {
		return fail()
	}
	for _, v := range []string{alias.Source.ManifestSHA256, alias.Source.IdentitySHA256, alias.Source.AssetsSHA256, alias.Source.AssetRowSHA256, alias.Source.HistorySHA256, alias.Source.PlacementSHA256} {
		if !metadataSHA(v) {
			return fail()
		}
	}
	if digest(alias.RawHistory) != alias.Source.HistorySHA256 || digest(alias.RawPlacement) != alias.Source.PlacementSHA256 {
		return fail()
	}
	var history metadataHistory
	if metadataDecode(alias.RawHistory, 16<<20, &history) != nil || history.Format != "source-assets-custody-evidence-v1" || !metadataSHA(history.PlanSHA256) || history.Source != (sourceimport.AssetsSourceFingerprint{Revision: alias.Source.Revision, ManifestSHA256: alias.Source.ManifestSHA256, IdentitySHA256: alias.Source.IdentitySHA256, AssetsSHA256: alias.Source.AssetsSHA256}) {
		return fail()
	}
	if history.OriginalModePolicy != "" && history.OriginalModePolicy != sourceimport.AssetsOriginalModeStripWriteBitsV1 {
		return fail()
	}
	var row metadataRow
	if metadataDecode(history.AssetRow, 1<<20, &row) != nil || row.Table != "visual_assets" || row.RowID == nil || len(row.Cells) != len(metadataColumns) || row.SHA256 != alias.Source.AssetRowSHA256 {
		return fail()
	}
	for _, column := range metadataColumns {
		if _, ok := row.Cells[column]; !ok {
			return fail()
		}
	}
	// Important: Source hashes capitalized RowID/Cells only. The lower-case
	// envelope Table/SHA256 and its whitespace are not the source row digest.
	canonical, err := json.Marshal(struct {
		RowID *int64
		Cells map[string]metadataCell
	}{row.RowID, row.Cells})
	if err != nil || digest(canonical) != row.SHA256 {
		return fail()
	}
	var placement map[string]metadataCell
	if metadataDecode(alias.RawPlacement, 64<<10, &placement) != nil || len(placement) != len(metadataPlacement) {
		return fail()
	}
	for _, column := range metadataPlacement {
		v, ok := placement[column]
		if !ok || v != row.Cells[column] {
			return fail()
		}
	}
	a := assets.Asset{}
	for column, into := range map[string]*string{"id": &a.ID, "owner_user_id": &a.OwnerID, "original_filename": &a.OriginalFilename, "display_name": &a.DisplayName, "storage_key": &a.StorageKey, "media_kind": &a.Kind, "mime_type": &a.MIMEType, "created_at": &a.CreatedAt, "updated_at": &a.UpdatedAt} {
		*into, err = row.Cells[column].text()
		if err != nil {
			return fail()
		}
	}
	for column, into := range map[string]*int64{"storage_version": &a.StorageVersion, "byte_size": &a.ByteSize, "revision": &a.Revision} {
		*into, err = row.Cells[column].integer()
		if err != nil {
			return fail()
		}
	}
	for column, into := range map[string]*sql.NullString{"project_id": &a.ProjectID, "galgame_project_id": &a.GalgameProjectID, "video_editor_project_id": &a.VideoProjectID, "motion_compositor_project_id": &a.MotionProjectID, "folder_id": &a.FolderID} {
		*into, err = row.Cells[column].nullable()
		if err != nil {
			return fail()
		}
	}
	scopes := 0
	for _, v := range []sql.NullString{a.ProjectID, a.GalgameProjectID, a.VideoProjectID, a.MotionProjectID} {
		if v.Valid {
			scopes++
		}
	}
	if scopes > 1 || a.StorageVersion != 2 || a.ID != id || !metadataUUID(a.ID) || a.OwnerID != owner || !metadataOwner(a.OwnerID) || !metadataSegment(a.StorageKey) || a.OriginalFilename != alias.Filename || a.MIMEType != alias.MIME || a.ByteSize != alias.Blob.ByteSize || a.Revision < 0 || a.Kind == "" || a.CreatedAt == "" || a.UpdatedAt == "" {
		return fail()
	}
	// Custody.freeze already validates filename and MIME syntax and binds them to
	// the confirmed blob. Preserve their exact original strings; do not infer or
	// normalize media type from extensions and never claim to re-read blob bytes.
	raw, err := json.Marshal(alias)
	if err != nil {
		return fail()
	}
	evidence := MetadataEvidence{Source: alias.Source, SourceFingerprint: digest(raw), PlanSHA256: history.PlanSHA256, ContentSHA256: alias.Blob.SHA256, OriginalModePolicy: history.OriginalModePolicy, ByteSize: alias.Blob.ByteSize}
	return a, bytes.Clone(history.AssetRow), evidence, nil
}
func metadataDecode(raw []byte, limit int, out any) error {
	if len(raw) == 0 || len(raw) > limit || !utf8.Valid(raw) {
		return ErrMetadata
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if metadataUnique(d, 0) != nil {
		return ErrMetadata
	}
	if _, e := d.Token(); e != io.EOF {
		return ErrMetadata
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return ErrMetadata
	}
	return nil
}
func metadataUnique(d *json.Decoder, depth int) error {
	if depth > 12 {
		return ErrMetadata
	}
	token, e := d.Token()
	if e != nil || token == nil {
		return ErrMetadata
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if delim != '{' {
		return ErrMetadata
	}
	seen := map[string]bool{}
	for d.More() {
		token, e := d.Token()
		key, ok := token.(string)
		if e != nil || !ok || seen[strings.ToLower(key)] {
			return ErrMetadata
		}
		seen[strings.ToLower(key)] = true
		if metadataUnique(d, depth+1) != nil {
			return ErrMetadata
		}
	}
	end, e := d.Token()
	if e != nil || end != json.Delim('}') {
		return ErrMetadata
	}
	return nil
}
