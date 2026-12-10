// Package protocol owns the public Core service request and response contracts.
package protocol

import (
	"encoding/json"
	"slices"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Message struct {
	Role        string        `json:"role"`
	Content     string        `json:"content"`
	ResourceIDs []string      `json:"resource_ids"`
	Parts       []ContentPart `json:"parts,omitempty"`
	ToolCallID  string        `json:"tool_call_id,omitempty"`
}

// ContentPart is a Core resource reference or protocol content, never a local
// path. Adapters translate it to the selected SDK's standard content type.
type ContentPart struct {
	Type       string          `json:"type"`
	Text       string          `json:"text,omitempty"`
	ResourceID string          `json:"resource_id,omitempty"`
	Field      string          `json:"field,omitempty"`
	CallID     string          `json:"call_id,omitempty"`
	Name       string          `json:"name,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// AgentInput continues an already-issued remote task. MessageID is assigned by
// Core after a durable receipt, never taken from an HTTP caller.
type AgentInput struct {
	RequestID string        `json:"request_id"`
	Text      string        `json:"text"`
	Parts     []ContentPart `json:"parts,omitempty"`
	MessageID string        `json:"-"`
}
type Execution struct {
	RequestID     string            `json:"request_id"`
	ApplicationID string            `json:"application_id"`
	SessionID     string            `json:"session_id"`
	Kind          string            `json:"kind"`
	Capability    string            `json:"capability"`
	ConnectionID  string            `json:"connection_id"`
	Model         string            `json:"model"`
	Prompt        string            `json:"prompt"`
	Messages      []Message         `json:"messages"`
	Parameters    map[string]any    `json:"parameters"`
	ResourceIDs   []string          `json:"resource_ids"`
	Tools         []json.RawMessage `json:"tools"`
}

func (r *Execution) Normalize() error {
	r.Messages = slices.Clone(r.Messages)
	bad := func() error { return fault.New(422, "validation", "请求字段或参数不符合接口要求") }
	length := func(v string, min, max int) bool { n := utf8.RuneCountInString(v); return n >= min && n <= max }
	if !length(r.RequestID, 1, 160) || !length(r.ApplicationID, 1, 100) || !length(r.SessionID, 0, 160) || !length(r.ConnectionID, 0, 160) || !length(r.Model, 0, 160) || !length(r.Prompt, 0, 100000) {
		return bad()
	}
	if r.Kind == "" {
		r.Kind = "model"
	}
	switch r.Kind {
	case "model", "agent", "local", "integration":
	default:
		return bad()
	}
	if r.Capability == "" {
		r.Capability = "chat"
	}
	switch r.Capability {
	case "chat", "vision", "tools", "image_generation", "video_generation", "video_enhancement", "speech_synthesis", "speech_recognition", "audio_generation":
	default:
		return bad()
	}
	if len(r.Messages) > 200 || len(r.ResourceIDs) > 30 || len(r.Tools) > 100 {
		return bad()
	}
	if r.Messages == nil {
		r.Messages = []Message{}
	}
	if r.ResourceIDs == nil {
		r.ResourceIDs = []string{}
	}
	if r.Tools == nil {
		r.Tools = []json.RawMessage{}
	}
	if r.Parameters == nil {
		r.Parameters = map[string]any{}
	}
	for index := range r.Messages {
		m := &r.Messages[index]
		m.ResourceIDs = slices.Clone(m.ResourceIDs)
		if !slices.Contains([]string{"user", "assistant", "system", "developer", "tool"}, m.Role) || !length(m.Content, 0, 100000) || len(m.ResourceIDs) > 30 || len(m.Parts) > 64 || !length(m.ToolCallID, 0, 160) {
			return bad()
		}
		m.Parts = slices.Clone(m.Parts)
		for _, p := range m.Parts {
			if !slices.Contains([]string{"text", "image", "audio", "video", "file", "tool_call", "tool_result", "data"}, p.Type) || !length(p.Text, 0, 100000) || !length(p.ResourceID, 0, 160) || !length(p.Field, 0, 100) || !length(p.CallID, 0, 160) || !length(p.Name, 0, 160) {
				return bad()
			}
			if slices.Contains([]string{"image", "audio", "video", "file"}, p.Type) && p.ResourceID == "" {
				return bad()
			}
			if p.Type == "tool_call" && (p.CallID == "" || p.Name == "" || !json.Valid(p.Arguments)) {
				return bad()
			}
			if p.Type == "tool_result" && p.CallID == "" {
				return bad()
			}
			for _, raw := range []json.RawMessage{p.Arguments, p.Data} {
				if len(raw) > 2<<20 || len(raw) > 0 && !json.Valid(raw) {
					return bad()
				}
			}
		}
		if m.ResourceIDs == nil {
			m.ResourceIDs = []string{}
		}
	}
	return nil
}
