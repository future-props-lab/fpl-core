package assistant

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func (o OwnedRun) owned(ctx context.Context, q query) (status string, retired bool, err error) {
	var finished sql.NullString
	err = q.QueryRowContext(ctx, `SELECT r.status,o.retired_at FROM amadeus_runs r JOIN amadeus_go_run_ownership o ON o.run_id=r.id WHERE r.id=? AND r.conversation_id=? AND r.owner_user_id=? AND r.user_id=? AND o.owner_user_id=r.owner_user_id AND o.user_id=r.user_id AND o.lease_digest=? AND o.boot_id=?`, o.id, o.conversation, o.records.owner, o.records.user, leaseDigest(o.token), o.boot).Scan(&status, &finished)
	if err == sql.ErrNoRows {
		return "", false, fault.New(409, "run_ownership_lost", "当前执行器不持有此运行")
	}
	return status, finished.Valid, err
}
func (o OwnedRun) Heartbeat(ctx context.Context) error {
	return sqlite.Transaction(ctx, o.records.store.db, func(tx *sql.Tx) error {
		status, retired, err := o.owned(ctx, tx)
		if err != nil {
			return err
		}
		if retired || (status != "running" && status != "cancelling") {
			return fault.New(409, "run_not_active", "运行已经结束")
		}
		_, err = tx.ExecContext(ctx, "UPDATE amadeus_runs SET heartbeat_at=?,updated_at=? WHERE id=?", o.records.store.timestamp(), o.records.store.timestamp(), o.id)
		return err
	})
}

// Append accepts events only from the server-held run handle. Client event,
// heartbeat and finish routes remain 410 and cannot manufacture this handle.
func (o OwnedRun) Append(ctx context.Context, raw json.RawMessage) (out json.RawMessage, err error) {
	return o.appendEvent(ctx, raw, nil)
}

