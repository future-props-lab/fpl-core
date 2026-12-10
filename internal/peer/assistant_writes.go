package peer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// No public mint endpoint exists. A private live approved-action lease is
// mandatory; a browser, plugin or generic peer actor cannot manufacture one.
func (i Issuer) issueAssistantWrite(ctx context.Context, s identity.Session, owned assistant.OwnedAction) (Receipt, []byte, error) {
	call, err := owned.PreparedOperation(ctx, s.AccountID)
	if err != nil {
		return Receipt{}, nil, err
	}
	parts := strings.SplitN(call.Operation, ".", 2)
	if len(parts) != 2 || Services[parts[0]] == "" || len(call.Operation) > 121 || len(call.Arguments) == 0 || !json.Valid(call.Arguments) || !bytes.HasPrefix(bytes.TrimSpace(call.Arguments), []byte("{")) {
		return Receipt{}, nil, fault.New(422, "invalid_arguments", "批准业务范围无效")
	}
	resource, target := parts[0], Services[parts[0]]
	actor := protocol.Actor{UserID: s.AccountID, PlatformRole: s.Role, AuthKind: "session", SessionID: &s.Digest, Scopes: []string{"studio:private_read", "studio:write"}, Purpose: "studio"}
	// Reuse the strict browser/grant authority with the read-only projection.
	g := Grant{Purpose: protocol.AssistantOperationWritePurpose, Source: "core", Target: target, TargetService: resource, Actor: actor, Method: "POST", Path: protocol.AssistantOperationWritePath, Headers: map[string]string{}, AuthoritySource: s.Audience, Expires: i.now().Unix() + 60}
	if _, err = i.verifyAssistantWriteBrowser(ctx, g); err != nil {
		return Receipt{}, nil, err
	}
	app, err := i.Accounts.Application(ctx, target)
	if err != nil {
		return Receipt{}, nil, err
	}
	body, err := json.Marshal(call)
	if err != nil {
		return Receipt{}, nil, err
	}
	if len(body) > 1<<20 {
		return Receipt{}, nil, fault.New(422, "invalid_arguments", "批准业务请求超过1MiB")
	}
	sum := sha256.Sum256(body)
	g.BodySHA256 = hex.EncodeToString(sum[:])
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return Receipt{}, nil, err
	}
	g.ID = hex.EncodeToString(id)
	g.Assertions = []Assertion{{Name: "x-fpl-context", Service: g.Purpose, Method: g.Method, Path: g.Path, RequestSHA256: &g.BodySHA256}}
	plain, err := json.Marshal(g)
	if err != nil {
		return Receipt{}, nil, err
	}
	token, err := i.Cipher.Encrypt(string(plain))
	if err != nil {
		return Receipt{}, nil, err
	}
	if err = owned.CheckRunning(ctx); err != nil {
		return Receipt{}, nil, err
	}
	return Receipt{Endpoint: app.Origin + "/__core_peer", Token: token}, body, nil
}
func (i Issuer) verifyAssistantWriteBrowser(ctx context.Context, g Grant) (identity.Account, error) {
	if g.Actor.Local || len(g.Actor.Scopes) != 2 || g.Actor.Scopes[0] != "studio:private_read" || g.Actor.Scopes[1] != "studio:write" {
		return identity.Account{}, fault.New(403, "peer_scope_mismatch", "批准业务身份范围无效")
	}
	projection := g
	projection.Actor.Scopes = []string{"studio:private_read"}
	return i.verifyAssistantBrowser(ctx, projection)
}
func (i Issuer) verifyAssistantWrite(ctx context.Context, g Grant) (identity.Account, error) {
	deny := func() (identity.Account, error) {
		return identity.Account{}, fault.New(403, "peer_scope_mismatch", "批准业务交接范围无效")
	}
	if g.Purpose != protocol.AssistantOperationWritePurpose || g.Source != "core" || Services[g.TargetService] != g.Target || g.TargetService == "" || g.Method != "POST" || g.Path != protocol.AssistantOperationWritePath || g.Depth != 0 || len(g.Headers) != 0 || len(g.Assertions) != 1 || !checksum.MatchString(g.BodySHA256) {
		return deny()
	}
	a := g.Assertions[0]
	if a.Name != "x-fpl-context" || a.Service != g.Purpose || a.Method != g.Method || a.Path != g.Path || a.RequestSHA256 == nil || *a.RequestSHA256 != g.BodySHA256 {
		return deny()
	}
	return i.verifyAssistantWriteBrowser(ctx, g)
}
