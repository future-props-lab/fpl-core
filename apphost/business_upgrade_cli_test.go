package apphost

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func upgradeDefinition(root string, upgrade func(context.Context, string) error) Definition {
	return Definition{ApplicationID: businessTestApp, Editors: true, Upgrade: upgrade, Initialize: func(context.Context, string) error { panic("upgrade must not initialize") }, Open: func(context.Context, Runtime) (http.Handler, func() error, error) {
		panic("upgrade must not open workers")
	}}
}
func TestSharedUpgradeCLIUsesBusinessOwnerBeforeEditorControl(t *testing.T) {
	ctx := context.Background()
	root, registry := businessFixture(t)
	d := upgradeDefinition(root, func(ctx context.Context, actual string) error {
		if actual != root {
			t.Fatal("unexpected root")
		}
		return UpgradeBusiness(ctx, actual, businessTestApp, registry)
	})
	if err := Run(ctx, []string{"upgrade", "--data-root", root}, d); err != nil {
		t.Fatal(err)
	}
	businessAssert(t, root, registry, true)
	before, err := os.ReadFile(filepath.Join(root, "hub-control.json"))
	if err != nil {
		t.Fatal("shared editor control was not upgraded after business", err)
	}
	if err = Run(ctx, []string{"upgrade", "--data-root", root}, d); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(root, "hub-control.json"))
	if err != nil || string(before) != string(after) {
		t.Fatal("repeat upgrade replaced established secret", err)
	}
}
func TestFailedBusinessUpgradeDoesNotInitializeReplacementControl(t *testing.T) {
	root, registry := businessFixture(t)
	failure := errors.New("synthetic business failure")
	if err := Run(context.Background(), []string{"upgrade", "--data-root", root}, upgradeDefinition(root, func(context.Context, string) error { return failure })); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	businessAssert(t, root, registry, false)
	if _, err := os.Lstat(filepath.Join(root, "hub-control.json")); !os.IsNotExist(err) {
		t.Fatal("business failure still manufactured control", err)
	}
}
func TestServeFencesInterruptedBusinessUpgradeBeforeIdentityOrWorkers(t *testing.T) {
	root, registry := businessFixture(t)
	func() {
		defer func() {
			if recover() != "cut" {
				t.Fatal("crash was not injected")
			}
		}()
		_ = upgradeBusiness(context.Background(), root, businessTestApp, registry, func(string) error { panic("cut") })
	}()
	called := false
	d := upgradeDefinition(root, func(context.Context, string) error { called = true; return nil })
	err := d.serve(context.Background(), root, "", 0)
	if err == nil || !strings.Contains(err.Error(), "业务升级尚未结算") || called {
		t.Fatal("serve opened or repaired interrupted upgrade", err, called)
	}
}
func TestServeDoesNotInvokeOfflineBusinessUpgradeHook(t *testing.T) {
	root, registry := businessFixture(t)
	called := false
	d := upgradeDefinition(root, func(context.Context, string) error { called = true; return nil })
	if err := d.serve(context.Background(), root, "", 0); err == nil || called {
		t.Fatal("serve implicitly upgraded an existing root", err, called)
	}
	businessAssert(t, root, registry, false)
}
