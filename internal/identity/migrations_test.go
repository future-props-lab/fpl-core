package identity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestExplicitUserSchemaUpgradePreservesIDsSessionsGrantsAndBindings(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "identity.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var original []sqlite.Migration
	if err := json.Unmarshal(migrationBytes, &original); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Apply(ctx, db, "core-identity", original); err != nil {
		t.Fatal(err)
	}
	user := "11111111-1111-4111-8111-111111111111"
	local := "22222222-2222-4222-8222-222222222222"
	hash, err := HashPassword("synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO account(id,username,display_name,password,role,revision,legacy) VALUES(?,?,?,?,?,9,0),(?,'local-owner','Local owner',NULL,'admin',0,1)", user, "Synthetic.User", "Original name", hash, "user", local); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO app_client VALUES('dsh-test',?,'http://127.0.0.1:19311','/callback')", digest("synthetic-app-token")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO account_application VALUES(?,'dsh-test')", user); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO identity_bridge_binding VALUES('bridge',?,'dsh-test')", user); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO account_session VALUES(?,?,'synthetic-csrf',?,'dsh-test')", digest("synthetic-session"), user, time.Now().Unix()+3600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO app_login VALUES(?,?,'dsh-test',?)", digest("synthetic-code"), user, time.Now().Unix()+60); err != nil {
		t.Fatal(err)
	}
	legacyInvite := "synthetic-prototype-invitation-1234567890"
	legacyExpiry := time.Now().Unix() + 86400
	if _, err := db.Exec("INSERT INTO account_invite VALUES(?,?)", digest(legacyInvite), legacyExpiry); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, root); err == nil {
		t.Fatal("startup silently upgraded a development database")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM _fpl_service_schema").Scan(&count); err != nil || count != 3 {
		t.Fatal("failed Open changed schema", count, err)
	}
	if err := Upgrade(ctx, root); err != nil {
		t.Fatal(err)
	}
	store, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='account_invite'").Scan(&count); err != nil || count != 0 {
		t.Fatal("second invitation fact remains", err)
	}
	if count, err := store.VerifyCredentials(ctx, nil); err != nil || count != 0 {
		t.Fatal("hash-only historical invitation treated as decryptable secret", err)
	}
	var originalDigest string
	var expires string
	if err := db.QueryRow("SELECT g.original_digest,CAST(i.expires_at AS TEXT) FROM identity_go_legacy_invites g JOIN registration_invite_codes i ON i.id=g.invite_id").Scan(&originalDigest, &expires); err != nil || originalDigest != digest(legacyInvite) {
		t.Fatal("historical invitation digest lost", err)
	}
	stamp, err := identityTime(expires)
	if err != nil || !stamp.Equal(time.Unix(legacyExpiry, 0)) {
		t.Fatal("historical invitation expiry changed", err)
	}
	if _, err := store.Create(ctx, "legacy.invited", "Legacy invited", "synthetic-invited-password", "user", legacyInvite); err != nil {
		t.Fatal("historical invitation cannot redeem", err)
	}
	if _, err := store.Create(ctx, "legacy.reused", "Must fail", "synthetic-invited-password", "user", legacyInvite); err == nil {
		t.Fatal("historical invitation redeemed twice")
	}
	account, err := store.Account(ctx, user)
	if err != nil || account.ID != user || account.Username != "Synthetic.User" || account.DisplayName != "Original name" || account.Revision != 9 || account.Role != "user" || account.Status != "active" {
		t.Fatal("account facts changed during upgrade", err)
	}
	owner, err := store.LocalOwner(ctx)
	if err != nil || owner.ID != local || !owner.Legacy {
		t.Fatal("local recovery identity changed", err)
	}
	session, err := store.Session(ctx, "synthetic-session", "dsh-test")
	if err != nil || session.AccountID != user || session.CSRF != "synthetic-csrf" {
		t.Fatal("session binding lost", err)
	}
	if granted, err := store.HasGrant(ctx, user, "dsh-test"); err != nil || !granted {
		t.Fatal("application grant lost", err)
	}
	var bound string
	if err := db.QueryRow("SELECT account_id FROM identity_bridge_binding WHERE bridge_id='bridge'").Scan(&bound); err != nil || bound != user {
		t.Fatal("bridge binding changed", err)
	}
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='account'").Scan(&count); err != nil || count != 0 {
		t.Fatal("two mutable account facts remained", err)
	}
	violations, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	if violations.Next() {
		t.Fatal("upgrade left broken foreign keys")
	}
	violations.Close()
	if err := Upgrade(ctx, root); err != nil {
		t.Fatal("explicit upgrade not idempotent", err)
	}
}

