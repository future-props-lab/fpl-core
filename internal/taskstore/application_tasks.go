package taskstore

import (
	"context"
	"encoding/json"
)

// ApplicationTasks applies ownership before the history limit, so another
// application's recent traffic cannot displace this application's history.
func (s *Store) ApplicationTasks(ctx context.Context, application string) ([]Task, error) {
	raw, err := json.Marshal([]string{application})
	if err != nil {
		return nil, err
	}
	prefix := string(raw[:len(raw)-1]) + ","
	rows, err := s.db.QueryContext(ctx, "SELECT value FROM tasks WHERE substr(scope,1,?)=? ORDER BY rowid DESC LIMIT 500", len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Task{}
	for rows.Next() {
		var raw string
		var task Task
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &task); err != nil {
			return nil, err
		}
		result = append(result, task)
	}
	return result, rows.Err()
}
