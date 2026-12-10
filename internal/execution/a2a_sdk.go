package execution

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2aclient/agentcard"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type AgentWaiting struct{ State string }

func (e *AgentWaiting) Error() string { return e.State }

// Private binding of one Core operation to an original remote interaction.
// The Card is frozen; a changed discovery response cannot move an issued task.
type a2aBinding struct {
	Version    int             `json:"version"`
	Card       json.RawMessage `json:"card"`
	CardSHA256 string          `json:"card_sha256"`
	TaskID     a2a.TaskID      `json:"task_id"`
	ContextID  string          `json:"context_id"`
	MessageID  string          `json:"message_id"`
	Seen       map[string]bool `json:"seen"`
	State      a2a.TaskState   `json:"state"`
	Chunks     int             `json:"chunks,omitempty"`
	lastSaved  string
}

func originalA2A(records []taskstore.ModelObservation) (*a2aBinding, error) {
	var found *a2aBinding
	for _, r := range records {
		var row struct {
			Binding *a2aBinding `json:"a2a_binding"`
		}
		if json.Unmarshal(r.Private, &row) == nil && row.Binding != nil {
			if row.Binding.Version != 1 {
				return nil, standardError("a2a_binding_version", true)
			}
			if found != nil && (found.CardSHA256 != row.Binding.CardSHA256 || found.TaskID != "" && found.TaskID != row.Binding.TaskID || found.ContextID != "" && found.ContextID != row.Binding.ContextID) {
				return nil, standardError("a2a_binding_conflict", true)
			}
			found = row.Binding
		}
	}
	if found == nil || found.TaskID == "" {
		return nil, standardError("a2a_original_task_unconfirmed", true)
	}
	return found, nil
}
func saveA2A(observe func(taskstore.ModelObservation) error, state *a2aBinding) error {
	raw, e := json.Marshal(map[string]any{"a2a_binding": state})
	if e == nil && hashBytes(raw) == state.lastSaved {
		return nil
	}
	if e != nil || observe == nil || observe(taskstore.ModelObservation{Private: raw, QueryEvidence: state.TaskID != ""}) != nil {
		return standardError("a2a_observation_unconfirmed", true)
	}
	state.lastSaved = hashBytes(raw)
	return nil
}
func hashBytes(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }

