package tenants

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"strings"
	"sync"
	"syscall"

	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceoriginals"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

const visualActivationName = "source-visual.json"
const visualProviderName = "source-visual-provider.json"
const visualApplication = "dsh-visual-workshop"

type visualActivationRecord struct {
	Version                                                                                                                                                                                                       int `json:"version"`
	Kind, State, Instance, AccountID, IdentitySHA256, ManifestSHA256, CoreOrigin, ApplicationOrigin, ProviderInstance, ProviderSHA256, CustodyRoot, HistorySHA256, CatalogSHA256, SettingsSHA256, TargetKeyDomain string
	MaximumOriginalBytes                                                                                                                                                                                          int64
}
type visualPin struct {
	hash [32]byte
	file *os.File
	path string
	info os.FileInfo
}

// SourceVisualScope authorizes only the verified Visual scope. The preparing
// whole-account barrier and prepared source profile remain retained, so other
// application/assistant/integration surfaces cannot appear as empty histories.
type SourceVisualScope struct {
	sourceVisualScopePrivacy
	root              string
	record            visualActivationRecord
	provider          publication.Provider
	pins              []visualPin
	originals         *sourceoriginals.Runtime
	additional        map[string]*additionalSourceScope
	integrationsReady bool
	mu                sync.RWMutex
	closed            bool
}

// Promote redaction to both values and pointers without copying live state.
type sourceVisualScopePrivacy struct{}

func (sourceVisualScopePrivacy) Format(s fmt.State, _ rune) {
	io.WriteString(s, "[private verified Visual source scope]")
}
func (sourceVisualScopePrivacy) MarshalJSON() ([]byte, error) { return nil, sourceImportInvalid() }
func (s *SourceVisualScope) AccountID() string {
	if s == nil {
		return ""
	}
	return s.record.AccountID
}
func (s *SourceVisualScope) ApplicationOrigin() string {
	if s == nil {
		return ""
	}
	return s.record.ApplicationOrigin
}
func visualFilePin(path string, limit int64) (visualPin, []byte, error) {
	raw, err := privatefile.Read(path, limit)
	if err != nil {
		return visualPin{}, nil, sourceImportInvalid()
	}
	parent, err := privatefile.CheckRoot(filepath.Dir(path))
	if err != nil || parent != filepath.Dir(path) {
		return visualPin{}, nil, sourceImportInvalid()
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return visualPin{}, nil, sourceImportInvalid()
	}
	info, err := f.Stat()
	actual, e := os.Lstat(path)
	if err != nil || e != nil || !os.SameFile(info, actual) || !info.Mode().IsRegular() || info.Size() != int64(len(raw)) {
		f.Close()
		return visualPin{}, nil, sourceImportInvalid()
	}
	held, err := io.ReadAll(io.NewSectionReader(f, 0, limit+1))
	if err != nil || string(held) != string(raw) {
		f.Close()
		return visualPin{}, nil, sourceImportInvalid()
	}
	return visualPin{file: f, path: path, info: info, hash: sha256.Sum256(raw)}, raw, nil
}
func (s *SourceVisualScope) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil {
		return sourceImportPending()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return sourceImportPending()
	}
	if _, err := privatefile.CheckRoot(s.root); err != nil {
		return sourceImportInvalid()
	}
	for _, p := range s.pins {
		now, err := p.file.Stat()
		path, e := os.Lstat(p.path)
		if err != nil || e != nil || !os.SameFile(now, p.info) || !os.SameFile(path, p.info) || now.Mode() != p.info.Mode() || now.Size() != p.info.Size() || !now.ModTime().Equal(p.info.ModTime()) {
			return sourceImportInvalid()
		}
		raw, e := io.ReadAll(io.NewSectionReader(p.file, 0, p.info.Size()+1))
		if e != nil || sha256.Sum256(raw) != p.hash {
			return sourceImportInvalid()
		}
	}
	sha, err := SourceAuthorizationDigest(s.root)
	if err != nil || sha != s.record.IdentitySHA256 {
		return sourceImportInvalid()
	}
	return nil
}
func (s *SourceVisualScope) AdmitAccount(ctx context.Context, account string) error {
	if err := s.Check(ctx); err != nil {
		return err
	}
	if account != s.record.AccountID {
		return sourceImportPending()
	}
	return nil
}
func (s *SourceVisualScope) AdmitApplication(ctx context.Context, account, application string) error {
	if err := s.AdmitAccount(ctx, account); err != nil {
		return err
	}
	if application != visualApplication && s.additional[application] == nil {
		return fault.New(409, "source_scope_pending", "当前已完成视觉范围；其他公共历史仍保留在迁入档案中")
	}
	return nil
}
func (s *SourceVisualScope) AdmitRPC(ctx context.Context, account, application, method string) error {
	if err := s.AdmitApplication(ctx, account, application); err != nil {
		return err
	}
	for _, prefix := range []string{"model.", "task.", "resource.", "transcription."} {
		if strings.HasPrefix(method, prefix) {
			return nil
		}
	}
	// This is the native Core artifact namespace over the already admitted
	// resource store. Frozen Source shared Assets remain owned and presented by
	// Visual; they are not an unimported Core file-library overlay. The fixed
	// Source revision predates this native namespace and has no such database.
	if strings.HasPrefix(method, "file-library.") {
		return nil
	}
	for _, allowed := range []string{"resource-library.sources", "resource-library.catalog", "resource-library.detail", "resource-library.file", "resource-library.refresh", "resource-library.add-source", "resource-library.remove-source"} {
		if method == allowed {
			return nil
		}
	}
	if s.integrationsReady && (strings.HasPrefix(method, "integrations.") || method == "resource-library.imports") {
		return nil
	}
	return fault.New(409, "source_scope_pending", "此公共能力的历史数据尚未发布，原始记录已保留")
}

