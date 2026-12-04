package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSkillArchiveSDKUsesFiniteAudienceBytePortAndDoesNotRetry(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/v1/applications/dsh-video-editor/integrations/skills/skill/versions/v1/content" || r.Header.Get("Authorization") != "Bearer synthetic-service-credential-1234567890" || r.Header.Get("X-FPL-User-Session") != "synthetic-browser" || r.Header.Get("Cookie") != "" {
			t.Error("wrong service boundary")
		}
		if calls > 1 {
			w.WriteHeader(503)
			io.WriteString(w, `{"code":"unavailable"}`)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		io.WriteString(w, "actual bytes")
	}))
	defer server.Close()
	c, err := New(server.URL, "dsh-video-editor", "synthetic-service-credential-1234567890")
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	response, err := c.SkillArchive(context.Background(), "synthetic-browser", "skill", "v1")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || string(body) != "actual bytes" {
		t.Fatal(err)
	}
	if _, err = c.SkillArchive(context.Background(), "synthetic-browser", "skill", "v1"); err == nil || calls != 2 {
		t.Fatal("failed request retried", calls, err)
	}
	if _, err = c.SkillArchive(context.Background(), "synthetic-browser", "../escape", "v1"); err == nil || calls != 2 {
		t.Fatal("unsafe id used")
	}
}
