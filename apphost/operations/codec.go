package operations

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
)

// Compression is used inside the bounded session cache and for reading legacy
// durable results. Durable completion markers never include the result body.
const compressedKey = "__fpl_receipt_gzip_v1__"
const MaxResultBytes = 64 << 20

type compressedResult struct {
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
	Data   []byte `json:"data"`
}

// EncodeResult accepts application JSON, including exact historical formatting.
// Compression is used only when it saves at least 20 percent including base64.
func EncodeResult(raw []byte) ([]byte, error) {
	if len(raw) > MaxResultBytes || !json.Valid(raw) {
		return nil, fmt.Errorf("invalid or oversized operation result")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) == nil {
		if _, exists := fields[compressedKey]; exists {
			return nil, fmt.Errorf("reserved operation result field")
		}
	}
	if len(raw) < 4096 {
		return raw, nil
	}
	var buf bytes.Buffer
	writer, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err = writer.Write(raw); err != nil {
		return nil, err
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	encoded, err := json.Marshal(map[string]compressedResult{compressedKey: {len(raw), hex.EncodeToString(sum[:]), buf.Bytes()}})
	if err != nil {
		return nil, err
	}
	if len(encoded)*5 >= len(raw)*4 {
		return raw, nil
	}
	return encoded, nil
}

// DecodeResult supports legacy plain JSON and the versioned storage envelope.
// Length, hash and bounded inflation protect historical/imported records too.
func DecodeResult(raw []byte) ([]byte, error) {
	if len(raw) > MaxResultBytes || !json.Valid(raw) {
		return nil, fmt.Errorf("invalid or oversized stored operation result")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw, nil
	}
	value, exists := fields[compressedKey]
	if !exists {
		return raw, nil
	}
	if len(fields) != 1 {
		return nil, fmt.Errorf("invalid compressed operation result")
	}
	var envelope compressedResult
	d := json.NewDecoder(bytes.NewReader(value))
	d.DisallowUnknownFields()
	if d.Decode(&envelope) != nil || envelope.Bytes < 1 || envelope.Bytes > MaxResultBytes || len(envelope.SHA256) != 64 {
		return nil, fmt.Errorf("invalid compressed operation result")
	}
	reader, err := gzip.NewReader(bytes.NewReader(envelope.Data))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	decoded, err := io.ReadAll(io.LimitReader(reader, int64(envelope.Bytes)+1))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(decoded)
	if len(decoded) != envelope.Bytes || hex.EncodeToString(sum[:]) != envelope.SHA256 || !json.Valid(decoded) {
		return nil, fmt.Errorf("compressed operation result integrity failure")
	}
	var nested map[string]json.RawMessage
	if json.Unmarshal(decoded, &nested) == nil {
		if _, exists := nested[compressedKey]; exists {
			return nil, fmt.Errorf("nested operation result envelope")
		}
	}
	return decoded, nil
}
