package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/sqlite"
	"github.com/google/uuid"
)

func integrationTable(kind string) (string, string, error) {
	switch kind {
	case "tool-apis":
		return "integration_tool_apis", "tool_api", nil
	case "mcp":
		return "integration_mcp_servers", "mcp", nil
	}
	return "", "", fault.New(404, "not_found", "集成不存在")
}
func (s *Store) MutateIntegration(ctx context.Context, change integrations.Change) (map[string]any, error) {
	if change.Kind == "skills" {
		return s.updateSkill(ctx, change)
	}
	table, history, err := integrationTable(change.Kind)
	if err != nil {
		return nil, err
	}
	id := change.ID
	if change.Action == "create" {
		u, err := uuid.NewRandom()
		if err != nil {
			return nil, err
		}
		id = u.String()
	}
	var out map[string]any
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if change.Action != "create" {
			current, err := readRecord(ctx, tx, change.Kind, id)
			if err != nil {
				return err
			}
			revision, ok := current["revision"].(int64)
			if !ok {
				return fault.New(503, "integration_corrupt", "集成修订字段不可读")
			}
			if revision != change.Expected || revision == math.MaxInt64 {
				raw, _ := json.Marshal(redactRecord(current))
				return &fault.Error{Status: 409, Code: "revision_conflict", Detail: "配置已发生变化，请核对后重试", Current: raw}
			}
		}
		if change.Action == "delete" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM integration_checks WHERE owner_user_id=? AND resource_kind=? AND resource_id=?", "local-owner", history, id); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE owner_user_id=? AND id=? AND revision=?", "local-owner", id, change.Expected)
			return err
		}
		if change.Action != "create" && change.Action != "update" {
			return fault.New(422, "invalid_integration", "集成变更无效")
		}
		values, err := definitionColumns(change)
		if err != nil {
			return err
		}
		stamp := s.now().UTC().Format("2006-01-02 15:04:05.000000")
		values["status"] = "unchecked"
		values["status_message"] = ""
		values["last_checked_at"] = nil
		values["updated_at"] = stamp
		if change.Kind == "mcp" {
			values["server_name"] = ""
			values["server_version"] = ""
			values["protocol_version"] = ""
		}
		if change.Action == "create" {
			values["id"] = id
			values["owner_user_id"] = "local-owner"
			values["revision"] = int64(0)
			values["created_at"] = stamp
		} else {
			values["revision"] = change.Expected + 1
		}
		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		args := make([]any, 0, len(keys)+3)
		assignments := make([]string, len(keys))
		for i, key := range keys {
			args = append(args, values[key])
			assignments[i] = key + "=?"
		}
		if change.Action == "create" {
			_, err = tx.ExecContext(ctx, "INSERT INTO "+table+"("+strings.Join(keys, ",")+") VALUES("+strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")+")", args...)
		} else {
			args = append(args, "local-owner", id, change.Expected)
			_, err = tx.ExecContext(ctx, "UPDATE "+table+" SET "+strings.Join(assignments, ",")+" WHERE owner_user_id=? AND id=? AND revision=?", args...)
		}
		if err != nil {
			return publicWriteError(err)
		}
		if change.Kind == "mcp" && change.Action == "update" {
			if _, err = tx.ExecContext(ctx, "DELETE FROM integration_mcp_tools WHERE server_id=?", id); err != nil {
				return err
			}
		}
		out, err = readRecord(ctx, tx, change.Kind, id)
		return err
	})
	return redactRecord(out), err
}
func publicWriteError(err error) error {
	var sqliteCode interface{ Code() int }
	if errors.As(err, &sqliteCode) && (sqliteCode.Code() == 2067 || sqliteCode.Code() == 1555) {
		return fault.New(409, "duplicate_integration", "集成名称已存在")
	}
	return err
}
func redactRecord(value map[string]any) map[string]any {
	if value == nil {
		return nil
	}
	if sensitive, _ := value["sensitive_result"].(bool); sensitive && value["status_message"] != "" {
		value["status_message"] = "敏感服务详情已隐藏"
	}
	return value
}
