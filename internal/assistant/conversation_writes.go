package assistant

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func validRevision(v *int64) bool { return v != nil && *v >= 0 && *v < 1<<63-1 }
func invalidInput() error {
	return fault.New(422, "validation", "助手请求字段不符合接口要求")
}
func (r Records) Patch(ctx context.Context, id string, b protocol.ConversationPatch) (out protocol.Conversation, err error) {
	if e := r.requireWritableHistory(id); e != nil {
		return out, e
	}
	if !validRevision(b.ExpectedRevision) || b.Title != nil && (utf8.RuneCountInString(*b.Title) < 1 || utf8.RuneCountInString(*b.Title) > 120) {
		return out, invalidInput()
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		c, err := r.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.Revision != *b.ExpectedRevision {
			return conflict(c, *b.ExpectedRevision)
		}
		if b.Title != nil {
			c.Title = strip(*b.Title)
		}
		if b.ModelID != nil {
			c.ModelID = b.ModelID
		}
		_, err = tx.ExecContext(ctx, "UPDATE amadeus_conversations SET title=?,model_id=?,revision=revision+1,updated_at=? WHERE id=? AND owner_user_id=? AND user_id=? AND revision=?", c.Title, c.ModelID, r.store.timestamp(), id, r.owner, r.user, c.Revision)
		if err != nil {
			return err
		}
		out, err = r.get(ctx, tx, id)
		return err
	})
	return out, err
}
func validateReferences(refs []protocol.AssistantReference) error {
	if len(refs) > 20 {
		return invalidInput()
	}
	kinds := map[string]map[string]bool{"visual": {"node": true}, "video": {"clip": true}, "presentation": {"slide": true, "slide_element": true}, "thought": {"note": true}, "galgame": {"story_block": true}, "motion_compositor": {"layer": true}, "annotation": {"segment": true}, "director": {"entity": true}, "interview": {"material": true}}
	for _, v := range refs {
		if utf8.RuneCountInString(v.ID) > 120 || utf8.RuneCountInString(v.Application) > 120 || utf8.RuneCountInString(v.Name) > 200 || utf8.RuneCountInString(v.Value) > 2000 || utf8.RuneCountInString(v.Source) > 500 || v.Thumbnail != nil && utf8.RuneCountInString(*v.Thumbnail) > 400000 {
			return invalidInput()
		}
		if t := v.Target; t != nil {
			if !kinds[t.ProjectResource][t.ElementKind] || utf8.RuneCountInString(t.ProjectID) < 1 || utf8.RuneCountInString(t.ProjectID) > 120 || utf8.RuneCountInString(t.ElementID) < 1 || utf8.RuneCountInString(t.ElementID) > 120 || t.ParentID != nil && (utf8.RuneCountInString(*t.ParentID) < 1 || utf8.RuneCountInString(*t.ParentID) > 120) || (t.ElementKind == "slide_element" || t.ElementKind == "entity") && t.ParentID == nil {
				return invalidInput()
			}
		}
	}
	return nil
}
func (r Records) AddMessage(ctx context.Context, id string, b protocol.ConversationMessageIn) (out protocol.ConversationDetail, err error) {
	if e := r.requireWritableHistory(id); e != nil {
		return out, e
	}
	if !validRevision(b.ExpectedRevision) || b.Role != "user" && b.Role != "assistant" && b.Role != "tool" || utf8.RuneCountInString(b.Content) < 1 || utf8.RuneCountInString(b.Content) > 100000 {
		return out, invalidInput()
	}
	if err := validateReferences(b.References); err != nil {
		return out, err
	}
	if b.References == nil {
		b.References = []protocol.AssistantReference{}
	}
	refs, err := json.Marshal(b.References)
	if err != nil {
		return out, err
	}
	messageID, err := uuid()
	if err != nil {
		return out, err
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		c, err := r.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.ExecutorKind == "legacy-pi" {
			return fault.New(409, "legacy_readonly", "旧内核对话只读，请新建 Code Agent 对话")
		}
		if c.Revision != *b.ExpectedRevision {
			return conflict(c, *b.ExpectedRevision)
		}
		if c.Title == "新对话" && b.Role == "user" {
			title := []rune(b.Content)
			if len(title) > 48 {
				title = title[:48]
			}
			c.Title = strings.ReplaceAll(string(title), "\n", " ")
		}
		now := r.store.timestamp()
		if _, err = tx.ExecContext(ctx, "UPDATE amadeus_conversations SET title=?,revision=revision+1,updated_at=? WHERE id=? AND owner_user_id=? AND user_id=? AND revision=?", c.Title, now, id, r.owner, r.user, c.Revision); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO amadeus_messages(id,conversation_id,owner_user_id,role,content,references_json,run_id,status,pinned,created_at) VALUES(?,?,?,?,?,?,NULL,'completed',0,?)", messageID, id, r.owner, b.Role, b.Content, string(refs), now); err != nil {
			return err
		}
		out, err = r.detail(ctx, tx, id)
		return err
	})
	return out, err
}
func (r Records) Pin(ctx context.Context, id, messageID string, pinned bool) (out protocol.ConversationMessage, err error) {
	if e := r.requireWritableHistory(id); e != nil {
		return out, e
	}
	err = sqlite.Transaction(ctx, r.store.db, func(tx *sql.Tx) error {
		c, err := r.get(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.ExecutorKind == "legacy-pi" {
			return fault.New(409, "legacy_readonly", "旧内核对话只读")
		}
		result, err := tx.ExecContext(ctx, "UPDATE amadeus_messages SET pinned=? WHERE id=? AND conversation_id=? AND owner_user_id=? AND role IN ('user','assistant')", pinned, messageID, id, r.owner)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fault.New(404, "not_found", "找不到可操作的已保存消息")
		}
		detail, err := r.detail(ctx, tx, id)
		if err != nil {
			return err
		}
		for _, m := range detail.Messages {
			if m.ID == messageID {
				out = m
				return nil
			}
		}
		return fault.New(404, "not_found", "找不到可操作的已保存消息")
	})
	return out, err
}
