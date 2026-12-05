package videoprovider

import (
	"bytes"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"io"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type workflow struct {
	imagesMin, imagesMax, audioMin, audioMax, durationMin, durationMax, durationDefault, promptMax int
	resolutions                                                                                    []string
	square, prompt, required, video, temporary, subject, single, flac                              bool
	seedMin                                                                                        int64
	mode                                                                                           string
}

const motion = "wan2.2animate-v4-motion_retargeting"

func autoWorkflow(model string) (workflow, bool) {
	w := workflow{imagesMin: 1, imagesMax: 9, durationMin: 1, durationMax: 15, durationDefault: 5, promptMax: 20000, resolutions: []string{"480p", "768p"}, prompt: true, required: true, flac: true, seedMin: 1, mode: "reference"}
	switch strings.TrimPrefix(model, "minimax_h3_") {
	case "adl_int8":
		w.imagesMax = 6
		w.audioMax = 3
		w.resolutions = []string{"768p"}
		w.seedMin = 0
		w.promptMax = 15000
	case "zm_titi", "zm_titim":
		w.durationMin = 5
		w.durationMax = 25
		w.durationDefault = 10
		w.resolutions = []string{"768p"}
		w.seedMin = -1
		w.required = false
		w.promptMax = 2048
		w.video = true
		w.temporary = true
		w.subject = strings.HasSuffix(model, "titim")
		w.single = !w.subject
		if w.single {
			w.imagesMax = 1
		}
	case "zm_nono":
		w.audioMax = 3
		w.resolutions = []string{"480p", "768p", "960p"}
		w.seedMin = -1
		w.flac = false
	case "zm_u30":
		w.audioMax = 3
		w.resolutions = []string{"480p", "768p", "960p"}
		w.seedMin = 0
	case "zm_u24", "zm_u08":
		w.audioMax = 3
		w.square = true
		w.seedMin = 0
	case "image_audio_to_video_v2_15s":
		w.imagesMin = 0
		w.audioMax = 3
	case "lightx2v_v5_15s":
		w.square = true
	case "image_audio_to_video_v2":
		w.imagesMin = 0
		w.audioMax = 3
		w.durationMax = 10
		w.resolutions = []string{"480p", "768p", "1080p"}
	case "image_audio_to_video":
		w.imagesMax = 1
		w.audioMin = 1
		w.audioMax = 1
		w.resolutions = []string{"480p", "768p", "1080p"}
		w.seedMin = -1
		w.prompt = false
	case "lightx2v_v5":
		w.durationMax = 10
		w.square = true
		w.resolutions = []string{"480p", "768p", "1080p"}
	case "lightx2v_no_pic":
		w.imagesMin = 0
		w.imagesMax = 0
		w.square = true
		w.mode = "text"
	case "lightx2v":
		w.imagesMin = 2
		w.imagesMax = 2
		w.square = true
		w.mode = "frames"
	case motion:
		w.imagesMax = 1
		w.resolutions = []string{"464x832", "832x464"}
		w.prompt = false
		w.video = true
		w.single = true
	default:
		return workflow{}, false
	}
	if model != motion && !strings.HasPrefix(model, "minimax_h3_") {
		return workflow{}, false
	}
	return w, true
}

// decodeObject rejects duplicate keys and trailing data, retaining exact numbers.
func decodeObject(raw []byte, limit int) (map[string]any, error) {
	if len(raw) > limit {
		return nil, fault("json_limit", false, false)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		if depth > 32 {
			return nil, fault("json_depth", false, false)
		}
		t, e := d.Token()
		if e != nil {
			return nil, e
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return t, nil
		}
		switch delim {
		case '{':
			m := map[string]any{}
			for d.More() {
				k, e := d.Token()
				if e != nil {
					return nil, e
				}
				s, ok := k.(string)
				if !ok {
					return nil, fault("json_key", false, false)
				}
				if _, exists := m[s]; exists {
					return nil, fault("json_duplicate", false, false)
				}
				v, e := read(depth + 1)
				if e != nil {
					return nil, e
				}
				m[s] = v
			}
			_, e = d.Token()
			return m, e
		case '[':
			a := []any{}
			for d.More() {
				v, e := read(depth + 1)
				if e != nil {
					return nil, e
				}
				a = append(a, v)
			}
			_, e = d.Token()
			return a, e
		}
		return nil, fault("json_shape", false, false)
	}
	v, e := read(0)
	if e != nil {
		return nil, fault("invalid_json", false, false)
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, fault("invalid_json", false, false)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fault("invalid_json", false, false)
	}
	return m, nil
}
func number(v any, min, max int64, integer bool) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	r, ok := boundedNumber(n)
	return ok && (!integer || r.IsInt()) && r.Cmp(new(big.Rat).SetInt64(min)) >= 0 && r.Cmp(new(big.Rat).SetInt64(max)) <= 0
}
func numeric(v any, min, max string) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	r, ok := boundedNumber(n)
	lo, _ := new(big.Rat).SetString(min)
	hi, _ := new(big.Rat).SetString(max)
	return ok && r.Cmp(lo) >= 0 && r.Cmp(hi) <= 0
}