// LifecycleAccounts limits this daemon's coordination to its published
// account. Other source profiles remain unopened behind the retained barrier.
func (s *SourceVisualScope) LifecycleAccounts(ctx context.Context, application string, accounts []protocol.Account) ([]protocol.Account, error) {
	if err := s.AdmitApplication(ctx, s.AccountID(), application); err != nil {
		return nil, err
	}
	for _, a := range accounts {
		if a.ID == s.AccountID() && a.Active {
			return []protocol.Account{a}, nil
		}
	}
	return nil, sourceImportInvalid()
}
func (s *SourceVisualScope) OriginalService() sourceoriginals.Service {
	if s == nil || s.originals == nil {
		return sourceoriginals.Service{}
	}
	base := s.originals.Service()
	return sourceoriginals.Service{MaxBytes: base.MaxBytes, OpenReader: func(ctx context.Context, scope sourceoriginals.Scope) (*custody.ScopedReader, error) {
		if scope.Application == visualApplication {
			return base.OpenReader(ctx, scope)
		}
		extra := s.additional[scope.Application]
		if extra == nil || extra.runtime == nil {
			return nil, sourceImportPending()
		}
		return extra.runtime.Service().OpenReader(ctx, scope)
	}}
}
func (s *SourceVisualScope) ApplicationOriginFor(application string) string {
	if s == nil {
		return ""
	}
	if application == visualApplication {
		return s.record.ApplicationOrigin
	}
	if extra := s.additional[application]; extra != nil {
		return extra.record.ApplicationOrigin
	}
	return ""
}
func (s *SourceVisualScope) PublishedApplication(application string) bool {
	return s != nil && (application == visualApplication || s.additional[application] != nil)
}
func (s *SourceVisualScope) Publication(ctx context.Context, binding protocol.InstallationBinding, providerSHA string) (protocol.SourcePublication, error) {
	if err := s.AdmitApplication(ctx, binding.AccountID, binding.ApplicationID); err != nil {
		return protocol.SourcePublication{}, err
	}
	r := s.record
	scope := "visual"
	if binding.ApplicationID != visualApplication {
		extra := s.additional[binding.ApplicationID]
		if extra == nil {
			return protocol.SourcePublication{}, sourceImportPending()
		}
		r = extra.record
		scope = sourceApplicationScopes[binding.ApplicationID]
	}
	if binding.ApplicationOrigin != r.ApplicationOrigin || providerSHA != r.ProviderSHA256 {
		return protocol.SourcePublication{}, sourceImportInvalid()
	}
	return protocol.SourcePublication{Version: 1, Scope: scope, State: "published", CoreInstance: r.Instance, ApplicationID: binding.ApplicationID, ApplicationInstance: r.ProviderInstance, AccountID: r.AccountID, CoreOrigin: r.CoreOrigin, ApplicationOrigin: r.ApplicationOrigin, ProviderSHA256: r.ProviderSHA256, IdentitySHA256: r.IdentitySHA256, ManifestSHA256: r.ManifestSHA256}, nil
}
func (s *SourceVisualScope) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	var err error
	if s.originals != nil {
		err = s.originals.Close()
	}
	for _, extra := range s.additional {
		if extra.runtime != nil {
			err = errors.Join(err, extra.runtime.Close())
		}
	}
	for _, p := range s.pins {
		err = errors.Join(err, p.file.Close())
	}
	return err
}

