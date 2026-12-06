package assistant

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type actionInput struct {
	ToolName  string         `json:"tool_name"`
	Arguments map[string]any `json:"arguments"`
	RunID     *string        `json:"run_id"`
}
type decisionInput struct {
	ArgumentsSHA256 string `json:"arguments_sha256"`
	Approve         bool   `json:"approve"`
}
type answerInput struct {
	Answer string `json:"answer"`
	Note   string `json:"note"`
}

func strip(value string) string {
	return strings.TrimFunc(value, func(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f })
}
func argumentsHash(value map[string]any) (string, error) {
	b, err := jsonio.PythonJSON(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

const actionProjection = "id,tool_name,arguments_json AS arguments,arguments_sha256,status,result_json AS result,run_id,CAST(created_at AS TEXT) AS created_at,CAST(updated_at AS TEXT) AS updated_at"

func (r Records) action(ctx context.Context, q query, conversation, id string) (json.RawMessage, error) {
	rows, err := recordRows(ctx, q, "SELECT "+actionProjection+" FROM amadeus_actions WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=?", map[string]bool{"arguments": true, "result": true}, id, conversation, r.owner, r.user)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, fault.New(404, "not_found", "操作不存在")
	}
	return rows[0], nil
}

type preparedAction struct {
	input      actionInput
	args       json.RawMessage
	digest, id string
}

func prepareAction(body json.RawMessage) (preparedAction, error) {
	b, err := input[actionInput]("ActionIn", body)
	if err != nil {
		return preparedAction{}, err
	}
	if b.Arguments == nil {
		return preparedAction{}, invalidInput()
	}
	digest, err := argumentsHash(b.Arguments)
	if err != nil {
		return preparedAction{}, err
	}
	args, err := json.Marshal(b.Arguments)
	if err != nil {
		return preparedAction{}, err
	}
	id, err := uuid()
	if err != nil {
		return preparedAction{}, err
	}
	return preparedAction{input: b, args: args, digest: digest, id: id}, nil
}
func (r Records) propose(ctx context.Context, tx *sql.Tx, conversation string, prepared preparedAction) (json.RawMessage, error) {
	b := prepared.input
	if _, err := r.get(ctx, tx, conversation); err != nil {
		return nil, err
	}
	if b.RunID != nil && *b.RunID != "" {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_runs WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=? AND status='running' AND mode='agent'", *b.RunID, conversation, r.owner, r.user).Scan(&n); err != nil {
			return nil, err
		}
		if n != 1 {
			return nil, fault.New(409, "run_not_active", "运行不存在或已经结束")
		}
	}
	now := r.store.timestamp()
	if _, err := tx.ExecContext(ctx, "INSERT INTO amadeus_actions(id,conversation_id,owner_user_id,user_id,tool_name,arguments_json,arguments_sha256,status,result_json,run_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,'pending',NULL,?,?,?)", prepared.id, conversation, r.owner, r.user, b.ToolName, string(prepared.args), prepared.digest, b.RunID, now, now); err != nil {
		return nil, err
	}
	return r.action(ctx, tx, conversation, prepared.id)
}

// Propose stores the Python-compatible approval fingerprint without executing it.
func (r Records) Propose(ctx context.Context, conversation string, body json.RawMessage) (out json.RawMessage, err error) {
	if e := r.requireWritableHistory(conversation); e != nil {
		return out, e
	}
	prepared, err := prepareAction(body)
	if err != nil {
		return nil, err
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error { out, err = r.propose(ctx, tx, conversation, prepared); return err })
	return out, err
}
func (r Records) Decide(ctx context.Context, conversation, id string, body json.RawMessage) (out json.RawMessage, err error) {
	if e := r.requireWritableHistory(conversation); e != nil {
		return out, e
	}
	b, err := input[decisionInput]("ActionDecisionIn", body)
	if err != nil {
		return nil, err
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		if _, err := r.get(ctx, tx, conversation); err != nil {
			return err
		}
		var runID *string
		err := tx.QueryRowContext(ctx, "SELECT run_id FROM amadeus_actions WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=?", id, conversation, r.owner, r.user).Scan(&runID)
		if err == sql.ErrNoRows {
			return fault.New(404, "not_found", "操作不存在")
		}
		if err != nil {
			return err
		}
		if runID != nil && *runID != "" {
			var n int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_runs WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=? AND status IN ('running','waiting_approval')", *runID, conversation, r.owner, r.user).Scan(&n); err != nil {
				return err
			}
			if n != 1 {
				return fault.New(409, "run_not_active", "运行已经结束，审批已失效")
			}
		}
		status := "rejected"
		if b.Approve {
			status = "approved"
		}
		changed, err := tx.ExecContext(ctx, "UPDATE amadeus_actions SET status=?,updated_at=? WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=? AND status='pending' AND arguments_sha256=?", status, r.store.timestamp(), id, conversation, r.owner, r.user, b.ArgumentsSHA256)
		if err != nil {
			return err
		}
		n, err := changed.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fault.New(409, "approval_conflict", "操作已变更或已处理")
		}
		out, err = r.action(ctx, tx, conversation, id)
		return err
	})
	return out, err
}
func (r Records) Answer(ctx context.Context, conversation, id string, body json.RawMessage) (out json.RawMessage, err error) {
	if e := r.requireWritableHistory(conversation); e != nil {
		return out, e
	}
	b, err := input[answerInput]("QuestionAnswerIn", body)
	if err != nil {
		return nil, err
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		var options string
		var allow bool
		err := tx.QueryRowContext(ctx, "SELECT options_json,allow_text FROM amadeus_questions WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=?", id, conversation, r.owner, r.user).Scan(&options, &allow)
		if err == sql.ErrNoRows {
			return fault.New(404, "not_found", "提问不存在")
		}
		if err != nil {
			return err
		}
		var choices []string
		if err = json.Unmarshal([]byte(options), &choices); err != nil {
			return err
		}
		answer := strip(b.Answer)
		found := false
		for _, choice := range choices {
			if choice == answer {
				found = true
			}
		}
		if !allow && (!found || len(choices) == 0) {
			return fault.New(422, "invalid_answer", "答案不在可选范围")
		}
		value, err := json.Marshal(map[string]string{"answer": answer, "note": strip(b.Note)})
		if err != nil {
			return err
		}
		changed, err := tx.ExecContext(ctx, "UPDATE amadeus_questions SET status='answered',answer_json=?,updated_at=? WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=? AND status='pending'", string(value), r.store.timestamp(), id, conversation, r.owner, r.user)
		if err != nil {
			return err
		}
		n, err := changed.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fault.New(409, "question_conflict", "提问已经回答")
		}
		out, err = r.question(ctx, tx, conversation, id)
		if err != nil {
			return err
		}
		return nil
	})
	return out, err
}
