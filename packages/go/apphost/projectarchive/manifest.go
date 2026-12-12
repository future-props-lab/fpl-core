// Package projectarchive implements the public portable project ZIP envelope.
// Providers own project semantics, authorization, storage and import decisions.
package projectarchive

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

const JSONLimit int64 = 10 << 20

type Limits struct {
	Bytes int64
	Files int
}

func DefaultLimits() Limits { return Limits{Bytes: 8 << 30, Files: 10000} }

type Asset struct {
	ID    string `json:"source_id"`
	Path  string `json:"path"`
	Bytes int64  `json:"byte_size"`
	SHA   string `json:"sha256"`
}
type Manifest struct {
	Format       string          `json:"format"`
	Version      int             `json:"format_version"`
	Application  string          `json:"application_id"`
	Exported     string          `json:"exported_at"`
	Source       json.RawMessage `json:"source_project"`
	ProjectBytes int64           `json:"project_byte_size"`
	ProjectSHA   string          `json:"project_sha256"`
	Assets       []Asset         `json:"assets"`
}

func invalid(message string) error { return fault.New(422, "invalid_project_snapshot", message) }
func capacity() error              { return fault.New(413, "snapshot_too_large", "项目快照超过大小限制") }
func digest(value string) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == 32 && value == strings.ToLower(value)
}
func application(value string) bool {
	return value == "visual-workshop" || value == "galgame-workshop" || value == "video-editor"
}
func object(raw json.RawMessage) bool {
	var value map[string]json.RawMessage
	return utf8.Valid(raw) && json.Valid(raw) && json.Unmarshal(raw, &value) == nil && value != nil
}
func (m Manifest) Validate() error {
	if m.Format != "future-props-project-snapshot" || m.Version != 1 || !application(m.Application) || !utf8.ValidString(m.Exported) || utf8.RuneCountInString(m.Exported) < 1 || utf8.RuneCountInString(m.Exported) > 64 || !object(m.Source) || m.ProjectBytes < 2 || !digest(m.ProjectSHA) || m.Assets == nil {
		return invalid("manifest.json 不是受支持的项目快照清单")
	}
	ids, paths := map[string]bool{}, map[string]bool{}
	for _, a := range m.Assets {
		key := textutil.Fold(a.Path)
		if !utf8.ValidString(a.ID) || utf8.RuneCountInString(a.ID) < 1 || utf8.RuneCountInString(a.ID) > 64 || !utf8.ValidString(a.Path) || utf8.RuneCountInString(a.Path) < 1 || utf8.RuneCountInString(a.Path) > 255 || a.Bytes < 1 || !digest(a.SHA) || ids[a.ID] || paths[key] {
			return invalid("快照素材 ID、路径或摘要无效")
		}
		ids[a.ID], paths[key] = true, true
	}
	return nil
}
func DownloadName(title, app string) string {
	var out strings.Builder
	for _, r := range title {
		if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
			out.WriteRune('_')
		} else {
			out.WriteRune(r)
		}
	}
	name := strings.Trim(out.String(), " .")
	if name == "" {
		name = "project"
	}
	runes := []rune(name)
	if len(runes) > 80 {
		name = string(runes[:80])
	}
	return name + "-" + app + "-snapshot.zip"
}

// ValidMediaKind matches one portable media kind, never a substring of the list.
func ValidMediaKind(kind string) bool {
	switch kind {
	case "image", "video", "audio", "font", "document":
		return true
	default:
		return false
	}
}
