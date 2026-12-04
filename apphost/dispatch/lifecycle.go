package dispatch

import (
	"context"
	"github.com/future-props-lab/fpl-core/protocol"
)

// LifecycleBlockers conservatively retains every nonterminal local intent.
// Querying a missing remote receipt is not proof that submission never occurred.
func (s *Store) LifecycleBlockers(ctx context.Context) ([]protocol.LifecycleBlocker, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,status FROM dispatch WHERE status NOT IN ('completed','erased') ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.LifecycleBlocker{}
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			return nil, err
		}
		out = append(out, protocol.LifecycleBlocker{Kind: "core_dispatch_" + status, ID: id})
	}
	return out, rows.Err()
}
