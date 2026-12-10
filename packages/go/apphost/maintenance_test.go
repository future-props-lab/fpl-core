package apphost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

func TestPausedInstallationRequiresExistingBoundStorageAndRetainsFence(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(base, 0700)
	root := filepath.Join(base, "application")
	calls := 0
	d := installationDefinition(t, &calls)
	config := IdentityConfig{ID: d.ApplicationID, Origin: "http://127.0.0.1:19310", Token: strings.Repeat("s", 43)}
	binding := installationRecord{Schema: 1, CoreOrigin: config.Origin, InstallationBinding: protocol.InstallationBinding{ApplicationID: d.ApplicationID, ApplicationOrigin: "http://127.0.0.1:19363", AccountID: "original-account", BridgeID: "original-bridge"}}
	if err = d.initializeConfig(context.Background(), root, config, &binding); err != nil {
		t.Fatal(err)
	}
	fn := func(PausedInstallation) error { t.Fatal("unpaused root lent maintenance binding"); return nil }
	if !errors.Is(WithPausedInstallation(context.Background(), root, d.ApplicationID, fn), ErrPausedInstallation) {
		t.Fatal("unpaused maintenance accepted")
	}
	pause := filepath.Join(root, ".storage-paused")
	privatefile.JSON(pause, map[string]string{"reason": "explicit-source-import"})
	var retained PausedInstallation
	err = WithPausedInstallation(context.Background(), root, d.ApplicationID, func(p PausedInstallation) error {
		retained = p
		if p.AccountID != "original-account" || p.ApplicationID != d.ApplicationID || p.Instance == "" {
			t.Fatal("original installation lost")
		}
		return p.Check(context.Background())
	})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(retained.Check(context.Background()), ErrPausedInstallation) {
		t.Fatal("maintenance binding escaped callback")
	}
	if _, err = d.owned(root); err == nil {
		t.Fatal("maintenance unpaused ordinary startup")
	}
	if err = d.serve(context.Background(), root, "", -1); err == nil {
		t.Fatal("paused business reached serving")
	}
	err = WithPausedInstallation(context.Background(), root, d.ApplicationID, func(p PausedInstallation) error {
		privatefile.JSON(filepath.Join(root, "identity.json"), IdentityConfig{ID: config.ID, Origin: config.Origin, Token: strings.Repeat("c", 43)})
		return p.Check(context.Background())
	})
	if !errors.Is(err, ErrPausedInstallation) {
		t.Fatal("changed private configuration adopted", err)
	}
	if _, err = os.Stat(pause); err != nil {
		t.Fatal("maintenance removed pause")
	}
}
