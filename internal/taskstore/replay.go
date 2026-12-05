package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (s *Store) Replay(ctx context.Context, r Request) (Task, bool, error) {
	if err := r.Normalize(); err != nil {
		return Task{}, false, err
	}
	fp, err := fingerprint(r)
	if err != nil {
		return Task{}, false, err
	}
	scope, err := legacyJSON([]string{r.ApplicationID, r.SessionID})
	if err != nil {
		return Task{}, false, err
	}
	var prior, raw string
	err = s.db.QueryRowContext(ctx, "SELECT fingerprint,value FROM tasks WHERE scope=? AND request_id=?", string(scope), r.RequestID).Scan(&prior, &raw)
	if err == sql.ErrNoRows {
		return Task{}, false, nil
	}
	if err != nil {
		return Task{}, false, err
	}
	if fp != prior {
		return Task{}, false, fault.New(409, "idempotency_conflict", "请求编号已用于其他输入")
	}
	var t Task
	err = json.Unmarshal([]byte(raw), &t)
	return t, err == nil, err
}
