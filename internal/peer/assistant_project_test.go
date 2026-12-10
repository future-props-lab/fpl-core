package peer

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func TestAssistantProjectGrantIsReadOnlyNonDelegableAndLive(t *testing.T) {
	i, actor := issuerFixture(t)
	ctx := context.Background()
	for _, audience := range []string{"core", "dsh-visual-workshop"} {
		c, err := i.Accounts.Issue(ctx, actor.UserID, audience, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		s, err := i.Accounts.Session(ctx, c.Token, audience)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := i.IssueAssistantProject(ctx, s, "video", "owned")
		if err != nil {
			t.Fatal(err)
		}
		g, _, err := i.Verify(ctx, "dsh-video-editor", receipt.Token)
		if err != nil {
			t.Fatal(err)
		}
		if g.Source != "core" || g.AuthoritySource != audience || g.Method != "GET" || g.Purpose != protocol.AssistantProjectPurpose {
			t.Fatal(g)
		}
		if _, _, err = i.Verify(ctx, "dsh-thought-workshop", receipt.Token); err == nil {
			t.Fatal("wrong target accepted")
		}
		request := peerRequest(actor)
		request.ApplicationID = "dsh-video-editor"
		request.TargetService = "thought"
		request.ParentGrant = &receipt.Token
		if _, err = i.Issue(ctx, request); err == nil {
			t.Fatal("specialized read was delegated")
		}
		for _, change := range []func(*Grant){func(g *Grant) { g.Method = "POST" }, func(g *Grant) { g.Path = "/v1/video-editor/projects/owned" }, func(g *Grant) { g.Headers["authorization"] = "secret" }, func(g *Grant) { g.TargetService = "thought" }, func(g *Grant) {
			g.Actor.AuthKind = "management_api_key"
			g.Actor.SessionID = nil
			key := "dsh-plugin-v1"
			g.Actor.APIKeyID = &key
		}} {
			copyBytes, _ := json.Marshal(g)
			var bad Grant
			json.Unmarshal(copyBytes, &bad)
			change(&bad)
			plain, _ := json.Marshal(bad)
			sealed, _ := i.Cipher.Encrypt(string(plain))
			if _, _, err = i.Verify(ctx, "dsh-video-editor", sealed); err == nil {
				t.Fatal("scope mutation accepted")
			}
		}
	}
	browser, err := i.Accounts.Issue(ctx, actor.UserID, "dsh-visual-workshop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := i.Accounts.DelegateApplication(ctx, "dsh-visual-workshop", browser.Token)
	if err != nil {
		t.Fatal(err)
	}
	pluginSession, err := i.Accounts.Session(ctx, plugin.Token, "dsh-visual-workshop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = i.IssueAssistantProject(ctx, pluginSession, "video", "owned"); err == nil {
		t.Fatal("plugin session issued browser project-read grant")
	}
	c, _ := i.Accounts.Issue(ctx, actor.UserID, "core", time.Hour)
	s, _ := i.Accounts.Session(ctx, c.Token, "core")
	receipt, err := i.IssueAssistantProject(ctx, s, "video", "owned")
	if err != nil {
		t.Fatal(err)
	}
	if err = i.Accounts.RevokeAll(ctx, actor.UserID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = i.Verify(ctx, "dsh-video-editor", receipt.Token); err == nil {
		t.Fatal("source session revocation ignored")
	}
}

func TestAssistantProjectGrantRefusesUnknownTraversalAndTargetRevocation(t *testing.T) {
	i, actor := issuerFixture(t)
	ctx := context.Background()
	c, _ := i.Accounts.Issue(ctx, actor.UserID, "core", time.Hour)
	s, _ := i.Accounts.Session(ctx, c.Token, "core")
	for _, pair := range [][2]string{{"unknown", "p"}, {"video", "../private"}, {"video", "%2fprivate"}, {"video", ""}} {
		if _, err := i.IssueAssistantProject(ctx, s, pair[0], pair[1]); err == nil {
			t.Fatal("invalid project accepted", pair)
		}
	}
	receipt, err := i.IssueAssistantProject(ctx, s, "video", "p")
	if err != nil {
		t.Fatal(err)
	}
	if err = i.Accounts.RevokeApplication(ctx, actor.UserID, "dsh-video-editor"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = i.Verify(ctx, "dsh-video-editor", receipt.Token); err == nil {
		t.Fatal("target revocation ignored")
	}
	if _, err = i.IssueAssistantProject(ctx, s, "video", "p"); err == nil {
		t.Fatal("revoked target issued")
	}
	bad := identity.Session{AccountID: actor.UserID, Role: "admin", Audience: "core", Digest: "not-real"}
	if _, err = i.IssueAssistantProject(ctx, bad, "visual", "p"); err == nil {
		t.Fatal("fabricated session issued")
	}
}