func TestInvalidPrototypeInvitationRejectsUpgradeWithoutDroppingOriginal(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "identity.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migrations := Migrations()
	boundary := 0
	for index, migration := range migrations {
		if migration.ID == "identity-invitations-v7" {
			boundary = index
			break
		}
	}
	if boundary == 0 {
		t.Fatal("invitation migration missing")
	}
	if err := sqlite.Apply(ctx, db, "core-identity", migrations[:boundary]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO account_invite VALUES('invalid-historical-digest',?)", time.Now().Unix()+3600); err != nil {
		t.Fatal(err)
	}
	if err := Upgrade(ctx, root); err == nil {
		t.Fatal("invalid historical invitation silently dropped")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM account_invite WHERE digest='invalid-historical-digest'").Scan(&count); err != nil || count != 1 {
		t.Fatal("original invalid row lost", err)
	}
	if err := db.QueryRow("SELECT count(*) FROM identity_go_legacy_invites").Scan(&count); err == nil {
		t.Fatal("partial upgrade table committed")
	}
}

func TestProfileFieldsAndRequiredPasswordChangeRemainAuthoritative(t *testing.T) {
	ctx := context.Background()
	store, _ := testStore(t)
	account, err := store.Create(ctx, "profile.user", "Original display name", "synthetic-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("UPDATE users SET email='synthetic@example.invalid',email_normalized='synthetic@example.invalid',avatar_relative_path='avatars/synthetic.webp',avatar_content_type='image/webp',avatar_content_sha256=?,must_change_password=1 WHERE id=?", strings.Repeat("a", 64), account.ID); err != nil {
		t.Fatal(err)
	}
	profile, err := store.Account(ctx, account.ID)
	if err != nil || !profile.MustChangePassword || profile.Email == nil || *profile.Email != "synthetic@example.invalid" || profile.AvatarPath != "avatars/synthetic.webp" {
		t.Fatal("profile facts dropped", err)
	}
	credentials, err := store.Login(ctx, "PROFILE.USER", "synthetic-password-123", "synthetic")
	if err != nil || !credentials.Account.MustChangePassword {
		t.Fatal("required password change lost at login", err)
	}
	if _, err := store.Issue(ctx, account.ID, "workshop", time.Hour); err == nil {
		t.Fatal("account bypassed required password change")
	}
	if err := store.ChangePassword(ctx, account.ID, "wrong", "new-synthetic-password-456"); err == nil {
		t.Fatal("wrong current password accepted")
	}
	if err := store.ChangePassword(ctx, account.ID, "synthetic-password-123", "new-synthetic-password-456"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Session(ctx, credentials.Token, "core"); err == nil {
		t.Fatal("password change retained old session")
	}
	profile, err = store.Account(ctx, account.ID)
	if err != nil || profile.MustChangePassword || profile.Email == nil || profile.AvatarPath != "avatars/synthetic.webp" {
		t.Fatal("password change lost profile metadata", err)
	}
	if _, err := store.Login(ctx, "profile.user", "new-synthetic-password-456", "synthetic"); err != nil {
		t.Fatal("new password unusable", err)
	}
}
