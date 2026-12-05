package providerresult

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sourcevalue"
	"math/big"
	"strconv"
)

// SourceInteger and SourceFloat retain the existing protocol helper API.
// Shared scalar mechanics live in Kit; generation field rules remain here.
func SourceInteger(value any) (json.Number, bool) { return sourcevalue.Integer(value) }
func SourceFloat(value any) (json.Number, bool)   { return sourcevalue.Float(value) }
func sourceBool(value any) (bool, bool)           { return sourcevalue.Bool(value) }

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
