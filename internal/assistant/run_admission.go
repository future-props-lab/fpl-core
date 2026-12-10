package assistant

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// OwnedRun is held only by a live Go runner. Its unexported lease never enters
// a browser DTO, CLI payload or imported native job. Recording an event requires
// the original owned lease, not a run ID supplied by an application.
type OwnedRun struct {
	records                       Records
	id, conversation, boot, token string
}

func leaseDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// AdmitOwnedRun is the storage half of admission. The service must first resolve
// the real native connection and validate external context/capability access.
// No public RPC directly calls this method while that service is unavailable.
func (r Records) AdmitOwnedRun(ctx context.Context, conversation string, raw json.RawMessage, connection, boot string) (owned OwnedRun, out protocol.AssistantRunDetail, err error) {
	if e := r.requireWritableHistory(conversation); e != nil {
		return owned, out, e
	}
	b, err := input[protocol.AssistantRunInput]("RunCreateIn", raw)
	if err != nil {
		return owned, out, err
	}
	if boot == "" || len(boot) > 200 || len(connection) != 64 {
		return owned, out, fault.New(503, "agent_unavailable", "原生连接和运行归属未核验")
	}
	if _, err = hex.DecodeString(connection); err != nil {
		return owned, out, fault.New(503, "agent_unavailable", "原生连接指纹无效")
	}
	if err = validateReferences(b.References); err != nil {
		return owned, out, err
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return owned, out, err
	}
	id, err := uuid()
	if err != nil {
		return owned, out, err
	}
	token := rand.Text()
	stamp := r.store.timestamp()
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		c, e := r.get(ctx, tx, conversation)
		if e != nil {
			return e
		}
		if c.ExecutorKind == "legacy-pi" {
			return fault.New(409, "legacy_readonly", "旧内核对话只读，请新建会话")
		}
		if c.AgentID != nil && *c.AgentID != b.AgentID {
			return fault.New(409, "agent_changed", "切换 Agent 请新建会话")
		}
		var pending int
		for _, q := range []string{"SELECT count(*) FROM amadeus_questions WHERE conversation_id=? AND owner_user_id=? AND user_id=? AND status='pending'", "SELECT count(*) FROM amadeus_actions WHERE conversation_id=? AND owner_user_id=? AND user_id=? AND run_id IS NOT NULL AND status IN ('pending','approved','running')"} {
			if e = tx.QueryRowContext(ctx, q, conversation, r.owner, r.user).Scan(&pending); e != nil {
				return e
			}
			if pending > 0 {
				return fault.New(409, "interaction_pending", "请先处理当前提问或审批")
			}
		}
		if b.SourceRunID != nil {
			if e = r.validateContinuation(ctx, tx, conversation, *b.SourceRunID, b.Mode); e != nil {
				return e
			}
		}
		if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_runs WHERE (owner_user_id=? AND user_id=? AND active_owner_key IS NOT NULL) OR active_owner_key=?", r.owner, r.user, r.owner+":"+r.user).Scan(&pending); e != nil {
			return e
		}
		if pending > 0 {
			return fault.New(409, "run_already_active", "已有任务正在运行或结果尚待核对")
		}
		if b.SourceRunID != nil {
			if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_runs WHERE source_run_id=?", *b.SourceRunID).Scan(&pending); e != nil {
				return e
			}
			if pending > 0 {
				return fault.New(409, "run_already_active", "继续请求已经处理")
			}
		}
		detail, e := r.detail(ctx, tx, conversation)
		if e != nil {
			return e
		}
		messages := []map[string]any{}
		for _, m := range detail.Messages[max(0, len(detail.Messages)-60):] {
			if m.Role == "user" && m.Status != "completed" && m.Status != "accepted" {
				continue
			}
			encoded, _ := json.Marshal(m)
			var value map[string]any
			decoder := json.NewDecoder(bytes.NewReader(encoded))
			decoder.UseNumber()
			if e = decoder.Decode(&value); e != nil {
				return e
			}
			delete(value, "pinned")
			messages = append(messages, value)
		}
		config := map[string]any{"agent_connection_signature": connection, "agent_id": b.AgentID, "codex_image_generation": b.CodexImageGeneration, "messages": messages, "actions": detail.Actions, "questions": detail.Questions}
		for key, value := range map[string]*string{"reasoning_effort": b.ReasoningEffort, "model_variant": b.ModelVariant, "harness_effort": b.HarnessEffort, "service_tier": b.ServiceTier} {
			if value != nil {
				config[key] = *value
			}
		}
		encode := func(v any) string { raw, _ := json.Marshal(v); return string(raw) }
		_, e = tx.ExecContext(ctx, `INSERT INTO amadeus_runs(id,conversation_id,owner_user_id,user_id,agent_id,agent_model,execution_config,model_id,mode,source_run_id,status,active_owner_key,context_json,references_json,capabilities_json,partial_text,last_event_sequence,heartbeat_at,error_message,response_message_id,created_at,updated_at,finished_at,input_ready_at) VALUES(?,?,?,?,?,?,?,?,?,?,'running',?,?,?,?,'',0,?,NULL,NULL,?,?,NULL,NULL)`, id, conversation, r.owner, r.user, b.AgentID, b.AgentModel, encode(config), b.ModelID, b.Mode, b.SourceRunID, r.owner+":"+r.user, encode(b.Context), encode(b.References), encode(b.Capabilities), stamp, stamp, stamp)
		if e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO amadeus_go_run_ownership VALUES(?,?,?,?,?,?,NULL)", id, r.owner, r.user, leaseDigest(token), boot, stamp); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "UPDATE amadeus_conversations SET agent_id=? WHERE id=? AND owner_user_id=? AND user_id=?", b.AgentID, conversation, r.owner, r.user)
		if e != nil {
			return e
		}
		out, e = r.run(ctx, tx, conversation, id)
		return e
	})
	owned = OwnedRun{records: r, id: id, conversation: conversation, boot: boot, token: token}
	if err != nil {
		if confirmed, ok := owned.reconcileAdmission(ctx, err); ok {
			return owned, confirmed, nil
		}
		return OwnedRun{}, protocol.AssistantRunDetail{}, err
	}
	return owned, out, nil
}

