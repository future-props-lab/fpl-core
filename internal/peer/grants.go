// Package peer issues bounded, request-specific capabilities for independent applications.
package peer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

var Services = map[string]string{"visual": "dsh-visual-workshop", "video": "dsh-video-editor", "galgame": "dsh-galgame-workshop", "annotation": "dsh-audio-annotation", "thought": "dsh-thought-workshop", "presentation": "dsh-presentation-workshop"}
var checksum = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Assertion = protocol.ComponentAssertion
type Request = protocol.PeerGrantRequest
type Grant = protocol.PeerGrant
type Receipt = protocol.PeerGrantReceipt

type Issuer struct {
	Accounts *identity.Store
	Cipher   *secrets.Cipher
	Now      func() time.Time
}

func (i Issuer) now() time.Time {
	if i.Now != nil {
		return i.Now()
	}
	return time.Now()
}
func registered(app string) bool {
	for _, id := range Services {
		if app == id {
			return true
		}
	}
	return false
}
func validMethod(method string) bool {
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
		return true
	}
	return false
}

func (i Issuer) read(token string) (Grant, error) {
	var g Grant
	plain, err := i.Cipher.DecryptTTL(token, 300*time.Second)
	if err != nil {
		return g, fault.New(401, "unauthorized", "交接授权已失效")
	}
	if err := json.Unmarshal([]byte(plain), &g); err != nil || g.Expires < i.now().Unix() || g.Expires > i.now().Unix()+300 || g.ID == "" || g.Depth < 0 || g.Depth > 4 {
		return g, fault.New(401, "unauthorized", "交接授权已失效")
	}
	if err := g.Actor.Validate(); err != nil {
		return g, fault.New(401, "unauthorized", "交接授权已失效")
	}
	return g, nil
}
func (i Issuer) Issue(ctx context.Context, r Request) (Receipt, error) {
	target := Services[r.TargetService]
	if !registered(r.ApplicationID) || target == "" || target == r.ApplicationID {
		return Receipt{}, fault.New(403, "forbidden", "应用交接范围无效")
	}
	if err := r.Actor.Validate(); err != nil {
		return Receipt{}, err
	}
	authority := r.ApplicationID
	depth := 0
	if r.ParentGrant != nil && *r.ParentGrant != "" {
		parent, err := i.read(*r.ParentGrant)
		if err != nil {
			return Receipt{}, err
		}
		if parent.Purpose != "" {
			return Receipt{}, fault.New(403, "forbidden", "专用读取授权不能派生交接授权")
		}
		if parent.Target != r.ApplicationID || parent.Actor.UserID != r.Actor.UserID || parent.Depth >= 4 {
			return Receipt{}, fault.New(403, "forbidden", "交接授权链无效")
		}
		authority = parent.AuthoritySource
		if authority == "" {
			authority = parent.Source
		}
		depth = parent.Depth + 1
		r.Actor = parent.Actor
	}
	if _, err := i.Accounts.ActiveActor(ctx, authority, r.Actor); err != nil {
		return Receipt{}, err
	}
	if len(r.Assertions) > 8 || !validMethod(r.Method) || !(strings.HasPrefix(r.Path, "/v1/") || strings.HasPrefix(r.Path, "/_internal/v1/")) || len(r.Path) > 8192 || !checksum.MatchString(r.BodySHA256) {
		return Receipt{}, fault.New(422, "validation", "交接请求无效")
	}
	encodedHeaders, err := json.Marshal(r.Headers)
	if err != nil || len(encodedHeaders) > 512<<10 {
		return Receipt{}, fault.New(422, "validation", "交接元数据无效")
	}
	for name, value := range r.Headers {
		allowed := strings.HasPrefix(name, "x-fpl-") || name == "range" || name == "if-none-match" || name == "if-modified-since" || name == "accept"
		if !allowed || strings.ContainsAny(name+value, "\r\n") {
			return Receipt{}, fault.New(422, "validation", "交接元数据无效")
		}
	}
	granted, err := i.Accounts.HasGrant(ctx, r.Actor.UserID, target)
	if err != nil {
		return Receipt{}, err
	}
	if !granted {
		return Receipt{}, fault.New(403, "forbidden", "请先用同一 Core 账号登录目标应用")
	}
	client, err := i.Accounts.Application(ctx, target)
	if err != nil {
		return Receipt{}, err
	}
	if r.Assertions == nil {
		r.Assertions = []Assertion{}
	}
	if r.Headers == nil {
		r.Headers = map[string]string{}
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return Receipt{}, err
	}
	g := Grant{Source: r.ApplicationID, Target: target, TargetService: r.TargetService, Actor: r.Actor, Method: r.Method, Path: r.Path, BodySHA256: r.BodySHA256, Assertions: r.Assertions, Headers: r.Headers, AuthoritySource: authority, Depth: depth, Expires: i.now().Unix() + 300, ID: hex.EncodeToString(id)}
	plain, err := json.Marshal(g)
	if err != nil {
		return Receipt{}, err
	}
	token, err := i.Cipher.Encrypt(string(plain))
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Endpoint: client.Origin + "/__core_peer", Token: token}, nil
}
func (i Issuer) Verify(ctx context.Context, target, token string) (Grant, identity.Account, error) {
	g, err := i.read(token)
	if err != nil {
		return g, identity.Account{}, err
	}
	if g.Target != target {
		return g, identity.Account{}, fault.New(403, "forbidden", "交接目标不一致")
	}
	if g.Purpose != "" {
		switch g.Purpose {
		case protocol.AssistantProjectPurpose:
			a, err := i.verifyAssistantProject(ctx, g)
			return g, a, err
		case protocol.AssistantOperationWritePurpose:
			a, err := i.verifyAssistantWrite(ctx, g)
			return g, a, err
		case protocol.AssistantOperationsPurpose:
			a, err := i.verifyAssistantOperation(ctx, g)
			return g, a, err
		default:
			return g, identity.Account{}, fault.New(403, "peer_scope_mismatch", "未知专用交接授权")
		}
	}
	authority := g.AuthoritySource
	if authority == "" {
		authority = g.Source
	}
	a, err := i.Accounts.ActiveActor(ctx, authority, g.Actor)
	if err != nil {
		return g, a, err
	}
	if _, err := i.Accounts.Application(ctx, target); err != nil {
		return g, a, err
	}
	ok, err := i.Accounts.HasGrant(ctx, g.Actor.UserID, target)
	if err != nil {
		return g, a, err
	}
	if !ok {
		return g, a, fault.New(403, "forbidden", "目标应用授权已撤销")
	}
	return g, a, nil
}
