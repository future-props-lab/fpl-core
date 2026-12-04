package identity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	s, err := Initialize(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, root
}
func TestPythonScryptAndNewArgon2(t *testing.T) {
	data, err := os.ReadFile("testdata/python-passwords.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]string
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(fixture["password"], fixture["scrypt"]) || VerifyPassword("wrong", fixture["scrypt"]) {
		t.Fatal("Python scrypt compatibility failed")
	}
	hash, err := HashPassword(fixture["password"])
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(fixture["password"], hash) || VerifyPassword("wrong", hash) {
		t.Fatal("Argon2 verification failed")
	}
	if VerifyPassword("x", "$argon2id$v=19$m=99999999,t=3,p=4$c2FsdHNhbHQ$YWFhYWFhYWFhYWFhYWFhYQ") {
		t.Fatal("unbounded Argon2 parameters accepted")
	}
}

func TestAccountRevocationAndReopen(t *testing.T) {
	ctx := context.Background()
	s, root := testStore(t)
	a, err := s.Create(ctx, "Alice", "Alice", "test-password-123", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := s.Login(ctx, "ALICE", "test-password-123", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, credentials.Token, "core"); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, a.ID, false, 1); err == nil {
		t.Fatal("stale revision accepted")
	}
	if err := s.ResetPassword(ctx, a.ID, "another-password-123"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, credentials.Token, "core"); err == nil {
		t.Fatal("old session survived password reset")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.Login(ctx, "alice", "another-password-123", "test"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Update(ctx, a.ID, false, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Login(ctx, "alice", "another-password-123", "test"); err == nil {
		t.Fatal("disabled account logged in")
	}
}

func TestApplicationCodesAreBoundSingleUseAndRevocable(t *testing.T) {
	ctx := context.Background()
	s, _ := testStore(t)
	owner, err := s.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Register(ctx, Application{ID: "dsh-thought-workshop", Origin: "http://127.0.0.1:19363", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Register(ctx, Application{ID: "dsh-video-editor", Origin: "http://127.0.0.1:19361", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	code, _, err := s.Code(ctx, owner.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, b.ID, b.Token, code); err == nil {
		t.Fatal("wrong application consumed login code")
	}
	credentials, err := s.Exchange(ctx, a.ID, a.Token, code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exchange(ctx, a.ID, a.Token, code); err == nil {
		t.Fatal("login code reused")
	}
	if _, err := s.Session(ctx, credentials.Token, "core"); err == nil {
		t.Fatal("app credential accepted by Core")
	}
	if _, err := s.Session(ctx, credentials.Token, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeApplication(ctx, owner.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, credentials.Token, a.ID); err == nil {
		t.Fatal("session survived grant revocation")
	}
	code, _, err = s.Code(ctx, owner.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	s.now = func() time.Time { return clock.Add(2 * time.Minute) }
	if _, err := s.Exchange(ctx, a.ID, a.Token, code); err == nil {
		t.Fatal("expired code accepted")
	}
}

func TestInvitationsAreAtomicAndLoginThrottles(t *testing.T) {
	ctx := context.Background()
	invites, admin, _ := invitationsFixture(t)
	s := invites.Store
	_, invite, err := invites.Create(ctx, admin, "Compatibility invitation", 1, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "invited", "User", "test-password-123", "admin", invite); err == nil {
		t.Fatal("admin created by invitation")
	}
	if _, err := s.Create(ctx, "invited", "User", "test-password-123", "user", invite); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "another", "User", "test-password-123", "user", invite); err == nil {
		t.Fatal("invitation reused")
	}
	for i := 0; i < 10; i++ {
		if _, err := s.Login(ctx, "missing", "wrong", "same-client"); err == nil {
			t.Fatal("missing account authenticated")
		}
	}
	if _, err := s.Login(ctx, "invited", "test-password-123", "same-client"); err == nil {
		t.Fatal("throttle bypassed")
	}
}
