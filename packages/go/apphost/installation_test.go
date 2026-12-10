package apphost

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func installationDefinition(t *testing.T, calls *int) Definition {
	return Definition{ApplicationID: "dsh-presentation-workshop", Version: "test", Editors: true, Initialize: func(ctx context.Context, root string) error {
		*calls++
		return privatefile.JSON(filepath.Join(root, "fixture-business.json"), map[string]string{"content": "synthetic-persisted-content"})
	}, Open: func(context.Context, Runtime) (http.Handler, func() error, error) {
		t.Fatal("invalid install reached business opening")
		return nil, nil, nil
	}}
}
func TestPublicWebHandlerKeepsUnknownAPIsOutOfSPAFallback(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "index.html"), []byte("<p>synthetic-core-ui</p>"), 0600)
	h, err := WebHandler(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/missing", "/v1", "/__private"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:19310"+path, nil))
		if w.Code != 404 || strings.Contains(w.Body.String(), "synthetic-core-ui") {
			t.Fatal(path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:19310/setup/authorize?request_id=synthetic", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "synthetic-core-ui") {
		t.Fatal(w.Code)
	}
}
