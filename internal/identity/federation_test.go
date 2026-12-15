package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFederationDoesNotAdoptLocalOwner(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, err := InitializeWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const app = "dsh-video-editor"
	if _, err = s.db.Exec("INSERT INTO app_client VALUES(?,?,?,?)", app, "fixture", "http://127.0.0.1:19362", "/apps/auth/callback"); err != nil {
		t.Fatal(err)
	}
	count := 0
	prepare := func(context.Context, Account) error { count++; return nil }
	login := func(issuer, subject string) Credentials {
		v, e := s.FederatedLogin(ctx, issuer, subject, "本机所有者", app, prepare)
		if e != nil {
			t.Fatal(e)
		}
		if v.Account.Role != "user" || !s.FederatedAccount(ctx, v.Account.ID, issuer) {
			t.Fatal("wrong identity")
		}
		return v
	}
	a := login("issuer", "one")
	if login("issuer", "one").Account.ID != a.Account.ID || login("issuer", "two").Account.ID == a.Account.ID || login("issuer2", "one").Account.ID == a.Account.ID || count != 3 {
		t.Fatal("subject isolation")
	}
	if err = s.RevokeApplication(ctx, a.Account.ID, app); err != nil {
		t.Fatal(err)
	}
	if _, err = s.FederatedLogin(ctx, "issuer", "one", "test", app, prepare); err == nil {
		t.Fatal("regranted")
	}
	if _, err = s.FederatedLogin(ctx, "issuer", "failed", "test", app, func(context.Context, Account) error { return errors.New("prepare failed") }); err == nil {
		t.Fatal("missing error")
	}
	login("issuer", "failed")
	if count != 4 {
		t.Fatal("prepare not retried")
	}
}

func TestOfflineDeviceRotationAndLogout(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	s, e := InitializeWorkspace(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	const app = "dsh-video-editor"
	if _, e = s.db.Exec("INSERT INTO app_client VALUES(?,?,?,?)", app, "fixture", "http://127.0.0.1:19362", "/apps/auth/callback"); e != nil {
		t.Fatal(e)
	}
	a, e := s.FederatedLogin(ctx, "test", "one", "test", app, func(context.Context, Account) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	d1, d2 := rand.Text()+rand.Text(), rand.Text()+rand.Text()
	if e = s.RememberDevice(ctx, a.Token, d1); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.now = func() time.Time { return time.Now().Add(800 * 24 * time.Hour) }
	if _, e = s.ResumeDevice(ctx, "other", app, d1, d2); e == nil {
		t.Fatal("wrong issuer")
	}
	b, e := s.ResumeDevice(ctx, "test", app, d1, d2)
	if e != nil || a.Account.ID != b.Account.ID {
		t.Fatal(e)
	}
	if _, e = s.ResumeDevice(ctx, "test", app, d1, d2); e == nil {
		t.Fatal("stale device")
	}
	if e = s.Revoke(ctx, b.Token); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ResumeDevice(ctx, "test", app, d2, d1); e == nil {
		t.Fatal("logout")
	}
}
