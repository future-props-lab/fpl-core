package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type Records struct {
	store       *Store
	owner, user string
	authorize   func(context.Context) error
	projectRead func(context.Context, string, string) (bool, error)
}

func (s *Store) Records(owner, user string) (Records, error) {
	if owner == "" || user == "" {
		return Records{}, fault.New(401, "unauthorized", "助手账号归属缺失")
	}
	return Records{store: s, owner: owner, user: user}, nil
}

// WithAuthorization binds a fresh authenticated request check. It is supplied
// by Core's HTTP/RPC adapter, never decoded from operation arguments.
func (r Records) WithAuthorization(check func(context.Context) error) Records {
	r.authorize = check
	return r
}

// WithProjectReader uses the business provider's current ownership rules. The
// callback is an authenticated adapter port, never a list supplied in a fork.
func (r Records) WithProjectReader(read func(context.Context, string, string) (bool, error)) Records {
	r.projectRead = read
	return r
}
func (r Records) authorizeMutation(ctx context.Context) error {
	if r.authorize != nil {
		return r.authorize(ctx)
	}
	return ctx.Err()
}

type query interface {
	sqlite.RowQuery
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

const conversationColumns = "id,executor_kind,agent_id,title,model_id,revision,CAST(created_at AS TEXT),CAST(updated_at AS TEXT)"

type scanner interface{ Scan(...any) error }

func conversation(row scanner) (c protocol.Conversation, err error) {
	err = row.Scan(&c.ID, &c.ExecutorKind, &c.AgentID, &c.Title, &c.ModelID, &c.Revision, &c.CreatedAt, &c.UpdatedAt)
	if err == sql.ErrNoRows {
		err = fault.New(404, "not_found", "对话不存在")
	}
	if err != nil {
		return c, err
	}
	c.CreatedAt, err = wireTime(c.CreatedAt)
	if err != nil {
		return c, err
	}
	c.UpdatedAt, err = wireTime(c.UpdatedAt)
	return c, err
}
func wireTime(value string) (string, error) {
	var parsed time.Time
	var err error
	for _, layout := range []string{"2006-01-02 15:04:05.999999999", time.RFC3339Nano, "2006-01-02T15:04:05.999999999"} {
		parsed, err = time.Parse(layout, value)
		if err == nil {
			break
		}
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(parsed.UTC().Format("2006-01-02T15:04:05.000000"), ".000000"), nil
}
func (r Records) get(ctx context.Context, q query, id string) (protocol.Conversation, error) {
	c, e := conversation(q.QueryRowContext(ctx, "SELECT "+conversationColumns+" FROM amadeus_conversations WHERE id=? AND owner_user_id=? AND user_id=?", id, r.owner, r.user))
	c.ObservationOnly = r.store.HistoryReadOnly(id)
	return c, e
}
func (r Records) List(ctx context.Context) ([]protocol.ConversationSummary, error) {
	// Load the list before querying latest runs: SQLite deliberately uses one
	// connection, so nested open cursors would block on their own connection.
	rows, err := r.store.db.QueryContext(ctx, "SELECT "+conversationColumns+" FROM amadeus_conversations WHERE owner_user_id=? AND user_id=? ORDER BY updated_at DESC,id", r.owner, r.user)
	if err != nil {
		return nil, err
	}
	items := []protocol.ConversationSummary{}
	for rows.Next() {
		c, err := conversation(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		c.ObservationOnly = r.store.HistoryReadOnly(c.ID)
		items = append(items, protocol.ConversationSummary{Conversation: c, Projects: []protocol.ConversationProject{}})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i := range items {
		var contexts string
		var status string
		err = r.store.db.QueryRowContext(ctx, "SELECT context_json,status FROM amadeus_runs WHERE conversation_id=? AND owner_user_id=? AND user_id=? ORDER BY created_at DESC,id DESC LIMIT 1", items[i].ID, r.owner, r.user).Scan(&contexts, &status)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		items[i].LatestRunStatus = &status
		var values []map[string]any
		if err = json.Unmarshal([]byte(contexts), &values); err != nil {
			return nil, err
		}
		positions := map[[2]string]int{}
		for _, v := range values {
			resource, _ := v["projectResource"].(string)
			id, _ := v["projectId"].(string)
			if resource == "" || id == "" {
				continue
			}
			title, _ := v["title"].(string)
			title = strip(title)
			if title == "" {
				title = id
			}
			p := protocol.ConversationProject{Resource: resource, ID: id, Title: title}
			key := [2]string{resource, id}
			if j, ok := positions[key]; ok {
				items[i].Projects[j] = p
			} else {
				positions[key] = len(items[i].Projects)
				items[i].Projects = append(items[i].Projects, p)
			}
		}
	}
	return items, nil
}
func (r Records) Create(ctx context.Context) (protocol.Conversation, error) {
	id, err := uuid()
	if err != nil {
		return protocol.Conversation{}, err
	}
	now := r.store.timestamp()
	_, err = r.store.db.ExecContext(ctx, "INSERT INTO amadeus_conversations(id,owner_user_id,user_id,executor_kind,agent_id,title,model_id,revision,created_at,updated_at) VALUES(?,?,?,'code-agent',NULL,'新对话',NULL,0,?,?)", id, r.owner, r.user, now, now)
	if err != nil {
		return protocol.Conversation{}, err
	}
	return r.get(ctx, r.store.db, id)
}
func (r Records) Detail(ctx context.Context, id string) (protocol.ConversationDetail, error) {
	return r.detail(ctx, r.store.db, id)
}
func (r Records) detail(ctx context.Context, q query, id string) (out protocol.ConversationDetail, err error) {
	out.Conversation, err = r.get(ctx, q, id)
	if err != nil {
		return out, err
	}
	out.Messages = []protocol.ConversationMessage{}
	rows, err := q.QueryContext(ctx, "SELECT id,role,content,references_json,run_id,status,pinned,CAST(created_at AS TEXT) FROM amadeus_messages WHERE conversation_id=? AND owner_user_id=? ORDER BY created_at,id", id, r.owner)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var m protocol.ConversationMessage
		var refs string
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &refs, &m.RunID, &m.Status, &m.Pinned, &m.CreatedAt); err != nil {
			rows.Close()
			return out, err
		}
		if !json.Valid([]byte(refs)) {
			rows.Close()
			return out, fault.New(500, "invalid_record", "助手引用记录不可读")
		}
		m.References, err = referenceOutput(json.RawMessage(refs))
		if err != nil {
			rows.Close()
			return out, err
		}
		m.CreatedAt, err = wireTime(m.CreatedAt)
		if err != nil {
			rows.Close()
			return out, err
		}
		out.Messages = append(out.Messages, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	out.Actions, err = recordRows(ctx, q, "SELECT id,tool_name,arguments_json AS arguments,arguments_sha256,status,result_json AS result,run_id,CAST(created_at AS TEXT) AS created_at,CAST(updated_at AS TEXT) AS updated_at FROM amadeus_actions WHERE conversation_id=? AND owner_user_id=? AND user_id=? ORDER BY created_at,id", map[string]bool{"arguments": true, "result": true}, id, r.owner, r.user)
	if err != nil {
		return out, err
	}
	out.Questions, err = recordRows(ctx, q, "SELECT id,run_id,tool_call_id,prompt,options_json AS options,allow_text,status,answer_json AS answer,CAST(created_at AS TEXT) AS created_at,CAST(updated_at AS TEXT) AS updated_at FROM amadeus_questions WHERE conversation_id=? AND owner_user_id=? AND user_id=? ORDER BY created_at,id", map[string]bool{"options": true, "answer": true}, id, r.owner, r.user)
	return out, err
}
func recordRows(ctx context.Context, q sqlite.RowQuery, statement string, fields map[string]bool, args ...any) ([]json.RawMessage, error) {
	rows, err := sqlite.JSONRows(ctx, q, statement, fields, args...)
	if err != nil {
		return nil, err
	}
	out := []json.RawMessage{}
	for _, row := range rows {
		if refs, ok := row["references"]; ok {
			raw, err := json.Marshal(refs)
			if err != nil {
				return nil, err
			}
			projected, err := referenceOutput(raw)
			if err != nil {
				return nil, err
			}
			row["references"] = projected
		}
		for _, key := range []string{"created_at", "updated_at", "heartbeat_at", "finished_at"} {
			if value, ok := row[key].(string); ok {
				row[key], err = wireTime(value)
				if err != nil {
					return nil, err
				}
			}
		}
		if value, ok := row["allow_text"].(int64); ok {
			row["allow_text"] = value != 0
		}
		b, err := json.Marshal(row)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}
func conflict(c protocol.Conversation, expected int64) error {
	return fault.Revision(expected, c.Revision, c)
}
