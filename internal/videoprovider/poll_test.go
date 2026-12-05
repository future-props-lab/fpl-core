package videoprovider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAutoDLPollStatesNeverInventsCompletion(t *testing.T) {
	for _, tc := range []struct {
		status, extra, want string
		err                 bool
	}{{"queued", "", "pending", false}, {"pending", "", "pending", false}, {"running", "", "processing", false}, {"processing", "", "processing", false}, {"failed", "", "failed", false}, {"cancelled", "", "failed", false}, {"canceled", "", "failed", false}, {"error", "", "failed", false}, {"completed", `,"results":[{"type":"image","url":"https://private/image"}]`, "unknown", true}, {"completed", `,"outputs":[{"type":"video","url":"https://private/video"}]`, "unknown", true}, {"unknown", "", "unknown", true}, {"success", `,"results":[{"type":"video","url":"https://private/video"}]`, "completed", false}} {
		t.Run(tc.status+tc.want, func(t *testing.T) {
			c := client(t, AutoDL, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"code":"success","data":{"status":%q%s}}`, tc.status, tc.extra)
			})
			o, e := c.Poll(context.Background(), access(), "id")
			if o.State() != tc.want || (e != nil) != tc.err {
				t.Fatalf("state %s safe error %v", o.State(), e)
			}
		})
	}
}
func TestZealmanFiniteObservationRecovery(t *testing.T) {
	type reply struct {
		path, body string
		status     int
	}
	for _, tc := range []struct {
		name         string
		replies      []reply
		state, phase string
		err          bool
	}{
		{"normal-running", []reply{{"/api/workflow/result", `{"pending":true}`, 200}, {"/api/comfy/proxy/history", `{}`, 200}, {"/api/tasks/id", `{"task":{"status":"running","progress":25}}`, 200}, {"/api/comfy/proxy/queue", `{"queue_running":[[1,"id",{}]]}`, 200}}, "processing", "running", false},
		{"queue-priority", []reply{{"/api/workflow/result", `{"pending":true}`, 200}, {"/api/comfy/proxy/history", `{}`, 200}, {"/api/tasks/id", `{"status":"running","progress":true}`, 200}, {"/api/comfy/proxy/queue", `{"queue_pending":[[1,"other"],[2,"id"]],"queue_running":[[1,"id"]]}`, 200}}, "pending", "queued", false},
		{"missing-optional-telemetry", []reply{{"/api/workflow/result", `{"pending":true}`, 200}, {"/api/comfy/proxy/history", `{}`, 200}, {"/api/tasks/id", `{}`, 404}, {"/api/comfy/proxy/queue", `{}`, 404}}, "pending", "unknown", false},
		{"transient-result-recovered", []reply{{"/api/workflow/result", `{}`, 503}, {"/api/tasks/id", `{"task":{"status":"running"}}`, 200}, {"/api/comfy/proxy/queue", `{}`, 404}}, "processing", "running", false},
		{"transient-history-recovered", []reply{{"/api/workflow/result", `{"pending":true}`, 200}, {"/api/comfy/proxy/history", `{}`, 429}, {"/api/tasks/id", `{"status":"completed"}`, 200}, {"/api/comfy/proxy/queue", `{}`, 404}}, "processing", "finalizing", false},
		{"transient-no-positive-evidence", []reply{{"/api/workflow/result", `{}`, 503}, {"/api/tasks/id", `{}`, 404}, {"/api/comfy/proxy/queue", `{}`, 404}}, "unknown", "unknown", true},
		{"transient-ledger-result", []reply{{"/api/workflow/result", `{}`, 503}, {"/api/tasks/id", `{"task":{"outputs":[{"type":"video","url":"/private/video"}]}}`, 200}}, "completed", "", false},
		{"history-definite-error", []reply{{"/api/workflow/result", `{"pending":true}`, 200}, {"/api/comfy/proxy/history", `{"id":{"status":{"status_str":"error","messages":[["execution_error",{"exception_message":"fixture-private-key"}]]}}}`, 200}}, "failed", "", false},
		{"finished-no-video", []reply{{"/api/workflow/result", `{"pending":false}`, 200}, {"/api/comfy/proxy/history", `{}`, 200}, {"/api/tasks/id", `{}`, 404}}, "failed", "", false},
		{"api-error-not-task-failed", []reply{{"/api/workflow/result", `{"error":"fixture-private-key"}`, 200}}, "unknown", "", true},
		{"malformed-no-recovery", []reply{{"/api/workflow/result", `{`, 200}}, "unknown", "", true},
		{"unauthorized-no-recovery", []reply{{"/api/workflow/result", `{}`, 401}}, "unknown", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			var grants atomic.Int32
			var resolves atomic.Int32
			c := client(t, Zealman, func(w http.ResponseWriter, r *http.Request) {
				i := int(n.Add(1)) - 1
				if i >= len(tc.replies) {
					t.Error("unbounded request/retry")
					w.WriteHeader(500)
					return
				}
				reply := tc.replies[i]
				if r.Method != "GET" || r.URL.Path != reply.path {
					t.Error("wrong observation chain")
				}
				w.WriteHeader(reply.status)
				fmt.Fprint(w, reply.body)
			})
			a := access()
			a.Authorize = func(context.Context) error { grants.Add(1); return nil }
			a.ResolveCredential = func(context.Context) (string, error) { resolves.Add(1); return "fixture-private-key", nil }
			o, e := c.Poll(context.Background(), a, "id")
			if o.State() != tc.state || (e != nil) != tc.err {
				t.Fatalf("state %s error %v", o.State(), e)
			}
			if tc.phase != "" && (o.data.Telemetry == nil || o.data.Telemetry.Phase != tc.phase) {
				t.Fatalf("wrong telemetry %v", o.data.Telemetry)
			}
			if n.Load() != int32(len(tc.replies)) || resolves.Load() != n.Load() || grants.Load() != 3*n.Load() {
				t.Fatal("missing per-hop fresh authorization or unexpected queries")
			}
			raw, _ := o.PrivateJSON()
			if strings.Contains(string(raw), "fixture-private-key") {
				t.Fatal("upstream error body leaked")
			}
			if tc.name == "queue-priority" && (o.data.Telemetry.QueuePosition != 2 || o.data.Telemetry.ReportedProgress != nil) {
				t.Fatal("invalid telemetry coercion")
			}
		})
	}
}
func TestRevocationAtEachZealmanHopStopsChain(t *testing.T) {
	for revokeAt := int32(1); revokeAt <= 4; revokeAt++ {
		t.Run(fmt.Sprint(revokeAt), func(t *testing.T) {
			var n atomic.Int32
			c := client(t, Zealman, func(w http.ResponseWriter, r *http.Request) { n.Add(1); fmt.Fprint(w, `{"pending":true}`) })
			a := access()
			a.Authorize = func(context.Context) error {
				if n.Load() >= revokeAt {
					return fmt.Errorf("fixture-private-key")
				}
				return nil
			}
			o, e := c.Poll(context.Background(), a, "known-id")
			assertFault(t, e, "authorization_revoked", true)
			if n.Load() != revokeAt || !o.HasTaskID() || o.HasResultURL() || o.State() == "failed" {
				t.Fatal("revocation lost identity or continued outbound chain")
			}
		})
	}
}
func TestTelemetryCannotCompleteTask(t *testing.T) {
	for _, queue := range []map[string]any{nil, {}} {
		info := executionInfo("id", map[string]any{"status": "completed", "progress": 100}, queue)
		if info.Phase != "finalizing" {
			t.Fatal("completion fabricated from telemetry")
		}
	}
}
