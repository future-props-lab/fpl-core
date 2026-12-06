package apphost

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/google/uuid"
)

// ConnectionApproval authorizes an explicitly named remote application account.
// Scope is defined and validated by the receiving provider, never a generic URL
// allowlist. Its credential grants only that scope, not a local account session.
type ConnectionApproval struct {
	Name              string          `json:"name"`
	SourceApplication string          `json:"source_application"`
	SourceOrigin      string          `json:"source_origin"`
	SourceAccount     string          `json:"source_account_id"`
	Scope             json.RawMessage `json:"scope"`
}
type ConnectionReceipt struct {
	ID          string `json:"id"`
	Credential  string `json:"credential,omitempty"`
	Endpoint    string `json:"endpoint"`
	Application string `json:"application_id"`
	Expires     int64  `json:"expires"`
	ConnectionApproval
}
type connectionRecord struct {
	ConnectionReceipt
	Digest        string          `json:"token_sha256"`
	Authorization json.RawMessage `json:"authorization"`
	Session       string          `json:"session"`
	Revoked       bool            `json:"revoked"`
}

// ApplicationConnections retains receiving-account authority only in its own
// private root. No account token, signing key or plugin credential is exported.
// A provider must validate scope and restrict every incoming operation itself.
type ApplicationConnections struct {
	mu                        sync.Mutex
	root, application, origin string
	jobs                      *BackgroundJobs
	incoming                  chan struct{}
	canonical                 func(ConnectionApproval) (ConnectionApproval, error)
}

