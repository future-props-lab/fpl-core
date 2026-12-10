package dispatch

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"io"
)

// LifecycleBlockers conservatively retains every nonterminal local intent.
// Querying a missing remote receipt is not proof that submission never occurred.
func (s *Store) LifecycleBlockers(ctx context.Context) ([]protocol.LifecycleBlocker, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,owner,fingerprint,status,task_id,result FROM dispatch WHERE status NOT IN ('completed','erased') ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.LifecycleBlocker{}
	for rows.Next() {
		var r Record
		var task, raw sql.NullString
		if err := rows.Scan(&r.ID, &r.Owner, &r.Fingerprint, &r.Status, &task, &raw); err != nil {
			return nil, err
		}
		r.TaskID = task.String
		if r.Status == "cancelled" && raw.Valid {
			d := json.NewDecoder(bytes.NewBufferString(raw.String))
			d.UseNumber()
			d.DisallowUnknownFields()
			if d.Decode(&r.Envelope) == nil && d.Decode(new(any)) == io.EOF && confirmedUnissuedCancellation(r) {
				continue
			}
		}
		out = append(out, protocol.LifecycleBlocker{Kind: "core_dispatch_" + r.Status, ID: r.ID})
	}
	return out, rows.Err()
}
