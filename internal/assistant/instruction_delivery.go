package assistant

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func decodeReceipt(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return invalidInput()
	}
	if decoder.Decode(new(any)) != io.EOF {
		return invalidInput()
	}
	return nil
}

// ClaimInstruction is called only from the private live engine callback. One
// pending instruction becomes sending before bytes reach the CLI. Sending and
// unknown outcomes are never automatically reclaimed, including after restart.
func (o OwnedRun) ClaimInstruction(ctx context.Context, ready bool) (out json.RawMessage, err error) {
	r := o.records
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		if err := o.requireRunning(ctx, tx); err != nil {
			return err
		}
		var at any
		if ready {
			at = r.store.timestamp()
		}
		if _, err := tx.ExecContext(ctx, "UPDATE amadeus_runs SET input_ready_at=? WHERE id=?", at, o.id); err != nil {
			return err
		}
		if !ready {
			return nil
		}
		var id, request, mid, prompt string
		err := tx.QueryRowContext(ctx, `SELECT id,request_id,message_id,prompt FROM amadeus_run_instructions WHERE run_id=? AND owner_user_id=? AND status='pending' ORDER BY sequence LIMIT 1`, o.id, r.owner).Scan(&id, &request, &mid, &prompt)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		var sequence int64
		if err = tx.QueryRowContext(ctx, "SELECT last_event_sequence FROM amadeus_runs WHERE id=?", o.id).Scan(&sequence); err != nil {
			return err
		}
		if sequence == 1<<63-1 {
			return fault.New(409, "event_conflict", "运行事件序列已耗尽")
		}
		sequence++
		eventID, err := uuid()
		if err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]string{"request_id": request, "message_id": mid})
		if err != nil {
			return err
		}
		stamp := r.store.timestamp()
		if _, err = tx.ExecContext(ctx, `UPDATE amadeus_run_instructions SET status='sending',dispatch_key=?,sequence=? WHERE id=?`, leaseDigest(o.token), sequence, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE amadeus_messages SET status='sending' WHERE id=?", mid); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE amadeus_runs SET last_event_sequence=?,heartbeat_at=?,updated_at=? WHERE id=?", sequence, stamp, stamp, o.id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO amadeus_run_events(id,run_id,owner_user_id,sequence,kind,payload_json,idempotency_key,created_at) VALUES(?,?,?,?,'user_instruction',?,?,?)`, eventID, o.id, r.owner, sequence, string(payload), "instruction:"+request, stamp); err != nil {
			return err
		}
		out, err = json.Marshal(map[string]string{"request_id": request, "text": prompt, "text_sha256": textDigest(prompt)})
		return err
	})
	if err == nil {
		if ready {
			r.store.inputReady.Store(o.id, inputReadiness{boot: o.boot, digest: leaseDigest(o.token), until: r.store.now().Add(5 * time.Second)})
		} else {
			r.store.inputReady.Delete(o.id)
		}
	}
	return out, err
}

// SettleInstruction accepts a matching receipt from this exact owned dispatch,
// even if cancellation already marked it unknown. A receipt never resends input
// or reopens the run, and repeated identical outcomes remain idempotent.
func (o OwnedRun) SettleInstruction(ctx context.Context, raw json.RawMessage) error {
	var b struct {
		Request string `json:"request_id"`
		SHA     string `json:"text_sha256"`
		Status  string `json:"status"`
	}
	if err := decodeReceipt(raw, &b); err != nil {
		return err
	}
	if b.Request == "" || len(b.Request) > 64 || len(b.SHA) != 64 || (b.Status != "accepted" && b.Status != "rejected" && b.Status != "unknown") {
		return invalidInput()
	}
	return sqlite.Transaction(ctx, o.records.store.db, func(tx *sql.Tx) error {
		if _, _, err := o.owned(ctx, tx); err != nil {
			return err
		}
		var id, mid, prompt, status string
		var dispatch sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT id,message_id,prompt,status,dispatch_key FROM amadeus_run_instructions WHERE run_id=? AND request_id=? AND owner_user_id=?`, o.id, b.Request, o.records.owner).Scan(&id, &mid, &prompt, &status, &dispatch)
		if err == sql.ErrNoRows {
			return fault.New(409, "instruction_receipt_conflict", "插入回执与投递记录不符")
		}
		if err != nil {
			return err
		}
		if !dispatch.Valid || dispatch.String != leaseDigest(o.token) || textDigest(prompt) != b.SHA || (status != "sending" && status != "unknown" && status != b.Status) {
			return fault.New(409, "instruction_receipt_conflict", "插入回执与投递记录不符")
		}
		if _, err = tx.ExecContext(ctx, "UPDATE amadeus_run_instructions SET status=? WHERE id=?", b.Status, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE amadeus_messages SET status=? WHERE id=?", b.Status, mid)
		return err
	})
}
