package identity

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestApplicationPasswordProofStaysBrowserAudienceAndFreshRoleBound(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, err := s.Create(ctx, "local-admin", "Admin", "synthetic-admin-password", "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	app, err := s.Register(ctx, Application{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19364", Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Grant(ctx, a.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	credentials, err := s.Issue(ctx, a.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, credentials.Token, app.ID)
	if err != nil || session.Kind != "browser" {
		t.Fatal(session.Kind, err)
	}
	code := func(err error, want string) {
		t.Helper()
		var e *fault.Error
		if !errors.As(err, &e) || e.Code != want {
			t.Fatal(want, err)
		}
	}
	code(s.RequireLocalAdministrator(ctx, session, true), "reauthentication_required")
	code(s.ReauthenticateApplication(ctx, session, "wrong"), "invalid_credentials")
	if err = s.ReauthenticateApplication(ctx, session, "synthetic-admin-password"); err != nil {
		t.Fatal(err)
	}
	if err = s.RequireLocalAdministrator(ctx, session, true); err != nil {
		t.Fatal(err)
	}
	otherCredentials, err := s.Issue(ctx, a.ID, app.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	otherSession, _ := s.Session(ctx, otherCredentials.Token, app.ID)
	code(s.RequireLocalAdministrator(ctx, otherSession, true), "reauthentication_required")
	plugin, err := s.DelegateApplication(ctx, app.ID, credentials.Token)
	if err != nil {
		t.Fatal(err)
	}
	pluginSession, err := s.Session(ctx, plugin.Token, app.ID)
	if err != nil || pluginSession.Kind != "plugin" {
		t.Fatal(pluginSession.Kind, err)
	}
	code(s.ReauthenticateApplication(ctx, pluginSession, "synthetic-admin-password"), "browser_session_required")
	code(s.RequireLocalAdministrator(ctx, pluginSession, false), "browser_session_required")
	_, err = s.DelegateApplication(ctx, app.ID, plugin.Token)
	code(err, "browser_session_required")
	// A synthetic old app token has no provenance; keep its existing business
	// identity, but never silently promote it into browser settings authority.
	if _, err = s.db.ExecContext(ctx, "UPDATE identity_go_session_kind SET kind='unclassified' WHERE session_digest=?", otherSession.Digest); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Session(ctx, otherCredentials.Token, app.ID); err != nil {
		t.Fatal("old business session invalidated", err)
	}
	code(s.RequireApplicationBrowser(ctx, otherSession), "browser_session_required")
	if _, err = s.db.ExecContext(ctx, "UPDATE users SET platform_role='user' WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	code(s.RequireLocalAdministrator(ctx, session, true), "platform_admin_required")
	if _, err = s.db.ExecContext(ctx, "UPDATE users SET platform_role='admin' WHERE id=?", a.ID); err != nil {
		t.Fatal(err)
	}
	clock := s.now
	s.now = func() time.Time { return clock().Add(601 * time.Second) }
	code(s.RequireLocalAdministrator(ctx, session, true), "reauthentication_required")
	s.now = clock
	if err = s.RevokeApplication(ctx, a.ID, app.ID); err != nil {
		t.Fatal(err)
	}
	code(s.RequireApplicationBrowser(ctx, session), "unauthorized")
}

func TestSessionIssuanceAndProvenanceAreOneTransaction(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, err := s.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, "CREATE TRIGGER synthetic_kind_failure BEFORE INSERT ON identity_go_session_kind BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Issue(ctx, a.ID, "core", time.Hour); err == nil {
		t.Fatal("incomplete provenance published")
	}
	var n int
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM account_session").Scan(&n); err != nil || n != 0 {
		t.Fatal("orphaned browser session", n, err)
	}
}

func TestProvenanceUpgradeRetainsTokensWithoutGuessingAppBrowserAuthority(t *testing.T) {
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "identity.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	migrations := Migrations()
	boundary := -1
	for i, m := range migrations {
		if m.ID == "identity-session-provenance-v9" {
			boundary = i
			break
		}
	}
	if boundary < 0 {
		t.Fatal("missing v9 migration")
	}
	if err = sqlite.Apply(ctx, db, "core-identity", migrations[:boundary]); err != nil {
		t.Fatal(err)
	}
	s := newStore(db)
	const owner = "00000000-1111-2222-3333-444444444444"
	if err = insertUser(ctx, db, owner, "local-owner", "Synthetic source owner", "", "admin", true); err != nil {
		t.Fatal(err)
	}
	core := Credentials{Token: "synthetic-pre-v9-core-token", CSRF: "synthetic-core-csrf"}
	app := Credentials{Token: "synthetic-pre-v9-application-token", CSRF: "synthetic-app-csrf"}
	expiry := time.Now().Add(time.Hour).Unix()
	for audience, c := range map[string]Credentials{"core": core, "dsh-synthetic": app} {
		if _, err = db.ExecContext(ctx, "INSERT INTO account_session VALUES(?,?,?,?,?)", digest(c.Token), owner, c.CSRF, expiry, audience); err != nil {
			t.Fatal(err)
		}
	}
	prior := Session{Digest: digest(app.Token), CSRF: app.CSRF, Expires: expiry}
	// Build the exact pre-v9 prefix rather than removing registrations from a
	// current database; later appended migrations must not invalidate this oracle.
	if err = sqlite.Apply(ctx, s.db, "core-identity", Migrations()); err != nil {
		t.Fatal(err)
	}
	current, err := s.Session(ctx, app.Token, "dsh-synthetic")
	if err != nil || current.Kind != "unclassified" || current.CSRF != prior.CSRF || current.Digest != prior.Digest || current.Expires != prior.Expires {
		t.Fatal("old token modified or promoted", current.Kind, err)
	}
	coreSession, err := s.Session(ctx, core.Token, "core")
	if err != nil || coreSession.Kind != "browser" {
		t.Fatal(coreSession.Kind, err)
	}
	var n int
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM account_session").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
