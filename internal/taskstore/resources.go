package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func (s *Store) RecordResource(ctx context.Context, r protocol.Resource) (protocol.Resource, error) {
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var raw string
		err := tx.QueryRowContext(ctx, "SELECT value FROM resources WHERE id=?", r.ID).Scan(&raw)
		if err == nil {
			var prior protocol.Resource
			if err := json.Unmarshal([]byte(raw), &prior); err != nil {
				return err
			}
			if prior != r {
				return fault.New(409, "upload_conflict", "资源回执与当前上传不匹配")
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO resources VALUES(?,?)", r.ID, string(data))
		return err
	})
	return r, err
}
func (s *Store) Resource(ctx context.Context, id string) (protocol.Resource, error) {
	var r protocol.Resource
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM resources WHERE id=?", id).Scan(&raw)
	if err == sql.ErrNoRows {
		return r, fault.New(404, "not_found", "资源不存在")
	}
	if err != nil {
		return r, err
	}
	err = json.Unmarshal([]byte(raw), &r)
	return r, err
}
func (s *Store) Resources(ctx context.Context) ([]protocol.Resource, error) {
	cfg, err := s.Config(ctx, "hidden_resources", json.RawMessage(`[]`))
	if err != nil {
		return nil, err
	}
	var hidden []string
	if err := json.Unmarshal(cfg.Value, &hidden); err != nil {
		return nil, err
	}
	excluded := map[string]bool{}
	for _, id := range hidden {
		excluded[id] = true
	}
	rows, err := s.db.QueryContext(ctx, "SELECT value FROM resources ORDER BY rowid DESC LIMIT 500")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []protocol.Resource{}
	for rows.Next() {
		var raw string
		var r protocol.Resource
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		if !excluded[r.ID] {
			result = append(result, r)
		}
	}
	return result, rows.Err()
}
