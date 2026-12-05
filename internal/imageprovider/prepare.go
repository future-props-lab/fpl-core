// Package imageprovider implements the pinned native Ark Seedream image
// protocol. It owns no task queue, resources, credential store or execution gate.
package imageprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const Kind = "volcengine_image"
const SeedreamModel = "doubao-seedream-4-5-251128"
const DefaultBaseURL = "https://ark.cn-beijing.volces.com/api/v3"
const MaxReferenceBytes int64 = 45 << 20

var sizes = []string{"2048x2048", "2560x1440", "1440x2560", "2304x1728", "1728x2304"}

type Fault struct {
	Code                 string
	Attempted, Uncertain bool
}

func (e *Fault) Error() string { return "image provider: " + e.Code }
func failure(code string, attempted bool) error {
	return &Fault{Code: code, Attempted: attempted, Uncertain: attempted}
}

type ReferenceSlot struct {
	ID string `json:"id"`
}
type Prepared struct {
	model, prompt, size string
	references          []ReferenceSlot
}

func (Prepared) Format(s fmt.State, _ rune)    { fmt.Fprint(s, "imageprovider.Prepared(private)") }
func (Prepared) MarshalJSON() ([]byte, error)  { return nil, failure("private_prepared", false) }
func (p Prepared) References() []ReferenceSlot { return append([]ReferenceSlot(nil), p.references...) }
func Sizes() []string                          { return append([]string(nil), sizes...) }

type snapshot struct {
	Version    int             `json:"version"`
	Model      string          `json:"model"`
	Prompt     string          `json:"prompt"`
	Size       string          `json:"size"`
	References []ReferenceSlot `json:"references"`
}

func (p Prepared) Snapshot() ([]byte, error) {
	if p.model != SeedreamModel {
		return nil, failure("invalid_prepared", false)
	}
	return json.Marshal(snapshot{1, p.model, p.prompt, p.size, p.References()})
}
func RestorePrepared(raw json.RawMessage) (Prepared, error) {
	if len(raw) > 1<<20 {
		return Prepared{}, failure("snapshot_limit", false)
	}
	m, e := providerresult.ReadObject(context.Background(), bytes.NewReader(raw), nil)
	if e != nil || len(m) != 5 {
		return Prepared{}, failure("invalid_snapshot", false)
	}
	var saved snapshot
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&saved) != nil || saved.Version != 1 {
		return Prepared{}, failure("invalid_snapshot", false)
	}
	ids := []string{}
	for _, slot := range saved.References {
		ids = append(ids, slot.ID)
	}
	payload, _ := json.Marshal(map[string]any{"prompt": saved.Prompt, "size": saved.Size, "reference_asset_ids": ids})
	p, e := Prepare(saved.Model, payload)
	if e != nil || p.prompt != saved.Prompt || p.size != saved.Size {
		return Prepared{}, failure("invalid_snapshot", false)
	}
	return p, nil
}
func Prepare(model string, raw json.RawMessage) (Prepared, error) {
	if model != SeedreamModel {
		return Prepared{}, failure("unsupported_model", false)
	}
	if len(raw) > 1<<20 {
		return Prepared{}, failure("input_limit", false)
	}
	m, e := providerresult.ReadObject(context.Background(), bytes.NewReader(raw), nil)
	if e != nil {
		return Prepared{}, failure("invalid_input", false)
	}
	if value, ok := m["kind"]; ok && value != "image" {
		return Prepared{}, failure("invalid_kind", false)
	}
	if value, ok := m["model_id"]; ok {
		if _, ok = value.(string); !ok {
			return Prepared{}, failure("invalid_model_id", false)
		}
	}
	prompt, ok := m["prompt"].(string)
	if !ok || !utf8.ValidString(prompt) || utf8.RuneCountInString(prompt) < 1 || utf8.RuneCountInString(prompt) > 6000 {
		return Prepared{}, failure("invalid_prompt", false)
	}
	prompt = strings.TrimFunc(prompt, func(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f })
	if prompt == "" || utf8.RuneCountInString(prompt) > 2000 {
		return Prepared{}, failure("invalid_prompt", false)
	}
	size := "1024x1024"
	if v, ok := m["size"]; ok {
		size, ok = v.(string)
		if !ok {
			return Prepared{}, failure("unsupported_size", false)
		}
	}
	accepted := false
	for _, s := range sizes {
		if size == s {
			accepted = true
		}
	}
	if !accepted {
		return Prepared{}, failure("unsupported_size", false)
	}
	if m["seed"] != nil {
		return Prepared{}, failure("unsupported_seed", false)
	}
	node, revision := m["canvas_node_id"], m["expected_canvas_revision"]
	if (node == nil) != (revision == nil) {
		return Prepared{}, failure("invalid_canvas_binding", false)
	}
	if node != nil {
		n, ok := node.(string)
		if !ok || utf8.RuneCountInString(n) < 1 || utf8.RuneCountInString(n) > 64 || !nonnegativeInteger(revision) {
			return Prepared{}, failure("invalid_canvas_binding", false)
		}
	}
	p := Prepared{model: model, prompt: prompt, size: size}
	seen := map[string]bool{}
	if v, exists := m["reference_asset_ids"]; exists {
		list, ok := v.([]any)
		if !ok || len(list) > 14 {
			return Prepared{}, failure("invalid_references", false)
		}
		for _, item := range list {
			id, ok := item.(string)
			if !ok || !validID(id) || seen[id] {
				return Prepared{}, failure("invalid_references", false)
			}
			seen[id] = true
			p.references = append(p.references, ReferenceSlot{id})
		}
	}
	if v := m["reference_asset_id"]; v != nil {
		id, ok := v.(string)
		if !ok {
			return Prepared{}, failure("invalid_references", false)
		}
		if id != "" && !seen[id] {
			if !validID(id) {
				return Prepared{}, failure("invalid_references", false)
			}
			p.references = append(p.references, ReferenceSlot{id})
		}
	}
	if len(p.references) > 14 {
		return Prepared{}, failure("too_many_references", false)
	}
	return p, nil
}
func validID(id string) bool {
	return id != "" && len(id) <= 1024 && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}
func nonnegativeInteger(v any) bool {
	var raw string
	switch x := v.(type) {
	case json.Number:
		raw = x.String()
	case string:
		raw = strings.TrimSpace(x)
	case bool:
		return true
	default:
		return false
	}
	if len(raw) > 128 || !regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$`).MatchString(raw) {
		return false
	}
	if i := strings.IndexAny(raw, "eE"); i >= 0 {
		power, e := strconv.ParseInt(raw[i+1:], 10, 64)
		if e != nil || power > 64 || power < -64 {
			return false
		}
	}
	n, ok := new(big.Rat).SetString(raw)
	return ok && n.IsInt() && n.Sign() >= 0
}
