package assistant

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-kit/fault"
)

// Active and History only read durable records. In particular they neither
// expire an unknown run nor lease/replay its native job or pending instruction.
func (r Records) Active(ctx context.Context) (*protocol.AssistantRunDetail, error) {
	var id, conversation string
	err := r.store.db.QueryRowContext(ctx, "SELECT id,conversation_id FROM amadeus_runs WHERE owner_user_id=? AND user_id=? AND active_owner_key IS NOT NULL LIMIT 1", r.owner, r.user).Scan(&id, &conversation)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := r.Run(ctx, conversation, id)
	return &out, err
}
func (r Records) History(ctx context.Context, conversation string) ([]protocol.AssistantRunDetail, error) {
	if _, err := r.get(ctx, r.store.db, conversation); err != nil {
		return nil, err
	}
	rows, err := r.store.db.QueryContext(ctx, "SELECT id FROM amadeus_runs WHERE conversation_id=? AND owner_user_id=? AND user_id=? ORDER BY created_at", conversation, r.owner, r.user)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := []protocol.AssistantRunDetail{}
	for _, id := range ids {
		v, err := r.Run(ctx, conversation, id)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}
func (r Records) Run(ctx context.Context, conversation, id string) (out protocol.AssistantRunDetail, err error) {
	return r.run(ctx, r.store.db, conversation, id)
}
func (r Records) run(ctx context.Context, q query, conversation, id string) (out protocol.AssistantRunDetail, err error) {
	rows, err := recordRows(ctx, q, `SELECT id,conversation_id,model_id,agent_id,agent_model,execution_config,mode,source_run_id,status,context_json AS context,references_json AS "references",capabilities_json AS capabilities,partial_text,CAST(heartbeat_at AS TEXT) AS heartbeat_at,error_message,CAST(created_at AS TEXT) AS created_at,CAST(updated_at AS TEXT) AS updated_at,CAST(finished_at AS TEXT) AS finished_at FROM amadeus_runs WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=?`, map[string]bool{"execution_config": true, "context": true, "references": true, "capabilities": true}, id, conversation, r.owner, r.user)
	if err != nil {
		return out, err
	}
	if len(rows) != 1 {
		return out, fault.New(404, "not_found", "运行不存在")
	}
	var run map[string]json.RawMessage
	if err = json.Unmarshal(rows[0], &run); err != nil {
		return out, err
	}
	var config map[string]json.RawMessage
	if err = json.Unmarshal(run["execution_config"], &config); err != nil {
		return out, err
	}
	for _, key := range []string{"reasoning_effort", "model_variant", "harness_effort", "service_tier", "usage"} {
		run[key] = json.RawMessage("null")
		if v, ok := config[key]; ok {
			run[key] = v
		}
	}
	run["codex_image_generation"] = json.RawMessage("true")
	run["generated_images"] = json.RawMessage("[]")
	for _, key := range []string{"codex_image_generation", "generated_images"} {
		if v, ok := config[key]; ok {
			run[key] = v
		}
	}
	out.Run, err = json.Marshal(run)
	if err != nil {
		return out, err
	}
	out.Run, err = contracts().Project("RunOut", out.Run)
	if err != nil {
		return out, err
	}
	out.Events, err = recordRows(ctx, q, "SELECT id,run_id,sequence,kind,payload_json AS payload,idempotency_key,CAST(created_at AS TEXT) AS created_at FROM amadeus_run_events WHERE run_id=? AND owner_user_id=? ORDER BY sequence", map[string]bool{"payload": true}, id, r.owner)
	if err != nil {
		return out, err
	}
	out.Instructions, err = recordRows(ctx, q, `SELECT i.request_id,m.id AS message_id,m.content AS text,m.references_json AS "references",i.status,i.sequence,CAST(i.created_at AS TEXT) AS created_at FROM amadeus_run_instructions i JOIN amadeus_messages m ON m.id=i.message_id WHERE i.run_id=? AND i.owner_user_id=? AND m.owner_user_id=? AND m.conversation_id=? ORDER BY i.sequence`, map[string]bool{"references": true}, id, r.owner, r.owner, conversation)
	// Receiving new instructions requires a live native runner capability, not
	// merely an old input_ready_at timestamp imported from another process.
	out.CanReceive = false
	return out, err
}