func (o OwnedRun) appendEvent(ctx context.Context, raw json.RawMessage, saved *protocol.AssistantGeneratedImage) (out json.RawMessage, err error) {
	b, err := input[struct {
		Kind    string          `json:"kind"`
		Payload json.RawMessage `json:"payload"`
		Key     string          `json:"idempotency_key"`
	}]("RunEventIn", raw)
	if err != nil {
		return nil, err
	}
	if len(b.Payload) > 1<<20 {
		return nil, fault.New(422, "event_too_large", "运行事件超过 1 MiB")
	}
	if strings.HasPrefix(b.Key, "instruction:") || strings.HasPrefix(b.Key, "codex-image:") && saved == nil {
		return nil, fault.New(422, "reserved_event_key", "此事件回执由Go持久化端口维护")
	}
	r := o.records
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		status, retired, e := o.owned(ctx, tx)
		if e != nil {
			return e
		}
		existing, e := recordRows(ctx, tx, "SELECT id,run_id,sequence,kind,payload_json AS payload,idempotency_key,CAST(created_at AS TEXT) AS created_at FROM amadeus_run_events WHERE run_id=? AND idempotency_key=?", map[string]bool{"payload": true}, o.id, b.Key)
		if e != nil {
			return e
		}
		if len(existing) > 0 {
			out = existing[0]
			return nil
		}
		if retired || (status != "running" && status != "cancelling") {
			return fault.New(409, "run_not_active", "运行已经结束")
		}
		var partial, encoded, agent, mode string
		var sequence int64
		if e = tx.QueryRowContext(ctx, "SELECT partial_text,execution_config,agent_id,mode,last_event_sequence FROM amadeus_runs WHERE id=?", o.id).Scan(&partial, &encoded, &agent, &mode, &sequence); e != nil {
			return e
		}
		var config map[string]json.RawMessage
		if e = json.Unmarshal([]byte(encoded), &config); e != nil {
			return e
		}
		switch b.Kind {
		case "assistant_delta":
			var delta struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(b.Payload, &delta) != nil || delta.Text == "" {
				return fault.New(422, "invalid_event", "增量文本无效")
			}
			if utf8.RuneCountInString(partial)+utf8.RuneCountInString(delta.Text) > 100000 {
				return fault.New(422, "event_too_large", "回复超过 100000 字")
			}
			partial += delta.Text
		case "run_usage":
			usage, e := contracts().Normalize("TokenUsage", b.Payload)
			if e != nil {
				return fault.New(422, "invalid_event", "用量事件无效")
			}
			var values map[string]json.RawMessage
			json.Unmarshal(usage, &values)
			for k, v := range values {
				if string(v) == "null" {
					delete(values, k)
				}
			}
			if len(values) == 0 {
				return fault.New(422, "invalid_event", "用量事件为空")
			}
			usage, _ = json.Marshal(values)
			config["usage"] = usage
		case "image_generation":
			value, e := contracts().Normalize("ImageGenerationEvent", b.Payload)
			if e != nil {
				return fault.New(422, "invalid_event", "图片事件无效")
			}
			var image struct {
				Status string          `json:"status"`
				Image  json.RawMessage `json:"image"`
			}
			json.Unmarshal(value, &image)
			if (image.Status == "completed") != (len(image.Image) > 0 && string(image.Image) != "null") {
				return fault.New(422, "invalid_event", "只有完成的图片事件可包含原件")
			}
			if agent != "codex" || mode != "agent" || string(config["codex_image_generation"]) != "true" {
				return fault.New(403, "image_generation_disabled", "当前运行未启用生图")
			}
			if image.Status == "completed" {
				if saved == nil {
					return fault.New(422, "image_original_required", "图片须通过原件保存端口登记后发布")
				}
				proof, e := json.Marshal(saved)
				if e != nil {
					return e
				}
				proof, e = contracts().Normalize("GeneratedImage", proof)
				if e != nil {
					return e
				}
				if !bytes.Equal(bytes.TrimSpace(proof), bytes.TrimSpace(image.Image)) {
					return fault.New(409, "image_receipt_conflict", "原件与图片事件不一致")
				}
				var images []json.RawMessage
				if prior, ok := config["generated_images"]; ok {
					if e = json.Unmarshal(prior, &images); e != nil {
						return e
					}
				}
				images = append(images, proof)
				config["generated_images"], e = json.Marshal(images)
				if e != nil {
					return e
				}
			}
		}
		if sequence == 1<<63-1 {
			return fault.New(409, "event_conflict", "运行事件序列已耗尽")
		}
		sequence++
		stamp := r.store.timestamp()
		configBytes, e := json.Marshal(config)
		if e != nil {
			return e
		}
		eventID, e := uuid()
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "UPDATE amadeus_runs SET partial_text=?,execution_config=?,last_event_sequence=?,heartbeat_at=?,updated_at=? WHERE id=?", partial, string(configBytes), sequence, stamp, stamp, o.id); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO amadeus_run_events(id,run_id,owner_user_id,sequence,kind,payload_json,idempotency_key,created_at) VALUES(?,?,?,?,?,?,?,?)", eventID, o.id, r.owner, sequence, b.Kind, string(b.Payload), b.Key, stamp); e != nil {
			return e
		}
		rows, e := recordRows(ctx, tx, "SELECT id,run_id,sequence,kind,payload_json AS payload,idempotency_key,CAST(created_at AS TEXT) AS created_at FROM amadeus_run_events WHERE id=?", map[string]bool{"payload": true}, eventID)
		if e != nil {
			return e
		}
		out = rows[0]
		return nil
	})
	return out, err
}

