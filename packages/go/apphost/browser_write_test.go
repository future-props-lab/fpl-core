package apphost

import (
	"context"
	client "github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"testing"
)

func TestBrowserWriteKeepsOriginalProvenanceAndLiveSession(t *testing.T) {
	for name, change := range map[string]func(*client.Session){
		"plugin":       func(s *client.Session) { s.Kind = "plugin" },
		"unclassified": func(s *client.Session) { s.Kind = "unclassified" },
		"audience":     func(s *client.Session) { s.Audience = "dsh-other-workshop" },
		"revoked":      func(s *client.Session) { s.Account.Active = false },
		"password":     func(s *client.Session) { s.Account.MustChangePassword = true },
		"role":         func(s *client.Session) { s.Account.Role = "admin" },
		"account":      func(s *client.Session) { s.Account.ID = "other" },
		"session":      func(s *client.Session) { s.ID = "other-session" },
		"expired":      func(s *client.Session) { s.Expires = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			a := &backgroundDriftAuthority{}
			s, _ := a.Introspect(context.Background(), "synthetic-token")
			p := Principal{Account: s.Account, OwnerID: s.Account.ID, Token: "synthetic-token", authority: a, Actor: protocol.Actor{UserID: s.Account.ID, PlatformRole: s.Account.Role, AuthKind: "session", SessionID: &s.ID, Purpose: "studio", Scopes: []string{"studio:private_read", "studio:write"}}}
			if err := p.RefreshBrowserWrite(context.Background()); err != nil {
				t.Fatal(err)
			}
			a.change = change
			if err := p.RefreshBrowserWrite(context.Background()); err == nil {
				t.Fatal("changed browser authorization accepted")
			}
		})
	}
}
