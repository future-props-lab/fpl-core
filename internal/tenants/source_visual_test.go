package tenants

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestSourceVisualScopeRetainsWholeAccountBarrierAndPins(t *testing.T) {
	ctx := context.Background()
	root, id, sha := sourceProfileFixture(t)
	gate := filepath.Join(root, "provisioning", sourceImportGateName)
	pin, _, err := visualFilePin(gate, 4096)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the in-package admission policy independently from the public
	// constructor, which must verify the full real provider/custody archive.
	s := &SourceVisualScope{root: root, record: visualActivationRecord{AccountID: id, IdentitySHA256: sha, ApplicationOrigin: "http://127.0.0.1:9361", ProviderSHA256: strings.Repeat("b", 64)}, pins: []visualPin{pin}}
	defer s.Close()
	if err := s.AdmitRPC(ctx, id, visualApplication, "model.catalog"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][3]string{{id, "core", "model.catalog"}, {"another", visualApplication, "model.catalog"}, {id, visualApplication, "assistant.list"}, {id, visualApplication, "integrations.catalog"}, {"another", visualApplication, "file-library.page"}} {
		if s.AdmitRPC(ctx, args[0], args[1], args[2]) == nil {
			t.Fatal("unpublished scope admitted", args)
		}
	}
	if e := s.AdmitRPC(ctx, id, visualApplication, "file-library.page"); e != nil {
		t.Fatal("native artifact library denied", e)
	}
	s.integrationsReady = true
	if e := s.AdmitRPC(ctx, id, visualApplication, "integrations.catalog"); e != nil {
		t.Fatal(e)
	}
	if e := s.AdmitRPC(ctx, id, visualApplication, "resource-library.imports"); e != nil {
		t.Fatal(e)
	}
	if e := s.AdmitRPC(ctx, id, visualApplication, "assistant.list"); e == nil {
		t.Fatal("integration publication opened assistant history")
	}
	expectSourceGate(t, CheckSourceImportGate(root), "source_import_pending")
	all := []protocol.Account{{ID: id, Active: true}, {ID: "another-preparing-account", Active: true}}
	allowed, err := s.LifecycleAccounts(ctx, visualApplication, all)
	if err != nil || len(allowed) != 1 || allowed[0].ID != id {
		t.Fatal("lifecycle opened an unpublished account", err)
	}
	if _, err := s.LifecycleAccounts(ctx, "another-app", all); err == nil {
		t.Fatal("other application coordinated scoped account")
	}
	if _, err := s.Publication(ctx, protocol.InstallationBinding{AccountID: id, ApplicationID: visualApplication, ApplicationOrigin: s.ApplicationOrigin()}, strings.Repeat("c", 64)); err == nil {
		t.Fatal("another provider acknowledgement accepted")
	}
	before, _ := os.ReadFile(gate)
	if err := privatefile.Write(gate, before); err != nil {
		t.Fatal(err)
	}
	if s.Check(ctx) == nil {
		t.Fatal("replaced gate adopted")
	}
}

func TestSourceVisualOpenDoesNotManufacturePublication(t *testing.T) {
	ctx := context.Background()
	root, _, _ := sourceProfileFixture(t)
	identityRoot := filepath.Join(root, "identity")
	if err := os.Mkdir(identityRoot, 0700); err != nil {
		t.Fatal(err)
	}
	accounts, err := identity.Initialize(ctx, identityRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer accounts.Close()
	if _, err := OpenSourceVisualScope(ctx, root, "synthetic-instance", "http://127.0.0.1:19310", accounts); err == nil {
		t.Fatal("missing publication became ready")
	}
	if _, err := os.Lstat(filepath.Join(root, "provisioning", visualActivationName)); !os.IsNotExist(err) {
		t.Fatal("startup manufactured publication")
	}
	expectSourceGate(t, CheckSourceImportGate(root), "source_import_pending")
}
