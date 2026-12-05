package apphost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func TestExplicitApplicationInitializationAndMissingIdentity(t *testing.T) {
	ctx := context.Background()
	parent, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(parent, 0700)
	root := filepath.Join(parent, "data")
	pairing := filepath.Join(parent, "pairing.json")
	if err := privatefile.JSON(pairing, IdentityConfig{Origin: "http://127.0.0.1:19310", ID: "dsh-audio-annotation", Token: strings.Repeat("x", 43)}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	d := Definition{ApplicationID: "dsh-audio-annotation", Version: "test", Port: 9365, Initialize: func(ctx context.Context, root string) error {
		calls++
		return privatefile.JSON(filepath.Join(root, "owned-test.json"), map[string]bool{"explicit": true})
	}, Open: func(ctx context.Context, runtime Runtime) (http.Handler, func() error, error) {
		t.Fatal("incomplete data reached runtime startup")
		return nil, nil, nil
	}}
	if err := Run(ctx, []string{"serve", "--data-root", root}, d); err == nil {
		t.Fatal("missing app data initialized on startup")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("startup created app storage")
	}
	if err := Run(ctx, []string{"init", "--data-root", root, "--identity-file", pairing}, d); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("application initializer not called once")
	}
	if err := Run(ctx, []string{"init", "--data-root", root, "--identity-file", pairing}, d); err == nil || calls != 1 {
		t.Fatal("existing app data overwritten")
	}
	if err := os.WriteFile(filepath.Join(root, ".storage-paused"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, []string{"serve", "--data-root", root}, d); err == nil {
		t.Fatal("paused source started")
	}
	os.Remove(filepath.Join(root, ".storage-paused"))
	os.Remove(filepath.Join(root, "go-access.json"))
	if err := Run(ctx, []string{"serve", "--data-root", root}, d); err == nil {
		t.Fatal("missing original key replaced")
	}
	if _, err := os.Stat(filepath.Join(root, "go-access.json")); !os.IsNotExist(err) {
		t.Fatal("replacement key created")
	}
}
func TestPackagedStaticFilesRejectTraversalAndSymlinks(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "index.html"), []byte("<p>app</p>"), 0600)
	os.WriteFile(filepath.Join(root, "entry.js"), []byte("public-script"), 0600)
	outside := filepath.Join(t.TempDir(), "private")
	os.WriteFile(outside, []byte("private-material"), 0600)
	os.Symlink(outside, filepath.Join(root, "link"))
	h, err := staticHandler(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/link", "/../private", "/%2e%2e/private"} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:9365"+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "private-material") {
			t.Fatal("static server exposed private file")
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:9365/entry.js", nil))
	if w.Code != 200 || w.Body.String() != "public-script" {
		t.Fatal("packaged script unavailable", w.Code)
	}
}