// One configured credential satisfies one advertised scheme. Authentication
// flows needing user interaction stay explicit instead of falling back to no auth.
func a2aAuthHeader(card *a2a.AgentCard, secret string) (string, error) {
	if len(card.SecurityRequirements) == 0 {
		return "", nil
	}
	for _, alternative := range card.SecurityRequirements {
		if len(alternative) == 0 {
			return "", nil
		}
		if len(alternative) != 1 {
			continue
		}
		for name := range alternative {
			switch scheme := card.SecuritySchemes[name].(type) {
			case a2a.HTTPAuthSecurityScheme:
				if strings.EqualFold(scheme.Scheme, "bearer") && secret != "" {
					return "", nil
				}
			case a2a.APIKeySecurityScheme:
				if scheme.Location == a2a.APIKeySecuritySchemeLocationHeader && regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`).MatchString(scheme.Name) && secret != "" {
					switch strings.ToLower(scheme.Name) {
					case "host", "cookie", "content-length", "content-type", "connection", "transfer-encoding":
						continue
					}
					return scheme.Name, nil
				}
			}
		}
	}
	return "", standardError("unsupported_agent_auth", false)
}

func (d *HTTPDriver) retainAgentChunk(ctx context.Context, r protocol.Execution, event *a2a.TaskArtifactUpdateEvent, state *a2aBinding, observe func(taskstore.ModelObservation) error) error {
	a, ok := CurrentModelAuthority(ctx)
	if !ok || d.Results == nil || event.Artifact == nil || event.Artifact.ID == "" || state.Chunks >= 1024 {
		return standardError("a2a_invalid_artifact", true)
	}
	raw, e := json.Marshal(event)
	if e != nil || len(raw) > 128<<20 {
		return standardError("a2a_output_limit", true)
	}
	slot := fmt.Sprintf("a2a-private-chunk/%d/%s", state.Chunks, hashBytes(raw))
	summary, e := d.Results.RetainStream(ctx, a.TaskID(), r.ApplicationID, slot, "application/json", bytes.NewReader(raw), a.Check, observe)
	if e != nil {
		return standardError("a2a_chunk_unconfirmed", true)
	}
	marker, _ := json.Marshal(map[string]any{"a2a_chunk": map[string]any{"artifact_id": event.Artifact.ID, "slot": slot, "append": event.Append, "last_chunk": event.LastChunk, "summary": summary}})
	if observe(taskstore.ModelObservation{Private: marker, QueryEvidence: true}) != nil {
		return standardError("a2a_chunk_unconfirmed", true)
	}
	state.Chunks++
	return saveA2A(observe, state)
}

type agentTransport struct {
	base   http.RoundTripper
	origin *url.URL
	secret string
	header string
	check  func(context.Context) error
}

func (t agentTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != t.origin.Scheme || r.URL.Host != t.origin.Host {
		return nil, fmt.Errorf("agent credential origin mismatch")
	}
	if e := t.check(r.Context()); e != nil {
		return nil, e
	}
	request := r.Clone(r.Context())
	request.Header = r.Header.Clone()
	request.Header.Del("Cookie")
	request.Header.Del("Authorization")
	if t.secret != "" {
		if t.header != "" {
			request.Header.Set(t.header, t.secret)
		} else {
			request.Header.Set("Authorization", "Bearer "+t.secret)
		}
	}
	response, e := t.base.RoundTrip(request)
	if response != nil && response.Body != nil {
		response.Body = &sdkBoundedBody{ReadCloser: response.Body, remaining: 128 << 20}
	}
	return response, e
}

func (d *HTTPDriver) a2aClient(ctx context.Context, c catalog.Connection, state *a2aBinding, check func(context.Context) error) (*a2aclient.Client, *a2a.AgentCard, error) {
	base, e := url.Parse(c.BaseURL)
	if e != nil {
		return nil, nil, standardError("invalid_connection", false)
	}
	secret, e := d.Catalog.Secret(ctx, c.CredentialRef)
	if e != nil {
		return nil, nil, standardError("credential_unreadable", false)
	}
	client := &http.Client{Transport: agentTransport{base: d.client.Transport, origin: base, secret: secret, check: check}, Timeout: time.Hour, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if len(state.Card) == 0 {
		location := strings.TrimRight(c.BaseURL, "/") + "/.well-known/agent-card.json"
		if strings.HasSuffix(base.Path, ".json") {
			location = c.BaseURL
		}
		request, e := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
		if e != nil {
			return nil, nil, standardError("invalid_agent_card", false)
		}
		response, e := client.Do(request)
		if e != nil {
			return nil, nil, standardError("agent_card_unavailable", false)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return nil, nil, standardError("agent_card_unavailable", false)
		}
		raw, e := io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
		if e != nil || len(raw) > 1<<20 {
			return nil, nil, standardError("invalid_agent_card", false)
		}
		// RawMessage is compacted/HTML-escaped when the private receipt is
		// marshaled. Hash that stable representation so a restart preserves it.
		canonical, err := json.Marshal(json.RawMessage(raw))
		if err != nil {
			return nil, nil, standardError("invalid_agent_card", false)
		}
		state.Card = canonical
		state.CardSHA256 = hashBytes(canonical)
	}
	if hashBytes(state.Card) != state.CardSHA256 {
		return nil, nil, standardError("agent_card_changed", true)
	}
	card, e := agentcard.DefaultCardParser(state.Card)
	if e != nil || len(card.SupportedInterfaces) == 0 {
		return nil, nil, standardError("unsupported_agent_card", false)
	}
	for _, endpoint := range card.SupportedInterfaces {
		if endpoint == nil {
			return nil, nil, standardError("invalid_agent_card", false)
		}
		u, e := url.Parse(endpoint.URL)
		if e != nil || u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil {
			return nil, nil, standardError("agent_endpoint_not_configured", false)
		}
	}
	header, e := a2aAuthHeader(card, secret)
	if e != nil {
		return nil, nil, e
	}
	client.Transport = agentTransport{base: d.client.Transport, origin: base, secret: secret, header: header, check: check}
	result, e := a2aclient.NewFromCard(ctx, card, a2aclient.WithDefaultsDisabled(), a2aclient.WithJSONRPCTransport(client), a2aclient.WithRESTTransport(client))
	if e != nil {
		return nil, nil, standardError("a2a_transport_unavailable", false)
	}
	return result, card, nil
}

func (d *HTTPDriver) a2aParts(ctx context.Context, r protocol.Execution) (a2a.ContentParts, error) {
	parts := a2a.ContentParts{}
	if r.Prompt != "" && len(r.Messages) == 0 {
		parts = append(parts, a2a.NewTextPart(r.Prompt))
	}
	ids := append([]string(nil), r.ResourceIDs...)
	for _, m := range r.Messages {
		if m.Content != "" {
			parts = append(parts, a2a.NewTextPart(m.Content))
		}
		ids = append(ids, m.ResourceIDs...)
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				parts = append(parts, a2a.NewTextPart(p.Text))
			case "data":
				var value any
				if json.Unmarshal(p.Data, &value) != nil {
					return nil, standardError("invalid_input", false)
				}
				parts = append(parts, a2a.NewDataPart(value))
			case "image", "audio", "video", "file":
				ids = append(ids, p.ResourceID)
			default:
				return nil, standardError("unsupported_agent_content", false)
			}
		}
	}
	total := int64(0)
	for _, id := range ids {
		f, info, e := d.inputResource(ctx, r.ApplicationID, id)
		if e != nil {
			return nil, standardError("invalid_input", false)
		}
		total += info.ByteSize
		if total > 20<<20 {
			f.Close()
			return nil, standardError("input_too_large", false)
		}
		raw, e := io.ReadAll(io.LimitReader(f, 20<<20+1))
		f.Close()
		if e != nil || int64(len(raw)) != info.ByteSize {
			return nil, standardError("invalid_input", false)
		}
		part := a2a.NewRawPart(raw)
		part.Filename = info.Name
		part.MediaType = info.MIMEType
		parts = append(parts, part)
	}
	return parts, nil
}

func (d *HTTPDriver) executeA2A(ctx context.Context, r protocol.Execution, c catalog.Connection, emit Emit, state *a2aBinding, reply *protocol.AgentInput, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	authority, ok := CurrentModelAuthority(ctx)
	if !ok || observe == nil {
		return nil, standardError("model_authority_required", false)
	}
	initial := state == nil
	if initial {
		state = &a2aBinding{Version: 1, MessageID: a2a.NewMessageID(), Seen: map[string]bool{}}
	}
	if state.Seen == nil {
		state.Seen = map[string]bool{}
	}
	client, card, e := d.a2aClient(ctx, c, state, authority.Check)
	if e != nil {
		return nil, e
	}
	var remote *a2a.Task
	if !initial {
		remote, e = client.GetTask(ctx, &a2a.GetTaskRequest{ID: state.TaskID})
		if e != nil {
			return nil, standardError("a2a_query_unconfirmed", true)
		}
		if e = checkRemote(state, remote); e != nil {
			return nil, e
		}
	}
	if initial || reply != nil && (remote.Status.State == a2a.TaskStateInputRequired || remote.Status.State == a2a.TaskStateAuthRequired) {
		var parts a2a.ContentParts
		messageID := state.MessageID
		if reply != nil {
			parts, e = d.a2aParts(ctx, protocol.Execution{ApplicationID: r.ApplicationID, Messages: []protocol.Message{{Role: "user", Content: reply.Text, Parts: reply.Parts}}})
			if e != nil {
				return nil, e
			}
			messageID = reply.MessageID
		} else {
			parts, e = d.a2aParts(ctx, r)
			if e != nil {
				return nil, e
			}
		}
		message := a2a.NewMessage(a2a.MessageRoleUser, parts...)
		message.ID = messageID
		message.TaskID = state.TaskID
		message.ContextID = state.ContextID
		if e = saveA2A(observe, state); e != nil {
			return nil, e
		}
		request := &a2a.SendMessageRequest{Message: message, Config: &a2a.SendMessageConfig{ReturnImmediately: true}}
		if card.Capabilities.Streaming {
			for event, err := range client.SendStreamingMessage(ctx, request) {
				if err != nil {
					if state.TaskID == "" {
						return nil, standardError("a2a_send_unconfirmed", true)
					}
					break
				}
				info := event.TaskInfo()
				if info.TaskID != "" {
					if state.TaskID != "" && state.TaskID != info.TaskID || state.ContextID != "" && info.ContextID != "" && state.ContextID != info.ContextID {
						return nil, standardError("a2a_task_conflict", true)
					}
					state.TaskID = info.TaskID
					state.ContextID = info.ContextID
					if e = saveA2A(observe, state); e != nil {
						return nil, e
					}
				}
				switch v := event.(type) {
				case *a2a.Message:
					if e = d.emitAgentMessage(v, state, emit); e != nil {
						return nil, e
					}
					if state.TaskID == "" {
						return d.a2aDeliver(ctx, r, []*a2a.Artifact{{ID: a2a.ArtifactID(v.ID), Parts: v.Parts}}, state, observe)
					}
				case *a2a.Task:
					remote = v
				case *a2a.TaskStatusUpdateEvent:
					remote = &a2a.Task{ID: v.TaskID, ContextID: v.ContextID, Status: v.Status}
				case *a2a.TaskArtifactUpdateEvent:
					if e = d.retainAgentChunk(ctx, r, v, state, observe); e != nil {
						return nil, e
					}
				}
			}
		} else {
			response, err := client.SendMessage(ctx, request)
			if err != nil {
				return nil, standardError("a2a_send_unconfirmed", true)
			}
			switch v := response.(type) {
			case *a2a.Message:
				if e = d.emitAgentMessage(v, state, emit); e != nil {
					return nil, e
				}
				return d.a2aDeliver(ctx, r, []*a2a.Artifact{{ID: a2a.ArtifactID(v.ID), Parts: v.Parts}}, state, observe)
			case *a2a.Task:
				remote = v
				state.TaskID = v.ID
				state.ContextID = v.ContextID
			default:
				return nil, standardError("a2a_invalid_result", true)
			}
		}
		if state.TaskID == "" {
			return nil, standardError("a2a_original_task_unconfirmed", true)
		}
		if e = saveA2A(observe, state); e != nil {
			return nil, e
		}
	}
	if !initial && reply == nil && card.Capabilities.Streaming && remote != nil && (remote.Status.State == a2a.TaskStateWorking || remote.Status.State == a2a.TaskStateSubmitted) {
		for event, err := range client.SubscribeToTask(ctx, &a2a.SubscribeToTaskRequest{ID: state.TaskID}) {
			if err != nil {
				break
			}
			info := event.TaskInfo()
			if info.TaskID != state.TaskID || info.ContextID != "" && info.ContextID != state.ContextID {
				return nil, standardError("a2a_task_conflict", true)
			}
			switch v := event.(type) {
			case *a2a.TaskArtifactUpdateEvent:
				if e = d.retainAgentChunk(ctx, r, v, state, observe); e != nil {
					return nil, e
				}
			case *a2a.TaskStatusUpdateEvent:
				remote = &a2a.Task{ID: v.TaskID, ContextID: v.ContextID, Status: v.Status}
			case *a2a.Task:
				remote = v
			case *a2a.Message:
				if e = d.emitAgentMessage(v, state, emit); e != nil {
					return nil, e
				}
			}
		}
		remote = nil // Final truth always comes from GetTask, never an incomplete stream.
	}
	for {
		if remote == nil {
			remote, e = client.GetTask(ctx, &a2a.GetTaskRequest{ID: state.TaskID})
			if e != nil {
				return nil, standardError("a2a_query_unconfirmed", true)
			}
		}
		if e = checkRemote(state, remote); e != nil {
			return nil, e
		}
		state.State = remote.Status.State
		if remote.Status.Message != nil {
			if e = d.emitAgentMessage(remote.Status.Message, state, emit); e != nil {
				return nil, e
			}
		}
		if e = saveA2A(observe, state); e != nil {
			return nil, e
		}
		switch remote.Status.State {
		case a2a.TaskStateCompleted:
			// A final task snapshot supplies whole artifacts, not unconfirmed SSE chunks.
			full, err := client.GetTask(ctx, &a2a.GetTaskRequest{ID: state.TaskID})
			if err != nil || checkRemote(state, full) != nil || full.Status.State != a2a.TaskStateCompleted {
				return nil, standardError("a2a_final_snapshot_unconfirmed", true)
			}
			return d.a2aDeliver(ctx, r, full.Artifacts, state, observe)
		case a2a.TaskStateInputRequired, a2a.TaskStateAuthRequired:
			status := "waiting_input"
			if remote.Status.State == a2a.TaskStateAuthRequired {
				status = "waiting_auth"
			}
			raw, _ := json.Marshal(map[string]any{"agent_state": status, "provider_task_id": state.TaskID, "context_id": state.ContextID, "resources": []protocol.Resource{}})
			return raw, &AgentWaiting{State: status}
		case a2a.TaskStateFailed, a2a.TaskStateRejected, a2a.TaskStateCanceled:
			return nil, &OutcomeError{Code: "a2a_task_ended", Message: "远程智能体确认任务已结束：" + string(remote.Status.State)}
		case a2a.TaskStateSubmitted, a2a.TaskStateWorking:
		default:
			return nil, standardError("a2a_unknown_state", true)
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, standardError("a2a_query_unconfirmed", true)
		case <-timer.C:
		}
		remote = nil
	}
}
func checkRemote(state *a2aBinding, t *a2a.Task) error {
	if t == nil || t.ID == "" || state.TaskID != "" && t.ID != state.TaskID || state.ContextID != "" && t.ContextID != state.ContextID {
		return standardError("a2a_task_conflict", true)
	}
	return nil
}
func (d *HTTPDriver) emitAgentMessage(m *a2a.Message, state *a2aBinding, emit Emit) error {
	if m == nil || m.Role != a2a.MessageRoleAgent {
		return nil
	}
	key := m.ID
	if key == "" {
		raw, _ := json.Marshal(m.Parts)
		key = hashBytes(raw)
	}
	if state.Seen[key] {
		return nil
	}
	for _, part := range m.Parts {
		if text := part.Text(); text != "" {
			if e := emit(text); e != nil {
				return e
			}
		}
	}
	state.Seen[key] = true
	return nil
}
func (d *HTTPDriver) a2aDeliver(ctx context.Context, r protocol.Execution, artifacts []*a2a.Artifact, state *a2aBinding, observe func(taskstore.ModelObservation) error) (json.RawMessage, error) {
	out := []protocol.Resource{}
	data := []any{}
	if len(artifacts) > 64 {
		return nil, standardError("a2a_output_limit", true)
	}
	for _, artifact := range artifacts {
		if artifact == nil || artifact.ID == "" || len(artifact.Parts) > 64 {
			return nil, standardError("a2a_invalid_artifact", true)
		}
		for i, part := range artifact.Parts {
			if part == nil {
				return nil, standardError("a2a_invalid_artifact", true)
			}
			slot := fmt.Sprintf("a2a/%s/%d", artifact.ID, i)
			switch value := part.Content.(type) {
			case a2a.Text:
				data = append(data, map[string]any{"artifact_id": artifact.ID, "text": string(value)})
			case a2a.Data:
				data = append(data, map[string]any{"artifact_id": artifact.ID, "data": value.Value})
			case a2a.Raw:
				a, _ := CurrentModelAuthority(ctx)
				prior, present, e := d.Results.RecoverIfPresent(ctx, slotTask(a.TaskID(), slot), r.ApplicationID, a.Check, observe)
				if e != nil {
					return nil, standardError("a2a_artifact_unconfirmed", true)
				}
				if present {
					if prior.SHA256 != hashBytes(value) || prior.ByteSize != int64(len(value)) {
						return nil, standardError("a2a_artifact_conflict", true)
					}
					out = append(out, prior)
					continue
				}
				resource, e := d.saveStream(ctx, r, slot, part.MediaType, bytes.NewReader(value), observe)
				if e != nil {
					return nil, e
				}
				out = append(out, resource)
			case a2a.URL:
				a, _ := CurrentModelAuthority(ctx)
				if e := saveStandard(observe, standardRecord{Slot: slot, URL: string(value)}, true); e != nil {
					return nil, e
				}
				resource, e := d.Results.MaterializeMedia(ctx, slotTask(a.TaskID(), slot), r.ApplicationID, string(value), a.Check, observe)
				if e != nil {
					return nil, standardError("a2a_artifact_unconfirmed", true)
				}
				out = append(out, resource)
			default:
				return nil, standardError("a2a_unsupported_artifact", true)
			}
		}
	}
	return json.Marshal(map[string]any{"agent_state": "completed", "provider_task_id": state.TaskID, "context_id": state.ContextID, "artifacts": data, "resources": out})
}
