package apphost

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"strings"
	"testing"
)

func TestJobAuthorizationRetainsOriginalIdentityAndRefreshesRevocationAndOwnerMapping(t *testing.T) {
	ctx := context.Background()
	authority := &testAuthority{}
	session, err := authority.Introspect(ctx, "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	p := Principal{Account: session.Account, OwnerID: "legacy-owned-data-id", Token: "synthetic-token", Actor: protocol.Actor{AuthKind: "session", SessionID: &session.ID}, authority: authority}
	proof, err := p.JobAuthorization()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(proof)
	if err != nil || strings.Contains(string(raw), "synthetic-token") {
		t.Fatal("job identity contains credential", err)
	}
	var saved JobAuthorization
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if err := saved.Refresh(ctx, authority, "synthetic-token"); err != nil {
		t.Fatal(err)
	}
	changed := saved
	changed.Role = "admin"
	if err := changed.Refresh(ctx, authority, "synthetic-token"); err == nil {
		t.Fatal("role change silently extended job authority")
	}
	changed = saved
	changed.SessionID = "other-session"
	if err := changed.Refresh(ctx, authority, "synthetic-token"); err == nil {
		t.Fatal("job switched to another session")
	}
	authority.profiles = map[string]client.DirectoryAccount{"legacy-owned-data-id": {ID: "legacy-owned-data-id", Active: true}}
	if err := saved.Refresh(ctx, authority, "synthetic-token"); err == nil {
		t.Fatal("alias collision permitted background write")
	}
	authority.profiles = nil
	authority.revoked = true
	var problem *fault.Error
	if err := saved.Refresh(ctx, authority, "synthetic-token"); !errors.As(err, &problem) || problem.Status != 401 {
		t.Fatal("revoked job did not fail closed", err)
	}
	authority.revoked = false
	authority.unavailable = true
	if err := saved.Refresh(ctx, authority, "synthetic-token"); !errors.As(err, &problem) || problem.Status != 503 {
		t.Fatal("temporary Core outage became permanent revocation", err)
	}
	if _, err := (Principal{}).JobAuthorization(); err == nil {
		t.Fatal("empty job identity captured")
	}
}
