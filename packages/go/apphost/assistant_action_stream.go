package apphost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type assistantActionStreamAuthority interface {
	AssistantActionStream(context.Context, string, string, string) (*http.Response, error)
}
type assistantActionFrame struct {
	Type    string          `json:"type"`
	Text    string          `json:"text,omitempty"`
	Message string          `json:"message,omitempty"`
	Action  json.RawMessage `json:"action,omitempty"`
}

func parseAssistantActionFrame(raw []byte, id string) (assistantActionFrame, error) {
	var value assistantActionFrame
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	invalid := func() (assistantActionFrame, error) {
		return value, fault.New(503, "operation_unconfirmed", "Core执行输出回执无效；请核对原操作")
	}
	if d.Decode(&value) != nil {
		return invalid()
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return invalid()
	}
	switch value.Type {
	case "output":
		if !utf8.ValidString(value.Text) || utf8.RuneCountInString(value.Text) > 1<<20 || value.Message != "" || len(value.Action) != 0 {
			return invalid()
		}
	case "error":
		if value.Message == "" || utf8.RuneCountInString(value.Message) > 4000 || value.Text != "" || len(value.Action) != 0 {
			return invalid()
		}
	case "end":
		if value.Text != "" || value.Message != "" {
			return invalid()
		}
		var action struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if json.Unmarshal(value.Action, &action) != nil || action.ID != id {
			return invalid()
		}
		switch action.Status {
		case "completed", "failed", "unknown", "cancelled":
		default:
			return invalid()
		}
	default:
		return invalid()
	}
	return value, nil
}
func (h *Host) installAssistantActionStreams(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/amadeus/conversations/{conversation_id}/actions/{action_id}/execute/stream", func(w http.ResponseWriter, r *http.Request) {
		started := false
		write := func(data []byte) error {
			if !started {
				w.Header().Set("Content-Type", "application/x-ndjson")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.WriteHeader(200)
				started = true
			}
			if _, err := w.Write(append(data, '\n')); err != nil {
				return err
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return nil
		}
		fail := func(err error) {
			if r.Context().Err() != nil {
				return
			}
			if !started {
				fault.WriteProblem(w, r, err)
				return
			}
			message := "执行输出中断；请读取原操作记录核对，不要重试执行"
			var problem *fault.Error
			if errors.As(err, &problem) {
				message = problem.Detail
			}
			data, _ := json.Marshal(assistantActionFrame{Type: "error", Message: message})
			_ = write(data)
		}
		p, err := h.authenticate(r)
		if err != nil {
			fail(err)
			return
		}
		if p.plugin != nil || p.peer != nil {
			fail(fault.New(403, "browser_session_required", "脚本执行需要原浏览器身份"))
			return
		}
		core, ok := h.cfg.Core.(assistantActionStreamAuthority)
		if !ok {
			fail(fault.New(503, "action_unavailable", "Core执行输出端口未连接"))
			return
		}
		if err = p.Refresh(r.Context()); err != nil {
			fail(err)
			return
		}
		response, err := core.AssistantActionStream(r.Context(), p.Token, r.PathValue("conversation_id"), r.PathValue("action_id"))
		if err != nil {
			fail(err)
			return
		}
		defer response.Body.Close()
		media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if response.StatusCode != 200 || err != nil || media != "application/x-ndjson" {
			fail(fault.New(503, "operation_unconfirmed", "Core未返回受限执行输出流"))
			return
		}
		scanner := bufio.NewScanner(io.LimitReader(response.Body, (32<<20)+1))
		scanner.Buffer(make([]byte, 64<<10), 16<<20)
		var total int
		ended := false
		for scanner.Scan() {
			line := scanner.Bytes()
			total += len(line) + 1
			if total > 32<<20 {
				fail(fault.New(503, "operation_unconfirmed", "执行输出超过传输限制"))
				return
			}
			frame, err := parseAssistantActionFrame(line, r.PathValue("action_id"))
			if err != nil {
				fail(err)
				return
			}
			if err = p.Refresh(r.Context()); err != nil {
				fail(err)
				return
			}
			if err = write(line); err != nil {
				return
			}
			if frame.Type == "end" || frame.Type == "error" {
				ended = true
				break
			}
		}
		if !ended {
			fail(fault.New(503, "operation_unconfirmed", "执行输出未收到最终回执；请读取原记录核对"))
		}
	})
}
