package tenants

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/internal/identity"
	integrationstorage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/sourceoriginals"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type SourceVisualPublishRequest struct {
	CoreRoot                string                              `json:"core_root"`
	ProviderPublication     sourcebusiness.FileEvidence         `json:"provider_publication"`
	CustodyRoot             string                              `json:"custody_root"`
	MaximumOriginalBytes    int64                               `json:"maximum_original_bytes"`
	SettingsArchiveRoot     string                              `json:"settings_archive_root"`
	MaintenanceKeyDirectory string                              `json:"maintenance_key_directory"`
	SettingsSource          sourceimport.CredentialsFingerprint `json:"settings_source"`
}
type SourceVisualPublishResult struct {
	State                string `json:"state"`
	Scope                string `json:"scope"`
	Originals            int    `json:"originals"`
	FullAccountPublished bool   `json:"full_account_published"`
}
type visualHistoryReceipt struct {
	OK        bool                                         `json:"ok"`
	Activated bool                                         `json:"activated"`
	State     string                                       `json:"state"`
	Phase     string                                       `json:"phase,omitempty"`
	Archives  map[string]sourcebusiness.TreeArchiveReceipt `json:"archives"`
}
type visualDesktopProof struct {
	Schema                                              int `json:"schema_version"`
	Instance, IdentitySHA, AccountID, CoreOrigin, State string
	Applications                                        map[string]identity.LocalDesktopApplication
}

func visualHash(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }

// PublishSourceVisualFile pins an explicit private maintenance request for the
// full stopped operation. It never infers a target from desktop defaults.
func PublishSourceVisualFile(ctx context.Context, request string) (SourceVisualPublishResult, error) {
	var result SourceVisualPublishResult
	pin, raw, err := visualFilePin(request, 64<<10)
	if err != nil {
		return result, err
	}
	defer pin.file.Close()
	var q SourceVisualPublishRequest
	if metadataVisualDecode(raw, &q) != nil {
		return result, sourceImportInvalid()
	}
	ownerRaw, err := privatefile.Read(filepath.Join(q.CoreRoot, "owner.json"), 4096)
	if err != nil {
		return result, sourceImportInvalid()
	}
	var owner sourceProfileOwner
	if metadataVisualDecode(ownerRaw, &owner) != nil || owner.Service != "fpl-core" || owner.Runtime != "go" {
		return result, sourceImportInvalid()
	}
	return PublishSourceVisual(ctx, owner.Instance, q, func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		now, err := privatefile.Read(request, 64<<10)
		info, e := os.Lstat(request)
		if err != nil || e != nil || !os.SameFile(info, pin.info) || visualHash(now) != visualHash(raw) {
			return sourceImportInvalid()
		}
		return nil
	})
}
func verifyVisualHistory(ctx context.Context, root, manifest string) (string, error) {
	raw, err := privatefile.Read(filepath.Join(root, "source-history/receipt.json"), 64<<10)
	if err != nil {
		return "", sourceImportInvalid()
	}
	ownerRaw, err := privatefile.Read(filepath.Join(root, "owner.json"), 4096)
	if err != nil {
		return "", sourceImportInvalid()
	}
	identitySHA, err := SourceAuthorizationDigest(root)
	if err != nil {
		return "", err
	}
	originRaw, err := privatefile.Read(filepath.Join(root, "source-history/origin.json"), 16<<10)
	var origin struct {
		Version                                                         int
		RootOwnerSHA256, IdentitySHA256, ManifestSHA256, SourceRevision string
	}
	if err != nil || metadataVisualDecode(originRaw, &origin) != nil || origin.Version != 1 || origin.RootOwnerSHA256 != visualHash(ownerRaw) || origin.IdentitySHA256 != identitySHA || origin.ManifestSHA256 != manifest || origin.SourceRevision != sourceimport.AssetsSourceRevision {
		return "", sourceImportInvalid()
	}
	var history visualHistoryReceipt
	if metadataVisualDecode(raw, &history) != nil || !history.OK || history.Activated || history.State != "history_preserved_only" || len(history.Archives) != 4 {
		return "", sourceImportInvalid()
	}
	for _, service := range []string{"models", "integrations", "amadeus", "rendering"} {
		r, ok := history.Archives[service]
		if !ok || r.Provider != "fpl-core-"+service+"-history" || r.ManifestSHA256 != manifest || r.SourceRevision != sourceimport.AssetsSourceRevision {
			return "", sourceImportInvalid()
		}
		actual, err := sourcebusiness.VerifyTree(ctx, filepath.Join(root, "source-history", service), r.PlanSHA256)
		if err != nil || actual != r {
			return "", sourceImportInvalid()
		}
	}
	return visualHash(raw), nil
}

