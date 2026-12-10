package tenants

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/sourceoriginals"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

var sourceApplicationScopes = map[string]string{"dsh-video-editor": "video", "dsh-presentation-workshop": "presentation", "dsh-thought-workshop": "thought"}

type additionalSourceScope struct {
	record   visualActivationRecord
	provider publication.Provider
	runtime  *sourceoriginals.Runtime
}

func sourceApplicationNames(application string) (string, string) {
	scope := sourceApplicationScopes[application]
	return "source-" + scope + ".json", "source-" + scope + "-provider.json"
}
func (s *SourceVisualScope) openAdditionalScopes(ctx context.Context, accounts *identity.Store) error {
	s.additional = map[string]*additionalSourceScope{}
	for application := range sourceApplicationScopes {
		recordName, providerName := sourceApplicationNames(application)
		if _, e := os.Lstat(filepath.Join(s.root, "provisioning", recordName)); os.IsNotExist(e) {
			continue
		} else if e != nil {
			return e
		}
		extra := &additionalSourceScope{}
		for _, name := range []string{recordName, providerName} {
			pin, raw, e := visualFilePin(filepath.Join(s.root, "provisioning", name), 64<<20)
			if e != nil {
				return e
			}
			s.pins = append(s.pins, pin)
			if name == recordName {
				e = metadataVisualDecode(raw, &extra.record)
			} else {
				e = metadataVisualDecode(raw, &extra.provider)
				if e == nil && visualHash(raw) != extra.record.ProviderSHA256 {
					return sourceImportInvalid()
				}
			}
			if e != nil {
				return e
			}
		}
		r, p := extra.record, extra.provider
		base := s.record
		if r.Version != 1 || r.Kind != "source-application" || r.State != "published" || r.Instance != base.Instance || r.AccountID != base.AccountID || r.IdentitySHA256 != base.IdentitySHA256 || r.ManifestSHA256 != base.ManifestSHA256 || r.CoreOrigin != base.CoreOrigin || r.CustodyRoot != base.CustodyRoot || r.MaximumOriginalBytes != base.MaximumOriginalBytes || p.Version != 1 || p.State != "verified_stopped" || p.Application != application || p.AccountID != r.AccountID || p.Instance != r.ProviderInstance || p.ApplicationOrigin != r.ApplicationOrigin || p.CoreOrigin != r.CoreOrigin || p.Source != s.provider.Source {
			return sourceImportInvalid()
		}
		if e := verifyAdditionalDesktop(ctx, s.root, accounts, application, r); e != nil {
			return e
		}
		runtime, e := sourceoriginals.OpenAttachedRuntime(ctx, s.originals, p, r.MaximumOriginalBytes, s.Check)
		if e != nil {
			return e
		}
		extra.runtime = runtime
		s.additional[application] = extra
	}
	return s.Check(ctx)
}
func verifyAdditionalDesktop(ctx context.Context, root string, accounts *identity.Store, application string, r visualActivationRecord) error {
	raw, e := privatefile.Read(filepath.Join(root, "local-desktop.json"), 64<<10)
	var desktop visualDesktopProof
	if e != nil || metadataVisualDecode(raw, &desktop) != nil || desktop.Schema != 1 || desktop.State != "ready" || desktop.Instance != r.Instance || desktop.IdentitySHA != r.IdentitySHA256 || desktop.AccountID != r.AccountID || desktop.CoreOrigin != r.CoreOrigin {
		return sourceImportInvalid()
	}
	local, ok := desktop.Applications[application]
	if !ok || local.AccountID != r.AccountID || local.CoreOrigin != r.CoreOrigin || local.Application.Origin != r.ApplicationOrigin {
		return sourceImportInvalid()
	}
	if _, e = accounts.Client(ctx, application, local.ClientToken); e != nil {
		return e
	}
	bound, e := accounts.VerifyInstallation(ctx, protocol.InstallationProof{ApplicationID: application, AccountID: r.AccountID, ApplicationOrigin: r.ApplicationOrigin, BridgeToken: local.Bridge.Token})
	if e != nil || bound.BridgeID != local.Bridge.ID {
		return sourceImportInvalid()
	}
	return nil
}

type SourceApplicationPublishRequest struct {
	CoreRoot            string                      `json:"core_root"`
	ProviderPublication sourcebusiness.FileEvidence `json:"provider_publication"`
}

