package embedded

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func TestPublicHistoryProofIsOptionalButMalformedProofNeverActivates(t *testing.T) {
	c := config(t, "dsh-thought-workshop")
	if err := os.Mkdir(c.Root, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	w := workspace{Instance: "same-instance", SourceHandoverSHA256: "source"}
	h := sourceHandover{Account: "same-account"}
	if p, e := verifyPublicHistory(ctx, c, w, h); e != nil || p != nil {
		t.Fatal("old root unexpectedly requires migration", e)
	}
	for _, raw := range [][]byte{[]byte(`{}`), []byte(`{"Version":1,"State":"published_observation_only"}`), []byte(`{"Version":1,"Version":2}`)} {
		if e := privatefile.Write(filepath.Join(c.Root, publicHistoryName), raw); e != nil {
			t.Fatal(e)
		}
		if _, e := verifyPublicHistory(ctx, c, w, h); e == nil {
			t.Fatal("unsealed proof activated")
		}
	}
}
func TestActivatedPublicHistoryBoundaryRefusesChangedProofAndLeavesBusinessAccessible(t *testing.T) {
	c := config(t, "dsh-thought-workshop")
	if e := os.Mkdir(c.Root, 0700); e != nil {
		t.Fatal(e)
	}
	p := publicHistory{Version: 1, State: "published_observation_only"}
	path := filepath.Join(c.Root, publicHistoryName)
	if e := privatefile.Write(path, mustJSON(p)); e != nil {
		t.Fatal(e)
	}
	handler := publicHistoryBoundary(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), publicHistoryFresh(c, p))
	check := func(path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatal(path, w.Code, want)
		}
	}
	check("/v1/amadeus/conversations", 204)
	if e := os.WriteFile(path, []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"/v1/amadeus/conversations", "/v1/assistant/history", "/v1/code-agents"} {
		check(path, 409)
	}
	check("/apps/thought-workshop", 204)
}
