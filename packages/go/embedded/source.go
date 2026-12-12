package embedded

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/identity"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

// PublishedSourceConfig is an explicit old workspace selection. Applications
// do not read the Core database; this provider owns its component readers.
type PublishedSourceConfig struct{ CoreRoot, ApplicationRoot, ApplicationID string }
type PublishedSource struct {
	publishedSourcePrivacy
	mu                           sync.Mutex
	config                       PublishedSourceConfig
	installation                 *apphost.PublishedInstallation
	account                      *identity.WorkspaceAccountSnapshot
	tasks                        *taskstore.WorkspaceSnapshot
	integrations                 *integrationstorage.WorkspaceSnapshot
	provider                     publication.Provider
	providerRaw                  []byte
	providerSHA                  [32]byte
	cipher                       *secrets.Cipher
	proof                        protocol.SourcePublication
	ownerSHA, keySHA, profileSHA [32]byte
	keyPath, profilePath         string
	closed                       bool
}

// Promote redaction to both values and pointers without copying live state.
type publishedSourcePrivacy struct{}

func (publishedSourcePrivacy) Format(w fmt.State, _ rune) {
	io.WriteString(w, "[private original workspace handover source]")
}
func (publishedSourcePrivacy) MarshalJSON() ([]byte, error) { return nil, sourceConflict() }
func sourceConflict() error {
	return fmt.Errorf("原工作空间来源、账号或发布证明未确认；未新建替代工作空间")
}

type PublishedSourceSummary struct {
	Application      string `json:"application_id"`
	AccountSHA256    string `json:"account_sha256"`
	IdentitySHA256   string `json:"identity_sha256"`
	ManifestSHA256   string `json:"manifest_sha256"`
	ModelConfigs     int    `json:"model_configs"`
	Tasks            int    `json:"tasks"`
	TaskEvents       int    `json:"task_events"`
	Resources        int    `json:"resources"`
	PendingArtifacts int    `json:"pending_artifacts"`
	Skills           int    `json:"skills"`
	SkillFiles       int    `json:"skill_files"`
	State            string `json:"state"`
}