// PublishSourceVisual performs the final stopped Core-owned checks for the
// user-requested Visual-first scope. It keeps the whole-account preparing gate
// and profile source intent, and publishes no assistant/integration/other-app
// readiness. No identity, replacement account, service, job or session is made.
func PublishSourceVisual(ctx context.Context, instance string, q SourceVisualPublishRequest, checkRequest func(context.Context) error) (result SourceVisualPublishResult, resultErr error) {
	if checkRequest == nil || instance == "" || q.MaximumOriginalBytes <= 0 || q.MaximumOriginalBytes > 64<<30 {
		return result, sourceImportInvalid()
	}
	pin, raw, err := visualFilePin(q.ProviderPublication.Path, 64<<20)
	if err != nil {
		return result, err
	}
	defer pin.file.Close()
	if int64(len(raw)) != q.ProviderPublication.Bytes || visualHash(raw) != q.ProviderPublication.SHA256 {
		return result, sourceImportInvalid()
	}
	var provider publication.Provider
	if metadataVisualDecode(raw, &provider) != nil || provider.Version != 1 || provider.State != "verified_stopped" || provider.Application != visualApplication || provider.AccountID == "" || provider.Instance == "" || len(provider.Originals) == 0 {
		return result, sourceImportInvalid()
	}
	profile, err := OpenSourceImportProfile(ctx, q.CoreRoot, provider.AccountID, provider.Source.IdentitySHA256)
	if err != nil {
		return result, err
	}
	defer func() { resultErr = errors.Join(resultErr, profile.Close()) }()
	check := func(ctx context.Context) error {
		if err := checkRequest(ctx); err != nil {
			return err
		}
		if err := profile.CheckStaging(ctx); err != nil {
			return err
		}
		current, e := privatefile.Read(q.ProviderPublication.Path, 64<<20)
		if e != nil || visualHash(current) != q.ProviderPublication.SHA256 {
			return sourceImportInvalid()
		}
		return nil
	}
	if err = check(ctx); err != nil {
		return result, err
	}
	owner, err := privatefile.Read(filepath.Join(q.CoreRoot, "owner.json"), 4096)
	if err != nil {
		return result, err
	}
	var ownership sourceProfileOwner
	if metadataVisualDecode(owner, &ownership) != nil || ownership.Instance != instance {
		return result, sourceImportInvalid()
	}
	accounts, err := identity.Open(ctx, filepath.Join(q.CoreRoot, "identity"))
	if err != nil {
		return result, err
	}
	defer accounts.Close()
	imports, err := accounts.SourceImportDigests(ctx)
	if err != nil || len(imports) != 1 || imports[0] != provider.Source.IdentitySHA256 {
		return result, sourceImportInvalid()
	}
	account, err := accounts.Account(ctx, provider.AccountID)
	if err != nil || !account.Active || account.Legacy || account.MustChangePassword {
		return result, sourceImportInvalid()
	}
	rawDesktop, err := privatefile.Read(filepath.Join(q.CoreRoot, "local-desktop.json"), 64<<10)
	if err != nil {
		return result, err
	}
	var desktop visualDesktopProof
	if metadataVisualDecode(rawDesktop, &desktop) != nil || desktop.Schema != 1 || desktop.State != "ready" || desktop.Instance != instance || desktop.IdentitySHA != provider.Source.IdentitySHA256 || desktop.AccountID != provider.AccountID || desktop.CoreOrigin != provider.CoreOrigin {
		return result, sourceImportInvalid()
	}
	local, ok := desktop.Applications[visualApplication]
	if !ok || local.AccountID != provider.AccountID || local.CoreOrigin != provider.CoreOrigin || local.Application.Origin != provider.ApplicationOrigin {
		return result, sourceImportInvalid()
	}
	if _, err = accounts.Client(ctx, visualApplication, local.ClientToken); err != nil {
		return result, err
	}
	binding, err := accounts.VerifyInstallation(ctx, protocol.InstallationProof{ApplicationID: visualApplication, AccountID: provider.AccountID, ApplicationOrigin: provider.ApplicationOrigin, BridgeToken: local.Bridge.Token})
	if err != nil || binding.BridgeID != local.Bridge.ID {
		return result, sourceImportInvalid()
	}
	record := visualActivationRecord{Version: 1, Kind: "source-visual", State: "published", Instance: instance, AccountID: provider.AccountID, IdentitySHA256: provider.Source.IdentitySHA256, ManifestSHA256: provider.Source.ManifestSHA256, CoreOrigin: provider.CoreOrigin, ApplicationOrigin: provider.ApplicationOrigin, ProviderInstance: provider.Instance, ProviderSHA256: q.ProviderPublication.SHA256, CustodyRoot: q.CustodyRoot, MaximumOriginalBytes: q.MaximumOriginalBytes}
	record.HistorySHA256, err = verifyVisualHistory(ctx, q.CoreRoot, provider.Source.ManifestSHA256)
	if err != nil {
		return result, err
	}
	err = profile.WithStores(ctx, func(store *taskstore.Store, cipher *secrets.Cipher, integrations *integrationstorage.Store) error {
		proof, err := store.VerifyInitialSourcePublication(ctx, provider.AccountID, provider.Source.IdentitySHA256, provider.Source.ManifestSHA256)
		if err != nil {
			return err
		}
		domain, err := cipher.SourceImportDomain()
		if err != nil || domain != proof.TargetKeyDomain {
			return sourceImportInvalid()
		}
		c := catalog.Catalog{Store: store, Cipher: cipher}
		if _, _, err = c.Saved(ctx); err != nil {
			return err
		}
		for _, reference := range proof.CredentialReferences {
			if _, err = c.Secret(ctx, reference); err != nil {
				return err
			}
		}
		tasks, err := store.Tasks(ctx, true)
		if err != nil || len(tasks) != 0 {
			return sourceImportInvalid()
		}
		if err = integrations.RequireEmpty(ctx); err != nil {
			return err
		}
		maintenance, err := secrets.Load(q.MaintenanceKeyDirectory)
		if err != nil {
			return err
		}
		maintenanceDomain, err := maintenance.SourceImportDomain()
		if err != nil || maintenanceDomain == domain {
			return sourceImportInvalid()
		}
		if q.SettingsSource.ManifestSHA256 != provider.Source.ManifestSHA256 || q.SettingsSource.SourceRevision != provider.Source.Revision || q.SettingsSource.ConfigSHA256 != proof.ConfigSourceSHA256 {
			return sourceImportInvalid()
		}
		archive := sourceimport.SettingsArchive{Root: q.SettingsArchiveRoot, MaintenanceCipher: maintenance, CheckMaintenance: func(ctx context.Context, s sourceimport.SettingsArchiveScope) error {
			if s.Source != q.SettingsSource || s.MaintenanceDomain != maintenanceDomain {
				return sourceImportInvalid()
			}
			return check(ctx)
		}}
		if err = archive.VerifyExisting(ctx, q.SettingsSource, proof.SettingsArchiveSHA256); err != nil {
			return err
		}
		record.CatalogSHA256, record.SettingsSHA256, record.TargetKeyDomain = proof.CatalogSHA256, proof.SettingsSHA256, domain
		return nil
	})
	if err != nil {
		return result, err
	}
	runtime, err := sourceoriginals.OpenRuntime(ctx, q.CustodyRoot, provider, q.MaximumOriginalBytes, check)
	if err != nil {
		return result, err
	}
	if err = runtime.Close(); err != nil {
		return result, err
	}
	if err = check(ctx); err != nil {
		return result, err
	}
	// Root-owned copies bind the normal daemon to this exact completed provider
	// output. The publication record is written last; a crash cannot infer ready.
	for _, file := range []struct {
		name string
		raw  []byte
	}{{visualProviderName, raw}, {visualActivationName, nil}} {
		data := file.raw
		if data == nil {
			data, err = json.Marshal(record)
			if err != nil {
				return result, err
			}
			data = append(data, '\n')
		}
		path := filepath.Join(q.CoreRoot, "provisioning", file.name)
		if old, e := privatefile.Read(path, 64<<20); e == nil {
			if strings.TrimSpace(string(old)) != strings.TrimSpace(string(data)) {
				return result, sourceImportInvalid()
			}
		} else if !os.IsNotExist(e) {
			return result, e
		}
		if err = privatefile.Write(path, data); err != nil {
			return result, err
		}
	}
	if err = check(ctx); err != nil {
		return result, err
	}
	return SourceVisualPublishResult{State: "published", Scope: "visual", Originals: len(provider.Originals), FullAccountPublished: false}, nil
}
