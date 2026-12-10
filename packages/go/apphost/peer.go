package apphost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type PeerAuthority interface {
	Authority
	VerifyPeer(context.Context, string) (protocol.PeerGrant, protocol.Account, error)
}
type peerAuthorization struct {
	Token string
	Grant protocol.PeerGrant
}

// PeerRoutes only exposes handlers deliberately registered by a provider. It
// must be configured before serving and must not contain browser/private APIs.
type PeerRoutes struct {
	root   string
	mux    *http.ServeMux
	limits map[string]int64
	slots  chan struct{}
}

func NewPeerRoutes(root string) *PeerRoutes {
	return &PeerRoutes{root: root, mux: http.NewServeMux(), limits: map[string]int64{}, slots: make(chan struct{}, 2)}
}

// Handle registers one owned peer capability. component binds the primary
// assertion; callers is the explicit list of application IDs allowed to use it.
func (p *PeerRoutes) Handle(method, pattern, component string, callers []string, maxBytes int64, handler http.Handler) {
	if p == nil || component == "" || len(callers) == 0 || maxBytes < 0 || maxBytes > 8<<30 || handler == nil {
		panic("invalid provider peer route")
	}
	callers = append([]string{}, callers...)
	p.limits[method+" "+pattern] = maxBytes
	p.mux.Handle(method+" "+pattern, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		principal, err := Current(r.Context())
		if err != nil {
			return err
		}
		grant, ok := PeerGrant(r.Context())
		if !ok || !slices.Contains(callers, grant.Source) {
			return fault.New(403, "peer_component_denied", "交接调用范围无效")
		}
		primary := 0
		for _, assertion := range grant.Assertions {
			if assertion.Name == "x-fpl-context" {
				primary++
				if assertion.Service != component || assertion.Method != r.Method || assertion.Path != r.URL.Path || assertion.RequestSHA256 != nil && *assertion.RequestSHA256 != grant.BodySHA256 {
					return fault.New(403, "peer_scope_mismatch", "交接请求范围不一致")
				}
			}
		}
		if primary != 1 {
			return fault.New(403, "peer_primary_required", "缺少明确的交接请求授权")
		}
		if r.ContentLength < 0 || r.ContentLength > maxBytes {
			return fault.New(413, "peer_body_too_large", "交接请求超过大小限制")
		}
		if err := principal.Refresh(r.Context()); err != nil {
			return err
		}
		handler.ServeHTTP(w, r)
		return nil
	}))
}

