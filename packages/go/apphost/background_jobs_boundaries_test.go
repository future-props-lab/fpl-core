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

type backgroundDriftAuthority struct {
	backgroundTestAuthority
	change func(*client.Session)
	app    string
}

func (a *backgroundDriftAuthority) ApplicationID() string {
	if a.app != "" {
		return a.app
	}
	return a.backgroundTestAuthority.ApplicationID()
}
func (a *backgroundDriftAuthority) Introspect(ctx context.Context, token string) (client.Session, error) {
	s, e := a.backgroundTestAuthority.Introspect(ctx, token)
	if a.change != nil {
		a.change(&s)
	}
	return s, e
}
func TestBackgroundProofRequiresOriginalLiveKindAudienceAccountRoleSession(t *testing.T) {
	cases := map[string]func(*client.Session){
		"kind-plugin":          func(s *client.Session) { s.Kind = "plugin" },
		"kind-unknown":         func(s *client.Session) { s.Kind = "unclassified" },
		"audience":             func(s *client.Session) { s.Audience = "dsh-other-workshop" },
		"account":              func(s *client.Session) { s.Account.ID = "foreign" },
		"role":                 func(s *client.Session) { s.Account.Role = "admin" },
		"inactive":             func(s *client.Session) { s.Account.Active = false },
		"session":              func(s *client.Session) { s.ID = "replacement" },
		"expired":              func(s *client.Session) { s.Expires = 0 },
		"must-change-password": func(s *client.Session) { s.Account.MustChangePassword = true },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			a := &backgroundDriftAuthority{}
			ctx := context.Background()
			s, e := a.Introspect(ctx, "synthetic-token")
			if e != nil {
				t.Fatal(e)
			}
			p := Principal{Account: s.Account, OwnerID: s.Account.ID, Token: "synthetic-token", authority: a, Actor: protocol.Actor{AuthKind: "session", SessionID: &s.ID, Scopes: []string{"studio:write"}}}
			proof, e := p.CaptureBackgroundJob(ctx)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := proof.PrivateJSON()
			if e != nil || strings.Contains(string(raw), "synthetic-token") {
				t.Fatal("token in proof", e)
			}
			if _, e = json.Marshal(proof); e == nil {
				t.Fatal("public serialization")
			}
			restored, e := RestoreBackgroundJobAuthorization(raw)
			if e != nil {
				t.Fatal(e)
			}
			if e = restored.Refresh(ctx, &BackgroundJobs{core: a}, p.Token); e != nil {
				t.Fatal("unchanged actor rejected", e)
			}
			a.change = change
			if e = restored.Refresh(ctx, &BackgroundJobs{core: a}, p.Token); e == nil {
				t.Fatal("drifted actor authorized")
			}
		})
	}
}
func TestBackgroundCaptureRejectsMisclassifiedBrowserAndOtherApplication(t *testing.T) {
	a := &backgroundDriftAuthority{}
	ctx := context.Background()
	s, _ := a.Introspect(ctx, "synthetic-token")
	p := Principal{Account: s.Account, OwnerID: s.Account.ID, Token: "synthetic-token", authority: a, Actor: protocol.Actor{AuthKind: "session", SessionID: &s.ID, Scopes: []string{"studio:write"}}}
	proof, e := p.CaptureBackgroundJob(ctx)
	if e != nil {
		t.Fatal(e)
	}
	other := &backgroundDriftAuthority{app: "dsh-other-workshop"}
	if e = proof.Refresh(ctx, &BackgroundJobs{core: other}, p.Token); e == nil {
		t.Fatal("cross application runtime")
	}
	a.change = func(s *client.Session) { s.Kind = "plugin" }
	if _, e = p.CaptureBackgroundJob(ctx); e == nil {
		t.Fatal("plugin Core session captured as browser")
	}
}

func TestBackgroundActorMissingProvenanceIsUnavailableRatherThanReclassified(t *testing.T) {
	authority := &backgroundDriftAuthority{}
	ctx := context.Background()
	session, err := authority.Introspect(ctx, "synthetic-token")
	if err != nil {
		t.Fatal(err)
	}
	principal := Principal{Account: session.Account, OwnerID: session.Account.ID, Token: "synthetic-token", authority: authority, Actor: protocol.Actor{AuthKind: "session", SessionID: &session.ID, Scopes: []string{"studio:write"}}}
	proof, err := principal.CaptureBackgroundJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !proof.MatchesIdentity(principal.OwnerID, authority.ApplicationID()) || proof.MatchesIdentity("other", authority.ApplicationID()) {
		t.Fatal("identity comparison")
	}
	authority.change = func(s *client.Session) { s.Kind = "" }
	err = proof.Refresh(ctx, (&Host{cfg: Config{Core: authority}}).BackgroundJobs(), principal.Token)
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Status != 503 || problem.Code != "background_actor_provenance_unavailable" {
		t.Fatal("missing provenance silently reclassified", err)
	}
}