// PublishSourceApplicationFile extends only a concrete verified provider scope.
// It retains the whole-account barrier and the original Visual publication.
func PublishSourceApplicationFile(ctx context.Context, path string) (out SourceVisualPublishResult, resultErr error) {
	pin, raw, e := visualFilePin(path, 64<<10)
	if e != nil {
		return out, e
	}
	defer pin.file.Close()
	var q SourceApplicationPublishRequest
	if metadataVisualDecode(raw, &q) != nil {
		return out, sourceImportInvalid()
	}
	lock, e := lifecycle.Acquire(q.CoreRoot)
	if e != nil {
		return out, e
	}
	defer lock.Close()
	accounts, e := identity.Open(ctx, filepath.Join(q.CoreRoot, "identity"))
	if e != nil {
		return out, e
	}
	defer accounts.Close()
	baseRaw, e := privatefile.Read(filepath.Join(q.CoreRoot, "provisioning", visualActivationName), 64<<10)
	var base visualActivationRecord
	if e != nil || metadataVisualDecode(baseRaw, &base) != nil {
		return out, sourceImportInvalid()
	}
	scope, e := OpenSourceVisualScope(ctx, q.CoreRoot, base.Instance, base.CoreOrigin, accounts)
	if e != nil {
		return out, e
	}
	defer func() { resultErr = errors.Join(resultErr, scope.Close()) }()
	providerPin, body, e := visualFilePin(q.ProviderPublication.Path, 64<<20)
	if e != nil {
		return out, e
	}
	defer providerPin.file.Close()
	if int64(len(body)) != q.ProviderPublication.Bytes || visualHash(body) != q.ProviderPublication.SHA256 {
		return out, sourceImportInvalid()
	}
	var p publication.Provider
	if metadataVisualDecode(body, &p) != nil || sourceApplicationScopes[p.Application] == "" || p.Version != 1 || p.State != "verified_stopped" || p.Source != scope.provider.Source || p.AccountID != base.AccountID || p.CoreOrigin != base.CoreOrigin || p.Instance == "" || p.BusinessSHA256 == "" || p.OrganizationPlanSHA256 == "" || p.Sidefiles.ManifestSHA256 != base.ManifestSHA256 || p.Sidefiles.Provider != p.Application+"-history" {
		return out, sourceImportInvalid()
	}
	r := base
	r.Kind = "source-application"
	r.ApplicationOrigin = p.ApplicationOrigin
	r.ProviderInstance = p.Instance
	r.ProviderSHA256 = q.ProviderPublication.SHA256
	check := func(ctx context.Context) error {
		if e := scope.Check(ctx); e != nil {
			return e
		}
		now, e := privatefile.Read(path, 64<<10)
		if e != nil || visualHash(now) != visualHash(raw) {
			return sourceImportInvalid()
		}
		now, e = privatefile.Read(q.ProviderPublication.Path, 64<<20)
		if e != nil || visualHash(now) != q.ProviderPublication.SHA256 {
			return sourceImportInvalid()
		}
		return nil
	}
	if e = verifyAdditionalDesktop(ctx, q.CoreRoot, accounts, p.Application, r); e != nil {
		return out, e
	}
	runtime, e := sourceoriginals.OpenAttachedRuntime(ctx, scope.originals, p, r.MaximumOriginalBytes, check)
	if e != nil {
		return out, e
	}
	if e = runtime.Close(); e != nil {
		return out, e
	}
	if e = check(ctx); e != nil {
		return out, e
	}
	recordName, providerName := sourceApplicationNames(p.Application)
	record, _ := json.Marshal(r)
	record = append(record, '\n')
	for _, file := range []struct {
		name string
		body []byte
	}{{providerName, body}, {recordName, record}} {
		target := filepath.Join(q.CoreRoot, "provisioning", file.name)
		if old, e := privatefile.Read(target, 64<<20); e == nil {
			if string(old) != string(file.body) {
				return out, sourceImportInvalid()
			}
		} else if !os.IsNotExist(e) {
			return out, e
		}
		if e = privatefile.Write(target, file.body); e != nil {
			return out, e
		}
	}
	// Existing published scopes were pinned, so writing this new scope cannot
	// overwrite any of their acknowledged files. A retry checks identical bytes.
	return SourceVisualPublishResult{State: "published", Scope: sourceApplicationScopes[p.Application], Originals: len(p.Originals), FullAccountPublished: false}, nil
}
