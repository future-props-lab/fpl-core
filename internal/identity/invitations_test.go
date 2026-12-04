package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func invitationsFixture(t *testing.T) (Invitations, Session, string) {
	t.Helper()
	keys, session, password := keyFixture(t)
	if _, err := keys.Store.db.Exec("UPDATE users SET platform_role='admin',is_platform_admin=1 WHERE id=?", session.AccountID); err != nil {
		t.Fatal(err)
	}
	session.Role = "admin"
	return Invitations{Store: keys.Store, Cipher: keys.Cipher}, session, password
}

func TestInvitationLifecycleStatusPaginationAndReveal(t *testing.T) {
	ctx := context.Background()
	invites, admin, password := invitationsFixture(t)
	invite, secret, err := invites.Create(ctx, admin, "  Synthetic invitation  ", 3, 7, "127.0.0.1")
	if err != nil || invite.Status != "active" || invite.Name != "Synthetic invitation" || invite.MaxUses != 3 || len(secret) != 37 {
		t.Fatal("create", err)
	}
	if _, err := invites.Reveal(ctx, admin, invite.ID, ""); err == nil {
		t.Fatal("unconfirmed admin revealed invitation")
	}
	if err := invites.Store.Reauthenticate(ctx, admin, password); err != nil {
		t.Fatal(err)
	}
	if got, err := invites.Reveal(ctx, admin, invite.ID, ""); err != nil || got != secret {
		t.Fatal("original invitation unavailable", err)
	}
	list, err := invites.List(ctx, admin, "Synthetic", "active", 1, 1)
	if err != nil || list.Total != 1 || len(list.Items) != 1 {
		t.Fatal("list", err)
	}
	if _, err := invites.Change(ctx, admin, invite.ID, InvitationChange{Expected: 1, Action: "delete", Days: 7}, ""); err == nil {
		t.Fatal("stale invitation changed")
	}
	enabled := false
	invite, err = invites.Change(ctx, admin, invite.ID, InvitationChange{Expected: 0, Action: "updated", Enabled: &enabled}, "")
	if err != nil || invite.Status != "disabled" || invite.Revision != 1 {
		t.Fatal("disable", err)
	}
	// Status priority and expiration are identical for naive source timestamps.
	if _, err := invites.Store.db.Exec("UPDATE registration_invite_codes SET expires_at='2026-12-02 12:34:56.123456',used_count=max_uses WHERE id=?", invite.ID); err != nil {
		t.Fatal(err)
	}
	enabled = true
	invite, err = invites.Change(ctx, admin, invite.ID, InvitationChange{Expected: 1, Action: "updated", Enabled: &enabled}, "")
	if err != nil || invite.Status != "expired" {
		t.Fatal("expiry priority", err)
	}
	invite, err = invites.Change(ctx, admin, invite.ID, InvitationChange{Expected: 2, Action: "extend", Days: 2}, "")
	if err != nil || invite.Status != "exhausted" || invite.Expires != "2026-12-05T00:00:00.000000Z" {
		t.Fatal("extend", invite, err)
	}
	quota := 2
	if _, err := invites.Change(ctx, admin, invite.ID, InvitationChange{Expected: 3, Action: "updated", MaxUses: &quota}, ""); err == nil {
		t.Fatal("quota below usage accepted")
	}
	invite, err = invites.Change(ctx, admin, invite.ID, InvitationChange{Expected: 3, Action: "reset_expiry", Days: 1}, "")
	if err != nil || invite.Expires != "2026-12-10T00:00:00.000000Z" {
		t.Fatal("reset must use original validity", err)
	}
	invite, err = invites.Change(ctx, admin, invite.ID, InvitationChange{Expected: 4, Action: "delete", Days: 7}, "")
	if err != nil || invite.Status != "deleted" || invite.Enabled {
		t.Fatal("soft deletion", err)
	}
	list, err = invites.List(ctx, admin, "", "", 1, 25)
	if err != nil || list.Total != 0 {
		t.Fatal("deleted invitation appeared by default", err)
	}
	list, err = invites.List(ctx, admin, "", "deleted", 1, 25)
	if err != nil || list.Total != 1 {
		t.Fatal("deleted audit inventory lost", err)
	}
	if _, err := invites.Reveal(ctx, admin, invite.ID, ""); err == nil {
		t.Fatal("deleted invitation revealed")
	}
	if _, err := invites.Change(ctx, admin, invite.ID, InvitationChange{Expected: 5, Action: "extend", Days: 1}, ""); err == nil {
		t.Fatal("deleted invitation revived")
	}
}

