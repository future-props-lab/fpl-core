package apphost

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// BackgroundJobs is the provider's already configured authority, not a token
// store or a way to create sessions. It exposes no pairing files or secrets.
type BackgroundJobs struct {
	core   Authority
	plugin *PluginAccess
}

func (*BackgroundJobs) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private provider job authority>") }
func (*BackgroundJobs) MarshalJSON() ([]byte, error) { return nil, backgroundDenied() }

// BackgroundJobs derives the same authority supplied to this Host. It creates
// no session and exposes no local pairing file. Custom provider hosts may pass
// it to owning job use cases, just as Definition.Open receives Runtime.Jobs.
func (h *Host) BackgroundJobs() *BackgroundJobs {
	if h == nil {
		return nil
	}
	return &BackgroundJobs{core: h.cfg.Core, plugin: h.cfg.Plugin}
}

type backgroundBinding struct {
	Version      int              `json:"version"`
	Application  string           `json:"application"`
	Kind         string           `json:"kind"`
	Identity     JobAuthorization `json:"identity"`
	PluginDigest string           `json:"plugin_digest,omitempty"`
}

// BackgroundJobAuthorization retains the original actor of one application
// job. The credential remains separately in the provider's private storage.
type BackgroundJobAuthorization struct{ binding backgroundBinding }

// MatchesIdentity compares metadata only. It does not refresh a session,
// authorize a read or replace Refresh before IO/publication.
func (p BackgroundJobAuthorization) MatchesIdentity(owner, application string) bool {
	return p.binding.valid() && p.binding.Identity.OwnerID == owner && p.binding.Application == application
}

func (BackgroundJobAuthorization) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private original background actor>")
}
func (BackgroundJobAuthorization) MarshalJSON() ([]byte, error) { return nil, backgroundDenied() }
func backgroundDenied() error {
	return fault.New(401, "background_authorization_unavailable", "原任务账号、会话或插件授权已失效")
}
func (b backgroundBinding) valid() bool {
	j := b.Identity
	if b.Version != 1 || b.Application == "" || j.AccountID == "" || j.OwnerID == "" || j.SessionID == "" || (j.Role != "admin" && j.Role != "user") {
		return false
	}
	if b.Kind == "browser" {
		return b.PluginDigest == ""
	}
	digest, err := hex.DecodeString(b.PluginDigest)
	return b.Kind == "plugin" && err == nil && len(digest) == 32 && hex.EncodeToString(digest) == b.PluginDigest
}
func (p BackgroundJobAuthorization) PrivateJSON() (json.RawMessage, error) {
	if !p.binding.valid() {
		return nil, backgroundDenied()
	}
	return json.Marshal(p.binding)
}
func RestoreBackgroundJobAuthorization(raw json.RawMessage) (BackgroundJobAuthorization, error) {
	var out BackgroundJobAuthorization
	if len(raw) == 0 || len(raw) > 4096 {
		return out, backgroundDenied()
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var extra any
	if d.Decode(&out.binding) != nil || d.Decode(&extra) != io.EOF || !out.binding.valid() {
		return BackgroundJobAuthorization{}, backgroundDenied()
	}
	return out, nil
}
func checkBackgroundSession(ctx context.Context, authority Authority, token string, b backgroundBinding) (client.Session, error) {
	if authority == nil || authority.ApplicationID() != b.Application || token == "" || !b.valid() {
		return client.Session{}, backgroundDenied()
	}
	s, err := authority.Introspect(ctx, token)
	if err != nil {
		return s, upstream(err)
	}
	if s.Kind == "" || s.Audience == "" {
		return s, fault.New(503, "background_actor_provenance_unavailable", "Core 暂不能核验原始会话来源，请保留输入后更新连接")
	}
	j := b.Identity
	if s.Kind != b.Kind || s.Audience != b.Application || s.ID != j.SessionID || !s.Account.Active || s.Account.MustChangePassword || s.Account.ID != j.AccountID || s.Account.Role != j.Role || s.Expires <= time.Now().Unix() {
		return s, backgroundDenied()
	}
	if err = verifyOwnerMapping(ctx, authority, j.AccountID, j.OwnerID); err != nil {
		return s, err
	}
	return s, nil
}

// CaptureBackgroundJob accepts an already authenticated browser or this exact
// local plugin pairing. Peer grants and readonly plugins cannot create jobs.
// The returned metadata does not extend any expiry or grant new permissions.
func (p Principal) CaptureBackgroundJob(ctx context.Context) (BackgroundJobAuthorization, error) {
	var out BackgroundJobAuthorization
	if p.peer != nil || p.authority == nil || p.Token == "" {
		return out, backgroundDenied()
	}
	if err := p.Refresh(ctx); err != nil {
		return out, err
	}
	b := backgroundBinding{Version: 1, Application: p.authority.ApplicationID(), Identity: JobAuthorization{AccountID: p.Account.ID, OwnerID: p.OwnerID, Role: p.Account.Role}}
	if p.plugin == nil {
		if p.Actor.AuthKind != "session" || p.Actor.SessionID == nil || !slices.Contains(p.Actor.Scopes, "studio:write") {
			return out, backgroundDenied()
		}
		b.Kind = "browser"
		b.Identity.SessionID = *p.Actor.SessionID
	} else {
		if p.Actor.AuthKind != "management_api_key" || !slices.Contains(p.Actor.Scopes, "studio:write") {
			return out, backgroundDenied()
		}
		record, err := p.plugin.access.current(p.plugin.digest)
		if err != nil {
			return out, err
		}
		if record.ReadOnly || record.Session != p.Token || record.Account != p.Account.ID || record.Application != b.Application {
			return out, backgroundDenied()
		}
		s, err := p.authority.Introspect(ctx, p.Token)
		if err != nil {
			return out, upstream(err)
		}
		b.Kind = "plugin"
		b.PluginDigest = p.plugin.digest
		b.Identity.SessionID = s.ID
	}
	if _, err := checkBackgroundSession(ctx, p.authority, p.Token, b); err != nil {
		return out, err
	}
	out.binding = b
	if p.plugin != nil {
		if err := out.Refresh(ctx, &BackgroundJobs{core: p.authority, plugin: p.plugin.access}, p.Token); err != nil {
			return BackgroundJobAuthorization{}, err
		}
	}
	return out, nil
}

// Refresh is required before each external IO and publication, using the
// provider's own Runtime.Jobs. A changed or readonly pairing is a hard boundary;
// a new browser/session cannot replace the old actor of an unknown job.
func (p BackgroundJobAuthorization) Refresh(ctx context.Context, jobs *BackgroundJobs, token string) error {
	b := p.binding
	if jobs == nil || !b.valid() {
		return backgroundDenied()
	}
	checkPlugin := func() error {
		if b.Kind != "plugin" {
			return nil
		}
		if jobs.plugin == nil || jobs.plugin.application != b.Application {
			return backgroundDenied()
		}
		record, err := jobs.plugin.current(b.PluginDigest)
		if err != nil {
			return err
		}
		if record.ReadOnly || record.Account != b.Identity.AccountID || subtle.ConstantTimeCompare([]byte(record.Session), []byte(token)) != 1 {
			return backgroundDenied()
		}
		return nil
	}
	if err := checkPlugin(); err != nil {
		return err
	}
	if _, err := checkBackgroundSession(ctx, jobs.core, token, b); err != nil {
		return err
	}
	return checkPlugin()
}
