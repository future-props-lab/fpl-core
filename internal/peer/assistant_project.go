package peer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// IssueAssistantProject is internal to Core's authenticated assistant adapter.
// There is no HTTP endpoint accepting arbitrary sessions or requested paths.
func (i Issuer) IssueAssistantProject(ctx context.Context, s identity.Session, resource, id string) (Receipt, error) {
	if !protocol.AssistantProjectKey(resource, id) || Services[resource] == "" {
		return Receipt{}, fault.New(422, "invalid_arguments", "未知的项目引用")
	}
	if s.Audience != "core" && !registered(s.Audience) {
		return Receipt{}, fault.New(403, "forbidden", "原应用范围无效")
	}
	actor := protocol.Actor{UserID: s.AccountID, PlatformRole: s.Role, AuthKind: "session", SessionID: &s.Digest, Scopes: []string{"studio:private_read"}, Purpose: "studio"}
	if _, err := i.Accounts.BrowserActor(ctx, s.Audience, actor); err != nil {
		return Receipt{}, err
	}
	target := Services[resource]
	ok, err := i.Accounts.HasGrant(ctx, s.AccountID, target)
	if err != nil {
		return Receipt{}, err
	}
	if !ok {
		return Receipt{}, fault.New(403, "forbidden", "目标应用未授权")
	}
	app, err := i.Accounts.Application(ctx, target)
	if err != nil {
		return Receipt{}, err
	}
	path := protocol.AssistantProjectPath + resource + "/" + id
	checksum := sha256.Sum256(nil)
	idBytes := make([]byte, 16)
	if _, err = rand.Read(idBytes); err != nil {
		return Receipt{}, err
	}
	g := Grant{Purpose: protocol.AssistantProjectPurpose, Source: "core", Target: target, TargetService: resource, Actor: actor, Method: "GET", Path: path, BodySHA256: hex.EncodeToString(checksum[:]), Assertions: []Assertion{{Name: "x-fpl-context", Service: protocol.AssistantProjectPurpose, Method: "GET", Path: path}}, Headers: map[string]string{}, AuthoritySource: s.Audience, Expires: i.now().Unix() + 60, ID: hex.EncodeToString(idBytes)}
	plain, err := json.Marshal(g)
	if err != nil {
		return Receipt{}, err
	}
	token, err := i.Cipher.Encrypt(string(plain))
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Endpoint: app.Origin + "/__core_peer", Token: token}, nil
}

func (i Issuer) verifyAssistantProject(ctx context.Context, g Grant) (identity.Account, error) {
	deny := func() (identity.Account, error) {
		return identity.Account{}, fault.New(403, "peer_scope_mismatch", "项目引用核验授权范围无效")
	}
	parts := strings.Split(strings.TrimPrefix(g.Path, protocol.AssistantProjectPath), "/")
	checksum := sha256.Sum256(nil)
	if g.Purpose != protocol.AssistantProjectPurpose || g.Source != "core" || g.Method != "GET" || !strings.HasPrefix(g.Path, protocol.AssistantProjectPath) || len(parts) != 2 || !protocol.AssistantProjectKey(parts[0], parts[1]) || Services[parts[0]] != g.Target || parts[0] != g.TargetService || g.BodySHA256 != hex.EncodeToString(checksum[:]) || len(g.Headers) != 0 || g.Depth != 0 || len(g.Assertions) != 1 {
		return deny()
	}
	a := g.Assertions[0]
	if a.Name != "x-fpl-context" || a.Service != protocol.AssistantProjectPurpose || a.Method != "GET" || a.Path != g.Path || a.RequestSHA256 != nil {
		return deny()
	}
	return i.verifyAssistantBrowser(ctx, g)
}

func (i Issuer) verifyAssistantBrowser(ctx context.Context, g Grant) (identity.Account, error) {
	deny := func() (identity.Account, error) {
		return identity.Account{}, fault.New(403, "peer_scope_mismatch", "助手浏览器读取范围无效")
	}
	if g.Actor.Local || g.Actor.Purpose != "studio" || len(g.Actor.Scopes) != 1 || g.Actor.Scopes[0] != "studio:private_read" {
		return deny()
	}
	if g.AuthoritySource != "core" && !registered(g.AuthoritySource) {
		return deny()
	}
	account, err := i.Accounts.BrowserActor(ctx, g.AuthoritySource, g.Actor)
	if err != nil {
		return account, err
	}
	if _, err = i.Accounts.Application(ctx, g.Target); err != nil {
		return account, err
	}
	ok, err := i.Accounts.HasGrant(ctx, g.Actor.UserID, g.Target)
	if err != nil {
		return account, err
	}
	if !ok {
		return account, fault.New(403, "forbidden", "目标应用授权已撤销")
	}
	return account, nil
}