func NewApplicationConnections(root, application, origin string, jobs *BackgroundJobs, canonical func(ConnectionApproval) (ConnectionApproval, error)) (*ApplicationConnections, error) {
	if _, e := privatefile.CheckRoot(root); e != nil {
		return nil, e
	}
	if _, e := httpguard.Origin(origin); e != nil {
		return nil, e
	}
	if jobs == nil || jobs.core == nil || jobs.core.ApplicationID() != application || canonical == nil {
		return nil, connectionDenied()
	}
	return &ApplicationConnections{root: root, application: application, origin: origin, jobs: jobs, canonical: canonical}, nil
}
func connectionDenied() error {
	return fault.New(403, "application_connection_required", "需要目标账号明确批准且仍有效的工坊连接")
}
func (c *ApplicationConnections) path(id string) (string, error) {
	u, e := uuid.Parse(id)
	if e != nil || u.String() != id {
		return "", connectionDenied()
	}
	return filepath.Join(c.root, "go-connection-"+id+".json"), nil
}
func (c *ApplicationConnections) read(id string) (connectionRecord, error) {
	var r connectionRecord
	p, e := c.path(id)
	if e != nil {
		return r, e
	}
	raw, e := privatefile.Read(p, 128<<10)
	if e != nil {
		return r, connectionDenied()
	}
	if json.Unmarshal(raw, &r) != nil || r.ID != id || r.Credential != "" || r.Application != c.application || r.Endpoint != c.origin || r.Digest == "" || r.Expires <= time.Now().Unix() || r.Revoked {
		return connectionRecord{}, connectionDenied()
	}
	canonical, e := c.canonical(r.ConnectionApproval)
	if e != nil {
		return r, connectionDenied()
	}
	a, _ := json.Marshal(canonical)
	b, _ := json.Marshal(r.ConnectionApproval)
	if string(a) != string(b) {
		return r, connectionDenied()
	}
	return r, nil
}
func (c *ApplicationConnections) Approve(ctx context.Context, p Principal, in ConnectionApproval) (ConnectionReceipt, error) {
	var zero ConnectionReceipt
	// Approval is an explicit browser action. A peer, plugin or existing link
	// cannot mint a new connection, extend one or replace its original actor.
	if p.peer != nil || p.plugin != nil || !p.Actor.Local || p.Actor.AuthKind != "session" {
		return zero, connectionDenied()
	}
	if in.Name == "" || len(in.Name) > 240 || len(in.SourceAccount) > 128 || in.SourceAccount == "" || !strings.HasPrefix(in.SourceApplication, "dsh-") || in.SourceApplication == c.application {
		return zero, connectionDenied()
	}
	if _, e := httpguard.Origin(in.SourceOrigin); e != nil {
		return zero, e
	}
	canonical, e := c.canonical(in)
	if e != nil {
		return zero, e
	}
	in = canonical
	proof, e := p.CaptureBackgroundJob(ctx)
	if e != nil {
		return zero, e
	}
	if e = proof.Refresh(ctx, c.jobs, p.Token); e != nil {
		return zero, e
	}
	session, e := c.jobs.core.Introspect(ctx, p.Token)
	if e != nil {
		return zero, e
	}
	raw, e := proof.PrivateJSON()
	if e != nil {
		return zero, e
	}
	secret := make([]byte, 32)
	if _, e = rand.Read(secret); e != nil {
		return zero, e
	}
	id := uuid.NewString()
	credential := id + "." + base64.RawURLEncoding.EncodeToString(secret)
	out := ConnectionReceipt{ID: id, Endpoint: c.origin, Application: c.application, Expires: session.Expires, ConnectionApproval: in}
	record := connectionRecord{ConnectionReceipt: out, Digest: pluginDigest(credential), Authorization: raw, Session: p.Token}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e = proof.Refresh(ctx, c.jobs, p.Token); e != nil {
		return zero, e
	}
	path, _ := c.path(id)
	if e = privatefile.JSON(path, record); e != nil {
		return zero, e
	}
	out.Credential = credential
	return out, nil
}
func (c *ApplicationConnections) Revoke(ctx context.Context, p Principal, id string) error {
	if p.peer != nil || p.plugin != nil || !p.Actor.Local {
		return connectionDenied()
	}
	if e := p.Refresh(ctx); e != nil {
		return e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r, e := c.read(id)
	if e != nil {
		return e
	}
	proof, e := RestoreBackgroundJobAuthorization(r.Authorization)
	if e != nil {
		return e
	}
	if !proof.MatchesIdentity(p.OwnerID, c.application) {
		return connectionDenied()
	}
	r.Revoked = true
	path, _ := c.path(id)
	return privatefile.JSON(path, r)
}

type ConnectedAccount struct {
	ID, OwnerID, SourceApplication, SourceAccount string
	Scope                                         json.RawMessage
	Refresh                                       func(context.Context) error
}

func (c *ApplicationConnections) Authenticate(r *http.Request) (ConnectedAccount, error) {
	var zero ConnectedAccount
	if c == nil || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Sec-Fetch-Site") != "" || len(r.Header.Values("Authorization")) != 1 {
		return zero, connectionDenied()
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	parts := strings.Split(token, ".")
	if token == r.Header.Get("Authorization") || len(parts) != 2 || len(parts[1]) != 43 {
		return zero, connectionDenied()
	}
	record, e := c.read(parts[0])
	if e != nil {
		return zero, e
	}
	digest := pluginDigest(token)
	if subtle.ConstantTimeCompare([]byte(digest), []byte(record.Digest)) != 1 || r.Header.Get("X-FPL-Source-Account") != record.SourceAccount {
		return zero, connectionDenied()
	}
	proof, e := RestoreBackgroundJobAuthorization(record.Authorization)
	if e != nil {
		return zero, e
	}
	refresh := func(ctx context.Context) error {
		current, e := c.read(record.ID)
		if e != nil {
			return e
		}
		a, _ := json.Marshal(current)
		b, _ := json.Marshal(record)
		if string(a) != string(b) {
			return connectionDenied()
		}
		return proof.Refresh(ctx, c.jobs, current.Session)
	}
	if e = refresh(r.Context()); e != nil {
		return zero, e
	}
	return ConnectedAccount{ID: record.ID, OwnerID: proof.binding.Identity.OwnerID, SourceApplication: record.SourceApplication, SourceAccount: record.SourceAccount, Scope: append(json.RawMessage{}, record.Scope...), Refresh: refresh}, nil
}
func (c *ApplicationConnections) Install(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/app/connections", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, e := Current(r.Context())
		if e != nil {
			return e
		}
		in, e := jsonio.Decode[ConnectionApproval](w, r, 64<<10)
		if e != nil {
			return e
		}
		out, e := c.Approve(r.Context(), p, in)
		if e != nil {
			return e
		}
		if e = p.Refresh(r.Context()); e != nil {
			return e
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("DELETE /v1/app/connections/{connection}", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, e := Current(r.Context())
		if e != nil {
			return e
		}
		if e = c.Revoke(r.Context(), p, r.PathValue("connection")); e != nil {
			return e
		}
		jsonio.Write(w, 200, map[string]bool{"revoked": true})
		return nil
	}))
}

// AdmitConnection participates in the normal save/stop barrier. Incoming peers
// cannot claim an editor lease or use the browser's special save-flush paths.
func (b *EditorBarrier) AdmitConnection(ctx context.Context, a ConnectedAccount, readOnly bool) (func(), error) {
	if a.Refresh == nil {
		return nil, connectionDenied()
	}
	if e := a.Refresh(ctx); e != nil {
		return nil, e
	}
	if b == nil {
		return nil, fault.New(503, "lifecycle_unavailable", "应用停止屏障未连接")
	}
	if readOnly {
		return func() {}, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused() {
		return nil, fault.New(409, "application_stopping", "应用正在保存并停止任务")
	}
	b.inflight++
	var once sync.Once
	return func() { once.Do(func() { b.mu.Lock(); b.inflight--; b.mu.Unlock() }) }, nil
}

// AdmitIncoming bounds concurrent connected write streams independently of
// browser editor sessions. Read-only status does not consume these slots.
func (c *ApplicationConnections) AdmitIncoming(ctx context.Context) (func(), error) {
	c.mu.Lock()
	if c.incoming == nil {
		c.incoming = make(chan struct{}, 2)
	}
	slots := c.incoming
	c.mu.Unlock()
	select {
	case slots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-slots }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
