package catalog

import (
	"context"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type SourceSettingsImporter struct {
	Store          *taskstore.Store
	PersonalCipher *secrets.Cipher
	CheckStaging   func(context.Context, taskstore.SourceCatalogBinding) error
}
type SourceSettingsReceipt struct {
	State   string                          `json:"state"`
	Storage taskstore.SourceSettingsReceipt `json:"storage"`
}

// Import projects only the two explicit URL fields into the account. Machine
// enable flags, paths, deployment settings and source secrets remain exclusively
// in the separately verified maintenance archive, never in an account key domain.
func (m SourceSettingsImporter) Import(ctx context.Context, models SourceSnapshot, sourceOwner, targetAccount string, settings sourceimport.SettingsSnapshot, archive sourceimport.SettingsArchiveReceipt) (SourceSettingsReceipt, error) {
	if m.Store == nil || m.PersonalCipher == nil || m.CheckStaging == nil || !models.readerVerified || models.validate() != nil || !slices.Contains(models.accounts, sourceOwner) {
		return SourceSettingsReceipt{}, sourceCatalogApplyError()
	}
	f := settings.Fingerprint()
	s := models.source
	if f.ManifestSHA256 != s.ManifestSHA256 || f.SourceRevision != s.SourceRevision || f != archive.Source() {
		return SourceSettingsReceipt{}, sourceCatalogApplyError()
	}
	domain, err := m.PersonalCipher.SourceImportDomain()
	if err != nil || domain == archive.MaintenanceDomain() {
		return SourceSettingsReceipt{}, sourceCatalogApplyError()
	}
	selected, _ := jsonio.Bytes(struct {
		Version         int
		Snapshot, Owner string
	}{2, models.digest, sourceOwner})
	b := taskstore.SourceCatalogBinding{SourceOwner: sourceOwner, TargetAccount: targetAccount, SourceRevision: s.SourceRevision, ManifestSHA256: s.ManifestSHA256, ModelsSHA256: s.DatabaseSHA256, IdentitySHA256: s.IdentitySHA256, SnapshotSHA256: models.digest, SelectionSHA256: legacyHash(selected), CredentialsSHA256: f.ConfigSHA256, TargetKeyDomain: domain}
	if _, err = b.Fingerprint(); err != nil {
		return SourceSettingsReceipt{}, err
	}
	if err = m.CheckStaging(ctx, b); err != nil {
		return SourceSettingsReceipt{}, err
	}
	if err = archive.Verify(ctx); err != nil {
		return SourceSettingsReceipt{}, err
	}
	values, err := settings.PublicValues()
	if err != nil {
		return SourceSettingsReceipt{}, err
	}
	if err = m.CheckStaging(ctx, b); err != nil {
		return SourceSettingsReceipt{}, err
	}
	stored, err := m.Store.ImportSourceSettingsOnce(ctx, taskstore.SourceSettingsInput{Binding: b, Values: values, ArchiveSHA256: archive.Fingerprint()})
	out := SourceSettingsReceipt{State: "unconfirmed", Storage: stored}
	if err != nil {
		return out, err
	}
	out.State = "staged"
	if err = archive.Verify(ctx); err != nil {
		return out, err
	}
	return out, m.CheckStaging(ctx, b)
}