// Prevent short exponent inputs such as 1e999999999 from expanding an enormous
// integer inside math/big. No supported provider numeric range needs this.
func boundedNumber(n json.Number) (*big.Rat, bool) {
	s := string(n)
	if len(s) > 128 {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exponent, e := strconv.Atoi(s[i+1:])
		if e != nil || exponent < -64 || exponent > 64 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(s)
}
func str(m map[string]any, k, def string) (string, bool) {
	v := m[k]
	if v == nil {
		return def, true
	}
	s, ok := v.(string)
	return s, ok
}
func params(m map[string]any) (map[string]any, bool) {
	if m["workflow_parameters"] == nil {
		return map[string]any{}, true
	}
	v, ok := m["workflow_parameters"].(map[string]any)
	return v, ok
}

var subjectPattern = regexp.MustCompile(`^[A-Za-z0-9 '\-]+$`)
var subjectLetter = regexp.MustCompile(`[A-Za-z]`)

// Prepare accepts the original video request shape. Application-specific canvas
// fields are retained in the snapshot but never sent to the provider.
func Prepare(kind, model string, raw json.RawMessage, defaults Defaults) (Prepared, error) {
	m, e := decodeObject(raw, 1<<20)
	if e != nil {
		return Prepared{}, e
	}
	if !providerresult.NormalizeGenerationNumbers(m, true) {
		return Prepared{}, fault("invalid_workflow_input", false, false)
	}
	return prepareWorkflow(kind, model, m, defaults)
}

// prepareWorkflow is the Source's post-DTO workflow layer. Kept separate so
// independent leaf vectors do not pretend to exercise Pydantic's input stage.
func prepareWorkflow(kind, model string, m map[string]any, defaults Defaults) (Prepared, error) {
	bad := func() (Prepared, error) { return Prepared{}, fault("invalid_workflow_input", false, false) }
	_, durationExplicit := m["duration"]
	// The original request model ignores extra fields. Do not freeze arbitrary
	// metadata (or caller-supplied credential aliases) into this no-key snapshot.
	allowedFields := map[string]bool{}
	for _, k := range []string{"kind", "model_id", "prompt", "mode", "duration", "resolution", "ratio", "watermark", "generate_audio", "first_frame_asset_id", "last_frame_asset_id", "reference_asset_ids", "audio_asset_ids", "video_asset_ids", "workflow_parameters", "canvas_node_id", "expected_canvas_revision"} {
		allowedFields[k] = true
	}
	for k := range m {
		if !allowedFields[k] {
			delete(m, k)
		}
	}
	if m["kind"] != nil && m["kind"] != "video" {
		return bad()
	}
	if (m["canvas_node_id"] == nil) != (m["expected_canvas_revision"] == nil) {
		return bad()
	}
	if m["canvas_node_id"] != nil {
		node, ok := m["canvas_node_id"].(string)
		if !ok || len(node) == 0 || utf8.RuneCountInString(node) > 64 || !validPreparedRevision(m["expected_canvas_revision"]) {
			return bad()
		}
	}
	p := Prepared{kind: kind, model: model, payload: m, clientID: defaults.ClientID}
	prompt, ok := str(m, "prompt", "")
	if !ok || utf8.RuneCountInString(prompt) > 20000 {
		return bad()
	}
	prompt = strings.TrimSpace(prompt)
	m["prompt"] = prompt
	mode, ok := str(m, "mode", "text")
	if !ok || !slices.Contains([]string{"text", "frames", "reference"}, mode) {
		return bad()
	}
	m["mode"] = mode
	seen := map[string]bool{}
	counts := map[string]int{}
	add := func(id, kind, role string) bool {
		if id == "" || len(id) > 1024 || seen[id] {
			return false
		}
		seen[id] = true
		p.slots = append(p.slots, ReferenceSlot{id, kind, role})
		counts[kind]++
		return true
	}
	for _, f := range []string{"first_frame_asset_id", "last_frame_asset_id"} {
		s, ok := str(m, f, "")
		if !ok {
			return bad()
		}
		if s != "" && !add(s, "image", strings.TrimSuffix(f, "_asset_id")) {
			return bad()
		}
	}
	for _, f := range []struct{ field, kind string }{{"reference_asset_ids", "image"}, {"audio_asset_ids", "audio"}, {"video_asset_ids", "video"}} {
		if m[f.field] == nil {
			continue
		}
		a, ok := m[f.field].([]any)
		if !ok || len(a) > 30 {
			return bad()
		}
		for _, v := range a {
			s, ok := v.(string)
			if !ok || !add(s, f.kind, "") {
				return bad()
			}
		}
	}
	first, _ := str(m, "first_frame_asset_id", "")
	last, _ := str(m, "last_frame_asset_id", "")
	if mode == "text" && (prompt == "" || len(p.slots) > 0) || mode == "frames" && (first == "" || len(p.slots) != counts["image"] || counts["image"] > 2) || mode == "reference" && (first != "" || last != "") {
		return bad()
	}
	if mode == "reference" && len(p.slots) == 0 && m["canvas_node_id"] == nil {
		return bad()
	}
	if m["duration"] == nil {
		if durationExplicit {
			return bad()
		}
		m["duration"] = json.Number("5")
	}
	if !number(m["duration"], -1, 30, true) {
		return bad()
	}
	ps, ok := params(m)
	if !ok {
		return bad()
	}
	for k := range ps {
		if !contains(k, "width", "height", "seed", "megapixels", "upscale_factor", "video_subject_to_replace") {
			return bad()
		}
	}
	if kind == AutoDL {
		w, ok := autoWorkflow(model)
		if !ok {
			return bad()
		}
		if mode != w.mode && !(w.imagesMin == 0 && w.audioMax > 0 && (mode == "text" || mode == "reference")) {
			return bad()
		}
		if w.prompt {
			if w.required && prompt == "" || utf8.RuneCountInString(prompt) > w.promptMax {
				return bad()
			}
		} else {
			if prompt != "" {
				return bad()
			}
			delete(m, "prompt")
		}
		if model == motion {
			delete(m, "duration")
			delete(m, "ratio")
		} else {
			if !durationExplicit {
				m["duration"] = json.Number(fmtInt(int64(w.durationDefault)))
			}
			if !number(m["duration"], int64(w.durationMin), int64(w.durationMax), true) {
				return bad()
			}
			r, ok := str(m, "ratio", "9:16")
			if !ok {
				return bad()
			}
			if r == "" {
				r = "9:16"
			}
			m["ratio"] = r
		}
		resolution, ok := str(m, "resolution", "768p")
		if model == motion && m["resolution"] == nil {
			resolution = "464x832"
		}
		if !ok {
			return bad()
		}
		if resolution == "" {
			resolution = "768p"
		}
		m["resolution"] = resolution
		if !slices.Contains(w.resolutions, resolution) {
			return bad()
		}
		if model != motion {
			r := m["ratio"]
			if r != "9:16" && r != "16:9" && !(r == "1:1" && w.square) || resolution == "960p" && r != "9:16" {
				return bad()
			}
		}
		video := 0
		if w.video {
			video = 1
		}
		if counts["image"] < w.imagesMin || counts["image"] > w.imagesMax || counts["audio"] < w.audioMin || counts["audio"] > w.audioMax || counts["video"] != video || w.mode == "frames" && (first == "" || last == "") {
			return bad()
		}
		for _, k := range []string{"watermark", "generate_audio"} {
			if m[k] != nil {
				return bad()
			}
			delete(m, k)
		}
		clean := map[string]any{}
		for k, v := range ps {
			if v == nil {
				continue
			}
			if k == "seed" && w.seedMin >= 0 {
				clean[k] = v
			} else if k == "video_subject_to_replace" && w.subject {
				s, ok := v.(string)
				if !ok {
					return bad()
				}
				if strings.TrimSpace(s) != "" {
					targets := strings.Split(s, ",")
					for i, t := range targets {
						t = strings.TrimSpace(t)
						if !subjectPattern.MatchString(t) || !subjectLetter.MatchString(t) {
							return bad()
						}
						targets[i] = t
					}
					clean[k] = strings.Join(targets, ", ")
				}
			} else {
				return bad()
			}
		}
		if w.seedMin >= 0 {
			v := clean["seed"]
			if v == nil {
				if defaults.Seed == nil {
					return Prepared{}, fault("seed_required", false, false)
				}
				v = json.Number(fmtUint(*defaults.Seed))
			}
			if !number(v, w.seedMin, 999999999999999, true) {
				return bad()
			}
			clean["seed"] = v
		}
		m["workflow_parameters"] = clean
	} else if kind == Zealman {
		if model != U17 && model != U06 || prompt == "" || utf8.RuneCountInString(prompt) > 6000 || mode == "frames" || !number(m["duration"], 4, 15, true) || counts["image"] > 9 || counts["audio"] > 3 || counts["video"] > 1 || model == U06 && counts["video"] > 0 || counts["audio"] > 0 && counts["image"]+counts["video"] == 0 {
			return bad()
		}
		if !strings.HasPrefix(defaults.ClientID, "fpl-") || len(defaults.ClientID) < 5 || len(defaults.ClientID) > 128 || strings.ContainsAny(defaults.ClientID, "\r\n") {
			return Prepared{}, fault("client_id_required", false, false)
		}
		for _, k := range []string{"resolution", "watermark", "generate_audio"} {
			if m[k] != nil {
				return bad()
			}
			delete(m, k)
		}
		if model == U06 {
			if m["ratio"] != nil {
				return bad()
			}
			delete(m, "ratio")
		} else {
			r, ok := str(m, "ratio", "16:9")
			if !ok {
				return bad()
			}
			if r == "" {
				r = "16:9"
			}
			if _, ok := ratios[r]; !ok {
				return bad()
			}
			m["ratio"] = r
		}
		allowed := map[string]bool{"width": true, "height": true, "seed": true, "megapixels": true, "upscale_factor": true, "video_subject_to_replace": true}
		clean := map[string]any{}
		for k, v := range ps {
			if !allowed[k] {
				return bad()
			}
			if v == nil {
				continue
			}
			if model == U17 && (k == "megapixels" || k == "upscale_factor") || model == U06 && (k == "width" || k == "height" || k == "seed") {
				clean[k] = v
			} else {
				return bad()
			}
		}
		if model == U17 {
			if clean["megapixels"] == nil {
				clean["megapixels"] = json.Number("0.9")
			}
			if clean["upscale_factor"] == nil {
				clean["upscale_factor"] = json.Number("1.5")
			}
			if !numeric(clean["megapixels"], "0.1", "2") || !numeric(clean["upscale_factor"], "1", "2") {
				return bad()
			}
		} else {
			for k, v := range map[string]string{"width": "1344", "height": "768"} {
				if clean[k] == nil {
					clean[k] = json.Number(v)
				}
				if !number(clean[k], 256, 2048, true) {
					return bad()
				}
				r, _ := new(big.Rat).SetString(string(clean[k].(json.Number)))
				if new(big.Int).Mod(r.Num(), big.NewInt(32)).Sign() != 0 {
					return bad()
				}
			}
			if clean["seed"] == nil {
				if defaults.Seed == nil {
					return Prepared{}, fault("seed_required", false, false)
				}
				clean["seed"] = json.Number(fmtUint(*defaults.Seed))
			}
			if !number(clean["seed"], 0, 1<<50, true) {
				return bad()
			}
		}
		m["workflow_parameters"] = clean
	} else {
		return Prepared{}, fault("unsupported_protocol", false, false)
	}
	return p, nil
}

var ratios = map[string]string{"16:9": "16:9 (Widescreen)", "9:16": "9:16 (Portrait Widescreen)", "4:3": "4:3 (Standard)", "3:4": "3:4 (Portrait Standard)", "1:1": "1:1 (Square)"}

func fmtInt(v int64) string   { return strconv.FormatInt(v, 10) }
func fmtUint(v uint64) string { return strconv.FormatUint(v, 10) }

func validPreparedRevision(v any) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	// New DTO snapshots store canonical integer tokens. Legacy decimal/exponent
	// snapshots retain their former exact-rational validation, not float rounding.
	if strings.ContainsAny(n.String(), ".eE") {
		return number(n, 0, 1<<62, true)
	}
	normalized, ok := providerresult.SourceInteger(n)
	return ok && !strings.HasPrefix(normalized.String(), "-")
}
