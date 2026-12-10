package taskstore

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"math"
	"time"
)

func (s *Store) IntegrationValidationAttempts(ctx context.Context, offset int) (protocol.ValidationAttempts, error) {
	out := protocol.ValidationAttempts{Items: []protocol.ValidationAttempt{}}
	if offset < 0 {
		return out, fault.New(422, "validation", "检查记录分页无效")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT value FROM tasks WHERE json_extract(value,'$.request.kind')='integration' AND json_extract(value,'$.request.model') IN ('mcp','tool_api') AND (status IN ('interrupted','recoverable') OR (status='cancelled' AND json_extract(value,'$.execution_protocol')=2)) AND COALESCE(json_extract(value,'$.execution_outcome.status'),'') NOT IN ('completed','failed') ORDER BY rowid DESC LIMIT 101 OFFSET ?`, offset)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return out, err
		}
		var task Task
		if err := json.Unmarshal([]byte(raw), &task); err != nil {
			return out, err
		}
		kind := "tool.validate"
		if task.Request.Model == "mcp" {
			kind = "mcp.validate"
		}
		out.Items = append(out.Items, protocol.ValidationAttempt{ID: task.ID, Kind: kind, ConnectionID: task.Request.ConnectionID, Status: "unknown", CreatedAt: integrationTimestamp(time.UnixMicro(int64(math.RoundToEven(task.CreatedAt * 1e6))))})
	}
	if len(out.Items) > 100 {
		out.Items = out.Items[:100]
		out.HasMore = true
	}
	return out, rows.Err()
}
