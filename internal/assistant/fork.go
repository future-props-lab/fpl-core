package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (r Records) forkReplay(ctx context.Context, q query, source, message, request string) (protocol.Conversation, bool, error) {
	var anchor, branch string
	err := q.QueryRowContext(ctx, "SELECT message_id,branch_id FROM amadeus_fork_receipts WHERE conversation_id=? AND request_id=? AND owner_user_id=?", source, request, r.owner).Scan(&anchor, &branch)
	if err == sql.ErrNoRows {
		return protocol.Conversation{}, false, nil
	}
	if err != nil {
		return protocol.Conversation{}, false, err
	}
	if anchor != message {
		return protocol.Conversation{}, true, fault.New(409, "idempotency_conflict", "请求 ID 已用于其他消息")
	}
	c, err := r.get(ctx, q, branch)
	return c, true, err
}

// Fork snapshots saved messages before calling providers. It holds no SQLite
// transaction during network reads; one final transaction publishes both the
// branch and the original idempotency receipt, after a fresh identity check.
func (r Records) Fork(ctx context.Context, source, message, request string) (out protocol.Conversation, err error) {
	if e := r.requireWritableHistory(source); e != nil {
		return out, e
	}
	validation, _ := json.Marshal(map[string]string{"request_id": request})
	if _, err = contracts().Normalize("MessageForkIn", validation); err != nil {
		return out, invalidInput()
	}
	parent, err := r.get(ctx, r.store.db, source)
	if err != nil {
		return out, err
	}
	if out, replayed, err := r.forkReplay(ctx, r.store.db, source, message, request); replayed || err != nil {
		return out, err
	}
	detail, err := r.Detail(ctx, source)
	if err != nil {
		return out, err
	}
	messages := []protocol.ConversationMessage{}
	found := false
	for _, m := range detail.Messages {
		if m.Role == "user" || m.Role == "assistant" {
			messages = append(messages, m)
		}
		if m.ID == message {
			found = m.Role == "user" || m.Role == "assistant"
			break
		}
	}
	if !found {
		return out, fault.New(404, "not_found", "找不到可操作的已保存消息")
	}
	type project struct{ resource, id string }
	refs := make([][]protocol.AssistantReference, len(messages))
	unique := map[project]bool{}
	for i, m := range messages {
		if err = json.Unmarshal(m.References, &refs[i]); err != nil {
			return out, err
		}
		for _, ref := range refs[i] {
			if ref.Target != nil && !ref.Target.Unsaved {
				unique[project{ref.Target.ProjectResource, ref.Target.ProjectID}] = true
			}
		}
	}
	projects := make([]project, 0, len(unique))
	for p := range unique {
		projects = append(projects, p)
	}
	sort.Slice(projects, func(i, j int) bool {
		if projects[i].resource != projects[j].resource {
			return projects[i].resource < projects[j].resource
		}
		return projects[i].id < projects[j].id
	})
	if len(projects) > 0 && r.projectRead == nil {
		return out, fault.New(503, "project_reader_unavailable", "项目引用核验端口未连接")
	}
	allowed := map[project]bool{}
	// Bound fan-out to the source contract's four reads and cancel remaining
	// work on an unavailable provider. A failure never becomes an empty branch.
	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	var first error
	var wg sync.WaitGroup
	jobs := make(chan project)
	for range min(4, len(projects)) {
		wg.Go(func() {
			for p := range jobs {
				ok, e := r.projectRead(readCtx, p.resource, p.id)
				mu.Lock()
				if e != nil && first == nil {
					first = e
					cancel()
				}
				if e == nil {
					allowed[p] = ok
				}
				mu.Unlock()
			}
		})
	}
	for _, p := range projects {
		select {
		case jobs <- p:
		case <-readCtx.Done():
		}
	}
	close(jobs)
	wg.Wait()
	if first != nil {
		return out, first
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if err = r.authorizeMutation(ctx); err != nil {
		return out, err
	}
	id, err := uuid()
	if err != nil {
		return out, err
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		if _, e := r.get(ctx, tx, source); e != nil {
			return e
		}
		if prior, replayed, e := r.forkReplay(ctx, tx, source, message, request); replayed || e != nil {
			out = prior
			return e
		}
		stamp := r.store.timestamp()
		title := []rune(parent.Title)
		if len(title) > 115 {
			title = title[:115]
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO amadeus_conversations(id,owner_user_id,user_id,executor_kind,agent_id,title,model_id,revision,created_at,updated_at) VALUES(?,?,?,'code-agent',?,?,?,0,?,?)", id, r.owner, r.user, parent.AgentID, string(title)+" · 分叉", parent.ModelID, stamp, stamp); e != nil {
			return e
		}
		var previous time.Time
		for i, m := range messages {
			created, e := time.Parse("2006-01-02T15:04:05.999999999", m.CreatedAt)
			if e != nil {
				return e
			}
			if !previous.IsZero() && !created.After(previous) {
				created = previous.Add(time.Microsecond)
			}
			previous = created
			kept := []protocol.AssistantReference{}
			for _, ref := range refs[i] {
				if ref.Target != nil && !ref.Target.Unsaved && allowed[project{ref.Target.ProjectResource, ref.Target.ProjectID}] {
					kept = append(kept, ref)
				}
			}
			encoded, e := json.Marshal(kept)
			if e != nil {
				return e
			}
			mid, e := uuid()
			if e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "INSERT INTO amadeus_messages(id,conversation_id,owner_user_id,role,content,references_json,run_id,status,created_at,pinned) VALUES(?,?,?,?,?,?,NULL,?,?,0)", mid, id, r.owner, m.Role, m.Content, string(encoded), m.Status, created.Format("2006-01-02 15:04:05.000000")); e != nil {
				return e
			}
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO amadeus_fork_receipts(conversation_id,request_id,owner_user_id,message_id,branch_id) VALUES(?,?,?,?,?)", source, request, r.owner, message, id); e != nil {
			return e
		}
		out, err = r.get(ctx, tx, id)
		return err
	})
	return out, err
}
