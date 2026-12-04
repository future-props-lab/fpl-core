package identity

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/secrets"
)

func keyFixture(t *testing.T) (Keys, Session, string) {
	t.Helper()
	s, root := testStore(t)
	s.now = func() time.Time { return time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC) }
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(context.Background(), "key-owner", "Key owner", "synthetic-key-password", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Issue(context.Background(), a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(context.Background(), c.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	return Keys{Store: s, Cipher: cipher}, session, "synthetic-key-password"
}

func TestAPIKeyLifecycleScopesPrivateStorageAndFreshReauthentication(t *testing.T) {
	ctx := context.Background()
	k, session, password := keyFixture(t)
	key, secret, err := k.Create(ctx, session, " Synthetic key ", []string{"studio:write", "studio:write"}, 90, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if key.Name != "Synthetic key" || key.Revision != 0 || !key.Available || len(key.Scopes) != 2 || !strings.HasPrefix(secret, "fpm_") {
		t.Fatal("created key contract")
	}
	var hash, cipher, audit string
	if err := k.Store.db.QueryRowContext(ctx, "SELECT key_hash,secret_ciphertext FROM management_api_keys WHERE id=?", key.ID).Scan(&hash, &cipher); err != nil {
		t.Fatal(err)
	}
	if hash != digest(secret) || cipher == secret || strings.Contains(cipher, secret) {
		t.Fatal("plaintext persisted")
	}
	if _, err := k.Reveal(ctx, session, key.ID, ""); err == nil {
		t.Fatal("unconfirmed session revealed key")
	}
	if err := k.Store.Reauthenticate(ctx, session, "wrong-password"); err == nil {
		t.Fatal("wrong password accepted")
	}
	if err := k.Store.Reauthenticate(ctx, session, password); err != nil {
		t.Fatal(err)
	}
	if got, err := k.Reveal(ctx, session, key.ID, ""); err != nil || got != secret {
		t.Fatal("original secret did not round trip", err)
	}
	authority, err := k.Authenticate(ctx, secret, true)
	if err != nil || authority.Account.ID != session.AccountID || authority.KeyID != key.ID || len(authority.Scopes) != 3 {
		t.Fatal("authority", err)
	}
	if err := k.AuthorizeTask(ctx, session.AccountID, key.ID); err != nil {
		t.Fatal(err)
	}
	items, err := k.List(ctx, session)
	if err != nil || len(items) != 1 || items[0].LastUsed == nil || items[0].Revision != 0 {
		t.Fatal("last-used mutated revision or list", err)
	}
	raw, _ := json.Marshal(items)
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), hash) || strings.Contains(string(raw), cipher) {
		t.Fatal("private credential escaped list")
	}
	if _, err := k.Change(ctx, session, key.ID, "renew", 1, 30, ""); err == nil {
		t.Fatal("stale CAS accepted")
	}
	updated, err := k.Change(ctx, session, key.ID, "renew", 0, 30, "")
	if err != nil || updated.Revision != 1 || updated.Expires != "2027-04-02T00:00:00.000000Z" {
		t.Fatal("renew", updated.Expires, err)
	}
	updated, err = k.Change(ctx, session, key.ID, "revoke", 1, 0, "")
	if err != nil || updated.Revision != 2 || updated.Available || updated.Revoked == nil {
		t.Fatal("revoke", err)
	}
	if _, err := k.Authenticate(ctx, secret, false); err == nil {
		t.Fatal("revoked key authenticated")
	}
	if err := k.AuthorizeTask(ctx, session.AccountID, key.ID); err == nil {
		t.Fatal("queued task kept revoked authority")
	}
	if _, err := k.Reveal(ctx, session, key.ID, ""); err == nil {
		t.Fatal("revoked key revealed")
	}
	if _, err := k.Change(ctx, session, key.ID, "renew", 2, 30, ""); err == nil {
		t.Fatal("revoked key renewed")
	}
	if _, err := k.Change(ctx, session, key.ID, "delete", 2, 0, ""); err != nil {
		t.Fatal(err)
	}
	if err := k.Store.db.QueryRowContext(ctx, "SELECT group_concat(metadata_json) FROM security_audit_events").Scan(&audit); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(audit, secret) || strings.Contains(audit, cipher) || strings.Contains(audit, hash) {
		t.Fatal("credential leaked into audit")
	}
}

func TestAPIKeyOwnerScopeExpiryAndPasswordStatusAreRechecked(t *testing.T) {
	ctx := context.Background()
	k, session, _ := keyFixture(t)
	key, secret, err := k.Create(ctx, session, "read", []string{"studio:read"}, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Authenticate(ctx, secret, false); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Authenticate(ctx, secret, true); err == nil {
		t.Fatal("read-only key wrote")
	}
	if err := k.AuthorizeTask(ctx, session.AccountID, key.ID); err == nil {
		t.Fatal("read-only key dispatched task")
	}
	if err := k.AuthorizeTask(ctx, "another-account", key.ID); err == nil {
		t.Fatal("credential crossed owner")
	}
	for _, mutation := range []string{
		"UPDATE management_api_keys SET scopes='[\"unknown:scope\"]'",
		"UPDATE management_api_keys SET scopes='[]'",
		"UPDATE management_api_keys SET scopes='[\"studio:read\"]',expires_at='2026-12-03 00:00:00.000000'",
		"UPDATE management_api_keys SET expires_at='2027-01-01 00:00:00.000000'; UPDATE users SET must_change_password=1 WHERE username='key-owner'",
		"UPDATE users SET must_change_password=0,status='disabled' WHERE username='key-owner'",
	} {
		if _, err := k.Store.db.ExecContext(ctx, mutation); err != nil {
			t.Fatal(err)
		}
		if _, err := k.Authenticate(ctx, secret, false); err == nil {
			t.Fatal("invalid authority accepted", mutation)
		}
	}
}

func TestAPIKeyAuditFailureRollsBackCreationAndReauthenticationExpires(t *testing.T) {
	ctx := context.Background()
	k, session, password := keyFixture(t)
	if _, err := k.Store.db.ExecContext(ctx, "CREATE TRIGGER reject_key_audit BEFORE INSERT ON security_audit_events BEGIN SELECT RAISE(ABORT,'synthetic audit failure'); END"); err != nil {
		t.Fatal(err)
	}
	_, secret, err := k.Create(ctx, session, "rollback", []string{"studio:write"}, 30, "")
	if err == nil || secret != "" {
		t.Fatal("failed audit returned secret")
	}
	var count int
	if err := k.Store.db.QueryRowContext(ctx, "SELECT count(*) FROM management_api_keys").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial key commit", err)
	}
	if _, err := k.Store.db.ExecContext(ctx, "DROP TRIGGER reject_key_audit"); err != nil {
		t.Fatal(err)
	}
	key, _, err := k.Create(ctx, session, "freshness", []string{"studio:read"}, 30, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Store.Reauthenticate(ctx, session, password); err != nil {
		t.Fatal(err)
	}
	now := k.Store.now()
	k.Store.now = func() time.Time { return now.Add(601 * time.Second) }
	if _, err := k.Reveal(ctx, session, key.ID, ""); err == nil {
		t.Fatal("expired confirmation revealed secret")
	}
	for range 5 {
		if err := k.Store.Reauthenticate(ctx, session, "wrong"); err == nil {
			t.Fatal("bad reauthentication")
		}
	}
	if err := k.Store.Reauthenticate(ctx, session, password); err == nil {
		t.Fatal("brute-force limit bypassed")
	}
	k.Store.now = func() time.Time { return now.Add(902 * time.Second) }
	if err := k.Store.Reauthenticate(ctx, session, password); err != nil {
		t.Fatal("rate limit failed to expire", err)
	}
}
