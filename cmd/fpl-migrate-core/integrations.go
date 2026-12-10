package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	storage "github.com/future-props-lab/fpl-core/internal/integrations/storage"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
)

func runStageIntegrations(ctx context.Context, args []string, out io.Writer) int {
	report := struct {
		State, Phase string
		Activated    bool
		Component    storage.SourceAccountReceipt
	}{State: "unconfirmed", Phase: "request"}
	defer func() { json.NewEncoder(out).Encode(report) }()
	flags := flag.NewFlagSet("stage-integrations", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var path string
	flags.StringVar(&path, "request", "", "private approved account request")
	if flags.Parse(args) != nil || flags.NArg() != 0 || path == "" {
		return 1
	}
	q, held, e := readRequest(path)
	if e != nil {
		return 1
	}
	defer held.Close()
	if e = stageIntegrations(ctx, q, held.Check, &report.Phase, &report.Component); e != nil {
		return 1
	}
	report.State = "published_component"
	report.Phase = "complete"
	return 0
}

func stageIntegrations(ctx context.Context, r stageRequest, requestCheck func() error, phase *string, result *storage.SourceAccountReceipt) (resultErr error) {
	if e := validateRequest(r); e != nil {
		return e
	}
	if e := requestCheck(); e != nil {
		return e
	}
	*phase = "stopped-profile"
	profile, e := tenants.OpenSourceImportProfile(ctx, r.CoreRoot, r.TargetAccount, r.IdentitySourceSHA256)
	if e != nil {
		return e
	}
	defer func() { resultErr = errors.Join(resultErr, profile.Close()) }()
	*phase = "source-catalog"
	members, e := catalog.ReadLegacySnapshot(ctx, r.Catalog)
	if e != nil {
		return e
	}
	*phase = "source-membership"
	if e = members.VerifySourceMember(ctx, r.SourceOwner, r.Catalog.Manifest.SHA256, r.IdentitySourceSHA256); e != nil {
		return e
	}
	*phase = "source-credentials"
	credentials, e := sourceimport.ReadCredentials(ctx, r.Credentials)
	if e != nil {
		return e
	}
	defer credentials.Close()
	*phase = "approved-manifest"
	evidence := sourcebusiness.FileEvidence{Path: r.Catalog.Manifest.Path, Bytes: r.Catalog.Manifest.Bytes, SHA256: r.Catalog.Manifest.SHA256}
	data, e := sourcebusiness.ReadManifest(ctx, evidence)
	if e != nil {
		return e
	}
	entry, ok := data.Files[storage.SourceIntegrationsPath]
	if !ok {
		return errStage
	}
	business := sourcebusiness.Request{SnapshotRoot: r.Catalog.SnapshotRoot, Manifest: sourcebusiness.FileEvidence{Path: r.Catalog.Manifest.Path, Bytes: r.Catalog.Manifest.Bytes, SHA256: r.Catalog.Manifest.SHA256}, Database: sourcebusiness.FileEvidence{Path: filepath.Join(r.Catalog.SnapshotRoot, storage.SourceIntegrationsPath), Bytes: entry.Bytes, SHA256: entry.SHA256}, TempDir: r.Catalog.TempDir}
	*phase = "maintenance-key"
	key, e := openHeld(filepath.Join(r.MaintenanceKeyDirectory, "secret.key"), 128)
	if e != nil {
		return e
	}
	defer key.Close()
	maintenance, e := secrets.Load(r.MaintenanceKeyDirectory)
	if e != nil {
		return e
	}
	archiveParent, e := openHeldDirectory(r.SettingsArchiveRoot)
	if e != nil {
		return e
	}
	defer archiveParent.Close()
	archiveRoot := filepath.Join(r.SettingsArchiveRoot, "integrations")
	if e = os.Mkdir(archiveRoot, 0700); e != nil && !os.IsExist(e) {
		return e
	}
	check := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if requestCheck() != nil || key.Check() != nil || archiveParent.Check() != nil {
			return errStage
		}
		return profile.CheckStaging(ctx)
	}
	q := storage.SourceReadRequest{Business: business, SourceOwner: r.SourceOwner, TargetAccount: r.TargetAccount, IdentitySHA256: r.IdentitySourceSHA256}
	return profile.WithStores(ctx, func(_ *taskstore.Store, cipher *secrets.Cipher, store *storage.Store) error {
		domain, e := cipher.SourceImportDomain()
		if e != nil {
			return e
		}
		maintenanceDomain, e := maintenance.SourceImportDomain()
		if e != nil || domain == maintenanceDomain {
			return errStage
		}
		reader := storage.SourceAccountReader{Members: members, Credentials: credentials, TargetCipher: cipher, CheckStaging: func(ctx context.Context, b storage.SourceImportBinding) error {
			if b.SourceOwner != r.SourceOwner || b.TargetAccount != r.TargetAccount || b.ManifestSHA256 != r.Catalog.Manifest.SHA256 || b.IdentitySHA256 != r.IdentitySourceSHA256 || b.DatabaseSHA256 != entry.SHA256 || b.ConfigSHA256 != r.Credentials.Config.SHA256 || b.TargetKeyDomain != domain {
				return errStage
			}
			return check(ctx)
		}}
		archive := storage.SourceMaintenanceArchive{Root: archiveRoot, Cipher: maintenance, CheckMaintenance: func(ctx context.Context, s storage.SourceMaintenanceScope) error {
			if s.Source != (storage.SourceMaintenanceEvidence{SourceRevision: storage.SourceIntegrationsRevision, ManifestSHA256: r.Catalog.Manifest.SHA256, DatabaseSHA256: entry.SHA256, DatabaseBytes: entry.Bytes}) || s.KeyDomain != maintenanceDomain {
				return errStage
			}
			return check(ctx)
		}}
		*phase = "typed-maintenance-archive"
		receipt, e := archive.Write(ctx, reader, q)
		if e != nil {
			return e
		}
		initialized, e := store.SourceImportInitialized(ctx)
		if e != nil {
			return e
		}
		if !initialized {
			if e = store.InitializeSourceImport(ctx, check); e != nil {
				return e
			}
		}
		importer := storage.SourceAccountImporter{Store: store, Reader: reader, Archive: receipt}
		*phase = "original-files-and-account-rows"
		*result, e = importer.ImportWithSkillOriginals(ctx, q)
		if e != nil {
			return e
		}
		if result.State != "staged" {
			return errStage
		}
		*phase = "component-publication"
		if e = importer.PublishSourceImport(ctx, q); e != nil {
			return e
		}
		if _, e = sourcebusiness.ReadManifest(ctx, evidence); e != nil {
			return e
		}
		return check(ctx)
	})
}
