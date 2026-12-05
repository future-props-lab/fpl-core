package sourceimport

import (
	"encoding/base64"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"
)

const assetsDBRelative = ".runtime/independent-services/targets/assets/service.db"
const assetsIdentityRelative = ".runtime/independent-services/targets/identity/service.db"
const assetsRootRelative = ".runtime/independent-services/targets/assets/"

// Limits reject overlarge input; no row or file list is silently truncated.
const assetsMaxRows = 500000
const assetsMaxCells = 2000000
const assetsMaxCellBytes = 16 << 20
const assetsMaxRowBytes = 32 << 20
const assetsMaxTotalCellBytes = 256 << 20
const assetsMaxManifestBytes = 64 << 20
const assetsMaxDatabaseBytes = 2 << 30

type AssetsFileEvidence = CredentialsFileEvidence
type AssetsReadRequest struct {
	SnapshotRoot               string
	Manifest, Identity, Assets AssetsFileEvidence
	SourceRevision             string
	TempDir                    string
}
type AssetsSourceFingerprint struct {
	Revision       string `json:"source_revision"`
	ManifestSHA256 string `json:"manifest_sha256"`
	IdentitySHA256 string `json:"identity_sha256"`
	AssetsSHA256   string `json:"assets_sha256"`
}

// Values encode SQLite types without converting integers through float64 or
// losing invalid UTF-8 TEXT / BLOB bytes. Real values retain IEEE-754 bits.
type assetsCell struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (c assetsCell) text() (string, bool) {
	if c.Type != "text" {
		return "", false
	}
	v, e := base64.StdEncoding.DecodeString(c.Value)
	return string(v), e == nil && utf8.Valid(v)
}
func (c assetsCell) integer() (int64, bool) {
	if c.Type != "integer" {
		return 0, false
	}
	v, e := strconv.ParseInt(c.Value, 10, 64)
	return v, e == nil
}

type assetsFact struct {
	RowID  *int64                `json:"rowid,omitempty"`
	Table  string                `json:"table"`
	Cells  map[string]assetsCell `json:"cells"`
	SHA256 string                `json:"sha256"`
}

func (r assetsFact) text(name string) string { v, _ := r.Cells[name].text(); return v }

type assetsTable struct {
	DDL     string
	Columns []string
	Known   bool
	Rows    []assetsFact
}
type assetsManifestEntry struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
}
type assetsSnapshotState struct {
	source                                AssetsSourceFingerprint
	accounts                              map[string]bool
	tables                                map[string]assetsTable
	files                                 map[string]assetsManifestEntry
	symlinks                              map[string]string
	rows, unknownTables, unknownOwnerRows int
}
type AssetsSnapshot struct{ state *assetsSnapshotState }

func (AssetsSnapshot) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private frozen Assets metadata snapshot")
}
func (AssetsSnapshot) String() string               { return "private frozen Assets metadata snapshot" }
func (AssetsSnapshot) GoString() string             { return "private frozen Assets metadata snapshot" }
func (AssetsSnapshot) MarshalJSON() ([]byte, error) { return nil, assetsInvalid() }
func (AssetsSnapshot) MarshalText() ([]byte, error) { return nil, assetsInvalid() }

type AssetsSnapshotSummary struct {
	Source                                                       AssetsSourceFingerprint `json:"source"`
	Tables, Rows, Accounts, UnknownTables, UnclassifiedOwnerRows int
}

func (s AssetsSnapshot) Summary() AssetsSnapshotSummary {
	if s.state == nil {
		return AssetsSnapshotSummary{}
	}
	v := s.state
	return AssetsSnapshotSummary{v.source, len(v.tables), v.rows, len(v.accounts), v.unknownTables, v.unknownOwnerRows}
}
func assetsInvalid() error {
	return fmt.Errorf("冻结 Assets 元数据、归属或批准文件证据无效；未生成迁入计划")
}
