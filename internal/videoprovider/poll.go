package videoprovider

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"net/http"
	"net/url"
	"strings"
)

// Poll is one bounded observation cycle (AutoDL one GET, ZEALMAN at most four).
// The owner decides when to poll again. A query failure never authorizes a POST.
func (c *Client) Poll(ctx context.Context, a Access, taskID string) (Observation, error) {
	o := Observation{data: observationData{TaskID: taskID, State: "unknown"}}
	if strings.TrimSpace(taskID) == "" || len(taskID) > 4096 {
		return Observation{}, fault("invalid_task_id", false, false)
	}
	if c.kind == AutoDL {
		m, e := c.request(ctx, a, http.MethodGet, "/api/v1/comfyui/comfyui_workflow/result/"+url.PathEscape(taskID), "", nil)
		if responseOK(c.kind, m) {
			data := object(m["data"])
			status := strings.ToLower(textValue(data["status"]))
			switch status {
			case "success", "completed":
				o.setResult(videoResult(map[string]any{"results": data["results"]}))
			case "failed", "error", "cancelled", "canceled":
				o.data.State = "failed"
				o.data.ErrorCode = "upstream_failed"
			case "queued", "pending":
				o.data.State = "pending"
			case "running", "processing":
				o.data.State = "processing"
			}
		}
		if e == nil && o.resultErr != nil {
			e = fault("inline_retention_unconfirmed", true, true)
		}
		if e != nil {
			return o, e
		}
		if o.data.State == "unknown" {
			return o, fault("poll_unconfirmed", true, true)
		}
		return o, nil
	}
	query := "?prompt_id=" + url.QueryEscape(taskID)
	body, e := c.request(ctx, a, http.MethodGet, "/api/workflow/result"+query, "", nil)
	if terminal := c.zealmanResult(body, taskID); terminal != nil {
		if (terminal.State() == "unknown" || terminal.resultErr != nil) && e == nil {
			e = fault("inline_result_unconfirmed", true, true)
		}
		return *terminal, e
	}
	// Authorization revocation/cancellation must stop the finite chain immediately.
	if stopQuery(ctx, e) {
		return o, e
	}
	if e != nil && !recoverQuery(e) {
		return o, e
	}
	var original error
	if e != nil {
		original = e
	} else if !responseOK(Zealman, body) {
		return o, fault("poll_unconfirmed", true, true)
	} else {
		history, he := c.request(ctx, a, http.MethodGet, "/api/comfy/proxy/history"+query, "", nil)
		if responseOK(Zealman, history) && textValue(object(object(history[taskID])["status"])["status_str"]) == "error" {
			o.data.State = "failed"
			o.data.ErrorCode = "upstream_failed"
			return o, he
		}
		if stopQuery(ctx, he) {
			return o, he
		}
		if he != nil && !recoverQuery(he) {
			return o, he
		}
		if he != nil {
			original = he
		} else if !responseOK(Zealman, history) {
			return o, fault("poll_unconfirmed", true, true)
		}
	}
	ledger, le := c.request(ctx, a, http.MethodGet, "/api/tasks/"+url.PathEscape(taskID), "", nil)
	task := ledger
	if v, ok := ledger["task"]; ok {
		task = object(v)
	}
	if terminal := c.zealmanResult(task, taskID); terminal != nil {
		if (terminal.State() == "unknown" || terminal.resultErr != nil) && le == nil {
			le = fault("inline_result_unconfirmed", true, true)
		}
		return *terminal, le
	}
	if stopQuery(ctx, le) {
		return o, le
	}
	if le != nil || !responseOK(Zealman, ledger) {
		task = nil
	}
	if original == nil && body["pending"] == false {
		o.data.State = "failed"
		o.data.ErrorCode = "completed_without_video"
		return o, nil
	}
	queue, qe := c.request(ctx, a, http.MethodGet, "/api/comfy/proxy/queue", "", nil)
	if stopQuery(ctx, qe) {
		return o, qe
	}
	if qe != nil || !responseOK(Zealman, queue) {
		queue = nil
	}
	info := executionInfo(taskID, task, queue)
	o.data.Telemetry = &info
	switch info.Phase {
	case "running", "finalizing":
		o.data.State = "processing"
	case "queued":
		o.data.State = "pending"
	default:
		if original != nil {
			return o, original
		}
		o.data.State = "pending"
	}
	return o, nil
}
func stopQuery(ctx context.Context, e error) bool {
	if ctx.Err() != nil {
		return true
	}
	f, ok := e.(*Fault)
	return ok && (f.Code == "authorization_revoked" || f.Code == "authorization_unavailable" || f.Code == "credential_unavailable")
}
func recoverQuery(e error) bool {
	f, ok := e.(*Fault)
	return ok && contains(f.Code, "http_transient", "transport_unconfirmed", "response_interrupted")
}
func videoResult(m map[string]any) any {
	items, _ := m["results"].([]any)
	if len(items) == 0 {
		items, _ = m["outputs"].([]any)
	}
	for _, v := range items {
		item := object(v)
		if item["type"] == "video" {
			if providerresult.IsInline(item["url"]) {
				return item["url"]
			}
			if u := textValue(item["url"]); u != "" && len(u) <= 16384 {
				return u
			}
		}
	}
	return ""
}
func (c *Client) zealmanResult(m map[string]any, id string) *Observation {
	if !responseOK(Zealman, m) {
		return nil
	}
	o := Observation{data: observationData{TaskID: id, State: "unknown"}}
	if result := videoResult(m); result != "" {
		if providerresult.IsInline(result) {
			o.setResult(result)
			return &o
		}
		raw, _ := result.(string)
		base, _ := url.Parse(c.root + "/")
		u, e := url.Parse(raw)
		if e != nil {
			return nil
		}
		o.data.State = "completed"
		o.data.ResultURL = base.ResolveReference(u).String()
		return &o
	}
	if contains(textValue(m["status"]), "error", "failed", "cancelled") || truthy(m["error"]) {
		o.data.State = "failed"
		o.data.ErrorCode = "upstream_failed"
		return &o
	}
	return nil
}
func executionInfo(id string, ledger, queue map[string]any) Telemetry {
	info := Telemetry{Phase: "unknown"}
	pending := queuePosition(queue, "queue_pending", id)
	running := queuePosition(queue, "queue_running", id)
	status := textValue(ledger["status"])
	switch {
	case pending > 0:
		info.Phase = "queued"
		info.QueuePosition = pending
	case running > 0:
		info.Phase = "running"
	case status == "completed" || status == "success":
		info.Phase = "finalizing"
	case queue == nil:
		if status == "running" {
			info.Phase = "running"
		} else if status == "pending" || status == "queued" {
			info.Phase = "queued"
		}
	}
	if n, ok := ledger["progress"].(json.Number); ok && numeric(n, "0", "100") {
		if v, e := n.Float64(); e == nil {
			info.ReportedProgress = &v
		}
	}
	return info
}
func queuePosition(queue map[string]any, bucket, id string) int {
	items, _ := queue[bucket].([]any)
	for i, v := range items {
		entry, _ := v.([]any)
		if len(entry) > 1 && entry[1] == id {
			return i + 1
		}
	}
	return 0
}
