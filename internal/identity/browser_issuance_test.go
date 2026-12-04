package identity

import (
	"context"
	"testing"
)

func TestSSOExchangeRecordsBrowserSourceAndCanPairPlugin(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	owner, err := s.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	app, err := s.Register(ctx, Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19363", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	code, _, err := s.Code(ctx, owner.ID, app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, "CREATE TRIGGER synthetic_exchange_kind_failure BEFORE INSERT ON identity_go_session_kind BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exchange(ctx, app.ID, app.Token, code); err == nil {
		t.Fatal("published unclassified browser")
	}
	var count int
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM app_login WHERE digest=?", digest(code)).Scan(&count); err != nil || count != 1 {
		t.Fatal("failed issuance consumed one-use code", count, err)
	}
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM account_session").Scan(&count); err != nil || count != 0 {
		t.Fatal("orphaned session", count, err)
	}
	if _, err = s.db.ExecContext(ctx, "DROP TRIGGER synthetic_exchange_kind_failure"); err != nil {
		t.Fatal(err)
	}
	browser, err := s.Exchange(ctx, app.ID, app.Token, code)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, browser.Token, app.ID)
	if err != nil || session.Kind != "browser" {
		t.Fatal(session.Kind, err)
	}
	if err = s.RequireApplicationBrowser(ctx, session); err != nil {
		t.Fatal(err)
	}
	plugin, err := s.DelegateApplication(ctx, app.ID, browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	delegated, err := s.Session(ctx, plugin.Token, app.ID)
	if err != nil || delegated.Kind != "plugin" {
		t.Fatal(delegated.Kind, err)
	}
	if _, err = s.DelegateApplication(ctx, app.ID, plugin.Token); err == nil {
		t.Fatal("plugin minted another pairing")
	}
	if _, err = s.Exchange(ctx, app.ID, app.Token, code); err == nil {
		t.Fatal("successful exchange reused code")
	}
}
func TestInvitationBrowserProvenanceFailureRollsBackRedemption(t *testing.T) {
	ctx := context.Background()
	invites, admin, _ := invitationsFixture(t)
	s := invites.Store
	invite, secret, err := invites.Create(ctx, admin, "Browser provenance", 1, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, "CREATE TRIGGER synthetic_registration_kind_failure BEFORE INSERT ON identity_go_session_kind BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	body := AccountRegistration{Username: "browser-provenance", Password: "synthetic-register-password", Invitation: secret}
	if _, err = s.RedeemInvitation(ctx, body, "test-provenance", nil); err == nil {
		t.Fatal("registration published session without provenance")
	}
	var count int
	if err = s.db.QueryRowContext(ctx, "SELECT used_count FROM registration_invite_codes WHERE id=?", invite.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed provenance consumed invitation", count, err)
	}
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE username_normalized=?", body.Username).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed provenance created account", count, err)
	}
	if _, err = s.db.ExecContext(ctx, "DROP TRIGGER synthetic_registration_kind_failure"); err != nil {
		t.Fatal(err)
	}
	browser, err := s.RedeemInvitation(ctx, body, "test-provenance", nil)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, browser.Token, "core")
	if err != nil || session.Kind != "browser" {
		t.Fatal(session.Kind, err)
	}
}
