package assistant

import (
	"context"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// ServiceBlockers reads active leases without changing them. Unknown outcomes
// and pending approvals remain durable records and are never replayed by stop.
func (s *Store) ServiceBlockers(ctx context.Context) ([]protocol.LifecycleBlocker, error) {
	out := []protocol.LifecycleBlocker{}
	for _, q := range []struct{ statement, kind string }{
		{"SELECT id FROM amadeus_runs WHERE active_owner_key IS NOT NULL", "assistant_active_run"},
		{"SELECT id FROM amadeus_native_jobs WHERE status IN ('queued','running')", "assistant_active_job"},
		{"SELECT id FROM amadeus_actions WHERE status='running'", "assistant_active_action"},
	} {
		statement := q.statement
		if s.historyImported {
			switch q.kind {
			case "assistant_active_run", "assistant_active_action":
				statement += " AND conversation_id NOT IN (SELECT id FROM amadeus_go_history_conversations)"
			case "assistant_active_job":
				statement += " AND id NOT IN (SELECT id FROM amadeus_go_history_jobs)"
			}
		}
		rows, err := s.db.QueryContext(ctx, statement)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, protocol.LifecycleBlocker{Kind: q.kind, ID: id})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
