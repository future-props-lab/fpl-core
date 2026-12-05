package sourceimport

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/pelletier/go-toml/v2"
)

// SettingsSnapshot is a private, verified offline capability. Unknown TOML
// fields are archived, not interpreted as commands, grants or runtime settings.
type SettingsSnapshot struct{ state *settingsState }
type settingsState struct {
	mu                sync.RWMutex
	raw, typed        []byte
	root              string
	source            CredentialsFingerprint
	urls              map[string]json.RawMessage
	projectionErr     bool
	sections, unknown int
}
type SettingsSummary struct {
	Sections        int                    `json:"section_count"`
	UnknownSections int                    `json:"unknown_section_count"`
	Source          CredentialsFingerprint `json:"source"`
}

func (SettingsSnapshot) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private source settings>") }
func (SettingsSnapshot) MarshalJSON() ([]byte, error) { return nil, settingsInvalid() }
func settingsInvalid() error {
	return fmt.Errorf("来源公共设置或维护归档不可核对；未激活旧服务")
}
func (s SettingsSnapshot) Fingerprint() CredentialsFingerprint {
	if s.state == nil {
		return CredentialsFingerprint{}
	}
	s.state.mu.RLock()
	defer s.state.mu.RUnlock()
	return s.state.source
}
func (s SettingsSnapshot) Summary() SettingsSummary {
	if s.state == nil {
		return SettingsSummary{}
	}
	s.state.mu.RLock()
	defer s.state.mu.RUnlock()
	return SettingsSummary{s.state.sections, s.state.unknown, s.state.source}
}
func (s SettingsSnapshot) Close() error {
	if s.state == nil {
		return nil
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	clear(s.state.raw)
	clear(s.state.typed)
	s.state.raw = nil
	s.state.typed = nil
	s.state.urls = nil
	return nil
}
func (s SettingsSnapshot) PublicValues() (map[string]json.RawMessage, error) {
	if s.state == nil {
		return nil, settingsInvalid()
	}
	s.state.mu.RLock()
	defer s.state.mu.RUnlock()
	if len(s.state.raw) == 0 || s.state.projectionErr {
		return nil, settingsInvalid()
	}
	out := map[string]json.RawMessage{}
	for k, v := range s.state.urls {
		out[k] = append(json.RawMessage(nil), v...)
	}
	return out, nil
}

type settingsTypedNode struct {
	Kind  string          `json:"kind"`
	Value json.RawMessage `json:"value"`
}

func settingsTyped(v any) (settingsTypedNode, error) {
	kind := ""
	var value any
	switch x := v.(type) {
	case map[string]any:
		kind = "table"
		out := map[string]settingsTypedNode{}
		for k, v := range x {
			n, e := settingsTyped(v)
			if e != nil {
				return settingsTypedNode{}, e
			}
			out[k] = n
		}
		value = out
	case []any:
		kind = "array"
		out := make([]settingsTypedNode, 0, len(x))
		for _, v := range x {
			n, e := settingsTyped(v)
			if e != nil {
				return settingsTypedNode{}, e
			}
			out = append(out, n)
		}
		value = out
	case string:
		kind = "string"
		value = x
	case bool:
		kind = "boolean"
		value = x
	case int64:
		kind = "integer"
		value = json.Number(strconv.FormatInt(x, 10))
	case float64:
		kind = "float64-bits"
		value = fmt.Sprintf("%016x", math.Float64bits(x))
	default:
		if v == nil {
			return settingsTypedNode{}, settingsInvalid()
		}
		kind = reflect.TypeOf(v).String()
		switch kind {
		case "time.Time", "toml.LocalDate", "toml.LocalTime", "toml.LocalDateTime":
			value = v
		default:
			return settingsTypedNode{}, settingsInvalid()
		}
	}
	raw, err := jsonio.Bytes(value)
	if err != nil {
		return settingsTypedNode{}, settingsInvalid()
	}
	return settingsTypedNode{kind, raw}, nil
}

// ReadSettings reads only approved manifest/config bytes through the existing
// rooted held descriptors. No source key is exported and no target is written.
func ReadSettings(ctx context.Context, r CredentialsRequest) (SettingsSnapshot, error) {
	if r.SourceRevision != CredentialsSourceRevision {
		return SettingsSnapshot{}, settingsInvalid()
	}
	root, err := filepath.Abs(r.SnapshotRoot)
	if err != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	path, err := filepath.Abs(r.Config.Path)
	if err != nil || path != filepath.Join(root, credentialsConfigPath) {
		return SettingsSnapshot{}, settingsInvalid()
	}
	m, err := credentialsOpen(r.Manifest, 64<<20)
	if err != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	defer m.file.Close()
	manifest, err := m.read(ctx, r.Manifest)
	if err != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	defer clear(manifest)
	if credentialsManifest(manifest, r.Config) != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	f, err := credentialsOpen(r.Config, 4<<20)
	if err != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	defer f.file.Close()
	if f.version.Mode&0077 != 0 {
		return SettingsSnapshot{}, settingsInvalid()
	}
	raw, err := f.read(ctx, r.Config)
	if err != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	defer clear(raw)
	if !utf8.Valid(raw) {
		return SettingsSnapshot{}, settingsInvalid()
	}
	var doc map[string]any
	if toml.Unmarshal(raw, &doc) != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	tree, err := settingsTyped(doc)
	if err != nil {
		return SettingsSnapshot{}, err
	}
	typed, err := jsonio.Bytes(tree)
	if err != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	urls := map[string]json.RawMessage{}
	badProjection := false
	if section, exists := doc["integrations"]; exists {
		fields, ok := section.(map[string]any)
		if !ok {
			badProjection = true
		} else {
			for src, dst := range map[string]string{"temp_media_upload_url": "temporary_upload_url", "autodl_temp_media_upload_url": "autodl_temporary_upload_url"} {
				if v, present := fields[src]; present {
					if text, ok := v.(string); ok {
						urls[dst], _ = json.Marshal(text)
					} else {
						badProjection = true
					}
				}
			}
		}
	}
	unknown := 0
	for k := range doc {
		if _, ok := credentialsFields[k]; !ok {
			unknown++
		}
	}
	if err = ctx.Err(); err != nil {
		return SettingsSnapshot{}, err
	}
	if m.verify() != nil || f.verify() != nil {
		return SettingsSnapshot{}, settingsInvalid()
	}
	return SettingsSnapshot{state: &settingsState{raw: append([]byte(nil), raw...), typed: typed, root: root, source: CredentialsFingerprint{r.SourceRevision, r.Manifest.SHA256, r.Config.SHA256, r.Config.Bytes}, urls: urls, projectionErr: badProjection, sections: len(doc), unknown: unknown}}, nil
}
