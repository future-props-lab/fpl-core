package peer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestAssistantProjectTransportPreservesMissingVersusUnavailable(t *testing.T) {
	for _, item := range []struct {
		name    string
		status  int
		body    string
		allowed bool
		failure bool
	}{
		{"owned", 200, `{"allowed":true}`, true, false},
		{"denied", 403, `{"code":"forbidden","detail":"no access"}`, false, false},
		{"missing", 404, `{"code":"not_found","detail":"missing"}`, false, false},
		{"capability missing", 404, `{"code":"peer_route_missing"}`, false, true},
		{"unexpected html", 404, `<html>missing</html>`, false, true},
		{"invalid success", 200, `{}`, false, true},
		{"provider failure", 500, `{"code":"internal_error"}`, false, true},
	} {
		t.Run(item.name, func(t *testing.T) {
			i, actor := issuerFixture(t)
			ctx := context.Background()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/__core_peer" || r.Method != "POST" || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" || r.Header.Get("X-Core-Peer-Path") != "/_internal/v1/amadeus/project-access/video/project" {
					t.Error("project check escaped finite transport")
				}
				if _, _, err := i.Verify(r.Context(), "dsh-video-editor", strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); err != nil {
					t.Error("actual grant could not be verified", err)
				}
				w.WriteHeader(item.status)
				w.Write([]byte(item.body))
			}))
			defer srv.Close()
			if err := i.Accounts.RemoveApplication(ctx, "dsh-video-editor"); err != nil {
				t.Fatal(err)
			}
			if _, err := i.Accounts.Register(ctx, identity.Application{ID: "dsh-video-editor", Origin: srv.URL, Callback: "/apps/auth/callback"}, ""); err != nil {
				t.Fatal(err)
			}
			if err := i.Accounts.Grant(ctx, actor.UserID, "dsh-video-editor"); err != nil {
				t.Fatal(err)
			}
			c, err := i.Accounts.Issue(ctx, actor.UserID, "core", time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			session, err := i.Accounts.Session(ctx, c.Token, "core")
			if err != nil {
				t.Fatal(err)
			}
			allowed, err := i.ReadAssistantProject(ctx, session, "video", "project")
			if allowed != item.allowed || (err != nil) != item.failure {
				t.Fatal(allowed, err)
			}
			if item.failure {
				var f *fault.Error
				if !errors.As(err, &f) || f.Status != 503 {
					t.Fatal("unavailable converted to permission denial", err)
				}
			}
		})
	}
}
