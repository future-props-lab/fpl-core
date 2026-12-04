package identity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFirstAdminProofCreatesRealAccountOnceAndRejectsSubstitution(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	proof, pending, err := s.FirstAdminProof(ctx, root)
	if err != nil || !pending || proof == "" {
		t.Fatal(pending, err)
	}
	q := FirstAdminRequest{Token: "wrong-synthetic-bootstrap-proof-long", Username: "first-admin", DisplayName: "First Admin", Password: "synthetic-first-password"}
	if _, err = s.BootstrapFirstAdmin(ctx, q, "test", nil, nil); err == nil {
		t.Fatal("forged bootstrap proof accepted")
	}
	q.Token = proof
	callbacks := 0
	c, err := s.BootstrapFirstAdmin(ctx, q, "test", func(ctx context.Context, a Account) error {
		if !a.Legacy {
			t.Fatal("checked wrong storage scope")
		}
		return nil
	}, func(ctx context.Context, a Account) error {
		callbacks++
		if a.Legacy || a.Username != q.Username {
			t.Fatal("new account kept bootstrap storage scope")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if callbacks != 1 || c.Account.Role != "admin" || c.Account.Legacy || c.Account.MustChangePassword {
		t.Fatal("wrong first-admin identity", callbacks, c.Account.Role)
	}
	if pending, err = s.NeedsFirstAdmin(ctx); err != nil || pending {
		t.Fatal("bootstrap stayed open", err)
	}
	if _, err = s.BootstrapFirstAdmin(ctx, q, "test", nil, nil); err == nil {
		t.Fatal("bootstrap proof replayed")
	}
	if _, pending, err = s.FirstAdminProof(ctx, root); err != nil || pending {
		t.Fatal("consumed proof disclosed", err)
	}
	logged, err := s.Login(ctx, q.Username, q.Password, "test-first-login")
	if err != nil || logged.Account.ID != c.Account.ID {
		t.Fatal("real password login failed", err)
	}
	session, err := s.Session(ctx, c.Token, "core")
	if err != nil || session.Kind != "browser" {
		t.Fatal(session.Kind, err)
	}
	if err = s.RequireLocalAdministrator(ctx, session, true); err != nil {
		t.Fatal("first password proof not bound to new browser", err)
	}
	if _, err = s.LocalOwner(ctx); err == nil {
		t.Fatal("old unauthenticated virtual admin remained")
	}
}
func TestFirstAdminChecksUnusedStateAndPreparationRollsBack(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	proof, _, err := s.FirstAdminProof(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	q := FirstAdminRequest{Token: proof, Username: "initial-admin", Password: "synthetic-first-password"}
	if _, err = s.BootstrapFirstAdmin(ctx, q, "test", func(context.Context, Account) error { return errors.New("existing private business") }, nil); err == nil {
		t.Fatal("existing data adopted")
	}
	if _, err = s.BootstrapFirstAdmin(ctx, q, "test", nil, func(context.Context, Account) error { return errors.New("profile preparation failed") }); err == nil {
		t.Fatal("incomplete profile published")
	}
	if pending, err := s.NeedsFirstAdmin(ctx); err != nil || !pending {
		t.Fatal("failed setup consumed proof", err)
	}
	if _, err = s.BootstrapFirstAdmin(ctx, q, "test", nil, nil); err != nil {
		t.Fatal("same proof could not recover preparation failure", err)
	}
}
func TestFirstAdminNeverReplacesMissingProofOrAdoptsUsedIdentity(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	if err := os.Remove(filepath.Join(root, "go-first-admin.json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.FirstAdminProof(ctx, root); err == nil {
		t.Fatal("missing original proof replaced")
	}
	if _, err := os.Stat(filepath.Join(root, "go-first-admin.json")); !os.IsNotExist(err) {
		t.Fatal("replacement proof created")
	}
	other, otherRoot := testStore(t)
	proof, _, err := other.FirstAdminProof(ctx, otherRoot)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := other.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.Issue(ctx, owner.ID, "core", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err = other.BootstrapFirstAdmin(ctx, FirstAdminRequest{Token: proof, Username: "takeover", Password: "synthetic-first-password"}, "test", nil, nil); err == nil {
		t.Fatal("used identity automatically adopted")
	}
}
func TestFirstAdminAuditFailureDoesNotPublishUserSession(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	proof, _, err := s.FirstAdminProof(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, "CREATE TRIGGER first_admin_audit_failure BEFORE INSERT ON security_audit_events WHEN NEW.action='account.first_admin_created' BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	q := FirstAdminRequest{Token: proof, Username: "first-admin", Password: "synthetic-first-password"}
	if _, err = s.BootstrapFirstAdmin(ctx, q, "test", nil, nil); err == nil {
		t.Fatal("audit failure published admin")
	}
	owner, err := s.LocalOwner(ctx)
	if err != nil || owner.Username != "local-owner" {
		t.Fatal("bootstrap identity partly changed", err)
	}
	var n int
	s.db.QueryRowContext(ctx, "SELECT count(*) FROM account_session").Scan(&n)
	if n != 0 {
		t.Fatal("orphan session survived rollback", n)
	}
	if pending, err := s.NeedsFirstAdmin(ctx); err != nil || !pending {
		t.Fatal("proof was consumed by failed audit", err)
	}
}

func TestFirstAdminStatusRecognizesExistingIdentityWithoutAllowingBootstrap(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"other-account", "existing-session"} {
		t.Run(kind, func(t *testing.T) {
			s, root := testStore(t)
			proof, _, err := s.FirstAdminProof(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "other-account" {
				_, err = s.Create(ctx, "existing-user", "Existing user", "synthetic-user-password", "user", "")
			} else {
				owner, e := s.LocalOwner(ctx)
				if e != nil {
					t.Fatal(e)
				}
				_, err = s.Issue(ctx, owner.ID, "core", time.Hour)
			}
			if err != nil {
				t.Fatal(err)
			}
			if needed, err := s.NeedsFirstAdmin(ctx); err != nil || needed {
				t.Fatal("existing login branch did not become readable status", needed, err)
			}
			if _, _, err = s.FirstAdminProof(ctx, root); err == nil {
				t.Fatal("CLI disclosed proof for used identity")
			}
			if _, err = s.BootstrapFirstAdmin(ctx, FirstAdminRequest{Token: proof, Username: "takeover", Password: "synthetic-first-password"}, "test", nil, nil); err == nil {
				t.Fatal("status projection enabled takeover")
			}
		})
	}
	s, _ := testStore(t)
	s.Close()
	if _, err := s.NeedsFirstAdmin(ctx); err == nil {
		t.Fatal("unreadable database became existing-user success")
	}
}
