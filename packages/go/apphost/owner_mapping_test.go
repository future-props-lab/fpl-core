package apphost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
)

func TestAliasCannotCollideWithAnUnmappedCanonicalAccount(t *testing.T) {
	for _, active := range []bool{true, false} {
		authority := &testAuthority{profiles: map[string]client.DirectoryAccount{"other-canonical": {ID: "other-canonical", Active: active}}}
		host, err := New(Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: []byte(strings.Repeat("s", 32)), OwnerAliases: map[string]string{"canonical-id": "other-canonical"}})
		if err != nil {
			t.Fatal(err)
		}
		called := false
		handler := host.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(200) }))
		r := httptest.NewRequest("GET", "http://127.0.0.1:9363/v1/content", nil)
		r.AddCookie(&http.Cookie{Name: "dsh_thought_workshop_session", Value: "synthetic-token"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 409 || called {
			t.Fatalf("alias crossed into another canonical account: %d", w.Code)
		}
	}
}
func TestAliasDirectoryOutageFailsClosedAndRefreshRechecksMapping(t *testing.T) {
	authority := &testAuthority{directoryUnavailable: true}
	if err := verifyOwnerMapping(context.Background(), authority, "canonical-id", "legacy-id"); err == nil {
		t.Fatal("directory outage treated as an unused alias")
	}
	authority.directoryUnavailable = false
	if err := verifyOwnerMapping(context.Background(), authority, "canonical-id", "legacy-id"); err != nil {
		t.Fatal(err)
	}
	authority.profiles = map[string]client.DirectoryAccount{"legacy-id": {ID: "legacy-id", Active: true}}
	if err := verifyOwnerMapping(context.Background(), authority, "canonical-id", "legacy-id"); err == nil {
		t.Fatal("later canonical collision not detected")
	}
	if err := verifyOwnerMapping(context.Background(), authority, "canonical-id", "canonical-id"); err != nil {
		t.Fatal("identity mapping required unnecessary directory access", err)
	}
}
