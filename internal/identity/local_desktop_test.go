package identity

import (
	"context"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func localDesktopFixture(t *testing.T) (*Store, LocalDesktopApplication) {
	t.Helper()
	s, _ := testStore(t)
	a, err := s.Create(context.Background(), "desktop-original", "Original", "synthetic-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	return s, LocalDesktopApplication{AccountID: a.ID, CoreOrigin: "http://127.0.0.1:19310", Application: Application{ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:9361", Callback: "/apps/auth/callback"}, ClientToken: strings.Repeat("s", 43), Bridge: protocol.InstallationBridge{ID: "synthetic-local-bridge", Token: strings.Repeat("b", 43)}}
}

func TestLocalDesktopBindsExistingUserWithoutSessionOrPasswordChange(t *testing.T) {
	s, v := localDesktopFixture(t)
	ctx := context.Background()
	before, err := s.Account(ctx, v.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM account_session").Scan(&count); err != nil {
		t.Fatal(err)
	}
	grant, err := s.ConfigureLocal(ctx, v)
	if err != nil || grant.AccountID != v.AccountID || grant.Client == nil || grant.Bridge.Token != v.Bridge.Token {
		t.Fatal("configuration", err)
	}
	var after int
	s.db.QueryRow("SELECT count(*) FROM account_session").Scan(&after)
	if count != after {
		t.Fatal("configuration issued user session")
	}
	if _, err = s.ConfigureLocal(ctx, v); err != nil {
		t.Fatal("same-input reconciliation", err)
	}
	current, _ := s.Account(ctx, v.AccountID)
	if current != before {
		t.Fatal("original account changed")
	}
	credentials, err := s.LocalDesktopSession(ctx, v, v.Application.ID, v.ClientToken, v.Bridge.Token)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, credentials.Token, v.Application.ID)
	if err != nil || session.AccountID != v.AccountID || session.Kind != "browser" || session.Audience != v.Application.ID {
		t.Fatal("original app session", err)
	}
	if _, err = s.Session(ctx, credentials.Token, "core"); err == nil {
		t.Fatal("application session became Core owner session")
	}
	if _, err = s.Login(ctx, "desktop-original", "synthetic-password-123", "test"); err != nil {
		t.Fatal("original password lost", err)
	}
}

func TestLocalDesktopRejectsWrongScopeLateRevocationAndAuditFailure(t *testing.T) {
	t.Run("scope and revocation", func(t *testing.T) {
		s, v := localDesktopFixture(t)
		ctx := context.Background()
		if _, e := s.ConfigureLocal(ctx, v); e != nil {
			t.Fatal(e)
		}
		for _, q := range []struct{ app, client, bridge string }{{"dsh-video-editor", v.ClientToken, v.Bridge.Token}, {v.Application.ID, "wrong", v.Bridge.Token}, {v.Application.ID, v.ClientToken, "wrong"}} {
			if _, e := s.LocalDesktopSession(ctx, v, q.app, q.client, q.bridge); e == nil {
				t.Fatal("foreign launch accepted")
			}
		}
		if e := s.RevokeApplication(ctx, v.AccountID, v.Application.ID); e != nil {
			t.Fatal(e)
		}
		if _, e := s.LocalDesktopSession(ctx, v, v.Application.ID, v.ClientToken, v.Bridge.Token); e == nil {
			t.Fatal("revoked app minted local session")
		}
		if _, e := s.ConfigureLocal(ctx, v); e == nil {
			t.Fatal("retry restored revoked grant")
		}
	})
	t.Run("audit rollback", func(t *testing.T) {
		s, v := localDesktopFixture(t)
		ctx := context.Background()
		if _, e := s.ConfigureLocal(ctx, v); e != nil {
			t.Fatal(e)
		}
		if _, e := s.db.Exec(`CREATE TRIGGER fail_desktop_audit BEFORE INSERT ON security_audit_events BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); e != nil {
			t.Fatal(e)
		}
		_, e := s.LocalDesktopSession(ctx, v, v.Application.ID, v.ClientToken, v.Bridge.Token)
		if e == nil {
			t.Fatal("unrecorded session returned")
		}
		var n int
		s.db.QueryRow("SELECT count(*) FROM account_session").Scan(&n)
		if n != 0 {
			t.Fatal("audit failure retained session")
		}
	})
	t.Run("configuration rollback", func(t *testing.T) {
		s, v := localDesktopFixture(t)
		ctx := context.Background()
		if _, e := s.db.Exec(`CREATE TRIGGER fail_local_bridge BEFORE INSERT ON identity_go_bridges BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); e != nil {
			t.Fatal(e)
		}
		if _, e := s.ConfigureLocal(ctx, v); e == nil {
			t.Fatal("partial application acknowledged")
		}
		var n int
		s.db.QueryRow("SELECT count(*) FROM app_client").Scan(&n)
		if n != 0 {
			t.Fatal("partial app retained")
		}
	})
}