// OpenSourceVisualScope is called under the Core lifecycle lock. It verifies
// existing coordinator/provider receipts and exact committed custody baselines;
// ordinary startup never writes a publication or settles a partial import.
func OpenSourceVisualScope(ctx context.Context, root, instance, origin string, accounts *identity.Store) (scope *SourceVisualScope, resultErr error) {
	if accounts == nil {
		return nil, sourceImportInvalid()
	}
	s := &SourceVisualScope{root: root}
	defer func() {
		if resultErr != nil {
			s.Close()
		}
	}()
	for _, relative := range []string{"owner.json", filepath.Join("provisioning", sourceImportGateName), filepath.Join("provisioning", visualActivationName), filepath.Join("provisioning", visualProviderName)} {
		limit := int64(64 << 10)
		if filepath.Base(relative) == visualProviderName {
			limit = 64 << 20
		}
		pin, raw, err := visualFilePin(filepath.Join(root, relative), limit)
		if err != nil {
			return nil, err
		}
		s.pins = append(s.pins, pin)
		switch filepath.Base(relative) {
		case visualActivationName:
			if metadataVisualDecode(raw, &s.record) != nil {
				return nil, sourceImportInvalid()
			}
		case visualProviderName:
			if metadataVisualDecode(raw, &s.provider) != nil {
				return nil, sourceImportInvalid()
			}
			h := sha256.Sum256(raw)
			if hex.EncodeToString(h[:]) != s.record.ProviderSHA256 {
				return nil, sourceImportInvalid()
			}
		}
	}
	r, p := s.record, s.provider
	if r.Version != 1 || r.Kind != "source-visual" || r.State != "published" || r.Instance != instance || r.CoreOrigin != origin || r.AccountID == "" || r.MaximumOriginalBytes <= 0 || !sourceImportSHA(r.HistorySHA256) || !sourceImportSHA(r.CatalogSHA256) || !sourceImportSHA(r.SettingsSHA256) || !sourceImportSHA(r.TargetKeyDomain) || p.Version != 1 || p.State != "verified_stopped" || p.Application != visualApplication || p.AccountID != r.AccountID || p.Instance != r.ProviderInstance || p.CoreOrigin != origin || p.ApplicationOrigin != r.ApplicationOrigin || p.Source.IdentitySHA256 != r.IdentitySHA256 || p.Source.ManifestSHA256 != r.ManifestSHA256 {
		return nil, sourceImportInvalid()
	}
	imports, err := accounts.SourceImportDigests(ctx)
	if err != nil || len(imports) != 1 || imports[0] != r.IdentitySHA256 {
		return nil, sourceImportInvalid()
	}
	account, err := accounts.Account(ctx, r.AccountID)
	if err != nil || !account.Active || account.Legacy || account.MustChangePassword {
		return nil, sourceImportInvalid()
	}
	for _, relative := range []string{filepath.Join("provisioning", key(r.AccountID)+".json"), filepath.Join("accounts", key(r.AccountID), "profile.json")} {
		pin, raw, err := visualFilePin(filepath.Join(root, relative), 4096)
		if err != nil {
			return nil, err
		}
		s.pins = append(s.pins, pin)
		if filepath.Base(relative) == "profile.json" {
			var p profile
			if metadataVisualDecode(raw, &p) != nil || p.Schema != 1 || p.AccountID != r.AccountID {
				return nil, sourceImportInvalid()
			}
		} else {
			var i intent
			if metadataVisualDecode(raw, &i) != nil || i.Schema != 1 || i.AccountID != r.AccountID || i.Status != "prepared" || i.MigrationSource != r.IdentitySHA256 {
				return nil, sourceImportInvalid()
			}
		}
	}
	// Recheck preserved histories at startup; a publication cannot stand in for
	// missing archives. Keep their coordinator binding and the personal key pinned
	// while the daemon runs, without hashing multi-gigabyte archives per request.
	historySHA, err := verifyVisualHistory(ctx, root, r.ManifestSHA256)
	if err != nil || historySHA != r.HistorySHA256 {
		return nil, sourceImportInvalid()
	}
	for _, relative := range []string{"source-history/receipt.json", "source-history/origin.json", filepath.Join("accounts", key(r.AccountID), "access", "secret.key")} {
		pin, _, err := visualFilePin(filepath.Join(root, relative), 64<<10)
		if err != nil {
			return nil, err
		}
		s.pins = append(s.pins, pin)
	}
	cipher, err := secrets.Load(filepath.Join(root, "accounts", key(r.AccountID), "access"))
	if err != nil {
		return nil, sourceImportInvalid()
	}
	domain, err := cipher.SourceImportDomain()
	if err != nil || domain != r.TargetKeyDomain {
		return nil, sourceImportInvalid()
	}
	if err = s.Check(ctx); err != nil {
		return nil, err
	}
	s.originals, err = sourceoriginals.OpenRuntime(ctx, r.CustodyRoot, p, r.MaximumOriginalBytes, s.Check)
	if err != nil {
		return nil, fmt.Errorf("视觉原件运行租约: %w", err)
	}
	if err = s.openAdditionalScopes(ctx, accounts); err != nil {
		return nil, fmt.Errorf("其他应用原件运行租约: %w", err)
	}
	if err = s.openSourceIntegrations(ctx, cipher); err != nil {
		return nil, fmt.Errorf("集成迁入完成证明: %w", err)
	}
	return s, nil
}

