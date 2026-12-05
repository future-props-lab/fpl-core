package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

func identitySourceFixture(t *testing.T) (string, string, map[string]map[string]any) {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	path := filepath.Join(root, "service.db")
	db, err := sqlite.Create(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Apply(ctx, db, "identity", SourceMigrations()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	password, err := HashPassword("synthetic-source-password-123")
	if err != nil {
		t.Fatal(err)
	}
	id := func(table string) string {
		return uuid.NewSHA1(uuid.NameSpaceURL, []byte("synthetic-source-identity:"+table)).String()
	}
	stamp := "2026-01-02 03:04:05.123456"
	expected := map[string]map[string]any{}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("PRAGMA defer_foreign_keys=ON"); err != nil {
		t.Fatal(err)
	}
	for _, table := range sourceIdentityTables {
		rows, err := tx.Query("PRAGMA table_info(\"" + table + "\")")
		if err != nil {
			t.Fatal(err)
		}
		columns := []string{}
		values := []any{}
		expected[table] = map[string]any{}
		for rows.Next() {
			var pos, required, primary int
			var name, kind string
			var defaults any
			if err := rows.Scan(&pos, &name, &kind, &required, &defaults, &primary); err != nil {
				t.Fatal(err)
			}
			var value any = "synthetic"
			if required == 0 {
				value = nil
			}
			if kind == "INTEGER" || kind == "BOOLEAN" {
				value = int64(1)
			}
			if kind == "DATETIME" {
				value = stamp
			}
			if kind == "JSON" {
				value = `{"opaque":{"unknown_paid_state":"retained","integer":9007199254740993},"items":[]}`
			}
			switch name {
			case "id":
				value = id(table)
			case "user_id", "owner_user_id", "owner_id", "actor_user_id", "target_user_id":
				value = id("users")
			case "session_id":
				value = id("auth_sessions")
			case "invite_id":
				value = id("registration_invite_codes")
			case "audit_event_id":
				value = id("security_audit_events")
			case "username", "username_normalized":
				value = "frozen.user"
			case "display_name":
				value = "Synthetic frozen owner"
			case "email", "email_normalized":
				value = "synthetic@example.invalid"
			case "password_hash":
				value = password
			case "status":
				value = "active"
			case "platform_role":
				value = "admin"
			case "is_platform_admin", "must_change_password":
				value = int64(1)
			case "avatar_relative_path", "avatar_content_type", "avatar_content_sha256":
				value = ""
			case "purpose":
				value = "studio"
			case "token_hash", "csrf_hash", "code_hash", "key_hash", "fingerprint", "content_sha256":
				value = strings.Repeat("a", 64)
			case "secret", "pending_secret", "secret_ciphertext":
				value = "synthetic-opaque-encrypted-value"
			case "scopes":
				value = `["studio:private_read","studio:write"]`
			case "parent_id":
				value = nil
			}
			columns = append(columns, "\""+name+"\"")
			values = append(values, value)
			expected[table][name] = value
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		query := "INSERT INTO \"" + table + "\"(" + strings.Join(columns, ",") + ") VALUES(" + strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",") + ")"
		if _, err := tx.Exec(query, values...); err != nil {
			t.Fatal("synthetic source fixture", table, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	return path, hex.EncodeToString(sum[:]), expected
}

func TestIdentitySnapshotImportPreservesAllTablesOpaqueCellsAndExactTimes(t *testing.T) {
	path, digest, expected := identitySourceFixture(t)
	store, _ := testStore(t)
	ctx := context.Background()
	prepared := 0
	receipt, err := store.ImportSourceSnapshot(ctx, path, digest, func(context.Context, Account) error { prepared++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if prepared != 1 || len(receipt.Tables) != len(sourceIdentityTables) || receipt.SourceSHA != digest {
		t.Fatal("source closure incomplete")
	}
	for table, fields := range expected {
		if receipt.Tables[table] != 1 {
			t.Fatal("source table count changed", table)
		}
		for column, expected := range fields {
			var value any
			if err := store.db.QueryRow("SELECT CASE WHEN 1 THEN \"" + column + "\" END FROM \"" + table + "\"").Scan(&value); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(value, expected) {
				t.Fatalf("source storage class or bytes changed for %s.%s (%T -> %T)", table, column, expected, value)
			}
		}
	}
	if _, err := store.LocalOwner(ctx); err == nil {
		t.Fatal("imported account silently became a recovery login")
	}
	accounts, err := store.Accounts(ctx)
	if err != nil || len(accounts) != 1 || !accounts[0].MustChangePassword || accounts[0].Email == nil {
		t.Fatal("profile or password-change flag lost", err)
	}
	if _, err := store.Login(ctx, "FROZEN.USER", "synthetic-source-password-123", "synthetic"); err != nil {
		t.Fatal("preserved password hash unusable", err)
	}
	replayed, err := store.ImportSourceSnapshot(ctx, path, digest, func(context.Context, Account) error { t.Fatal("completed import reprovisioned a profile"); return nil })
	if err != nil || !reflect.DeepEqual(replayed, receipt) {
		t.Fatal("import receipt not immutable", err)
	}
	var imports int
	if err := store.db.QueryRow("SELECT count(*) FROM identity_go_snapshot_imports").Scan(&imports); err != nil || imports != 1 {
		t.Fatal("snapshot import repeated", err)
	}
}

func TestIdentityImportRollbackAndExistingDestinationProtection(t *testing.T) {
	path, digest, _ := identitySourceFixture(t)
	ctx := context.Background()
	store, _ := testStore(t)
	original, err := store.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec("CREATE TRIGGER injected_identity_import BEFORE INSERT ON security_audit_events BEGIN SELECT RAISE(ABORT,'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportSourceSnapshot(ctx, path, digest, nil); err == nil {
		t.Fatal("injected import failure committed")
	}
	owner, err := store.LocalOwner(ctx)
	if err != nil || owner.ID != original.ID {
		t.Fatal("failed import removed original bootstrap", err)
	}
	var rows int
	if err := store.db.QueryRow("SELECT count(*) FROM management_api_keys").Scan(&rows); err != nil || rows != 0 {
		t.Fatal("failed import retained partial credentials", err)
	}
	if _, err := store.db.Exec("DROP TRIGGER injected_identity_import"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportSourceSnapshot(ctx, path, digest, nil); err != nil {
		t.Fatal("known rollback could not retry", err)
	}
	used, _ := testStore(t)
	if _, err := used.Create(ctx, "existing.user", "Existing", "synthetic-existing-password", "user", ""); err != nil {
		t.Fatal(err)
	}
	called := false
	if _, err := used.ImportSourceSnapshot(ctx, path, digest, func(context.Context, Account) error { called = true; return nil }); err == nil || called {
		t.Fatal("existing destination was overwritten or provisioned")
	}
}

func TestIdentitySnapshotRejectsWritableChangedOrUncheckpointedSources(t *testing.T) {
	path, digest, _ := identitySourceFixture(t)
	store, _ := testStore(t)
	ctx := context.Background()
	if _, err := store.ImportSourceSnapshot(ctx, path, strings.Repeat("b", 64), nil); err == nil {
		t.Fatal("wrong source digest accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportSourceSnapshot(ctx, path, digest, nil); err == nil {
		t.Fatal("live writable identity database accepted")
	}
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"-wal", []byte("synthetic uncheckpointed data"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportSourceSnapshot(ctx, path, digest, nil); err == nil {
		t.Fatal("WAL content silently ignored")
	}
	if err := os.Remove(path + "-wal"); err != nil {
		t.Fatal(err)
	}
	_, err := store.ImportSourceSnapshot(ctx, path, digest, func(context.Context, Account) error {
		if err := os.Chmod(path, 0600); err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, err = file.Write([]byte("changed synthetic snapshot"))
		file.Close()
		os.Chmod(path, 0400)
		return err
	})
	if err == nil {
		t.Fatal("source changed during import was committed")
	}
	if _, err := store.LocalOwner(ctx); err != nil {
		t.Fatal(fmt.Errorf("source change removed destination bootstrap: %w", err))
	}
}
