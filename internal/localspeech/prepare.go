// Package localspeech owns only the standalone local speech protocol and its
// process/filesystem boundary. Accounts, catalogs, tasks and activation stay in
// Core's owning driver. Nothing here installs dependencies or downloads models.
package localspeech

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sourcevalue"
)

const QwenSmall = "qwen3-tts-0.6b-base"
const QwenLarge = "qwen3-tts-1.7b-base"
const Zonos = "zonos3-mini"

type Reference struct {
	ID       string `json:"id"`
	MIMEType string `json:"mime_type"`
}
type Prepared struct {
	kind, model string
	reference   Reference
	payload     []byte
}

func (Prepared) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private prepared local speech>") }
func (Prepared) MarshalJSON() ([]byte, error) { return nil, problem("private_speech_request") }
func (p Prepared) Model() string              { return p.model }
func (p Prepared) Kind() string               { return p.kind }
func (p Prepared) Reference() Reference       { return p.reference }

type preparedSnapshot struct {
	Version   int             `json:"version"`
	Kind      string          `json:"kind"`
	Model     string          `json:"model"`
	Reference Reference       `json:"reference"`
	Payload   json.RawMessage `json:"payload"`
}

func (p Prepared) Snapshot() ([]byte, error) {
	if !validModel(p.kind, p.model) || len(p.payload) == 0 {
		return nil, problem("invalid_speech_request")
	}
	return json.Marshal(preparedSnapshot{1, p.kind, p.model, p.reference, p.payload})
}
func problem(code string) error {
	return fault.New(409, code, "本地语音运行或原件尚未获得完整确认")
}
func validModel(kind, model string) bool {
	return kind == "local_qwen_tts" && (model == QwenSmall || model == QwenLarge) || kind == "local_zonos_tts" && model == Zonos
}
func object(raw []byte) (map[string]any, error) {
	if len(raw) > 64<<10 || !utf8.Valid(raw) {
		return nil, problem("invalid_speech_parameters")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil || m == nil || d.Decode(new(any)) != io.EOF {
		return nil, problem("invalid_speech_parameters")
	}
	return m, nil
}
func text(value any, min, max int, nonempty bool) (string, bool) {
	s, ok := value.(string)
	return s, ok && utf8.ValidString(s) && utf8.RuneCountInString(s) >= min && utf8.RuneCountInString(s) <= max && (!nonempty || strings.TrimSpace(s) != "")
}
func member(s string, values ...string) bool {
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}

// Prepare copies and normalizes only the Source-declared fields. The original
// Task request and its fingerprint remain owned by the caller and unchanged.
// Reference ownership has already been checked by the caller; this boundary
// enforces Source's exactly-one audio reference shape, never guesses its owner.
func Prepare(kind, model, prompt string, parameters json.RawMessage, references []Reference) (Prepared, error) {
	if !validModel(kind, model) || len(references) != 1 || references[0].ID == "" || !utf8.ValidString(references[0].ID) || strings.SplitN(references[0].MIMEType, "/", 2)[0] != "audio" {
		return Prepared{}, problem("invalid_speech_reference_or_model")
	}
	if _, ok := text(prompt, 1, 2000, true); !ok {
		return Prepared{}, problem("invalid_speech_text")
	}
	if len(parameters) == 0 {
		parameters = json.RawMessage(`{}`)
	}
	m, e := object(parameters)
	if e != nil {
		return Prepared{}, e
	}
	for k := range m {
		if !member(k, "language", "reference_text") && !(model == Zonos && member(k, "clone_mode", "emotion", "emotion_strength", "seed")) {
			return Prepared{}, problem("unsupported_speech_parameter")
		}
	}
	m["text"] = prompt
	if _, ok := m["language"]; !ok {
		m["language"] = "Chinese"
	}
	language, ok := m["language"].(string)
	if !ok {
		return Prepared{}, problem("invalid_speech_language")
	}
	if model != Zonos {
		if !member(language, "Chinese", "English", "Japanese", "Korean", "German", "French", "Russian", "Portuguese", "Spanish", "Italian") {
			return Prepared{}, problem("invalid_speech_language")
		}
		if _, ok = text(m["reference_text"], 1, 2000, true); !ok {
			return Prepared{}, problem("invalid_reference_text")
		}
	} else {
		if !member(language, "Chinese", "English", "Japanese") {
			return Prepared{}, problem("invalid_speech_language")
		}
		for k, v := range map[string]any{"reference_text": "", "clone_mode": "embedding", "emotion": "neutral", "emotion_strength": json.Number("0.5"), "seed": json.Number("42")} {
			if _, exists := m[k]; !exists {
				m[k] = v
			}
		}
		if _, ok = text(m["reference_text"], 0, 2000, false); !ok {
			return Prepared{}, problem("invalid_reference_text")
		}
		mode, mok := m["clone_mode"].(string)
		emotion, eok := m["emotion"].(string)
		if !mok || !member(mode, "embedding", "reference") || !eok || !member(emotion, "neutral", "happy", "angry", "sad", "serene", "scared", "confused") {
			return Prepared{}, problem("invalid_speech_controls")
		}
		seed, ok := sourcevalue.Integer(m["seed"])
		if !ok {
			return Prepared{}, problem("invalid_speech_seed")
		}
		n, e := strconv.ParseUint(seed.String(), 10, 32)
		if e != nil {
			return Prepared{}, problem("invalid_speech_seed")
		}
		m["seed"] = json.Number(strconv.FormatUint(n, 10))
		strength, ok := sourcevalue.Float(m["emotion_strength"])
		if !ok {
			return Prepared{}, problem("invalid_speech_strength")
		}
		f, e := strconv.ParseFloat(strength.String(), 64)
		if e != nil || f < 0 || f > 1 {
			return Prepared{}, problem("invalid_speech_strength")
		}
		m["emotion_strength"] = strength
	}
	raw, e := json.Marshal(m)
	if e != nil {
		return Prepared{}, problem("invalid_speech_parameters")
	}
	return Prepared{kind, model, references[0], raw}, nil
}

// RestorePrepared verifies a versioned canonical snapshot, not the original
// dynamic request. No process, installation or model invocation occurs here.
func RestorePrepared(raw []byte) (Prepared, error) {
	if len(raw) > 64<<10 {
		return Prepared{}, problem("invalid_speech_snapshot")
	}
	var v preparedSnapshot
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF || v.Version != 1 {
		return Prepared{}, problem("invalid_speech_snapshot")
	}
	m, e := object(v.Payload)
	if e != nil {
		return Prepared{}, e
	}
	prompt, ok := m["text"].(string)
	if !ok {
		return Prepared{}, problem("invalid_speech_snapshot")
	}
	delete(m, "text")
	params, _ := json.Marshal(m)
	p, e := Prepare(v.Kind, v.Model, prompt, params, []Reference{v.Reference})
	if e != nil || !bytes.Equal(p.payload, v.Payload) {
		return Prepared{}, problem("invalid_speech_snapshot")
	}
	return p, nil
}
