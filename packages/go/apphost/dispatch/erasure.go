package dispatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// EraseSessionTx scrubs understood local result/input bodies as part of an
// owning provider's permanent deletion. Request identity and fingerprints remain
// as tombstones; this does not delete Core execution or billing records.
func EraseSessionTx(ctx context.Context, tx *sql.Tx, owner, application, session string) error {
	if owner == "" || application == "" || session == "" {
		return fmt.Errorf("需要明确的调用清除范围")
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,result FROM dispatch WHERE owner=?", owner)
	if err != nil {
		return err
	}
	type entry struct {
		id   string
		body string
	}
	changes := []entry{}
	for rows.Next() {
		var id string
		var raw sql.NullString
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		if !raw.Valid {
			continue
		}
		var envelope Envelope
		if json.Unmarshal([]byte(raw.String), &envelope) != nil || envelope.Schema != 2 || envelope.Request.ApplicationID != application || envelope.Request.SessionID != session {
			continue
		}
		empty := Envelope{Schema: 2, Request: protocol.Execution{ApplicationID: application, SessionID: session, RequestID: envelope.Request.RequestID}}
		body, err := json.Marshal(empty)
		if err != nil {
			rows.Close()
			return err
		}
		changes = append(changes, entry{id, string(body)})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, change := range changes {
		if _, err := tx.ExecContext(ctx, "UPDATE dispatch SET status='erased',result=? WHERE owner=? AND id=?", change.body, owner, change.id); err != nil {
			return err
		}
	}
	return nil
}
