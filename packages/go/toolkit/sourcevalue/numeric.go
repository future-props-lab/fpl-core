// Package sourcevalue preserves the pinned Python 3.13/Pydantic 2.14.4 lax
// JSON scalar conversion used by maintained source contracts. Callers choose
// explicitly declared fields; this package never walks dynamic JSON, supplies
// defaults, or changes an original request/fingerprint.
package sourcevalue

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var sourceIntegerText = regexp.MustCompile(`^[+-]?[0-9](?:[0-9]|_[0-9])*(?:\.0+)?$`)
var sourceFloatText = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// Integer converts a non-null Pydantic lax integer. JSON float tokens
// first pass through Python's binary64 JSON decoding; integer tokens do not.
func Integer(value any) (json.Number, bool) {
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

// Float is for WorkflowVideoParameters' finite binary64 float fields.
// JSON 1 becomes the typed float wire value 1.0, not an arbitrary dynamic number.
func Float(value any) (json.Number, bool) {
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
func Bool(value any) (bool, bool) {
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