// CapturePublishedSource verifies the existing machine installation with Core,
// then captures this account and application's native namespace read-only.
// It does not stop the shared service, copy another application's SQL, open a
// target, release a source barrier or transfer execution ownership.
func CapturePublishedSource(ctx context.Context, c PublishedSourceConfig) (out *PublishedSource, resultErr error) {
	for _, root := range []string{c.CoreRoot, c.ApplicationRoot} {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return nil, sourceConflict()
		}
		if _, err := privatefile.CheckRoot(root); err != nil {
			return nil, err
		}
	}
	if c.CoreRoot == c.ApplicationRoot {
		return nil, sourceConflict()
	}
	installation, err := apphost.OpenPublishedInstallation(ctx, c.ApplicationRoot, c.ApplicationID)
	if err != nil {
		return nil, err
	}
	result := &PublishedSource{config: c, installation: installation, proof: installation.Publication()}
	defer func() {
		if resultErr != nil {
			result.Close()
		}
	}()
	providerFile := "application-source-publication.json"
	if c.ApplicationID == "dsh-visual-workshop" {
		providerFile = "visual-source-publication.json"
	}
	result.providerRaw, err = privatefile.Read(filepath.Join(c.ApplicationRoot, providerFile), 64<<20)
	if err != nil {
		return nil, err
	}
	result.providerSHA = sha256.Sum256(result.providerRaw)
	if json.Unmarshal(result.providerRaw, &result.provider) != nil || result.provider.Version != 1 || result.provider.State != "verified_stopped" || result.provider.Application != c.ApplicationID || result.provider.AccountID != result.proof.AccountID || result.provider.Instance != result.proof.ApplicationInstance || hex.EncodeToString(result.providerSHA[:]) != result.proof.ProviderSHA256 || result.provider.Source.ManifestSHA256 != result.proof.ManifestSHA256 || result.provider.Source.IdentitySHA256 != result.proof.IdentitySHA256 {
		return nil, sourceConflict()
	}
	raw, err := privatefile.Read(filepath.Join(c.CoreRoot, "owner.json"), 4096)
	if err != nil {
		return nil, err
	}
	var owner struct {
		Schema                     int `json:"schema_version"`
		Service, Runtime, Instance string
	}
	if json.Unmarshal(raw, &owner) != nil || owner.Schema != 1 || owner.Service != "fpl-core" || owner.Runtime != "go" || owner.Instance != result.proof.CoreInstance {
		return nil, sourceConflict()
	}
	result.ownerSHA = sha256.Sum256(raw)
	digest, err := tenants.SourceAuthorizationDigest(c.CoreRoot)
	if err != nil || digest != result.proof.IdentitySHA256 {
		return nil, sourceConflict()
	}
	result.account, err = identity.ReadWorkspaceAccount(ctx, filepath.Join(c.CoreRoot, "identity"), result.proof.AccountID)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256([]byte(result.proof.AccountID))
	profileRoot := filepath.Join(c.CoreRoot, "accounts", hex.EncodeToString(h[:]))
	raw, err = privatefile.Read(filepath.Join(profileRoot, "profile.json"), 4096)
	if err != nil {
		return nil, err
	}
	var profile struct {
		Schema  int    `json:"schema_version"`
		Account string `json:"account_id"`
	}
	if json.Unmarshal(raw, &profile) != nil || profile.Schema != 1 || profile.Account != result.proof.AccountID {
		return nil, sourceConflict()
	}
	result.profilePath = filepath.Join(profileRoot, "profile.json")
	result.profileSHA = sha256.Sum256(raw)
	result.cipher, err = secrets.Load(filepath.Join(profileRoot, "access"))
	if err != nil {
		return nil, err
	}
	result.keyPath = filepath.Join(profileRoot, "access", "secret.key")
	raw, err = privatefile.Read(result.keyPath, 4096)
	if err != nil {
		return nil, err
	}
	result.keySHA = sha256.Sum256(raw)
	result.tasks, err = taskstore.ReadWorkspaceSnapshot(ctx, filepath.Join(profileRoot, "state"), c.ApplicationID)
	if err != nil {
		return nil, err
	}
	result.integrations, err = integrationstorage.ReadWorkspace(ctx, filepath.Join(profileRoot, "integrations"), result.cipher, &integrationstorage.SourcePublicationBinding{SourceOwner: result.proof.AccountID, TargetAccount: result.proof.AccountID, ManifestSHA256: result.proof.ManifestSHA256, IdentitySHA256: result.proof.IdentitySHA256})
	if err != nil {
		return nil, err
	}
	if err = result.Check(ctx); err != nil {
		return nil, err
	}
	return result, nil
}
func (s *PublishedSource) Check(ctx context.Context) error {
	if s == nil {
		return sourceConflict()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.check(ctx)
}
func (s *PublishedSource) check(ctx context.Context) error {
	if s.closed || s.installation == nil || s.account == nil || s.tasks == nil || s.integrations == nil || s.cipher == nil {
		return sourceConflict()
	}
	if err := s.installation.Check(ctx); err != nil {
		return err
	}
	raw, err := privatefile.Read(filepath.Join(s.config.CoreRoot, "owner.json"), 4096)
	if err != nil || sha256.Sum256(raw) != s.ownerSHA {
		return sourceConflict()
	}
	raw, err = privatefile.Read(s.keyPath, 4096)
	if err != nil || sha256.Sum256(raw) != s.keySHA {
		return sourceConflict()
	}
	raw, err = privatefile.Read(s.profilePath, 4096)
	if err != nil || sha256.Sum256(raw) != s.profileSHA {
		return sourceConflict()
	}
	digest, err := tenants.SourceAuthorizationDigest(s.config.CoreRoot)
	if err != nil || digest != s.proof.IdentitySHA256 {
		return sourceConflict()
	}
	return errors.Join(s.account.Check(ctx), s.tasks.Check(ctx), s.integrations.Check(ctx))
}
func (s *PublishedSource) Summary() PublishedSourceSummary {
	if s == nil {
		return PublishedSourceSummary{State: "unconfirmed"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.tasks == nil {
		return PublishedSourceSummary{State: "closed"}
	}
	ns := s.tasks.Summary()
	is := s.integrations.Summary()
	h := sha256.Sum256([]byte(s.proof.AccountID))
	return PublishedSourceSummary{Application: s.config.ApplicationID, AccountSHA256: hex.EncodeToString(h[:]), IdentitySHA256: s.proof.IdentitySHA256, ManifestSHA256: s.proof.ManifestSHA256, ModelConfigs: ns.Configs, Tasks: ns.Tasks, TaskEvents: ns.Events, Resources: ns.Resources, PendingArtifacts: ns.PendingArtifacts, Skills: is.Rows["integration_skills"], SkillFiles: is.SkillFiles, State: "captured_readonly_not_transferred"}
}
func (s *PublishedSource) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.account != nil {
		s.account.Close()
	}
	if s.tasks != nil {
		s.tasks.Close()
	}
	if s.integrations != nil {
		s.integrations.Close()
	}
	if s.installation != nil {
		s.installation.Close()
	}
	s.cipher = nil
}
