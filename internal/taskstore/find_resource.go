package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// FindResource reconciles an uncertain local upload using an immutable content receipt.
func (s *Store) FindResource(ctx context.Context, application, name, mime, sha string, size int64) (*protocol.Resource, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM resources WHERE json_extract(value,'$.application_id')=? AND json_extract(value,'$.name')=? AND json_extract(value,'$.mime_type')=? AND json_extract(value,'$.sha256')=? AND json_extract(value,'$.byte_size')=? ORDER BY rowid LIMIT 1", application, name, mime, sha, size).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result protocol.Resource
	err = json.Unmarshal([]byte(raw), &result)
	return &result, err
}
