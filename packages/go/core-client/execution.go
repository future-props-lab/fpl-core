package client

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (c *Client) call(ctx context.Context, session, method string, params, output any) error {
	if session == "" || len(session) > 256 {
		return fmt.Errorf("需要有效的应用会话")
	}
	return c.invoke(ctx, "/v1/applications/"+c.application+"/rpc", map[string]any{"session": session, "method": method, "params": params}, output)
}

func (c *Client) ModelOptions(ctx context.Context, session string) (protocol.ModelOptions, error) {
	var result protocol.ModelOptions
	err := c.call(ctx, session, "model.options", struct{}{}, &result)
	return result, err
}
func (c *Client) ModelReference(ctx context.Context, session, id string) (*protocol.ModelReference, error) {
	var result *protocol.ModelReference
	err := c.call(ctx, session, "model.reference", map[string]string{"id": id}, &result)
	return result, err
}
func (c *Client) ResolveModelReference(ctx context.Context, session string, reference protocol.ModelReference) (*string, error) {
	var result *string
	err := c.call(ctx, session, "model.resolve-reference", reference, &result)
	return result, err
}

func (c *Client) TranscriptionParameters(ctx context.Context, session string, input protocol.TranscriptionParameterRequest) (protocol.TranscriptionResolution, error) {
	var result protocol.TranscriptionResolution
	err := c.call(ctx, session, "model.transcription-parameters", input, &result)
	return result, err
}
func (c *Client) Submit(ctx context.Context, session string, input protocol.Execution) (protocol.Task, error) {
	input.ApplicationID = c.application
	var result protocol.Task
	err := c.call(ctx, session, "task.submit", input, &result)
	return result, err
}

// Tasks returns only this application's history for the authenticated account.
func (c *Client) Tasks(ctx context.Context, session string) ([]protocol.Task, error) {
	var result struct {
		Items []protocol.Task `json:"items"`
	}
	err := c.call(ctx, session, "task.list", struct{}{}, &result)
	return result.Items, err
}
func (c *Client) Task(ctx context.Context, session, id string) (protocol.Task, error) {
	var result protocol.Task
	err := c.call(ctx, session, "task.get", map[string]string{"id": id}, &result)
	return result, err
}

func (c *Client) FindTask(ctx context.Context, session, sessionID, requestID string) (*protocol.Task, error) {
	var result *protocol.Task
	err := c.call(ctx, session, "task.find", map[string]string{"session_id": sessionID, "request_id": requestID}, &result)
	return result, err
}
func (c *Client) FindResource(ctx context.Context, session, name, mime, sha string, size int64) (*protocol.Resource, error) {
	var result *protocol.Resource
	err := c.call(ctx, session, "resource.find", map[string]any{"name": name, "mime_type": mime, "sha256": sha, "byte_size": size}, &result)
	return result, err
}
func (c *Client) CancelTask(ctx context.Context, session, id string) (protocol.Task, error) {
	var result protocol.Task
	err := c.call(ctx, session, "task.cancel", map[string]string{"id": id}, &result)
	return result, err
}

// ContinueAgent supplies new input to the original remote task with its own receipt.
func (c *Client) ContinueAgent(ctx context.Context, session, id string, input protocol.AgentInput) (protocol.Task, error) {
	var result protocol.Task
	err := c.call(ctx, session, "task.input", map[string]any{"id": id, "input": input}, &result)
	return result, err
}
func (c *Client) TaskEvents(ctx context.Context, session, id string, after int64) ([]protocol.TaskEvent, error) {
	var result []protocol.TaskEvent
	err := c.call(ctx, session, "task.events", map[string]any{"id": id, "after": after}, &result)
	return result, err
}

// ReconcileTask queries the original issued model attempt without submitting
// a replacement. The owning Core rechecks the current account session.
func (c *Client) ReconcileTask(ctx context.Context, session, id string) (protocol.Task, error) {
	var result protocol.Task
	err := c.call(ctx, session, "task.reconcile", map[string]string{"id": id}, &result)
	return result, err
}

type UploadProgress = protocol.UploadProgress
type ResourceChunk struct {
	protocol.Resource
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
	EOF        bool   `json:"eof"`
	Data       string `json:"data_base64"`
}

func (c *Client) PutResource(ctx context.Context, session, name, mime string, data []byte) (protocol.Resource, error) {
	var result protocol.Resource
	if len(data) > 16<<20 {
		return result, fmt.Errorf("单次上传超过 16 MB，请分段上传")
	}
	err := c.call(ctx, session, "resource.put", map[string]any{"name": name, "mime_type": mime, "data_base64": base64.StdEncoding.EncodeToString(data)}, &result)
	return result, err
}
func (c *Client) BeginUpload(ctx context.Context, session, name, mime string, size int64) (UploadProgress, error) {
	var result UploadProgress
	err := c.call(ctx, session, "resource.upload.begin", map[string]any{"name": name, "mime_type": mime, "byte_size": size}, &result)
	return result, err
}
func (c *Client) AppendUpload(ctx context.Context, session, id string, offset int64, data []byte) (UploadProgress, error) {
	var result UploadProgress
	if len(data) > 1<<20 {
		return result, fmt.Errorf("上传分段超过 1 MB")
	}
	err := c.call(ctx, session, "resource.upload.append", map[string]any{"id": id, "offset": offset, "data_base64": base64.StdEncoding.EncodeToString(data)}, &result)
	return result, err
}
func (c *Client) UploadStatus(ctx context.Context, session, id string) (UploadProgress, error) {
	var result UploadProgress
	err := c.call(ctx, session, "resource.upload.status", map[string]string{"id": id}, &result)
	return result, err
}
func (c *Client) FinishUpload(ctx context.Context, session, id string) (protocol.Resource, error) {
	var result protocol.Resource
	err := c.call(ctx, session, "resource.upload.finish", map[string]string{"id": id}, &result)
	return result, err
}
func (c *Client) AbortUpload(ctx context.Context, session, id string) (bool, error) {
	var result struct {
		Aborted bool `json:"aborted"`
	}
	err := c.call(ctx, session, "resource.upload.abort", map[string]string{"id": id}, &result)
	return result.Aborted, err
}
func (c *Client) ResourceChunk(ctx context.Context, session, id string, offset int64, limit int) (ResourceChunk, error) {
	var result ResourceChunk
	err := c.call(ctx, session, "resource.chunk", map[string]any{"id": id, "offset": offset, "limit": limit}, &result)
	return result, err
}