func TestRegistrationAtomicallyRedeemsQuotaPreparesStorageAndPublishesSession(t *testing.T) {
	ctx := context.Background()
	invites, admin, _ := invitationsFixture(t)
	invite, secret, err := invites.Create(ctx, admin, "Two uses", 2, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	email := " Groẞ@example.invalid "
	body := AccountRegistration{Username: " Alice.Row ", Email: &email, Password: "synthetic-register-password", Invitation: " " + secret + " "}
	prepared := 0
	credentials, err := invites.Store.RedeemInvitation(ctx, body, "generated-ip", func(ctx context.Context, a Account) error {
		prepared++
		if a.Role != "user" || a.Legacy || a.MustChangePassword || a.Username != "Alice.Row" || a.DisplayName != "Alice.Row" {
			t.Fatal("wrong registration account")
		}
		return nil
	})
	if err != nil || prepared != 1 || credentials.Account.Email == nil || *credentials.Account.Email != "Groẞ@example.invalid" {
		t.Fatal("registration", err)
	}
	if _, err := invites.Store.Session(ctx, credentials.Token, "core"); err != nil {
		t.Fatal("first session not committed", err)
	}
	if _, err := invites.Store.Login(ctx, "alice.row", body.Password, "test-login"); err != nil {
		t.Fatal("registered password unavailable", err)
	}
	duplicateEmail := "gross@example.invalid"
	body.Username = "duplicate-email"
	body.Email = &duplicateEmail
	if _, err := invites.Store.RedeemInvitation(ctx, body, "generated-ip", nil); err == nil {
		t.Fatal("Unicode email conflict accepted")
	}
	redemptions, err := invites.Redemptions(ctx, admin, invite.ID, 1, 25)
	if err != nil || redemptions.Total != 1 || redemptions.Items[0].Username != "Alice.Row" {
		t.Fatal("redemption history", err)
	}
	list, err := invites.List(ctx, admin, "", "", 1, 25)
	if err != nil || list.Items[0].Used != 1 || list.Items[0].Revision != 1 {
		t.Fatal("failed registration consumed quota", err)
	}
	body.Username = "rollback-user"
	body.Email = nil
	if _, err := invites.Store.RedeemInvitation(ctx, body, "generated-ip", func(context.Context, Account) error { return errors.New("synthetic private storage failure") }); err == nil {
		t.Fatal("storage failure committed identity")
	}
	var count int
	if err := invites.Store.db.QueryRow("SELECT count(*) FROM users WHERE username_normalized='rollback-user'").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial identity", err)
	}
	if _, err := invites.Store.RedeemInvitation(ctx, body, "generated-ip", nil); err != nil {
		t.Fatal("rolled-back invitation could not retry", err)
	}
	body.Username = "quota-exhausted"
	if _, err := invites.Store.RedeemInvitation(ctx, body, "generated-ip", nil); err == nil {
		t.Fatal("quota reused")
	}
	list, err = invites.List(ctx, admin, "", "exhausted", 1, 25)
	if err != nil || list.Total != 1 || list.Items[0].Used != 2 {
		t.Fatal("exhausted state", err)
	}
	var audit string
	if err := invites.Store.db.QueryRow("SELECT group_concat(metadata_json) FROM security_audit_events").Scan(&audit); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(audit, secret) || strings.Contains(audit, body.Password) {
		t.Fatal("registration secret leaked to audit")
	}
}

func TestConcurrentRegistrationAdmitsOnlyOneFinalQuotaAndAuditFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	invites, admin, _ := invitationsFixture(t)
	invite, secret, err := invites.Create(ctx, admin, "Single use", 1, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for n := range 8 {
		wg.Go(func() {
			_, err := invites.Store.RedeemInvitation(ctx, AccountRegistration{Username: fmt.Sprintf("parallel-%d", n), Password: "synthetic-register-password", Invitation: secret}, "parallel-test", nil)
			if err == nil {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	redemptions, err := invites.Redemptions(ctx, admin, invite.ID, 1, 25)
	if err != nil || successes.Load() != 1 || redemptions.Total != 1 {
		t.Fatal("quota was not atomic", successes.Load(), err)
	}
	_, freshSecret, err := invites.Create(ctx, admin, "Audit failure", 1, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invites.Store.db.Exec("CREATE TRIGGER reject_registration_audit BEFORE INSERT ON security_audit_events WHEN NEW.event_type='registration_invite.redeemed' BEGIN SELECT RAISE(ABORT,'synthetic registration audit failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := invites.Store.RedeemInvitation(ctx, AccountRegistration{Username: "audit-rollback", Password: "synthetic-register-password", Invitation: freshSecret}, "audit-test", nil); err == nil {
		t.Fatal("audit failure committed registration")
	}
	var count int
	if err := invites.Store.db.QueryRow("SELECT count(*) FROM users WHERE username='audit-rollback'").Scan(&count); err != nil || count != 0 {
		t.Fatal("audit rollback lost", err)
	}
}

func TestInvitationsRecheckAdminRoleAndRegistrationLimits(t *testing.T) {
	ctx := context.Background()
	invites, admin, _ := invitationsFixture(t)
	_, secret, err := invites.Create(ctx, admin, "Limit", 1, 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invites.Store.db.Exec("UPDATE users SET platform_role='user',is_platform_admin=0 WHERE id=?", admin.AccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := invites.List(ctx, admin, "", "", 1, 25); err == nil {
		t.Fatal("stale admin role listed invitations")
	}
	if _, _, err := invites.Create(ctx, admin, "Denied", 1, 7, ""); err == nil {
		t.Fatal("stale admin role created invitation")
	}
	for range 10 {
		if _, err := invites.Store.RedeemInvitation(ctx, AccountRegistration{Username: "invalid", Password: "bad", Invitation: secret}, "limit-test", nil); err == nil {
			t.Fatal("invalid password accepted")
		}
	}
	if _, err := invites.Store.RedeemInvitation(ctx, AccountRegistration{Username: "valid", Password: "synthetic-register-password", Invitation: secret}, "limit-test", nil); err == nil || !strings.Contains(err.Error(), "registration_rate_limited") {
		t.Fatal("registration throttle", err)
	}
	now := invites.Store.now()
	invites.Store.now = func() time.Time { return now.Add(301 * time.Second) }
	if _, err := invites.Store.RedeemInvitation(ctx, AccountRegistration{Username: "valid", Password: "synthetic-register-password", Invitation: secret}, "limit-test", nil); err != nil {
		t.Fatal("limit did not expire", err)
	}
}
