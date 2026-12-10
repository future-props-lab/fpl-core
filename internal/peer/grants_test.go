package peer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func issuerFixture(t *testing.T) (Issuer, protocol.Actor) {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	s, err := identity.Initialize(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	cipher, err := secrets.DecodeKey("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.LocalOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for index, app := range []string{"dsh-visual-workshop", "dsh-video-editor", "dsh-thought-workshop"} {
		origin := []string{"http://127.0.0.1:19360", "http://127.0.0.1:19361", "http://127.0.0.1:19363"}[index]
		if _, err := s.Register(ctx, identity.Application{ID: app, Origin: origin, Callback: "/apps/auth/callback"}, ""); err != nil {
			t.Fatal(err)
		}
		if err := s.Grant(ctx, a.ID, app); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.Issue(ctx, a.ID, "dsh-visual-workshop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sessionID := identity.SessionID(c.Token)
	actor := protocol.Actor{UserID: a.ID, PlatformRole: "admin", AuthKind: "session", Scopes: []string{"studio:read", "studio:private_read", "studio:write"}, SessionID: &sessionID, Purpose: "studio"}
	return Issuer{Accounts: s, Cipher: cipher}, actor
}
func peerRequest(actor protocol.Actor) Request {
	return Request{ApplicationID: "dsh-visual-workshop", Actor: actor, TargetService: "video", Method: "POST", Path: "/v1/video-editor/assets?source=visual", BodySHA256: strings.Repeat("a", 64)}
}

func TestGrantScopesAndLiveRevocation(t *testing.T) {
	i, actor := issuerFixture(t)
	ctx := context.Background()
	r := peerRequest(actor)
	receipt, err := i.Issue(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Endpoint != "http://127.0.0.1:19361/__core_peer" {
		t.Fatal("target endpoint changed", receipt.Endpoint)
	}
	g, a, err := i.Verify(ctx, "dsh-video-editor", receipt.Token)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != actor.UserID || g.Path != r.Path || g.BodySHA256 != r.BodySHA256 || g.Method != r.Method {
		t.Fatal("request binding lost")
	}
	if _, _, err := i.Verify(ctx, "dsh-thought-workshop", receipt.Token); err == nil {
		t.Fatal("wrong target consumed grant")
	}
	modified := []byte(receipt.Token)
	modified[len(modified)/2] ^= 1
	if _, _, err := i.Verify(ctx, "dsh-video-editor", string(modified)); err == nil {
		t.Fatal("tampered grant accepted")
	}
	if err := i.Accounts.RevokeApplication(ctx, actor.UserID, "dsh-video-editor"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := i.Verify(ctx, "dsh-video-editor", receipt.Token); err == nil {
		t.Fatal("revoked target grant still active")
	}
}

func TestGrantDelegationPreservesOriginalIdentity(t *testing.T) {
	i, actor := issuerFixture(t)
	ctx := context.Background()
	first, err := i.Issue(ctx, peerRequest(actor))
	if err != nil {
		t.Fatal(err)
	}
	apiKey := "peer:temporary"
	delegate := protocol.Actor{UserID: actor.UserID, PlatformRole: "admin", AuthKind: "management_api_key", Scopes: actor.Scopes, APIKeyID: &apiKey, Purpose: "studio"}
	secondRequest := Request{ApplicationID: "dsh-video-editor", Actor: delegate, TargetService: "thought", Method: "GET", Path: "/v1/thought-workshop/notes", BodySHA256: strings.Repeat("b", 64), ParentGrant: &first.Token}
	second, err := i.Issue(ctx, secondRequest)
	if err != nil {
		t.Fatal(err)
	}
	grant, _, err := i.Verify(ctx, "dsh-thought-workshop", second.Token)
	if err != nil {
		t.Fatal(err)
	}
	if grant.AuthoritySource != "dsh-visual-workshop" || grant.Depth != 1 || grant.Actor.AuthKind != "session" || grant.Actor.SessionID == nil || *grant.Actor.SessionID != *actor.SessionID {
		t.Fatal("parent identity was replaced")
	}
	if err := i.Accounts.RevokeAll(ctx, actor.UserID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := i.Verify(ctx, "dsh-thought-workshop", second.Token); err == nil {
		t.Fatal("delegated grant survived original session revocation")
	}
}
func TestGrantValidationAndExpiry(t *testing.T) {
	i, actor := issuerFixture(t)
	ctx := context.Background()
	r := peerRequest(actor)
	r.Headers = map[string]string{"authorization": "not-allowed"}
	if _, err := i.Issue(ctx, r); err == nil {
		t.Fatal("credentials forwarded through metadata")
	}
	r = peerRequest(actor)
	r.Headers = map[string]string{"x-fpl-test": "a\r\nInjected: true"}
	if _, err := i.Issue(ctx, r); err == nil {
		t.Fatal("header injection accepted")
	}
	r = peerRequest(actor)
	r.BodySHA256 = "not-a-hash"
	if _, err := i.Issue(ctx, r); err == nil {
		t.Fatal("unbound body accepted")
	}
	receipt, err := i.Issue(ctx, peerRequest(actor))
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(301 * time.Second)
	i.Now = func() time.Time { return future }
	if _, _, err := i.Verify(ctx, "dsh-video-editor", receipt.Token); err == nil {
		t.Fatal("expired grant accepted")
	}
}
