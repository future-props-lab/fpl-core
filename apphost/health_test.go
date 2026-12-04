package apphost

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestApplicationReadinessPreservesPluginAndGoContracts(t *testing.T) {
	for _, application := range []string{"dsh-visual-workshop", "dsh-video-editor", "dsh-presentation-workshop", "dsh-thought-workshop"} {
		for _, ready := range []bool{true, false} {
			handler := applicationHealth(application, "synthetic", "instance", func(ctx context.Context) error {
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("unbounded readiness probe")
				}
				if ready {
					return nil
				}
				return context.DeadlineExceeded
			})
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest("GET", "http://127.0.0.1:19364/ready", nil))
			var result struct {
				Status, Application, Service, Runtime, Instance string
				Ready                                           bool `json:"ready"`
				Connected                                       bool `json:"core_connected"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Application != application || result.Service != application || result.Runtime != "go" || result.Instance != "instance" || result.Ready != ready || result.Connected != ready {
				t.Fatal("identity or readiness contract differs")
			}
			if ready && (w.Code != 200 || result.Status != "ready") {
				t.Fatal("legacy plugin cannot recognize ready application")
			}
			if !ready && (w.Code != 503 || result.Status == "ready") {
				t.Fatal("Core outage reported as ready")
			}
		}
	}
}