// PeerGrant returns a detached value for the current explicitly routed peer
// handler. It is absent from normal browser requests.
func PeerGrant(ctx context.Context) (protocol.PeerGrant, bool) {
	p, err := Current(ctx)
	if err != nil || p.peer == nil {
		return protocol.PeerGrant{}, false
	}
	g := p.peer.Grant
	g.Assertions = append([]protocol.ComponentAssertion{}, g.Assertions...)
	g.Headers = map[string]string{}
	for k, v := range p.peer.Grant.Headers {
		g.Headers[k] = v
	}
	g.Actor.Scopes = append([]string{}, g.Actor.Scopes...)
	// Optional pointer fields are read-only protocol identity values; the
	// returned grant must also detach them before crossing provider code.
	raw, _ := json.Marshal(g)
	var out protocol.PeerGrant
	_ = json.Unmarshal(raw, &out)
	return out, true
}
func (p Principal) refreshPeer(ctx context.Context) error {
	authority, ok := p.authority.(PeerAuthority)
	if !ok {
		return fault.New(503, "core_identity_unavailable", "Core 交接授权服务未连接")
	}
	grant, account, err := authority.VerifyPeer(ctx, p.peer.Token)
	if err != nil {
		return upstream(err)
	}
	if !reflect.DeepEqual(grant, p.peer.Grant) || !account.Active || account.ID != p.Account.ID || account.Role != p.Account.Role {
		return fault.New(401, "unauthorized", "交接授权已失效")
	}
	return verifyOwnerMapping(ctx, p.authority, account.ID, p.OwnerID)
}
func peerPath(raw string) (*url.URL, error) {
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" || u.RawPath != "" || strings.ContainsAny(raw, "\x00\r\n\\") || path.Clean(u.Path) != u.Path || !(strings.HasPrefix(u.Path, "/v1/") || strings.HasPrefix(u.Path, "/_internal/v1/")) {
		return nil, fault.New(403, "peer_scope_mismatch", "交接路径无效")
	}
	return u, nil
}
func (h *Host) receivePeer(w http.ResponseWriter, r *http.Request) error {
	if len(r.Header.Values("Origin")) > 0 || len(r.Header.Values("Cookie")) > 0 || len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return fault.New(403, "peer_service_required", "交接需要服务授权")
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if len(token) == 0 || len(token) > 1<<20 {
		return fault.New(401, "unauthorized", "交接授权无效")
	}
	authority, ok := h.cfg.Core.(PeerAuthority)
	if !ok {
		return fault.New(503, "core_identity_unavailable", "Core 交接授权服务未连接")
	}
	verify, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	grant, account, err := authority.VerifyPeer(verify, token)
	cancel()
	if err != nil {
		return upstream(err)
	}
	if grant.Target != h.cfg.Core.ApplicationID() || grant.Path != r.Header.Get("X-Core-Peer-Path") || grant.Actor.UserID != account.ID || !account.Active || grant.Actor.PlatformRole != account.Role {
		return fault.New(403, "peer_scope_mismatch", "交接账号或目标不一致")
	}
	if err := grant.Actor.Validate(); err != nil {
		return err
	}
	target, err := peerPath(grant.Path)
	if err != nil {
		return err
	}
	forwarded := r.Clone(r.Context())
	forwarded.Method = grant.Method
	forwarded.URL = target
	forwarded.RequestURI = grant.Path
	_, pattern := h.cfg.PeerRoutes.mux.Handler(forwarded)
	if pattern == "" {
		return fault.New(404, "peer_route_missing", "提供方未开放此交接接口")
	}
	limit, registered := h.cfg.PeerRoutes.limits[pattern]
	if !registered {
		return fault.New(404, "peer_route_missing", "提供方未开放此交接接口")
	}
	if r.ContentLength < 0 || r.ContentLength > limit {
		return fault.New(413, "peer_body_too_large", "交接请求超过大小限制")
	}
	select {
	case h.cfg.PeerRoutes.slots <- struct{}{}:
		defer func() { <-h.cfg.PeerRoutes.slots }()
	case <-r.Context().Done():
		return r.Context().Err()
	}
	root, err := privatefile.CheckRoot(h.cfg.PeerRoutes.root)
	if err != nil {
		return fault.New(503, "peer_storage_unavailable", "交接暂存目录不可用")
	}
	file, err := os.CreateTemp(root, ".peer-incoming-*")
	if err != nil {
		return err
	}
	defer file.Close()
	// All supported native platforms permit unlinking an open private file.
	// A process crash cannot leave a copied request or grant on disk.
	if err := os.Remove(file.Name()); err != nil {
		return fmt.Errorf("交接暂存文件不可解除目录引用")
	}
	digest := sha256.New()
	size, err := io.CopyBuffer(io.MultiWriter(file, digest), io.LimitReader(r.Body, r.ContentLength+1), make([]byte, 128<<10))
	if err != nil {
		return err
	}
	if size != r.ContentLength || hex.EncodeToString(digest.Sum(nil)) != grant.BodySHA256 {
		return fault.New(403, "peer_body_changed", "交接请求内容已变化")
	}
	owner := account.ID
	if mapped := h.cfg.OwnerAliases[owner]; mapped != "" {
		owner = mapped
	}
	actor := grant.Actor
	actor.Local = false
	p := Principal{Account: account, OwnerID: owner, Actor: actor, authority: h.cfg.Core, peer: &peerAuthorization{token, grant}}
	if err := p.Refresh(r.Context()); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	forwarded.Header = make(http.Header)
	forwarded.Header.Set("Content-Type", r.Header.Get("Content-Type"))
	for name, value := range grant.Headers {
		forwarded.Header.Set(name, value)
	}
	forwarded.Body = io.NopCloser(file)
	forwarded.ContentLength = size
	forwarded = forwarded.WithContext(context.WithValue(r.Context(), principalKey{}, p))
	h.cfg.PeerRoutes.mux.ServeHTTP(w, forwarded)
	return nil
}
