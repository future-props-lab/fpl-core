package taskstore

import (
	"context"
	"fmt"
)

// RequireEmpty is an explicit migration guard. It never recovers tasks,
// removes resources or treats an unreadable store as empty.
func (s *Store) RequireEmpty(ctx context.Context) error {
	for _, table := range []string{"configs", "tasks", "resources", "events"} {
		var count int
		if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("目标 Core 已有配置、任务或资源，禁止覆盖迁入")
		}
	}
	return nil
}
