package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// SaveConfigs commits a catalog, derived execution settings and encrypted credentials together.
func (s *Store) SaveConfigs(ctx context.Context, guard string, expected int64, updates map[string]json.RawMessage) error {
	keys := make([]string, 0, len(updates))
	for key, value := range updates {
		if !json.Valid(value) {
			return fault.New(422, "validation", "配置 JSON 无效")
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		current, err := readConfig(ctx, tx, guard, json.RawMessage(`{}`))
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return fault.New(409, "revision_conflict", "目录已更新，输入已保留，请核对后重试")
		}
		for _, key := range keys {
			prior, err := readConfig(ctx, tx, key, json.RawMessage(`{}`))
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO configs VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,value=excluded.value", key, prior.Revision+1, string(updates[key])); err != nil {
				return err
			}
		}
		return nil
	})
}