func metadataVisualDecode(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 64 {
			return sourceImportInvalid()
		}
		token, err := d.Token()
		if err != nil {
			return sourceImportInvalid()
		}
		switch token {
		case json.Delim('{'):
			seen := map[string]bool{}
			for d.More() {
				key, err := d.Token()
				name, ok := key.(string)
				if err != nil || !ok || seen[strings.ToLower(name)] {
					return sourceImportInvalid()
				}
				seen[strings.ToLower(name)] = true
				if err = walk(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return sourceImportInvalid()
			}
		case json.Delim('['):
			for d.More() {
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return sourceImportInvalid()
			}
		}
		return nil
	}
	if walk(0) != nil {
		return sourceImportInvalid()
	}
	if _, err := d.Token(); err != io.EOF {
		return sourceImportInvalid()
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return sourceImportInvalid()
	}
	return nil
}

// UseSourceVisualScope accepts only an already opened concrete publication
// lease. JSON state, a generic callback or an imported identity cannot create it.
func (m *Manager) UseSourceVisualScope(scope *SourceVisualScope) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.stopping || len(m.opened) != 0 || scope == nil || scope.root != m.root {
		return sourceImportInvalid()
	}
	if err := scope.Check(context.Background()); err != nil {
		return err
	}
	m.sourceVisual = scope
	return nil
}
