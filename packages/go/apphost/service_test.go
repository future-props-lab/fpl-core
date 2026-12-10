package apphost

import (
	"context"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type initializerFixture struct{}

func (initializerFixture) Initialize(_ context.Context, c EmbeddedConfig) (protocol.InstallationGrant, error) {
	if err := os.Mkdir(c.Root, 0700); err != nil {
		return protocol.InstallationGrant{}, err
	}
	return protocol.InstallationGrant{Version: 1, Origin: c.Origin, ApplicationOrigin: c.Origin, AccountID: "synthetic-account", Client: &protocol.InstallationClient{ID: c.ApplicationID, Origin: c.Origin, Token: strings.Repeat("x", 43)}, Bridge: protocol.InstallationBridge{ID: "synthetic-bridge", Token: strings.Repeat("y", 43)}}, nil
}
func (initializerFixture) Open(context.Context, EmbeddedConfig) (*EmbeddedRuntime, error) {
	return nil, fmt.Errorf("incomplete fixture must not open")
}
func TestExplicitEmbeddedInitializationNeverOverwritesExistingData(t *testing.T) {
	ctx := context.Background()
	parent, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(parent, 0700)
	root := filepath.Join(parent, "data")
	calls := 0
	d := Definition{ApplicationID: "dsh-audio-annotation", Port: 9365, Embedded: initializerFixture{}, Initialize: func(ctx context.Context, root string) error {
		calls++
		return privatefile.JSON(filepath.Join(root, "owned-test.json"), map[string]bool{"explicit": true})
	}, Open: func(context.Context, Runtime) (http.Handler, func() error, error) {
		t.Fatal("invalid data reached workers")
		return nil, nil, nil
	}}
	if err := Run(ctx, []string{"serve", "--data-root", root}, d); err == nil {
		t.Fatal("startup initialized missing data")
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("startup created data")
	}
	for _, args := range [][]string{{"init", "--identity-file", "old.json"}, {"connect-core"}, {"enable-local-desktop"}} {
		if err := Run(ctx, append(args, "--data-root", root), d); err == nil || calls != 0 {
			t.Fatal("obsolete provisioning accepted", args, err)
		}
	}
	if err := Run(ctx, []string{"init", "--data-root", root}, d); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	owner, err := d.owned(root)
	if err != nil || !owner.Embedded || !owner.Bound {
		t.Fatal("new application is not independently embedded", owner, err)
	}
	if err := Run(ctx, []string{"init", "--data-root", root}, d); err == nil || calls != 1 {
		t.Fatal("existing data overwritten")
	}
	os.Remove(filepath.Join(root, "go-access.json"))
	if err := Run(ctx, []string{"serve", "--data-root", root}, d); err == nil {
		t.Fatal("missing account key replaced")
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
