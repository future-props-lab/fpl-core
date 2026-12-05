package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/httpapi"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func approvedInstallation(t *testing.T) (*identity.Store, protocol.InstallationGrant) {
	t.Helper()
	ctx := context.Background()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(base, 0700)
	identityRoot := filepath.Join(base, "identity")
	os.Mkdir(identityRoot, 0700)
	store, err := identity.Initialize(ctx, identityRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	keyRoot := filepath.Join(base, "keys")
	os.Mkdir(keyRoot, 0700)
	cipher, err := secrets.Initialize(keyRoot)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	origin := "http://" + srv.Listener.Addr().String()
	setup := identity.Setup{Store: store, Cipher: cipher, Origin: origin}
	api := httpapi.Identity{Store: store, Origin: origin, Setup: &setup}
	mux := http.NewServeMux()
	api.Install(mux)
	srv.Config.Handler = httpapi.Boundary(origin, mux)
	srv.Start()
	t.Cleanup(srv.Close)
	owner, err := store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	browser, err := store.Issue(ctx, owner.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.Session(ctx, browser.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	proof := strings.Repeat("synthetic-installation-proof", 3)
	hash := sha256.Sum256([]byte(proof))
	q := protocol.SetupRequest{Profile: "Native fixture", Challenge: hex.EncodeToString(hash[:]), Applications: []protocol.SetupApplication{{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19363"}}}
	created, err := setup.Begin(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = setup.Approve(ctx, session, created.ID); err != nil {
		t.Fatal(err)
	}
	result, err := setup.Exchange(ctx, created.ID, proof)
	if err != nil {
		t.Fatal(err)
	}
	return store, result.Applications[q.Applications[0].ID]
}
func installationDefinition(t *testing.T, calls *int) Definition {
	return Definition{ApplicationID: "dsh-presentation-workshop", Version: "test", Editors: true, Initialize: func(ctx context.Context, root string) error {
		*calls++
		return privatefile.JSON(filepath.Join(root, "fixture-business.json"), map[string]string{"content": "synthetic-persisted-content"})
	}, Open: func(context.Context, Runtime) (http.Handler, func() error, error) {
		t.Fatal("invalid install reached business opening")
		return nil, nil, nil
	}}
}
func TestConnectCoreInitializesOnlyVerifiedNewRootAndReusesBoundInstallation(t *testing.T) {
	_, grant := approvedInstallation(t)
	ctx := context.Background()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(base, 0700)
	file := filepath.Join(base, "authorization.json")
	root := filepath.Join(base, "application")
	if err := privatefile.JSON(file, grant); err != nil {
		t.Fatal(err)
	}
	calls := 0
	d := installationDefinition(t, &calls)
	if err := Run(ctx, []string{"connect-core", "--data-root", root, "--authorization-file", file}, d); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	binding, err := readInstallation(root)
	if err != nil || binding.AccountID != grant.AccountID || binding.BridgeID != grant.Bridge.ID {
		t.Fatal(binding, err)
	}
	if err = Run(ctx, []string{"connect-core", "--data-root", root, "--authorization-file", file}, d); err != nil || calls != 1 {
		t.Fatal("retry reinitialized business", err)
	}
	before, err := os.ReadFile(filepath.Join(root, "fixture-business.json"))
	if err != nil {
		t.Fatal(err)
	}
	foreign := grant
	foreign.AccountID = "foreign-account"
	privatefile.JSON(file, foreign)
	if err = d.connectCore(ctx, root, file); err == nil {
		t.Fatal("existing data adopted by another account")
	}
	after, _ := os.ReadFile(filepath.Join(root, "fixture-business.json"))
	if string(after) != string(before) {
		t.Fatal("business data modified")
	}
	privatefile.JSON(file, grant)
	os.Remove(filepath.Join(root, "go-installation.json"))
	if err = d.connectCore(ctx, root, file); err == nil {
		t.Fatal("missing original binding recreated")
	}
	if err = d.serve(ctx, root, "", 0); err == nil {
		t.Fatal("missing binding served on an unrelated origin")
	}
}
func TestConnectCoreDoesNotAdoptUnboundDataOrPublishAfterLateRevocation(t *testing.T) {
	store, grant := approvedInstallation(t)
	ctx := context.Background()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(base, 0700)
	file := filepath.Join(base, "authorization.json")
	privatefile.JSON(file, grant)
	root := filepath.Join(base, "application")
	calls := 0
	d := installationDefinition(t, &calls)
	os.Mkdir(root, 0700)
	privatefile.JSON(filepath.Join(root, "private-content.json"), map[string]string{"keep": "original"})
	if err := d.connectCore(ctx, root, file); err == nil || calls != 0 {
		t.Fatal("unbound directory adopted", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "private-content.json")); err != nil || !strings.Contains(string(data), "original") {
		t.Fatal("unbound data changed", err)
	}
	fresh := filepath.Join(base, "fresh")
	initialize := d.Initialize
	d.Initialize = func(ctx context.Context, stage string) error {
		if err := initialize(ctx, stage); err != nil {
			return err
		}
		return store.RevokeApplication(ctx, grant.AccountID, d.ApplicationID)
	}
	if err := d.connectCore(ctx, fresh, file); err == nil {
		t.Fatal("late-revoked install published")
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatal("failed authorization created final root")
	}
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
