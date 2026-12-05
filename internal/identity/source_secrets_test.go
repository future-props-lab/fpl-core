package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestSourceCredentialsRequireOriginalFernetKeyAndMatchingSecretHashes(t *testing.T) {
	ctx := context.Background()
	path, _, _ := identitySourceFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(ctx, path, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ table, hash, plain string }{{"management_api_keys", "key_hash", "fpm_synthetic-only-generated-token"}, {"registration_invite_codes", "code_hash", "synthetic-invitation-code"}} {
		encoded, err := cipher.Encrypt(row.plain)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE "+row.table+" SET secret_ciphertext=?,"+row.hash+"=?", encoded, digest(row.plain)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	os.Chmod(path, 0400)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	sourceSHA := hex.EncodeToString(sum[:])
	if count, err := VerifySourceCredentials(ctx, path, sourceSHA, cipher); err != nil || count != 2 {
		t.Fatal("source credentials could not be verified", count, err)
	}
	if _, err := VerifySourceCredentials(ctx, path, sourceSHA, nil); err == nil {
		t.Fatal("encrypted credentials imported without original key")
	}
	otherRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(otherRoot, 0700)
	wrong, err := secrets.Initialize(otherRoot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySourceCredentials(ctx, path, sourceSHA, wrong); err == nil {
		t.Fatal("replacement key accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(ctx, path, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE management_api_keys SET key_hash=?", digest("different synthetic token")); err != nil {
		t.Fatal(err)
	}
	db.Close()
	os.Chmod(path, 0400)
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum = sha256.Sum256(raw)
	if _, err := VerifySourceCredentials(ctx, path, hex.EncodeToString(sum[:]), cipher); err == nil {
		t.Fatal("decrypted secret did not match retained token hash")
	}
}

func TestImportedOriginalInvitationAndManagementKeyRemainUsable(t *testing.T) {
	ctx := context.Background()
	path, _, expected := identitySourceFixture(t)
	store, root := testStore(t)
	store.now = func() time.Time { return time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC) }
	cipher, err := secrets.Initialize(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(ctx, path, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ table, hash, plain string }{
		{"registration_invite_codes", "code_hash", "fpri_synthetic-original-source-invite"},
		{"management_api_keys", "key_hash", "fpm_synthetic-original-source-key"},
	} {
		encoded, err := cipher.Encrypt(item.plain)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE "+item.table+" SET "+item.hash+"=?,secret_ciphertext=?,expires_at='2027-01-01 00:00:00.000000'", digest(item.plain), encoded); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("UPDATE users SET must_change_password=0; UPDATE registration_invite_codes SET deleted_at=NULL,enabled=1,used_count=1,max_uses=2; UPDATE management_api_keys SET revoked_at=NULL"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	sourceSHA := hex.EncodeToString(sum[:])
	if count, err := VerifySourceCredentials(ctx, path, sourceSHA, cipher); err != nil || count != 2 {
		t.Fatal("original source secrets", err)
	}
	if _, err := store.ImportSourceSnapshot(ctx, path, sourceSHA, nil); err != nil {
		t.Fatal(err)
	}
	credentials, err := store.Login(ctx, "frozen.user", "synthetic-source-password-123", "source-test")
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.Session(ctx, credentials.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	invites := Invitations{Store: store, Cipher: cipher}
	inviteID := expected["registration_invite_codes"]["id"].(string)
	if plain, err := invites.Reveal(ctx, session, inviteID, ""); err != nil || plain != "fpri_synthetic-original-source-invite" {
		t.Fatal("imported invitation unavailable", err)
	}
	keys := Keys{Store: store, Cipher: cipher}
	keyID := expected["management_api_keys"]["id"].(string)
	if plain, err := keys.Reveal(ctx, session, keyID, ""); err != nil || plain != "fpm_synthetic-original-source-key" {
		t.Fatal("imported key unavailable", err)
	}
	if authority, err := keys.Authenticate(ctx, "fpm_synthetic-original-source-key", true); err != nil || authority.KeyID != keyID {
		t.Fatal("source private-read/write scopes not retained", err)
	}
	registered, err := store.RedeemInvitation(ctx, AccountRegistration{Username: "after-import", Password: "synthetic-after-import-password", Invitation: "fpri_synthetic-original-source-invite"}, "source-test", nil)
	if err != nil || registered.Account.ID == session.AccountID {
		t.Fatal("imported invitation could not register independently", err)
	}
	page, err := invites.Redemptions(ctx, session, inviteID, 1, 25)
	if err != nil || page.Total != 2 {
		t.Fatal("old redemption and new redemption not retained", err)
	}
	list, err := invites.List(ctx, session, "", "exhausted", 1, 25)
	if err != nil || list.Total != 1 || list.Items[0].ID != inviteID || list.Items[0].Used != 2 {
		t.Fatal("original quota not consumed", err)
	}
}
