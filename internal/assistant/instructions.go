package assistant

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type instructionInput struct {
	Request    string                        `json:"request_id"`
	Revision   *int64                        `json:"expected_revision"`
	Text       string                        `json:"text"`
	References []protocol.AssistantReference `json:"references"`
}

type inputReadiness struct {
	boot, digest string
	until        time.Time
}

func textDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// canReceive requires both a trusted live callback in this Store and its still
// active database lease. Neither a browser nor an imported timestamp can set it.
func (r Records) canReceive(ctx context.Context, q query, conversation, run string) (bool, error) {
	value, ok := r.store.inputReady.Load(run)
	if !ok {
		return false, nil
	}
	ready := value.(inputReadiness)
	if !r.store.now().Before(ready.until) {
		return false, nil
	}
	var count int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM amadeus_runs r JOIN amadeus_go_run_ownership o ON o.run_id=r.id WHERE r.id=? AND r.conversation_id=? AND r.owner_user_id=? AND r.user_id=? AND r.status='running' AND r.active_owner_key IS NOT NULL AND r.input_ready_at>? AND o.owner_user_id=r.owner_user_id AND o.user_id=r.user_id AND o.retired_at IS NULL AND o.boot_id=? AND o.lease_digest=? AND NOT EXISTS(SELECT 1 FROM amadeus_run_instructions i WHERE i.run_id=r.id AND i.status IN ('pending','sending'))`, run, conversation, r.owner, r.user, r.store.now().UTC().Add(-5*time.Second).Format("2006-01-02 15:04:05.000000"), ready.boot, ready.digest).Scan(&count)
	return count == 1, err
}

const instructionProjection = `i.request_id,m.id AS message_id,m.content AS text,m.references_json AS "references",i.status,i.sequence,CAST(i.created_at AS TEXT) AS created_at`

func (r Records) instruction(ctx context.Context, q query, conversation, run, request string) (json.RawMessage, error) {
	rows, err := recordRows(ctx, q, `SELECT `+instructionProjection+` FROM amadeus_run_instructions i JOIN amadeus_messages m ON m.id=i.message_id JOIN amadeus_runs r ON r.id=i.run_id WHERE i.run_id=? AND i.request_id=? AND i.owner_user_id=? AND m.owner_user_id=? AND m.conversation_id=? AND r.user_id=? AND r.owner_user_id=?`, map[string]bool{"references": true}, run, request, r.owner, r.owner, conversation, r.user, r.owner)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, fault.New(404, "not_found", "补充指令不存在")
	}
	return rows[0], nil
}

func (r Records) instructionReplay(ctx context.Context, q query, conversation, run, request, digest string) (json.RawMessage, bool, error) {
	var existing string
	err := q.QueryRowContext(ctx, `SELECT i.body_sha256 FROM amadeus_run_instructions i JOIN amadeus_runs r ON r.id=i.run_id WHERE i.run_id=? AND i.request_id=? AND i.owner_user_id=? AND r.conversation_id=? AND r.owner_user_id=? AND r.user_id=?`, run, request, r.owner, conversation, r.owner, r.user).Scan(&existing)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if existing != digest {
		return nil, true, fault.New(409, "instruction_conflict", "请求标识已用于其他消息")
	}
	out, err := r.instruction(ctx, q, conversation, run, request)
	return out, true, err
}

func (r Records) validateInstructionReferences(ctx context.Context, conversation string, refs []protocol.AssistantReference) error {
	if err := validateReferences(refs); err != nil {
		return err
	}
	checked := map[[2]string]bool{}
	for _, ref := range refs {
		if ref.Target != nil {
			key := [2]string{ref.Target.ProjectResource, ref.Target.ProjectID}
			if checked[key] {
				continue
			}
			if r.projectRead == nil {
				return fault.New(503, "project_reader_unavailable", "项目引用核验端口未连接")
			}
			readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			allowed, err := r.projectRead(readCtx, key[0], key[1])
			cancel()
			if err != nil {
				return err
			}
			if !allowed {
				return fault.New(403, "reference_unavailable", "引用的项目不存在或无权读取")
			}
			checked[key] = true
		} else if ref.Source == "imports" && ref.ID == "file:"+ref.Name {
			file, _, err := r.OpenFile(ctx, conversation, "imports", ref.Name)
			if err != nil {
				return err
			}
			if err = file.Close(); err != nil {
				return err
			}
		} else {
			return fault.New(422, "invalid_reference", "补充消息中的引用无效，请重新引用")
		}
	}
	return ctx.Err()
}

// AddInstruction prepares external references without a SQL transaction, then
// atomically reserves the conversation revision, pending message and receipt.
// A repeated request returns its original outcome, even after the run stopped.
func (r Records) AddInstruction(ctx context.Context, conversation, run string, raw json.RawMessage) (out json.RawMessage, err error) {
	normalized, err := contracts().Normalize("InstructionCreate", raw)
	if err != nil {
		return nil, invalidInput()
	}
	b, err := input[instructionInput]("InstructionCreate", normalized)
	if err != nil || !validRevision(b.Revision) || strip(b.Text) == "" && len(b.References) == 0 {
		return nil, invalidInput()
	}
	if _, err = r.Run(ctx, conversation, run); err != nil {
		return nil, err
	}
	if err = validateReferences(b.References); err != nil {
		return nil, err
	}
	// Keep normalized Reference defaults, including nulls, in the original
	// Python spaced/sorted request fingerprint. Never hash transport fields.
	var values map[string]json.RawMessage
	if err = json.Unmarshal(normalized, &values); err != nil {
		return nil, err
	}
	serialized := map[string]any{"text": values["text"], "references": values["references"]}
	canonical, err := jsonio.PythonJSON(serialized)
	if err != nil {
		return nil, err
	}
	digest := textDigest(string(canonical))
	// Reconcile a known request without re-reading resources that may since
	// have been removed or revoked. Its original body still has to match, and
	// the current account/session must still be authorized to read the receipt.
	if prior, replayed, replayErr := r.instructionReplay(ctx, r.store.db, conversation, run, b.Request, digest); replayed || replayErr != nil {
		if err = r.authorizeMutation(ctx); err != nil {
			return nil, err
		}
		return prior, replayErr
	}
	if err = r.validateInstructionReferences(ctx, conversation, b.References); err != nil {
		return nil, err
	}
	var promptRefs []map[string]json.RawMessage
	if err = json.Unmarshal(values["references"], &promptRefs); err != nil {
		return nil, err
	}
	for _, ref := range promptRefs {
		delete(ref, "thumbnail")
	}
	promptBody, err := jsonio.PythonJSON(map[string]any{"text": b.Text, "references": promptRefs})
	if err != nil {
		return nil, err
	}
	prompt := "用户补充要求（保持当前模式、权限及审批规则）：\n" + string(promptBody)
	if utf8.RuneCountInString(prompt) > 400000 {
		return nil, fault.New(422, "input_too_large", "补充消息及引用过长，请缩短后再发送")
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		c, e := r.get(ctx, tx, conversation)
		if e != nil {
			return e
		}
		if prior, replayed, e := r.instructionReplay(ctx, tx, conversation, run, b.Request, digest); replayed || e != nil {
			out = prior
			return e
		}
		ready, e := r.canReceive(ctx, tx, conversation, run)
		if e != nil {
			return e
		}
		if !ready {
			return fault.New(409, "input_not_ready", "当前运行暂不能接收补充，请保留输入稍后再试")
		}
		if c.ExecutorKind == "legacy-pi" {
			return fault.New(409, "legacy_readonly", "旧内核对话只读，请新建会话")
		}
		if c.Revision != *b.Revision {
			return conflict(c, *b.Revision)
		}
		var sequence int64
		if e = tx.QueryRowContext(ctx, "SELECT last_event_sequence FROM amadeus_runs WHERE id=?", run).Scan(&sequence); e != nil {
			return e
		}
		if sequence == 1<<63-1 {
			return fault.New(409, "event_conflict", "运行事件序列已耗尽")
		}
		mid, e := uuid()
		if e != nil {
			return e
		}
		iid, e := uuid()
		if e != nil {
			return e
		}
		stamp := r.store.timestamp()
		if _, e = tx.ExecContext(ctx, `UPDATE amadeus_conversations SET revision=revision+1,updated_at=? WHERE id=? AND revision=?`, stamp, conversation, c.Revision); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO amadeus_messages(id,conversation_id,owner_user_id,role,content,references_json,run_id,status,pinned,created_at) VALUES(?,?,?,'user',?,?,?,'pending',0,?)`, mid, conversation, r.owner, b.Text, string(values["references"]), run, stamp); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO amadeus_run_instructions(id,run_id,owner_user_id,request_id,message_id,body_sha256,prompt,status,dispatch_key,sequence,created_at) VALUES(?,?,?,?,?,?,?,'pending',NULL,?,?)`, iid, run, r.owner, b.Request, mid, digest, prompt, sequence+1, stamp); e != nil {
			return e
		}
		out, e = r.instruction(ctx, tx, conversation, run, b.Request)
		return e
	})
	return out, err
}
