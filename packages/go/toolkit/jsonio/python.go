package jsonio

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// PythonJSONCompact matches Python sorted JSON with compact separators.
// Existing request IDs must still identify their old receipts after changing language.
func PythonJSONCompact(value any) ([]byte, error) { return pythonJSON(value, false, false) }

// PythonJSON preserves the default comma-space and colon-space separators used by operation receipts.
func PythonJSON(value any) ([]byte, error) { return pythonJSON(value, true, false) }

// PythonJSONASCII preserves Python's default ASCII escaping, used by preview cache versions.
func PythonJSONASCII(value any) ([]byte, error) { return pythonJSON(value, true, true) }

// PythonJSONASCIICompact preserves signed retention payloads.
func PythonJSONASCIICompact(value any) ([]byte, error) { return pythonJSON(value, false, true) }
func pythonJSON(value any, spaced, ascii bool) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var tree any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&tree); err != nil {
		return nil, err
	}
	var out strings.Builder
	var write func(any) error
	quote := func(s string) {
		out.WriteByte('"')
		for _, r := range s {
			switch r {
			case '"':
				out.WriteString(`\"`)
			case '\\':
				out.WriteString(`\\`)
			case '\b':
				out.WriteString(`\b`)
			case '\f':
				out.WriteString(`\f`)
			case '\n':
				out.WriteString(`\n`)
			case '\r':
				out.WriteString(`\r`)
			case '\t':
				out.WriteString(`\t`)
			default:
				if ascii && r > 127 {
					if r <= 0xffff {
						fmt.Fprintf(&out, `\u%04x`, r)
					} else {
						high, low := utf16.EncodeRune(r)
						fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
					}
					continue
				}
				if r < 32 {
					fmt.Fprintf(&out, `\u%04x`, r)
				} else {
					out.WriteRune(r)
				}
			}
		}
		out.WriteByte('"')
	}
	write = func(v any) error {
		switch x := v.(type) {
		case nil:
			out.WriteString("null")
		case bool:
			if x {
				out.WriteString("true")
			} else {
				out.WriteString("false")
			}
		case string:
			quote(x)
		case json.Number:
			s := string(x)
			if strings.ContainsAny(s, ".eE") {
				f, err := x.Float64()
				if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
					return fmt.Errorf("non-finite JSON number")
				}
				format := byte('f')
				abs := math.Abs(f)
				if abs != 0 && (abs < 1e-4 || abs >= 1e16) {
					format = 'e'
				}
				s = strconv.FormatFloat(f, format, -1, 64)
				if !strings.ContainsAny(s, ".eE") {
					s += ".0"
				}
			}
			out.WriteString(s)
		case []any:
			out.WriteByte('[')
			for i, item := range x {
				if i > 0 {
					out.WriteByte(',')
					if spaced {
						out.WriteByte(' ')
					}
				}
				if err := write(item); err != nil {
					return err
				}
			}
			out.WriteByte(']')
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			out.WriteByte('{')
			for i, k := range keys {
				if i > 0 {
					out.WriteByte(',')
					if spaced {
						out.WriteByte(' ')
					}
				}
				quote(k)
				out.WriteByte(':')
				if spaced {
					out.WriteByte(' ')
				}
				if err := write(x[k]); err != nil {
					return err
				}
			}
			out.WriteByte('}')
		default:
			return fmt.Errorf("unsupported canonical JSON type")
		}
		return nil
	}
	if err := write(tree); err != nil {
		return nil, err
	}
	return []byte(out.String()), nil
}
func PythonFingerprint(value any) (string, error) {
	data, err := PythonJSONCompact(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
