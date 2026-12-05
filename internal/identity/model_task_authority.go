package identity

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const modelTaskCredentialFamily = "go-model-session:"
const modelTaskCredentialPrefix = modelTaskCredentialFamily + "v1:"
const modelTaskCredentialLimit = 1024

type modelTaskSessionBinding struct {
	Version  int    `json:"version"`
	Digest   string `json:"digest"`
	Owner    string `json:"owner"`
	Audience string `json:"audience"`
	Kind     string `json:"kind"`
}

func modelTaskCredentialError() error {
	return fault.New(401, "model_task_credential_unavailable", "模型任务原会话或应用授权已失效")
}
func (b modelTaskSessionBinding) valid() bool {
	hash, err := hex.DecodeString(b.Digest)
	return err == nil && len(hash) == 32 && hex.EncodeToString(hash) == b.Digest && b.Version == 1 && len(b.Owner) > 0 && len(b.Owner) <= 128 && utf8.ValidString(b.Owner) && !strings.ContainsFunc(b.Owner, unicode.IsControl) && applicationPattern.MatchString(b.Audience) && (b.Kind == "browser" || b.Kind == "plugin")
}

// ModelTaskCredential accepts only a server-authenticated Session. Its digest
// is not populated by public Session JSON. The returned ID is an internal task
// reference, not a bearer token, browser identity or governance capability.
// Fresh authorization is mandatory both at admission and before external I/O.
func ModelTaskCredential(session Session) (string, error) {
	binding := modelTaskSessionBinding{Version: 1, Digest: session.Digest, Owner: session.AccountID, Audience: session.Audience, Kind: session.Kind}
	if !binding.valid() || session.Expires <= 0 || session.MustChangePassword {
		return "", modelTaskCredentialError()
	}
	raw, err := json.Marshal(binding)
	if err != nil {
		return "", modelTaskCredentialError()
	}
	return modelTaskCredentialPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}
func parseModelTaskCredential(id string) (modelTaskSessionBinding, error) {
	var binding modelTaskSessionBinding
	if len(id) > modelTaskCredentialLimit || !strings.HasPrefix(id, modelTaskCredentialPrefix) {
		return binding, modelTaskCredentialError()
	}
	encoded := strings.TrimPrefix(id, modelTaskCredentialPrefix)
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.RawURLEncoding.EncodeToString(raw) != encoded {
		return binding, modelTaskCredentialError()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&binding) != nil || decoder.Decode(new(any)) != io.EOF || !binding.valid() {
		return modelTaskSessionBinding{}, modelTaskCredentialError()
	}
	canonical, err := json.Marshal(binding)
	if err != nil || !bytes.Equal(canonical, raw) {
		return modelTaskSessionBinding{}, modelTaskCredentialError()
	}
	return binding, nil
}

// AuthorizeModelTaskCredential recognizes only its reserved namespace. Even an
// unknown version/malformed owned ID is handled (and denied), never delegated
// to an unrelated key checker. No raw session token, CSRF or HTTP object is used.
func (s *Store) AuthorizeModelTaskCredential(ctx context.Context, owner, id string) (handled bool, err error) {
	if !strings.HasPrefix(id, modelTaskCredentialFamily) {
		return false, nil
	}
	binding, err := parseModelTaskCredential(id)
	if err != nil {
		return true, err
	}
	if owner == "" || binding.Owner != owner {
		return true, modelTaskCredentialError()
	}
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if s == nil || s.db == nil || s.now == nil {
		return true, fault.New(503, "identity_unavailable", "模型任务会话核验不可用")
	}
	var live int
	// One read snapshot checks provenance, account and grant together. It does
	// not promote plugins, touch governance state, or require a recent password.
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM account_session a
 JOIN users u ON u.id=a.account_id
 JOIN identity_go_session_kind k ON k.session_digest=a.digest
 WHERE a.digest=? AND a.account_id=? AND a.audience=? AND k.kind=?
 AND a.expires>? AND u.status='active' AND u.must_change_password=0
 AND (a.audience='core' OR EXISTS(
  SELECT 1 FROM account_application g JOIN app_client c ON c.id=g.application_id
  WHERE g.account_id=a.account_id AND g.application_id=a.audience
 ))`, binding.Digest, owner, binding.Audience, binding.Kind, s.now().Unix()).Scan(&live)
	if err != nil {
		return true, err
	}
	if live != 1 {
		return true, modelTaskCredentialError()
	}
	return true, nil
}

// ModelTaskAuthorizer composes only namespaces, preserving the existing
// management-key AuthorizeTask contract. It captures the identity Store and
// fallback function only, never request/token/CSRF state. A missing fallback
// denies unknown references; a model-ID failure cannot reach the fallback.
func (s *Store) ModelTaskAuthorizer(fallback func(context.Context, string, string) error) func(context.Context, string, string) error {
	return func(ctx context.Context, owner, id string) error {
		handled, err := s.AuthorizeModelTaskCredential(ctx, owner, id)
		if handled {
			return err
		}
		if fallback == nil {
			return modelTaskCredentialError()
		}
		return fallback(ctx, owner, id)
	}
}
