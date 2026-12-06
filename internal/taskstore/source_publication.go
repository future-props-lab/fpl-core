package taskstore

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// SourcePublicationProof is a stopped first-publication check. Current configs
// remain normally editable after activation; source receipts stay immutable.
type SourcePublicationProof struct {
	CatalogSHA256, SettingsSHA256, TargetKeyDomain string
	SettingsArchiveSHA256, ConfigSourceSHA256      string
	Configs                                        int
	CredentialReferences                           []string
}

func (s *Store) VerifyInitialSourcePublication(ctx context.Context, owner, identitySHA, manifestSHA string) (SourcePublicationProof, error) {
	var proof SourcePublicationProof
	p, found, err := s.readSourceConfigIntent(ctx)
	if err != nil || !found {
		return proof, sourceConfigsInvalid()
	}
	b := SourceCatalogBinding(p.Binding)
	if b.SourceOwner != owner || b.TargetAccount != owner || b.IdentitySHA256 != identitySHA || b.ManifestSHA256 != manifestSHA {
		return proof, sourceConfigsInvalid()
	}
	committed, err := sourceConfigReceipt(ctx, s.db, p)
	if err != nil || !committed {
		return proof, sourceConfigsInvalid()
	}
	receipt := receiptSourceConfigs(p, "committed")
	raw, err := jsonio.Bytes(receipt)
	if err != nil {
		return proof, err
	}
	proof.CatalogSHA256 = sourceConfigHash(raw)
	proof.TargetKeyDomain = b.TargetKeyDomain
	proof.Configs = receipt.ConfigCount
	settings, err := s.Config(ctx, "settings", nil)
	if err != nil || settings.Revision != 0 {
		return proof, sourceConfigsInvalid()
	}
	stored, err := s.Config(ctx, sourceSettingsReceiptKey, nil)
	if err != nil || stored.Revision != 0 {
		return proof, sourceConfigsInvalid()
	}
	var old sourceSettingsRecord
	var values map[string]json.RawMessage
	if json.Unmarshal(stored.Value, &old) != nil || json.Unmarshal(settings.Value, &values) != nil || old.Version != 1 || old.Kind != "source-settings-import" || old.Binding != p.Binding || old.Receipt.State != "committed" {
		return proof, sourceConfigsInvalid()
	}
	expected, encoded, archive, err := sourceSettingsSnapshot(SourceSettingsInput{Binding: b, Values: values, ArchiveSHA256: old.Receipt.ArchiveSHA256})
	if err != nil {
		return proof, err
	}
	complete, err := sourceSettingsStored(ctx, s.db, expected, encoded, archive)
	if err != nil || !complete {
		return proof, sourceConfigsInvalid()
	}
	proof.SettingsSHA256 = sourceConfigHash(stored.Value)
	proof.SettingsArchiveSHA256 = old.Receipt.ArchiveSHA256
	proof.ConfigSourceSHA256 = b.CredentialsSHA256
	for _, row := range p.Rows {
		if strings.HasPrefix(row.ID, "credential:") {
			proof.CredentialReferences = append(proof.CredentialReferences, strings.TrimPrefix(row.ID, "credential:"))
		}
	}
	return proof, nil
}
