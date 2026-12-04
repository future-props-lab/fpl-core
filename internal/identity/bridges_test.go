package identity

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBridgeCredentialsRemainAccountBoundAndDoNotExposeSecret(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	owner, err := store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c, err := store.Issue(ctx, owner.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.Session(ctx, c.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	pair, err := store.PairBridge(ctx, session, "Synthetic host")
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := store.AuthenticateBridge(ctx, pair.Token)
	if err != nil || bridge.AccountID != owner.ID {
		t.Fatal("bridge owner", err)
	}
	rows, err := store.Bridges(ctx, owner.ID)
	if err != nil || len(rows) != 1 {
		t.Fatal("bridge listing", err)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), pair.Token) || strings.Contains(string(raw), digest(pair.Token)) || strings.Contains(string(raw), owner.ID) {
		t.Fatal("list exposes private authority")
	}
	if err := store.AuthorizeBridgeScope(ctx, owner.ID, "b-"+pair.ID+"-dsh-example"); err != nil {
		t.Fatal(err)
	}
	if err := store.AuthorizeBridgeScope(ctx, "another-account", "b-"+pair.ID+"-dsh-example"); err == nil {
		t.Fatal("scope crossed owner")
	}
	if err := store.RevokeBridge(ctx, "another-account", pair.ID); err == nil {
		t.Fatal("another account revoked bridge")
	}
	if err := store.Revoke(ctx, c.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PairBridge(ctx, session, "Stale browser"); err == nil {
		t.Fatal("stale browser issued credential")
	}
	if _, err := store.AuthenticateBridge(ctx, pair.Token); err != nil {
		t.Fatal("browser logout stopped independent bridge", err)
	}
	if err := store.RevokeBridge(ctx, owner.ID, pair.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthenticateBridge(ctx, pair.Token); err == nil {
		t.Fatal("revoked token accepted")
	}
	if err := store.AuthorizeBridgeScope(ctx, owner.ID, "b-"+pair.ID+"-dsh-example"); err == nil {
		t.Fatal("durable worker ignored revocation")
	}
}

func TestBoundBridgeCannotGainAuthorityWhenApplicationRemoved(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	owner, err := store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Register(ctx, Application{ID: "dsh-example", Origin: "http://127.0.0.1:19311", Callback: "/apps/example"}, "synthetic-client-token-long-enough")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Code(ctx, owner.ID, "dsh-example"); err != nil {
		t.Fatal(err)
	}
	c, err := store.Issue(ctx, owner.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.Session(ctx, c.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	pair, err := store.PairBridge(ctx, session, "Bound synthetic host")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the immutable authority recorded by the legacy binding importer.
	if _, err := store.db.Exec(`UPDATE identity_go_bridges SET application_id='dsh-example' WHERE id=?`, pair.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthenticateBridge(ctx, pair.Token); err != nil {
		t.Fatal(err)
	}
	if err := store.AuthorizeBridgeScope(ctx, owner.ID, "b-"+pair.ID+"-other-app"); err == nil {
		t.Fatal("bound credential broadened")
	}
	if err := store.RemoveApplication(ctx, "dsh-example"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthenticateBridge(ctx, pair.Token); err == nil {
		t.Fatal("removed binding became unrestricted")
	}
	if err := store.AuthorizeBridgeScope(ctx, owner.ID, "b-"+pair.ID+"-dsh-example"); err == nil {
		t.Fatal("removed application kept worker authority")
	}
}
