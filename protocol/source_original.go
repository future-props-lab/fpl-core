package protocol

import (
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

const SourceOriginalKind = "source-imported-original"

// SourceOriginal is a verified historical original, not a current project grant.
// It deliberately excludes owner mappings, custody paths and private receipts.
type SourceOriginal struct {
	Schema           int    `json:"schema"`
	AssetID          string `json:"asset_id"`
	ApplicationID    string `json:"application_id"`
	Filename         string `json:"filename"`
	MIME             string `json:"mime_type"`
	ByteSize         int64  `json:"byte_size"`
	SHA256           string `json:"sha256"`
	ResourceKind     string `json:"resource_kind"`
	ResourceRevision int64  `json:"resource_revision"`
	Mode             string `json:"mode"`
}

func (m SourceOriginal) Validate(application, asset string, maxBytes int64) error {
	id, err := uuid.Parse(asset)
	sha, shaErr := hex.DecodeString(m.SHA256)
	if m.Schema != 1 || err != nil || id.String() != asset || m.AssetID != asset || m.ApplicationID != application || application == "" ||
		m.ResourceKind != SourceOriginalKind || m.ResourceRevision != 0 || m.Mode != "historical" ||
		m.Filename == "" || !utf8.ValidString(m.Filename) || len(m.Filename) > 1024 || strings.ContainsAny(m.Filename, "\x00\r\n/\\") ||
		m.MIME == "" || !utf8.ValidString(m.MIME) || len(m.MIME) > 255 || strings.ContainsAny(m.MIME, "\x00\r\n") ||
		shaErr != nil || len(sha) != 32 || strings.ToLower(m.SHA256) != m.SHA256 ||
		maxBytes <= 0 || m.ByteSize <= 0 || m.ByteSize >= math.MaxInt64 || m.ByteSize > maxBytes {
		return fmt.Errorf("迁入原件元信息或读取限额无效")
	}
	return nil
}
