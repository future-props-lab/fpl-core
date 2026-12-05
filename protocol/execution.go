// Package protocol owns the public Core service request and response contracts.
package protocol

import (
	"encoding/json"
	"slices"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Message struct {
	Role        string   `json:"role"`
	Content     string   `json:"content"`
	ResourceIDs []string `json:"resource_ids"`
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
	case "chat", "vision", "tools", "image_generation", "video_generation", "video_enhancement", "speech_synthesis", "speech_recognition", "voice", "audio_generation":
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
		if (m.Role != "user" && m.Role != "assistant") || !length(m.Content, 0, 100000) || len(m.ResourceIDs) > 5 {
			return bad()
		}
		if m.ResourceIDs == nil {
			m.ResourceIDs = []string{}
		}
	}
	return nil
}
