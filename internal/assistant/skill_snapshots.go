package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

var skillIdentity = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var pinnedSkillVersion = regexp.MustCompile(`^v[1-9][0-9]{0,22}$`)

type SkillSnapshot struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Content string `json:"content"`
	Path    string `json:"path"`
}

func (s SkillSnapshot) Validate() error {
	if !utf8.ValidString(s.Name) || utf8.RuneCountInString(s.Name) < 1 || utf8.RuneCountInString(s.Name) > 120 || !pinnedSkillVersion.MatchString(s.Version) || !utf8.ValidString(s.Content) || utf8.RuneCountInString(s.Content) > 50000 || strings.ToLower(s.Path) != "skill.md" {
		return fault.New(409, "skill_unavailable", "Skill指令快照不符合原契约")
	}
	return nil
}

func (o OwnedRun) StoreSkillSnapshots(ctx context.Context, skills map[string]json.RawMessage) error {
	values := map[string]SkillSnapshot{}
	for id, raw := range skills {
		var snapshot SkillSnapshot
		if !skillIdentity.MatchString(id) || json.Unmarshal(raw, &snapshot) != nil {
			return fault.New(409, "skill_unavailable", "Skill快照标识或内容无效")
		}
		if err := snapshot.Validate(); err != nil {
			return err
		}
		values[id] = snapshot
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return err
	}
	if err = o.records.authorizeMutation(ctx); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, o.records.store.db, func(tx *sql.Tx) error {
		if err := o.requireRunning(ctx, tx); err != nil {
			return err
		}
		var config string
		if err := tx.QueryRowContext(ctx, `SELECT execution_config FROM amadeus_runs WHERE id=?`, o.id).Scan(&config); err != nil {
			return err
		}
		var state map[string]json.RawMessage
		if err := json.Unmarshal([]byte(config), &state); err != nil {
			return err
		}
		if state == nil {
			return fault.New(409, "run_snapshot_invalid", "运行配置不是对象")
		}
		state["skills"] = encoded
		updated, err := json.Marshal(state)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE amadeus_runs SET execution_config=? WHERE id=?`, string(updated), o.id)
		return err
	})
}
