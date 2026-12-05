package providerresult

import (
	"encoding/json"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// These conversions belong only to the explicitly typed generation DTO fields.
// They emulate the pinned Python 3.13 / Pydantic 2.14.4 entry before workflow
// validation. They must never be applied recursively to arbitrary JSON or task
// request identity. The caller owns a newly decoded preparation map.
var sourceIntegerText = regexp.MustCompile(`^[+-]?[0-9](?:[0-9]|_[0-9])*(?:\.0+)?$`)
var sourceFloatText = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// SourceInteger converts a non-null Pydantic lax integer. JSON float tokens
// first pass through Python's binary64 JSON decoding; integer tokens do not.
func SourceInteger(value any) (json.Number, bool) {
	switch v := value.(type) {
	case bool:
		if v {
			return "1", true
		}
		return "0", true
	case json.Number:
		s := v.String()
		if strings.ContainsAny(s, ".eE") {
			f, err := strconv.ParseFloat(s, 64)
			// pydantic-core float-to-int has exclusive signed 64-bit endpoints.
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f <= -0x1p63 || f >= 0x1p63 {
				return "", false
			}
			return json.Number(strconv.FormatInt(int64(f), 10)), true
		}
		return integerDigits(s)
	case string:
		s := strings.TrimSpace(v)
		if !sourceIntegerText.MatchString(s) {
			return "", false
		}
		if i := strings.IndexByte(s, '.'); i >= 0 {
			s = s[:i]
		}
		return integerDigits(strings.ReplaceAll(s, "_", ""))
	default:
		return "", false
	}
}
func integerDigits(s string) (json.Number, bool) {
	negative := strings.HasPrefix(s, "-")
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	if s == "" {
		return "", false
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0", true
	}
	// Python's normal JSON/int conversion has a 4,300 decimal digit budget.
	if len(s) > 4300 {
		return "", false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	if negative {
		s = "-" + s
	}
	return json.Number(s), true
}

// SourceFloat is for WorkflowVideoParameters' finite binary64 float fields.
// JSON 1 becomes the typed float wire value 1.0, not an arbitrary dynamic number.
func SourceFloat(value any) (json.Number, bool) {
	var s string
	switch v := value.(type) {
	case bool:
		if v {
			s = "1"
		} else {
			s = "0"
		}
	case json.Number:
		s = v.String()
	case string:
		s = strings.TrimSpace(v)
		// The pinned Rust parser removes individual interior underscores before
		// parsing, including beside a sign/decimal/exponent, but rejects doubles.
		if strings.HasPrefix(s, "_") || strings.HasSuffix(s, "_") || strings.Contains(s, "__") {
			return "", false
		}
		s = strings.ReplaceAll(s, "_", "")
	default:
		return "", false
	}
	if !sourceFloatText.MatchString(s) {
		return "", false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return "", false
	}
	// Python repr uses exponent notation outside [1e-4,1e16), and retains
	// .0 on integral floats. JSON remains a Number, never a float64 map value.
	format := byte('f')
	if a := math.Abs(f); a != 0 && (a < 1e-4 || a >= 1e16) {
		format = 'g'
	}
	text := strconv.FormatFloat(f, format, -1, 64)
	if !strings.ContainsAny(text, ".e") {
		text += ".0"
	}
	return json.Number(text), true
}
func sourceBool(value any) (bool, bool) {
	switch v := value.(type) {
	case bool:
		return v, true
	case string:
		switch strings.ToLower(v) {
		case "1", "true", "t", "yes", "y", "on":
			return true, true
		case "0", "false", "f", "no", "n", "off":
			return false, true
		}
	case json.Number:
		f, e := strconv.ParseFloat(v.String(), 64)
		if e == nil {
			if f == 1 {
				return true, true
			}
			if f == 0 {
				return false, true
			}
		}
	}
	return false, false
}
func inIntegerRange(n json.Number, min int64, max *int64, multiple int64) bool {
	i, ok := new(big.Int).SetString(n.String(), 10)
	if !ok || i.Cmp(big.NewInt(min)) < 0 {
		return false
	}
	if max != nil && i.Cmp(big.NewInt(*max)) > 0 {
		return false
	}
	return multiple == 0 || new(big.Int).Mod(i, big.NewInt(multiple)).Sign() == 0
}

// NormalizeGenerationNumbers changes only declared, present, non-null numeric
// and boolean fields in an isolated image/video preparation object. It neither
// supplies defaults nor changes unknown/dynamic fields or caller request bytes.
func NormalizeGenerationNumbers(m map[string]any, video bool) bool {
	integer := func(object map[string]any, key string, min int64, max *int64, multiple int64) bool {
		v, exists := object[key]
		if !exists || v == nil {
			return true
		}
		n, ok := SourceInteger(v)
		if !ok || !inIntegerRange(n, min, max, multiple) {
			return false
		}
		object[key] = n
		return true
	}
	if !integer(m, "expected_canvas_revision", 0, nil, 0) {
		return false
	}
	if !video {
		return integer(m, "seed", 0, nil, 0)
	}
	thirty := int64(30)
	if !integer(m, "duration", -1, &thirty, 0) {
		return false
	}
	for _, key := range []string{"watermark", "generate_audio"} {
		if v := m[key]; v != nil {
			b, ok := sourceBool(v)
			if !ok {
				return false
			}
			m[key] = b
		}
	}
	raw, exists := m["workflow_parameters"]
	if !exists || raw == nil {
		return true
	}
	p, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	limit := int64(2048)
	seedLimit := int64(1 << 50)
	if !integer(p, "width", 256, &limit, 32) || !integer(p, "height", 256, &limit, 32) || !integer(p, "seed", 0, &seedLimit, 0) {
		return false
	}
	for _, field := range []struct {
		key string
		min float64
	}{{"megapixels", 0.1}, {"upscale_factor", 1}} {
		if v := p[field.key]; v != nil {
			n, ok := SourceFloat(v)
			if !ok {
				return false
			}
			f, _ := strconv.ParseFloat(n.String(), 64)
			if f < field.min || f > 2 {
				return false
			}
			p[field.key] = n
		}
	}
	return true
}
