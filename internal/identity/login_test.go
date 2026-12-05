package identity

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestLoginDoesNotLeaveSessionWhenRecentPasswordProofFails(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, err := s.Create(ctx, "Login", "Generated login", "test-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER synthetic_reauth_failure BEFORE INSERT ON identity_go_reauthentication BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	credentials, err := s.LoginFrom(ctx, "LOGIN", "test-password-123", "fixture", "127.0.0.1")
	if err == nil || credentials.Token != "" || credentials.CSRF != "" {
		t.Fatal("failed login returned credentials")
	}
	var sessions, proofs, audits int
	var last sql.NullString
	if err := s.db.QueryRow("SELECT count(*) FROM account_session WHERE account_id=?", a.ID).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM identity_go_reauthentication").Scan(&proofs); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM security_audit_events WHERE event_type='auth.login' AND actor_user_id=?", a.ID).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT last_login_at FROM users WHERE id=?", a.ID).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 || proofs != 0 || audits != 0 || last.Valid {
		t.Fatal("partial login survived rollback", sessions, proofs, audits, last.Valid)
	}
}

func TestPasswordResetCannotCommitBetweenLoginVerificationAndSessionInsert(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, err := s.Create(ctx, "Concurrent", "Generated login", "test-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := HashPassword("replacement-password-456")
	if err != nil {
		t.Fatal(err)
	}
	paused, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var calls atomic.Int32
	clock := time.Now()
	s.now = func() time.Time {
		if calls.Add(1) == 2 {
			close(paused)
			<-release
		}
		return clock
	}
	type result struct {
		Credentials Credentials
		Error       error
	}
	completed := make(chan result, 1)
	go func() {
		c, err := s.Login(ctx, "Concurrent", "test-password-123", "fixture")
		completed <- result{c, err}
	}()
	select {
	case <-paused:
	case <-time.After(5 * time.Second):
		t.Fatal("login did not reach session-insertion barrier")
	}
	blocked, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	resetError := sqlite.Transaction(blocked, s.db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(blocked, "UPDATE users SET password_hash=?,revision=revision+1 WHERE id=?", replacement, a.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(blocked, "DELETE FROM account_session WHERE account_id=?", a.ID)
		return err
	})
	cancel()
	unblock()
	var login result
	select {
	case login = <-completed:
	case <-time.After(5 * time.Second):
		t.Fatal("login did not finish")
	}
	if !errors.Is(resetError, context.DeadlineExceeded) {
		t.Fatal("password reset entered the credential-verification/session gap", resetError)
	}
	if login.Error != nil {
		t.Fatal(login.Error)
	}
	if _, err := s.Session(ctx, login.Credentials.Token, "core"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetPassword(ctx, a.ID, "replacement-password-456"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, login.Credentials.Token, "core"); err == nil {
		t.Fatal("reset did not revoke the committed login")
	}
}
func TestLoginAuditAndLastLoginArePartOfSessionTransaction(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, err := s.Create(ctx, "Login", "Generated login", "test-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER synthetic_audit_failure BEFORE INSERT ON security_audit_events WHEN NEW.event_type='auth.login' BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	if credentials, err := s.Login(ctx, "Login", "test-password-123", "fixture"); err == nil || credentials.Token != "" {
		t.Fatal("login succeeded without its audit")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM account_session WHERE account_id=?", a.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("audit failure left session", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER synthetic_audit_failure"); err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.now = func() time.Time { return clock }
	credentials, err := s.LoginFrom(ctx, "LOGIN", "test-password-123", "fixture", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, credentials.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	var proof int64
	var last string
	var ip, metadata, outcome string
	if err := s.db.QueryRow("SELECT confirmed_at FROM identity_go_reauthentication WHERE session_digest=?", session.Digest).Scan(&proof); err != nil || proof != clock.Unix() {
		t.Fatal("recent-password proof missing", err)
	}
	if err := s.db.QueryRow("SELECT CAST(last_login_at AS TEXT) FROM users WHERE id=?", a.ID).Scan(&last); err != nil || last != identityStamp(clock) {
		t.Fatal("last-login fact missing", err)
	}
	if err := s.db.QueryRow("SELECT client_ip,metadata_json,outcome FROM security_audit_events WHERE actor_user_id=? AND event_type='auth.login'", a.ID).Scan(&ip, &metadata, &outcome); err != nil || ip != "127.0.0.1" || outcome != "success" || strings.Contains(metadata, "password") {
		t.Fatal("login audit", err)
	}
	if err := s.ResetPassword(ctx, a.ID, "replacement-password-456"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, credentials.Token, "core"); err == nil {
		t.Fatal("reset kept old login session")
	}
	if _, err := s.Login(ctx, "Login", "test-password-123", "after-reset"); err == nil {
		t.Fatal("old password authenticated after reset")
	}
	if _, err := s.Login(ctx, "Login", "replacement-password-456", "after-reset"); err != nil {
		t.Fatal(err)
	}
}
func TestFailedLoginAuditDoesNotInventAccountAndLimitWindowExpires(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	clock := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.now = func() time.Time { return clock }
	if _, err := s.LoginFrom(ctx, "missing-generated-user", "wrong", "fixture", "127.0.0.1"); err == nil {
		t.Fatal("missing account login")
	}
	var actor, owner sql.NullString
	var metadata, outcome string
	if err := s.db.QueryRow("SELECT actor_user_id,owner_user_id,metadata_json,outcome FROM security_audit_events WHERE event_type='auth.login'").Scan(&actor, &owner, &metadata, &outcome); err != nil || actor.Valid || owner.Valid || outcome != "failure" || strings.Contains(metadata, "missing-generated-user") || strings.Contains(metadata, "wrong") {
		t.Fatal("unknown login audit invented identity or retained input", err)
	}
	if _, err := s.db.Exec("UPDATE login_attempt SET failures=10,expires=? WHERE bucket=?", clock.Unix(), digest("fixture")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, "missing-generated-user", "wrong", "fixture"); err == nil {
		t.Fatal("missing account accepted")
	}
	var attempts int
	if err := s.db.QueryRow("SELECT failures FROM login_attempt WHERE bucket=?", digest("fixture")).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatal("expired attempt window inherited old failures", attempts, err)
	}
}
