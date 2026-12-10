package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func input[T any](name string, raw json.RawMessage) (out T, err error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return out, invalidInput()
	}
	raw, err = contracts().Normalize(name, raw)
	if err != nil {
		return out, invalidInput()
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	d.UseNumber()
	if err = d.Decode(&out); err != nil {
		return out, invalidInput()
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return out, invalidInput()
	}
	return out, nil
}

// Invoke exposes only explicit record operations. Caller identity is fixed by
// Records and cannot be changed by an application payload or a stored context.
func (r Records) Invoke(ctx context.Context, method string, q protocol.AssistantRequest) (any, error) {
	if strings.HasPrefix(method, "assistant.") && !protocol.AssistantRead(method) {
		if err := r.authorizeMutation(ctx); err != nil {
			return nil, err
		}
	}
	switch method {
	case "assistant.source-history":
		if len(r.store.historical) == 0 {
			if _, e := os.Stat(filepath.Join(r.store.root, historyPlanName)); os.IsNotExist(e) {
				return map[string]any{"state": "native_not_imported"}, nil
			}
		}
		return r.store.HistorySummary(ctx)
	case "assistant.conversations":
		items, err := r.List(ctx)
		return map[string]any{"items": items}, err
	case "assistant.create":
		return r.Create(ctx)
	case "assistant.detail":
		return r.Detail(ctx, q.ConversationID)
	case "assistant.file-list":
		items, err := r.FileList(ctx, q.ConversationID)
		return map[string]any{"items": items}, err
	case "assistant.file-stat":
		file, info, err := r.OpenFile(ctx, q.ConversationID, q.FileKind, q.FileName)
		if err == nil {
			file.Close()
		}
		return info, err
	case "assistant.file-write":
		b, err := input[struct {
			Content  string `json:"content"`
			Expected string `json:"expected_sha256"`
		}]("FileWriteIn", q.Input)
		if err != nil {
			return nil, err
		}
		return r.WriteFile(ctx, q.ConversationID, q.FileKind, q.FileName, strings.NewReader(b.Content), b.Expected)
	case "assistant.fork":
		b, err := input[struct {
			RequestID string `json:"request_id"`
		}]("MessageForkIn", q.Input)
		if err != nil {
			return nil, err
		}
		return r.Fork(ctx, q.ConversationID, q.MessageID, b.RequestID)
	case "assistant.delete":
		if err := r.Delete(ctx, q.ConversationID, q.ExpectedRevision); err != nil {
			return nil, err
		}
		return map[string]bool{"deleted": true}, nil
	case "assistant.active":
		return r.Active(ctx)
	case "assistant.history":
		return r.History(ctx, q.ConversationID)
	case "assistant.run":
		return r.Run(ctx, q.ConversationID, q.RunID)
	case "assistant.instruction":
		return r.AddInstruction(ctx, q.ConversationID, q.RunID, q.Input)
	case "assistant.propose":
		return r.Propose(ctx, q.ConversationID, q.Input)
	case "assistant.decide":
		return r.Decide(ctx, q.ConversationID, q.ActionID, q.Input)
	case "assistant.answer":
		return r.Answer(ctx, q.ConversationID, q.QuestionID, q.Input)
	case "assistant.patch":
		b, err := input[protocol.ConversationPatch]("ConversationPatchIn", q.Input)
		if err != nil {
			return nil, err
		}
		return r.Patch(ctx, q.ConversationID, b)
	case "assistant.message":
		b, err := input[protocol.ConversationMessageIn]("MessageIn", q.Input)
		if err != nil {
			return nil, err
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(q.Input, &fields)
		if raw, ok := fields["references"]; ok {
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				return nil, invalidInput()
			}
			var refs []map[string]json.RawMessage
			if json.Unmarshal(raw, &refs) != nil {
				return nil, invalidInput()
			}
			for _, ref := range refs {
				for _, key := range []string{"id", "application", "name"} {
					v, ok := ref[key]
					if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
						return nil, invalidInput()
					}
				}
			}
		}
		return r.AddMessage(ctx, q.ConversationID, b)
	case "assistant.pin":
		b, err := input[struct {
			Pinned *bool `json:"pinned"`
		}]("MessagePinIn", q.Input)
		if err != nil {
			return nil, err
		}
		if b.Pinned == nil {
			return nil, invalidInput()
		}
		return r.Pin(ctx, q.ConversationID, q.MessageID, *b.Pinned)
	case "assistant.server-owned":
		return nil, fault.New(410, "server_owned_run", "运行状态由服务端执行器维护")
	case "assistant.model-turn":
		return nil, fault.New(410, "external_agent_required", "此接口已由 Code Agent 执行器替代")
	default:
		if strings.HasPrefix(method, "assistant.") {
			return nil, fault.New(503, "assistant_operation_unavailable", "助手操作尚未迁入当前执行器")
		}
		return nil, fault.New(404, "not_found", "助手操作不存在")
	}
}
