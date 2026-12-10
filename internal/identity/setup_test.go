package identity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func setupFixture(t *testing.T) (Setup, Session) {
	t.Helper()
	s, _ := testStore(t)
	ctx := context.Background()
	a, err := s.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, c.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(dir, 0700)
	cipher, err := secrets.Initialize(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Setup{Store: s, Cipher: cipher, Origin: "http://127.0.0.1:19310"}, session
}
func setupInput() (protocol.SetupRequest, string) {
	proof := strings.Repeat("synthetic-proof-", 4)
	return protocol.SetupRequest{Profile: "Isolated Host", Challenge: digest(proof), Applications: []protocol.SetupApplication{{ID: "dsh-presentation-workshop", Origin: "http://127.0.0.1:19363"}, {ID: "dsh-visual-workshop", Origin: "http://127.0.0.1:19361"}}}, proof
}
func TestSetupApprovalProofIdempotenceAndEncryptedRecovery(t *testing.T) {
	ctx := context.Background()
	s, admin := setupFixture(t)
	q, proof := setupInput()
	created, err := s.Begin(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.Exchange(ctx, created.ID, proof)
	if err != nil || pending.Status != "pending" || pending.Bridge != nil {
		t.Fatal(pending.Status, err)
	}
	if _, err = s.Exchange(ctx, created.ID, strings.Repeat("wrong", 12)); err == nil {
		t.Fatal("wrong proof accepted")
	}
	summary, err := s.Approve(ctx, admin, created.ID)
	if err != nil || summary.Status != "approved" {
		t.Fatal(summary.Status, err)
	}
	out, err := s.Exchange(ctx, created.ID, proof)
	if err != nil || len(out.Applications) != 2 || out.AccountID != admin.AccountID || out.Bridge == nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(ctx, admin, created.ID); err != nil {
		t.Fatal(err)
	}
	again, err := s.Exchange(ctx, created.ID, proof)
	if err != nil || again.Bridge.Token != out.Bridge.Token {
		t.Fatal("same-proof retry changed credentials", err)
	}
	var count int
	if err = s.Store.db.QueryRowContext(ctx, "SELECT count(*) FROM identity_go_bridges").Scan(&count); err != nil || count != 3 {
		t.Fatal("retry issued duplicate bridges", count, err)
	}
	var sealed string
	if err = s.Store.db.QueryRowContext(ctx, "SELECT result_cipher FROM identity_go_setup_requests WHERE id=?", created.ID).Scan(&sealed); err != nil || strings.Contains(sealed, out.Bridge.Token) {
		t.Fatal("plaintext setup token", err)
	}
	for id, g := range out.Applications {
		if g.Client == nil {
			t.Fatal("fresh app lacks original service credential")
		}
		if _, err = s.Store.Client(ctx, id, g.Client.Token); err != nil {
			t.Fatal(err)
		}
		binding, err := s.Store.VerifyInstallation(ctx, protocol.InstallationProof{ApplicationID: id, AccountID: admin.AccountID, ApplicationOrigin: g.ApplicationOrigin, BridgeToken: g.Bridge.Token})
		if err != nil || binding.BridgeID != g.Bridge.ID {
			t.Fatal(err)
		}
	}
	// A new Host proof can recover Go-created credentials after interruption,
	// without rotating a service credential used by an already-running app.
	created2, err := s.Begin(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(ctx, admin, created2.ID); err != nil {
		t.Fatal(err)
	}
	second, err := s.Exchange(ctx, created2.ID, proof)
	if err != nil {
		t.Fatal(err)
	}
	for id, g := range second.Applications {
		if g.Client == nil || g.Client.Token != out.Applications[id].Client.Token {
			t.Fatal("recovery rotated existing service identity")
		}
	}
	if count, err := s.Store.VerifyCredentials(ctx, s.Cipher); err != nil || count != 4 {
		t.Fatal("original installation key check", count, err)
	}
	if _, err := s.Store.VerifyCredentials(ctx, nil); err == nil {
		t.Fatal("missing original key accepted")
	}
	// Swapping two valid encrypted receipts cannot change the proof's authority.
	if _, err = s.Store.db.ExecContext(ctx, "UPDATE identity_go_setup_requests SET result_cipher=? WHERE id=?", sealed, created2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exchange(ctx, created2.ID, proof); err == nil {
		t.Fatal("receipt copied to another request accepted")
	}
}
func TestSetupApprovalIsAtomicAndRejectsForeignAccountOrOrigin(t *testing.T) {
	ctx := context.Background()
	s, admin := setupFixture(t)
	q, _ := setupInput()
	c, err := s.Begin(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.db.ExecContext(ctx, "CREATE TRIGGER fail_setup_audit BEFORE INSERT ON security_audit_events WHEN NEW.action='setup.approved' BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(ctx, admin, c.ID); err == nil {
		t.Fatal("audit failure published authorization")
	}
	for _, table := range []string{"app_client", "account_application", "identity_go_bridges", "identity_go_setup_app_secrets"} {
		var n int
		if err = s.Store.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Fatal(table, n, err)
		}
	}
	if _, err = s.Store.db.ExecContext(ctx, "DROP TRIGGER fail_setup_audit"); err != nil {
		t.Fatal(err)
	}
	foreign := "another-account"
	q.ExpectedAccount = &foreign
	bad, err := s.Begin(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(ctx, admin, bad.ID); err == nil {
		t.Fatal("foreign root adopted")
	}
	if _, err = s.Store.Register(ctx, Application{ID: q.Applications[1].ID, Origin: "http://127.0.0.1:19888", Callback: "/apps/auth/callback"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(ctx, admin, c.ID); err == nil {
		t.Fatal("foreign service origin replaced")
	}
	var n int
	s.Store.db.QueryRowContext(ctx, "SELECT count(*) FROM app_client").Scan(&n)
	if n != 1 {
		t.Fatal("partial app registration committed", n)
	}
}
func TestSetupExchangeHonorsRevocationExpirationAndRequestLimits(t *testing.T) {
	ctx := context.Background()
	s, admin := setupFixture(t)
	q, proof := setupInput()
	c, err := s.Begin(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(ctx, admin, c.ID); err != nil {
		t.Fatal(err)
	}
	out, err := s.Exchange(ctx, c.ID, proof)
	if err != nil {
		t.Fatal(err)
	}
	app := q.Applications[0].ID
	if _, err = s.Store.VerifyInstallation(ctx, protocol.InstallationProof{ApplicationID: app, AccountID: admin.AccountID, ApplicationOrigin: q.Applications[0].Origin, BridgeToken: out.Bridge.Token}); err == nil {
		t.Fatal("unscoped Core bridge accepted as app installation")
	}
	if err = s.Store.RevokeApplication(ctx, admin.AccountID, app); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exchange(ctx, c.ID, proof); err == nil {
		t.Fatal("revoked installation delivered credentials")
	}
	clock := s.Store.now()
	s.Store.now = func() time.Time { return clock.Add(301 * time.Second) }
	if _, err = s.Exchange(ctx, c.ID, proof); err == nil {
		t.Fatal("expired proof accepted")
	}
	for range 32 {
		if _, err = s.Begin(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.Begin(ctx, q); err == nil {
		t.Fatal("unbounded pending requests")
	}
}
func TestSetupOrdinaryAccountCannotRegisterAndHistoricalDigestIsPreserved(t *testing.T) {
	ctx := context.Background()
	s, _ := setupFixture(t)
	a, err := s.Store.Create(ctx, "setup-user", "User", "synthetic-user-password", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := s.Store.Issue(ctx, a.ID, "core", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.Store.Session(ctx, credentials.Token, "core")
	if err != nil {
		t.Fatal(err)
	}
	q, proof := setupInput()
	q.Applications = q.Applications[:1]
	created, err := s.Begin(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(ctx, user, created.ID); err == nil {
		t.Fatal("ordinary account registered a deployment")
	}
	original, err := s.Store.Register(ctx, Application{ID: q.Applications[0].ID, Origin: q.Applications[0].Origin, Callback: "/apps/auth/callback"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(ctx, user, created.ID); err != nil {
		t.Fatal(err)
	}
	out, err := s.Exchange(ctx, created.ID, proof)
	if err != nil {
		t.Fatal(err)
	}
	if out.Applications[original.ID].Client != nil {
		t.Fatal("invented original service credential")
	}
	if _, err = s.Store.Client(ctx, original.ID, original.Token); err != nil {
		t.Fatal("historical identity rotated", err)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), original.Token) {
		t.Fatal("recovered non-existent plaintext")
	}
}
