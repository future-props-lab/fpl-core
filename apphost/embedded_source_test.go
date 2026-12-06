package apphost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/protocol"
)

type switchProvider struct {
	result  EmbeddedSourceGrant
	fail    bool
	imports int
}

func (s *switchProvider) Initialize(context.Context, EmbeddedConfig) (protocol.InstallationGrant, error) {
	return protocol.InstallationGrant{}, errors.New("must not initialize an empty replacement")
}
func (s *switchProvider) Open(context.Context, EmbeddedConfig) (*EmbeddedRuntime, error) {
	return nil, errors.New("must not start workers during migration")
}
func (s *switchProvider) ImportPublished(context.Context, EmbeddedConfig, EmbeddedSourceConfig) (EmbeddedSourceGrant, error) {
	s.imports++
	return s.result, nil
}
func (s *switchProvider) VerifyPublished(context.Context, EmbeddedConfig) (EmbeddedSourceGrant, error) {
	if s.fail {
		return EmbeddedSourceGrant{}, errors.New("target verification failure")
	}
	return s.result, nil
}
func switchFixture(t *testing.T) (string, Definition, *switchProvider) {
	t.Helper()
	parent, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(parent, 0700)
	root := filepath.Join(parent, "application")
	p := &switchProvider{}
	d := Definition{ApplicationID: "dsh-thought-workshop", Embedded: p, Initialize: func(ctx context.Context, root string) error {
		return os.WriteFile(filepath.Join(root, "retained-business"), []byte("new edits and original history"), 0600)
	}, Open: func(context.Context, Runtime) (http.Handler, func() error, error) {
		t.Fatal("business opened during migration")
		return nil, nil, nil
	}}
	if e := d.initializeConfig(context.Background(), root, IdentityConfig{ID: d.ApplicationID, Origin: "http://127.0.0.1:19310", Token: "old-private-application-credential-0000"}, &installationRecord{Schema: 1, CoreOrigin: "http://127.0.0.1:19310", InstallationBinding: protocol.InstallationBinding{ApplicationID: d.ApplicationID, AccountID: "original-account", ApplicationOrigin: "http://127.0.0.1:9363", BridgeID: "original-bridge"}}); e != nil {
		t.Fatal(e)
	}
	owner, e := d.owned(root)
	if e != nil {
		t.Fatal(e)
	}
	original := protocol.SourcePublication{Version: 1, State: "published", Scope: "thought", ApplicationID: d.ApplicationID, ApplicationInstance: owner.Instance, AccountID: "original-account", CoreOrigin: "http://127.0.0.1:19310", ApplicationOrigin: "http://127.0.0.1:9363", ProviderSHA256: "provider-sha"}
	next := original
	next.CoreOrigin = next.ApplicationOrigin
	grant := protocol.InstallationGrant{Version: 1, Origin: next.CoreOrigin, ApplicationOrigin: next.ApplicationOrigin, AccountID: next.AccountID, Client: &protocol.InstallationClient{ID: d.ApplicationID, Origin: next.ApplicationOrigin, Callback: "/apps/auth/callback", Token: "new-independent-application-credential-0000"}, Bridge: protocol.InstallationBridge{ID: "new-bridge", Token: "new-private-desktop-bridge-000000000000"}}
	p.result = EmbeddedSourceGrant{Grant: grant, Original: original, Publication: next, ReceiptSHA256: "verified-target-receipt"}
	for name, value := range map[string]any{sourcePublicationName: original, "desktop-entry.json": desktopEntryRecord{Schema: 1, Instance: owner.Instance, Application: d.ApplicationID, Account: original.AccountID, CoreOrigin: original.CoreOrigin, Origin: original.ApplicationOrigin, BridgeToken: "old-private-bridge"}} {
		if e = os.WriteFile(filepath.Join(root, name), switchBytes(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	return root, d, p
}
func TestEmbeddedSwitchResumesPartialMetadataWithoutTouchingBusiness(t *testing.T) {
	root, d, p := switchFixture(t)
	ctx := context.Background()
	p.fail = true
	if e := d.MigrateEmbedded(ctx, root, "/explicit/source/core", 9363); e == nil {
		t.Fatal("failed target verification published")
	}
	plan, e := readEmbeddedSwitch(root)
	if e != nil || plan == nil || plan.State != "prepared" {
		t.Fatal(plan, e)
	}
	if e = checkEmbeddedSwitch(root); e == nil {
		t.Fatal("mixed metadata allowed startup")
	}
	// Model a crash after just one metadata file was durably replaced.
	if e = os.WriteFile(filepath.Join(root, "identity.json"), plan.Next["identity.json"], 0600); e != nil {
		t.Fatal(e)
	}
	p.fail = false
	if e = d.MigrateEmbedded(ctx, root, "/explicit/source/core", 9363); e != nil {
		t.Fatal(e)
	}
	if p.imports != 1 {
		t.Fatal("partial switch re-imported source")
	}
	if e = checkEmbeddedSwitch(root); e != nil {
		t.Fatal(e)
	}
	bytes, _ := os.ReadFile(filepath.Join(root, "retained-business"))
	if string(bytes) != "new edits and original history" {
		t.Fatal("business replaced")
	}
	owner, _ := d.owned(root)
	if !owner.Embedded {
		t.Fatal("embedded marker missing")
	}
	if e = d.MigrateEmbedded(ctx, root, "/explicit/source/core", 9363); e != nil {
		t.Fatal("same-target retry", e)
	}
}
func TestEmbeddedSwitchRefusesConflictingMetadata(t *testing.T) {
	root, d, p := switchFixture(t)
	p.fail = true
	_ = d.MigrateEmbedded(context.Background(), root, "/explicit/source/core", 9363)
	var identity IdentityConfig
	raw, _ := os.ReadFile(filepath.Join(root, "identity.json"))
	json.Unmarshal(raw, &identity)
	identity.Token = "unexpected-third-credential"
	os.WriteFile(filepath.Join(root, "identity.json"), switchBytes(identity), 0600)
	p.fail = false
	if e := d.MigrateEmbedded(context.Background(), root, "/explicit/source/core", 9363); e == nil {
		t.Fatal("third-party metadata change overwritten")
	}
	got, _ := os.ReadFile(filepath.Join(root, "identity.json"))
	if string(got) != string(switchBytes(identity)) {
		t.Fatal("conflict overwritten")
	}
}