func (o OwnedRun) MarkCancelling(ctx context.Context) error {
	err := sqlite.Transaction(ctx, o.records.store.db, func(tx *sql.Tx) error {
		status, retired, err := o.owned(ctx, tx)
		if err != nil {
			return err
		}
		if retired {
			return nil
		}
		if status != "running" && status != "cancelling" {
			return fault.New(409, "run_not_active", "运行已停止或等待确认")
		}
		if err = closeOwnedInstructions(ctx, tx, o.id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE amadeus_runs SET status='cancelling',updated_at=? WHERE id=?", o.records.store.timestamp(), o.id)
		return err
	})
	if err == nil {
		o.records.store.inputReady.Delete(o.id)
	}
	return err
}

func closeOwnedInstructions(ctx context.Context, tx *sql.Tx, id string) error {
	for _, pair := range [][2]string{{"pending", "rejected"}, {"sending", "unknown"}} {
		if _, err := tx.ExecContext(ctx, "UPDATE amadeus_messages SET status=? WHERE id IN (SELECT message_id FROM amadeus_run_instructions WHERE run_id=? AND status=?)", pair[1], id, pair[0]); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE amadeus_run_instructions SET status=? WHERE run_id=? AND status=?", pair[1], id, pair[0]); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "UPDATE amadeus_runs SET input_ready_at=NULL WHERE id=?", id)
	return err
}

// Finish is called only after the runner has reaped its owned child processes.
// A cancellation request alone never releases the active owner slot.
func (o OwnedRun) Finish(ctx context.Context, status string, message *string) (protocol.AssistantRunDetail, error) {
	if status != "completed" && status != "failed" && status != "cancelled" && status != "interrupted" {
		return protocol.AssistantRunDetail{}, fault.New(422, "invalid_status", "运行终态无效")
	}
	err := sqlite.Transaction(ctx, o.records.store.db, func(tx *sql.Tx) error {
		current, retired, err := o.owned(ctx, tx)
		if err != nil {
			return err
		}
		if retired {
			return nil
		}
		if current != "running" && current != "cancelling" {
			return fault.New(409, "run_not_active", "运行已停止或等待确认")
		}
		return o.records.settleOwnedRun(ctx, tx, o.id, status, message)
	})
	if err != nil {
		return protocol.AssistantRunDetail{}, err
	}
	o.records.store.inputReady.Delete(o.id)
	return o.records.Run(ctx, o.conversation, o.id)
}
func (r Records) settleOwnedRun(ctx context.Context, tx *sql.Tx, id, status string, message *string) error {
	stamp := r.store.timestamp()
	response, err := r.saveOwnedPartial(ctx, tx, id, status, stamp)
	if err != nil {
		return err
	}
	if err = closeOwnedInstructions(ctx, tx, id); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, "UPDATE amadeus_runs SET status=?,active_owner_key=NULL,error_message=?,response_message_id=?,finished_at=?,updated_at=? WHERE id=?", status, message, response, stamp, stamp, id); err != nil {
		return err
	}
	pendingStatus := "rejected"
	if status == "cancelled" {
		pendingStatus = "cancelled"
	}
	if _, err := tx.ExecContext(ctx, "UPDATE amadeus_actions SET status=?,result_json=?,updated_at=? WHERE run_id=? AND status='pending'", pendingStatus, `{"message":"运行已经结束，操作未执行"}`, stamp, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE amadeus_actions SET status='unknown',result_json=?,updated_at=? WHERE run_id=? AND status='running'", `{"message":"运行中断；请核实外部操作实际状态"}`, stamp, id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE amadeus_go_run_ownership SET retired_at=? WHERE run_id=?", stamp, id)
	return err
}

// RecoverOwnedRuns requires the provider's exclusive startup lock. Only runs
// explicitly admitted by a previous Go boot are settled; imported/unknown jobs
// and their active owner keys are never adopted or automatically replayed.
func (s *Store) RecoverOwnedRuns(ctx context.Context, boot string) error {
	if boot == "" {
		return fault.New(503, "run_ownership_lost", "启动归属缺失")
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT r.id,r.owner_user_id,r.user_id FROM amadeus_runs r JOIN amadeus_go_run_ownership o ON o.run_id=r.id WHERE o.boot_id<>? AND o.retired_at IS NULL AND r.status IN ('running','cancelling') AND r.active_owner_key IS NOT NULL AND o.owner_user_id=r.owner_user_id AND o.user_id=r.user_id", boot)
		if err != nil {
			return err
		}
		type pending struct{ id, owner, user string }
		items := []pending{}
		for rows.Next() {
			var item pending
			if err = rows.Scan(&item.id, &item.owner, &item.user); err != nil {
				rows.Close()
				return err
			}
			items = append(items, item)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, item := range items {
			r, e := s.Records(item.owner, item.user)
			if e != nil {
				return e
			}
			message := "Go 执行器已中断，未重放原生任务或外部操作"
			if e = r.settleOwnedRun(ctx, tx, item.id, "interrupted", &message); e != nil {
				return e
			}
		}
		return nil
	})
}
