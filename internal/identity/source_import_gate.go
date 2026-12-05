package identity

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func sourceImportReceiptInvalid() error {
	return fault.New(409, "source_import_invalid", "身份迁入回执无法核对；完整账号发布证明缺失")
}

// SourceImportDigests reads and validates identity-only import receipts. An
// empty result means no identity snapshot receipt is recorded, not that other
// storage is complete. Any receipt still requires the full-account import gate;
// this method never manufactures a marker or an account completion proof.
func (s *Store) SourceImportDigests(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT source_sha256,CASE WHEN length(receipt)<=65536 THEN receipt ELSE NULL END FROM identity_go_snapshot_imports ORDER BY source_sha256`)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, sourceImportReceiptInvalid()
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var digest, raw string
		if rows.Scan(&digest, &raw) != nil || len(result) >= 10000 {
			return nil, sourceImportReceiptInvalid()
		}
		decoded, err := hex.DecodeString(digest)
		if err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != digest {
			return nil, sourceImportReceiptInvalid()
		}
		var receipt SourceImportReceipt
		if sourceImportReceiptJSON([]byte(raw), &receipt) != nil || receipt.Schema != 1 || receipt.SourceSHA != digest || len(receipt.Tables) != len(sourceIdentityTables) || receipt.Tables["users"] < 1 {
			return nil, sourceImportReceiptInvalid()
		}
		for _, table := range sourceIdentityTables {
			count, ok := receipt.Tables[table]
			if !ok || count < 0 {
				return nil, sourceImportReceiptInvalid()
			}
		}
		result = append(result, digest)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if rows.Err() != nil {
		return nil, sourceImportReceiptInvalid()
	}
	return result, nil
}
func sourceImportReceiptJSON(raw []byte, out *SourceImportReceipt) error {
	if len(raw) == 0 || len(raw) > 65536 || !utf8.Valid(raw) {
		return sourceImportReceiptInvalid()
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if sourceImportReceiptUnique(d, 0) != nil {
		return sourceImportReceiptInvalid()
	}
	if _, err := d.Token(); err != io.EOF {
		return sourceImportReceiptInvalid()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 3 {
		return sourceImportReceiptInvalid()
	}
	for _, name := range []string{"schema_version", "source_sha256", "tables"} {
		if len(fields[name]) == 0 {
			return sourceImportReceiptInvalid()
		}
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return sourceImportReceiptInvalid()
	}
	return nil
}
func sourceImportReceiptUnique(d *json.Decoder, depth int) error {
	if depth > 3 {
		return sourceImportReceiptInvalid()
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return sourceImportReceiptInvalid()
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if delim != '{' {
		return sourceImportReceiptInvalid()
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok || seen[name] {
			return sourceImportReceiptInvalid()
		}
		seen[name] = true
		if err := sourceImportReceiptUnique(d, depth+1); err != nil {
			return err
		}
	}
	if _, err = d.Token(); err != nil {
		return sourceImportReceiptInvalid()
	}
	return nil
}
