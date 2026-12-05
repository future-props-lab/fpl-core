package storage

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// MCPTools reads retained discovery facts only; it performs no discovery or command.
func (s *Store) MCPTools(ctx context.Context, id string) ([]map[string]any, error) {
	if _, err := s.Record(ctx, "mcp", id); err != nil {
		return nil, err
	}
	return sqlite.JSONRows(ctx, s.db, `SELECT t.id,t.name,t.description,t.input_schema FROM integration_mcp_tools t JOIN integration_mcp_servers s ON s.id=t.server_id WHERE s.owner_user_id=? AND s.id=? ORDER BY t.name,t.id`, map[string]bool{"input_schema": true}, "local-owner", id)
}
