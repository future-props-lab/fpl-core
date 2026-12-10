package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func (o OwnedRun) requireRunning(ctx context.Context, q query) error {
	status, retired, err := o.owned(ctx, q)
	if err != nil {
		return err
	}
	if retired || status != "running" {
		return fault.New(409, "run_not_active", "运行已停止或等待确认")
	}
	return nil
}

// CheckRunning lets an owned tool adapter recheck the same private lease before
// reads or effects. It cannot reconstruct ownership from a public run ID.
func (o OwnedRun) CheckRunning(ctx context.Context) error {
	return o.requireRunning(ctx, o.records.store.db)
}

// Propose keeps the pending action and waiting transition in one transaction.
// It never executes the proposed effect or revives an existing native job.
func (o OwnedRun) Propose(ctx context.Context, name string, arguments json.RawMessage) (out json.RawMessage, err error) {
	raw, err := json.Marshal(map[string]any{"tool_name": name, "arguments": arguments, "run_id": o.id})
	if err != nil {
		return nil, err
	}
	prepared, err := prepareAction(raw)
	if err != nil {
		return nil, err
	}
	if err = o.records.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	err = sqlite.Transaction(ctx, o.records.store.db, func(tx *sql.Tx) error {
		if err := o.requireRunning(ctx, tx); err != nil {
			return err
		}
		out, err = o.records.propose(ctx, tx, o.conversation, prepared)
		if err != nil {
			return err
		}
		return o.pause(ctx, tx, "waiting_approval")
	})
	return out, err
}

type questionInput struct {
	ToolCall  string   `json:"tool_call_id"`
	Prompt    string   `json:"prompt"`
	Options   []string `json:"options"`
	AllowText bool     `json:"allow_text"`
}

const questionProjection = "id,run_id,tool_call_id,prompt,options_json AS options,allow_text,status,answer_json AS answer,CAST(created_at AS TEXT) AS created_at,CAST(updated_at AS TEXT) AS updated_at"

func (r Records) question(ctx context.Context, q query, conversation, id string) (json.RawMessage, error) {
	rows, err := recordRows(ctx, q, "SELECT "+questionProjection+" FROM amadeus_questions WHERE id=? AND conversation_id=? AND owner_user_id=? AND user_id=?", map[string]bool{"options": true, "answer": true}, id, conversation, r.owner, r.user)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, fault.New(404, "not_found", "提问不存在")
	}
	return rows[0], nil
}

func (o OwnedRun) Ask(ctx context.Context, raw json.RawMessage) (out json.RawMessage, err error) {
	b, err := input[questionInput]("QuestionIn", raw)
	if err != nil {
		return nil, err
	}
	if len(b.Options) == 0 && !b.AllowText {
		return nil, fault.New(422, "invalid_question", "提问必须允许回答")
	}
	seen := map[string]bool{}
	for i, option := range b.Options {
		option = strip(option)
		if option == "" || utf8.RuneCountInString(option) > 120 || seen[option] {
			return nil, fault.New(422, "invalid_question", "提问选项无效")
		}
		seen[option] = true
		b.Options[i] = option
	}
	id, err := uuid()
	if err != nil {
		return nil, err
	}
	options, err := json.Marshal(b.Options)
	if err != nil {
		return nil, err
	}
	if err = o.records.authorizeMutation(ctx); err != nil {
		return nil, err
	}
	err = sqlite.Transaction(ctx, o.records.store.db, func(tx *sql.Tx) error {
		if err := o.requireRunning(ctx, tx); err != nil {
			return err
		}
		r := o.records
		stamp := r.store.timestamp()
		if _, err := tx.ExecContext(ctx, "INSERT INTO amadeus_questions(id,conversation_id,run_id,owner_user_id,user_id,tool_call_id,prompt,options_json,allow_text,status,answer_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,'pending',NULL,?,?)", id, o.conversation, o.id, r.owner, r.user, b.ToolCall, strip(b.Prompt), string(options), b.AllowText, stamp, stamp); err != nil {
			return err
		}
		if err := o.pause(ctx, tx, "waiting_question"); err != nil {
			return err
		}
		out, err = r.question(ctx, tx, o.conversation, id)
		return err
	})
	return out, err
}

func (o OwnedRun) pause(ctx context.Context, tx *sql.Tx, status string) error {
	if err := o.requireRunning(ctx, tx); err != nil {
		return err
	}
	r := o.records
	stamp := r.store.timestamp()
	response, err := r.saveOwnedPartial(ctx, tx, o.id, status, stamp)
	if err != nil {
		return err
	}
	if err = closeOwnedInstructions(ctx, tx, o.id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE amadeus_runs SET status=?,active_owner_key=NULL,response_message_id=?,finished_at=?,updated_at=? WHERE id=?", status, response, stamp, stamp, o.id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE amadeus_go_run_ownership SET retired_at=? WHERE run_id=?", stamp, o.id)
	if err == nil {
		r.store.inputReady.Delete(o.id)
	}
	return err
}

func (r Records) saveOwnedPartial(ctx context.Context, tx *sql.Tx, id, status, stamp string) (response sql.NullString, err error) {
	var partial, config string
	if err = tx.QueryRowContext(ctx, "SELECT partial_text,response_message_id,execution_config FROM amadeus_runs WHERE id=? AND owner_user_id=? AND user_id=?", id, r.owner, r.user).Scan(&partial, &response, &config); err != nil {
		return response, err
	}
	var saved struct {
		Images []protocol.AssistantGeneratedImage `json:"generated_images"`
	}
	if err = json.Unmarshal([]byte(config), &saved); err != nil {
		return response, err
	}
	refs := []protocol.AssistantReference{}
	for _, image := range saved.Images {
		refs = append(refs, protocol.AssistantReference{ID: "file:outputs:" + image.Name, Application: "amadeus", Name: image.Name, Value: image.Name, Source: "outputs"})
	}
	encodedRefs, err := json.Marshal(refs)
	if err != nil {
		return response, err
	}
	if (partial != "" || len(refs) > 0) && !response.Valid {
		mid, err := uuid()
		if err != nil {
			return response, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO amadeus_messages(id,conversation_id,owner_user_id,role,content,references_json,run_id,status,pinned,created_at) SELECT ?,conversation_id,owner_user_id,'assistant',?,?,id,?,0,? FROM amadeus_runs WHERE id=?", mid, partial, string(encodedRefs), status, stamp, id); err != nil {
			return response, err
		}
		response = sql.NullString{String: mid, Valid: true}
	}
	return response, nil
}
