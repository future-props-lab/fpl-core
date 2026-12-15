package identity

import (
	"context"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"strings"
	"testing"
)

func TestTransferredOwnerKeepsInstallationProofButCannotLogin(t *testing.T) {
	ctx := context.Background()
	s, v := localDesktopFixture(t)
	if _, err := s.ConfigureLocal(ctx, v); err != nil {
		t.Fatal(err)
	}
	old, err := s.LocalDesktopSession(ctx, v, v.Application.ID, v.ClientToken, v.Bridge.Token)
	if err != nil {
		t.Fatal(err)
	}
	target, err := s.Create(ctx, "transfer-target", "Target", "synthetic-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SealTransferredAccount(ctx, v.AccountID, target.ID, v.Application.ID, strings.Repeat("a", 64), "test-transfer"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Session(ctx, old.Token, v.Application.ID); err == nil {
		t.Fatal("old session retained")
	}
	if _, err = s.LocalDesktopSession(ctx, v, v.Application.ID, v.ClientToken, v.Bridge.Token); err == nil {
		t.Fatal("old desktop session issued")
	}
	if allowed, err := s.HasGrant(ctx, v.AccountID, v.Application.ID); err != nil || allowed {
		t.Fatalf("old grant allowed %v %v", allowed, err)
	}
	if _, err = s.VerifyInstallation(ctx, protocol.InstallationProof{AccountID: v.AccountID, ApplicationID: v.Application.ID, ApplicationOrigin: v.Application.Origin, BridgeToken: v.Bridge.Token}); err != nil {
		t.Fatal("installation proof lost", err)
	}
}

func TestTransferredAccountCannotUseAPIKeyOrBridge(t *testing.T) {
	ctx := context.Background()
	keys, session, _ := keyFixture(t)
	_, token, err := keys.Create(ctx, session, "old key", []string{"studio:write"}, 90, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := keys.Store.PairBridge(ctx, session, "old bridge")
	if err != nil {
		t.Fatal(err)
	}
	target, err := keys.Store.Create(ctx, "another-target", "Target", "synthetic-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = keys.Store.SealTransferredAccount(ctx, session.AccountID, target.ID, "dsh-visual-workshop", strings.Repeat("b", 64), "sealed-key-test"); err != nil {
		t.Fatal(err)
	}
	if _, err = keys.Authenticate(ctx, token, false); err == nil {
		t.Fatal("old API key authenticated")
	}
	if _, err = keys.Store.AuthenticateBridge(ctx, bridge.Token); err == nil {
		t.Fatal("old bridge authenticated")
	}
}
