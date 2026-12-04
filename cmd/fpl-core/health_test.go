package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestCoreReadinessSupportsExistingRuntimeAndPendingOutcomes(t *testing.T) {
	for _, pending := range []int{0, 1, 7} {
		w := httptest.NewRecorder()
		coreHealth("instance", func() int { return pending })(w, httptest.NewRequest("GET", "http://127.0.0.1:19310/ready", nil))
		var result struct {
			Status, Application, Service, Runtime, Instance string
			Ready                                           bool
			Pending                                         int `json:"pending_outcomes"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Application != "dsh-core" || result.Service != "fpl-core" || result.Runtime != "go" || result.Instance != "instance" || result.Pending != pending {
			t.Fatal("Core identity or outcome contract differs")
		}
		if pending == 0 && (w.Code != 200 || result.Status != "ready" || !result.Ready) {
			t.Fatal("legacy runtime cannot recognize ready Core")
		}
		if pending > 0 && (w.Code != 503 || result.Status == "ready" || result.Ready) {
			t.Fatal("pending outcome reported as ready")
		}
	}
}