// A lost COMMIT acknowledgement is not permission to submit again. Confirm
// ownership through an independent connection: the original connection could
// still see its own uncommitted transaction after a driver failure.
func (o OwnedRun) reconcileAdmission(ctx context.Context, cause error) (protocol.AssistantRunDetail, bool) {
	var uncertain *sqlite.CommitError
	if !errors.As(cause, &uncertain) {
		return protocol.AssistantRunDetail{}, false
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	db, err := sqlite.Open(readCtx, filepath.Join(o.records.store.root, "amadeus.sqlite3"), false)
	if err != nil {
		return protocol.AssistantRunDetail{}, false
	}
	defer db.Close()
	status, retired, err := o.owned(readCtx, db)
	if err != nil || retired || status != "running" {
		return protocol.AssistantRunDetail{}, false
	}
	detail, err := o.records.run(readCtx, db, o.conversation, o.id)
	return detail, err == nil
}

func (r Records) validateContinuation(ctx context.Context, q query, conversation, source, mode string) error {
	var status, previousMode string
	err := q.QueryRowContext(ctx, "SELECT status,mode FROM amadeus_runs WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=?", source, conversation, r.owner, r.user).Scan(&status, &previousMode)
	if err == sql.ErrNoRows {
		return fault.New(404, "not_found", "来源运行不存在")
	}
	if err != nil {
		return err
	}
	valid := false
	failureStatus := 409
	var n int
	switch status {
	case "completed":
		failureStatus = 422
		valid = mode == previousMode || previousMode == "plan" && mode == "agent"
	case "waiting_question":
		err = q.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_questions WHERE run_id=? AND status='answered'", source).Scan(&n)
		valid = n > 0 && mode == previousMode
	case "waiting_approval":
		err = q.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_actions WHERE run_id=? AND status IN ('completed','failed','rejected','cancelled')", source).Scan(&n)
		valid = n > 0 && mode == "agent"
	}
	if err != nil {
		return err
	}
	if !valid {
		return fault.New(failureStatus, "invalid_continuation", "来源运行或交互结果尚不能继续")
	}
	return nil
}
