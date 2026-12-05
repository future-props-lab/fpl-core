package bridges

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Dashboard struct {
	Description  string   `json:"description"`
	Category     string   `json:"category"`
	Capabilities []string `json:"capabilities"`
	PackageName  string   `json:"package_name"`
	Version      string   `json:"version"`
	URL          string   `json:"url"`
	Icon         string   `json:"icon"`
	IconURL      string   `json:"icon_url"`
}
type Registration struct {
	ID        string                       `json:"id"`
	Name      string                       `json:"name"`
	Tools     []map[string]json.RawMessage `json:"tools"`
	Dashboard *Dashboard                   `json:"dashboard"`
}

var applicationID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,79}$`)

func Scope(bridge, application string) string { return "b-" + bridge + "-" + application }
func validLocalURL(raw string) bool {
	if raw == "" {
		return true
	}
	if strings.ContainsAny(raw, "\\") || strings.IndexFunc(raw, func(r rune) bool { return r <= 32 }) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && slices.Contains([]string{"127.0.0.1", "localhost", "::1"}, u.Hostname()) && u.User == nil && u.Port() != "0"
}
func Normalize(rows []Registration, boundApplication string) (map[string]Registration, error) {
	invalid := func() (map[string]Registration, error) {
		return nil, fault.New(422, "validation", "应用目录无效、重复或超出数量限制")
	}
	if len(rows) > 200 {
		return invalid()
	}
	out := map[string]Registration{}
	for _, row := range rows {
		if !applicationID.MatchString(row.ID) || len(out) >= 200 || utf8.RuneCountInString(row.Name) < 1 || utf8.RuneCountInString(row.Name) > 160 || len(row.Tools) > 100 || (boundApplication != "" && row.ID != boundApplication) {
			return invalid()
		}
		if _, exists := out[row.ID]; exists {
			return invalid()
		}
		if row.Tools == nil {
			row.Tools = []map[string]json.RawMessage{}
		}
		if d := row.Dashboard; d != nil {
			if d.Category == "" {
				d.Category = "development"
			}
			if d.Icon == "" {
				d.Icon = "app"
			}
			if d.Capabilities == nil {
				d.Capabilities = []string{}
			}
			if !slices.Contains([]string{"visual", "knowledge", "media", "development"}, d.Category) || !slices.Contains([]string{"app", "image", "notebook", "film", "code", "audio", "presentation", "table"}, d.Icon) || utf8.RuneCountInString(d.Description) > 500 || len(d.Capabilities) > 12 || utf8.RuneCountInString(d.PackageName) > 180 || utf8.RuneCountInString(d.Version) > 80 || utf8.RuneCountInString(d.URL) > 2048 || utf8.RuneCountInString(d.IconURL) > 2048 || !validLocalURL(d.URL) || !validLocalURL(d.IconURL) {
				return invalid()
			}
			labels := []string{}
			for _, label := range d.Capabilities {
				if strings.TrimSpace(label) == "" || utf8.RuneCountInString(label) > 40 {
					return invalid()
				}
				if !slices.Contains(labels, label) {
					labels = append(labels, label)
				}
			}
			d.Capabilities = labels
		}
		out[row.ID] = row
	}
	return out, nil
}

type Entry struct {
	Dashboard
	Name string `json:"name"`
}
type SavedCatalog map[string]map[string]Entry

func ReadCatalog(ctx context.Context, store *taskstore.Store) (SavedCatalog, int64, error) {
	cfg, err := store.Config(ctx, "application-catalog", json.RawMessage(`{}`))
	if err != nil {
		return nil, 0, err
	}
	var saved SavedCatalog
	err = json.Unmarshal(cfg.Value, &saved)
	if err == nil && saved == nil {
		err = errors.New("应用目录数据损坏，禁止空目录替代")
	}
	return saved, cfg.Revision, err
}

// ReplaceCatalog merges against the account's current catalog with CAS. Only the
// current bridge entry is replaced; another bridge's concurrent update survives.
func ReplaceCatalog(ctx context.Context, store *taskstore.Store, id string, rows map[string]Registration) error {
	for attempt := 0; attempt < 4; attempt++ {
		saved, revision, err := ReadCatalog(ctx, store)
		if err != nil {
			return err
		}
		entries := map[string]Entry{}
		for key, row := range rows {
			if row.Dashboard != nil {
				entries[key] = Entry{Dashboard: *row.Dashboard, Name: row.Name}
			}
		}
		saved[id] = entries
		raw, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		_, err = store.SaveConfig(ctx, "application-catalog", raw, revision)
		var conflict *fault.Error
		if errors.As(err, &conflict) && conflict.Code == "revision_conflict" {
			continue
		}
		return err
	}
	return fault.New(409, "revision_conflict", "应用目录已更新，请重新同步")
}
