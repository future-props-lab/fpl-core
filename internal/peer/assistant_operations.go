package peer

import (
	"bytes"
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

// IssueAssistantOperation is internal Go assembly. The only destinations are
// the target provider's operation catalog and its finite GET-operation reader.
// No public endpoint issues it from caller-supplied actors, URLs or methods.
func (i Issuer) IssueAssistantOperation(ctx context.Context, s identity.Session, resource string, call *protocol.AssistantOperationCall) (Receipt, []byte, error) {
	target := Services[resource]
	if target == "" || s.Audience != "core" && !registered(s.Audience) {
		return Receipt{}, nil, fault.New(422, "invalid_arguments", "未知的助手资源范围")
	}
	method, path := "GET", protocol.AssistantOperationsPath
	var body []byte
	if call != nil {
		if !strings.HasPrefix(call.Operation, resource+".") || len(call.Operation) > 121 || len(call.Arguments) == 0 || !json.Valid(call.Arguments) || !bytes.HasPrefix(bytes.TrimSpace(call.Arguments), []byte("{")) {
			return Receipt{}, nil, fault.New(422, "invalid_arguments", "读取操作或参数范围无效")
		}
		var err error
		body, err = json.Marshal(call)
		if err != nil {
			return Receipt{}, nil, err
		}
		if len(body) > 1<<20 {
			return Receipt{}, nil, fault.New(422, "invalid_arguments", "读取请求超过1MiB")
		}
		method, path = "POST", protocol.AssistantOperationReadPath
	}
	actor := protocol.Actor{UserID: s.AccountID, PlatformRole: s.Role, AuthKind: "session", SessionID: &s.Digest, Scopes: []string{"studio:private_read"}, Purpose: "studio"}
	if _, err := i.Accounts.BrowserActor(ctx, s.Audience, actor); err != nil {
		return Receipt{}, nil, err
	}
	allowed, err := i.Accounts.HasGrant(ctx, s.AccountID, target)
	if err != nil {
		return Receipt{}, nil, err
	}
	if !allowed {
		return Receipt{}, nil, fault.New(403, "forbidden", "目标应用未授权")
	}
	app, err := i.Accounts.Application(ctx, target)
	if err != nil {
		return Receipt{}, nil, err
	}
	digest := sha256.Sum256(body)
	checksum := hex.EncodeToString(digest[:])
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return Receipt{}, nil, err
	}
	g := Grant{Purpose: protocol.AssistantOperationsPurpose, Source: "core", Target: target, TargetService: resource, Actor: actor, Method: method, Path: path, BodySHA256: checksum, Assertions: []Assertion{{Name: "x-fpl-context", Service: protocol.AssistantOperationsPurpose, Method: method, Path: path, RequestSHA256: &checksum}}, Headers: map[string]string{}, AuthoritySource: s.Audience, Expires: i.now().Unix() + 60, ID: hex.EncodeToString(id)}
	plain, err := json.Marshal(g)
	if err != nil {
		return Receipt{}, nil, err
	}
	token, err := i.Cipher.Encrypt(string(plain))
	if err != nil {
		return Receipt{}, nil, err
	}
	return Receipt{Endpoint: app.Origin + "/__core_peer", Token: token}, body, nil
}

func (i Issuer) verifyAssistantOperation(ctx context.Context, g Grant) (identity.Account, error) {
	deny := func() (identity.Account, error) {
		return identity.Account{}, fault.New(403, "peer_scope_mismatch", "助手操作读取范围无效")
	}
	if g.Purpose != protocol.AssistantOperationsPurpose || g.Source != "core" || Services[g.TargetService] != g.Target || g.TargetService == "" || g.Depth != 0 || len(g.Headers) != 0 || len(g.Assertions) != 1 || !checksum.MatchString(g.BodySHA256) {
		return deny()
	}
	if !(g.Method == "GET" && g.Path == protocol.AssistantOperationsPath || g.Method == "POST" && g.Path == protocol.AssistantOperationReadPath) {
		return deny()
	}
	if g.Method == "GET" {
		empty := sha256.Sum256(nil)
		if g.BodySHA256 != hex.EncodeToString(empty[:]) {
			return deny()
		}
	}
	a := g.Assertions[0]
	if a.Name != "x-fpl-context" || a.Service != protocol.AssistantOperationsPurpose || a.Method != g.Method || a.Path != g.Path || a.RequestSHA256 == nil || *a.RequestSHA256 != g.BodySHA256 {
		return deny()
	}
	return i.verifyAssistantBrowser(ctx, g)
}
