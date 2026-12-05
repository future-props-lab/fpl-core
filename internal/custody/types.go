// Package custody preserves migrated originals and immutable source facts.
// It grants no application scope, execution authority or garbage-collection power.
package custody

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

type Disposition string

const (
	Quarantined Disposition = "quarantined"
	Historical  Disposition = "historical"
	Deferred    Disposition = "deferred"
	Unassigned  Disposition = "unassigned"
	Owned       Disposition = "owned"
)

// SourceEvidence is supplied only by a verified, account-bound source importer.
// These hashes preserve provenance; they are not browser/application credentials.
type SourceEvidence struct {
	Revision        string `json:"source_revision"`
	ManifestSHA256  string `json:"manifest_sha256"`
	IdentitySHA256  string `json:"identity_sha256"`
	AssetsSHA256    string `json:"assets_sha256"`
	AssetRowSHA256  string `json:"asset_row_sha256"`
	PlacementSHA256 string `json:"placement_sha256"`
	HistorySHA256   string `json:"history_sha256"`
}

// ImportRequest is an internal maintenance input, never an ordinary upload DTO.
// Placement/history are retained as bytes; this component interprets no document.
type ImportRequest struct {
	Owner, RequestID, AssetID, Filename, MIME, SHA256 string
	ByteSize, MaxBytes                                int64
	Disposition                                       Disposition
	Source                                            SourceEvidence
	RawPlacement                                      []byte
	RawHistory                                        []byte
}
type Blob struct {
	Owner, SHA256 string
	ByteSize      int64
}
type Alias struct {
	Owner, ID, Filename, MIME string
	Blob                      Blob
	Disposition               Disposition
	Source                    SourceEvidence
	RawPlacement              []byte
	RawHistory                []byte
}

// Receipt reports durable facts only. Repeated/pending imports never get a live
// staging capability, even if their caller supplies another source descriptor.
type Receipt struct {
	Owner, RequestID, AssetID, Fingerprint, State string
	Blob                                          Blob
	MigrationHold                                 bool
}

func digest(raw []byte) string { value := sha256.Sum256(raw); return hex.EncodeToString(value[:]) }
func hashValid(s string, bytes int) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == bytes && strings.ToLower(s) == s
}
func segment(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 128 && filepath.Base(s) == s && !strings.ContainsAny(s, "/\\\x00")
}
func invalid(message string) error { return fault.New(422, "invalid_custody_import", message) }
func (r ImportRequest) freeze() (ImportRequest, string, []byte, error) {
	id, err := uuid.Parse(r.AssetID)
	if err != nil || id.String() != r.AssetID || !utf8.ValidString(r.Owner) || !segment(r.Owner) || r.RequestID == "" || len(r.RequestID) > 128 || !utf8.ValidString(r.RequestID) || strings.ContainsAny(r.RequestID, "\x00\r\n") {
		return r, "", nil, invalid("迁入账号、旧UUID或稳定请求编号无效")
	}
	if r.ByteSize <= 0 || r.MaxBytes <= 0 || r.ByteSize > r.MaxBytes || r.ByteSize >= math.MaxInt64 || !hashValid(r.SHA256, 32) {
		return r, "", nil, invalid("原件长度、明确容量或完整摘要无效")
	}
	if !utf8.ValidString(r.Filename) || utf8.RuneCountInString(r.Filename) > 255 || r.Filename == "" || filepath.Base(r.Filename) != r.Filename || strings.ContainsAny(r.Filename, "/\\\x00\r\n") || !utf8.ValidString(r.MIME) || r.MIME == "" || len(r.MIME) > 160 || strings.ContainsAny(r.MIME, "\x00\r\n") {
		return r, "", nil, invalid("原文件名或MIME事实无效")
	}
	switch r.Disposition {
	case Quarantined, Historical, Deferred, Unassigned, Owned:
	default:
		return r, "", nil, invalid("迁入隔离分类无效")
	}
	if !hashValid(r.Source.Revision, 20) {
		return r, "", nil, invalid("来源提交摘要无效")
	}
	for _, s := range []string{r.Source.ManifestSHA256, r.Source.IdentitySHA256, r.Source.AssetsSHA256, r.Source.AssetRowSHA256, r.Source.PlacementSHA256, r.Source.HistorySHA256} {
		if !hashValid(s, 32) {
			return r, "", nil, invalid("来源证据摘要无效")
		}
	}
	if len(r.RawPlacement) == 0 || len(r.RawPlacement) > 64<<10 || !json.Valid(r.RawPlacement) || len(r.RawHistory) > 16<<20 || digest(r.RawPlacement) != r.Source.PlacementSHA256 || digest(r.RawHistory) != r.Source.HistorySHA256 {
		return r, "", nil, invalid("原放置或历史字节与来源证据不符")
	}
	r.RawPlacement = append([]byte(nil), r.RawPlacement...)
	r.RawHistory = append([]byte(nil), r.RawHistory...)
	raw, err := json.Marshal(r)
	if err != nil {
		return r, "", nil, err
	}
	return r, digest(raw), raw, nil
}
func (r ImportRequest) alias() Alias {
	return Alias{Owner: r.Owner, ID: r.AssetID, Filename: r.Filename, MIME: r.MIME, Blob: Blob{r.Owner, r.SHA256, r.ByteSize}, Disposition: r.Disposition, Source: r.Source, RawPlacement: append([]byte(nil), r.RawPlacement...), RawHistory: append([]byte(nil), r.RawHistory...)}
}
func (r Receipt) String() string { return fmt.Sprintf("custody import receipt (%s)", r.State) }
