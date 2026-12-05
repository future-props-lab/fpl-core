package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// SourceCatalogImporter is an explicit offline staging writer. A successful
// receipt proves component data only; it never releases the account import
// barrier, installs a runtime, submits work or activates an identity.
type SourceCatalogImporter struct {
	Store        *taskstore.Store
	Cipher       *secrets.Cipher
	CheckStaging func(context.Context, taskstore.SourceCatalogBinding) error
}
type SourceCatalogReceipt struct {
	State            string                         `json:"state"`
	Storage          taskstore.SourceConfigsReceipt `json:"storage"`
	Suppliers        int                            `json:"supplier_count"`
	Providers        int                            `json:"provider_count"`
	Models           int                            `json:"model_count"`
	Credentials      int                            `json:"credential_count"`
	RetiredProviders int                            `json:"retired_provider_count"`
}

func sourceCatalogApplyError() error {
	return fmt.Errorf("来源模型目录或目标账号迁入核验失败；未激活账号")
}

func sourceCatalogBinding(snapshot SourceSnapshot, owner, target string, credentials *sourceimport.Credentials, cipher *secrets.Cipher) (taskstore.SourceCatalogBinding, error) {
	if !snapshot.readerVerified || snapshot.validate() != nil || !legacyDigest(snapshot.digest) || !slices.Contains(snapshot.accounts, owner) || credentials == nil {
		return taskstore.SourceCatalogBinding{}, sourceCatalogApplyError()
	}
	f := credentials.Fingerprint()
	s := snapshot.source
	if f.SourceRevision != s.SourceRevision || f.ManifestSHA256 != s.ManifestSHA256 || !legacyDigest(f.ConfigSHA256) {
		return taskstore.SourceCatalogBinding{}, sourceCatalogApplyError()
	}
	domain, err := cipher.SourceImportDomain()
	if err != nil {
		return taskstore.SourceCatalogBinding{}, sourceCatalogApplyError()
	}
	selected, _ := jsonio.Bytes(struct {
		Version         int
		Snapshot, Owner string
	}{2, snapshot.digest, owner})
	b := taskstore.SourceCatalogBinding{SourceOwner: owner, TargetAccount: target, SourceRevision: s.SourceRevision, ManifestSHA256: s.ManifestSHA256, ModelsSHA256: s.DatabaseSHA256, IdentitySHA256: s.IdentitySHA256, SnapshotSHA256: snapshot.digest, SelectionSHA256: legacyHash(selected), CredentialsSHA256: f.ConfigSHA256, TargetKeyDomain: domain}
	_, err = b.Fingerprint()
	return b, err
}
func sourceCatalogStorage(plan *LegacyImportPlan, b taskstore.SourceCatalogBinding) (taskstore.SourceCatalogConfigs, error) {
	if plan == nil || legacyHash(plan.payload) != plan.summary.PlanSHA256 {
		return taskstore.SourceCatalogConfigs{}, sourceCatalogApplyError()
	}
	var payload legacyImportPayload
	if json.Unmarshal(plan.payload, &payload) != nil || payload.Owner != b.SourceOwner || payload.Source.ManifestSHA256 != b.ManifestSHA256 || payload.SnapshotSHA256 != b.SnapshotSHA256 || payload.SelectionSHA256 != b.SelectionSHA256 {
		return taskstore.SourceCatalogConfigs{}, sourceCatalogApplyError()
	}
	rows := make([]taskstore.SourceCatalogConfig, 0, len(payload.Configs))
	for _, r := range payload.Configs {
		rows = append(rows, taskstore.SourceCatalogConfig{ID: r.ID, Revision: r.Revision, Value: slices.Clone(r.Value)})
	}
	return taskstore.SourceCatalogConfigs{Binding: b, PlanSHA256: plan.summary.PlanSHA256, Rows: rows, RetiredArchive: slices.Clone(payload.RetiredArchive)}, nil
}
func verifySourceCatalogStorage(in taskstore.SourceCatalogConfigs, snapshot SourceSnapshot, b taskstore.SourceCatalogBinding, cipher *secrets.Cipher) error {
	if in.Binding != b {
		return sourceCatalogApplyError()
	}
	configs := make([]legacyImportConfig, 0, len(in.Rows))
	for _, r := range in.Rows {
		configs = append(configs, legacyImportConfig{ID: r.ID, Revision: r.Revision, Value: r.Value})
		if len(r.ID) > 11 && r.ID[:11] == "credential:" {
			var encoded string
			if json.Unmarshal(r.Value, &encoded) != nil {
				return sourceCatalogApplyError()
			}
			if _, err := cipher.Decrypt(encoded); err != nil {
				return sourceCatalogApplyError()
			}
		}
	}
	p := legacyImportPayload{FormatVersion: 2, State: "planned", Owner: b.SourceOwner, Source: snapshot.source, SnapshotSHA256: b.SnapshotSHA256, SelectionSHA256: b.SelectionSHA256, Configs: configs, RetiredArchive: in.RetiredArchive}
	raw, err := jsonio.Bytes(p)
	if err != nil || legacyHash(raw) != in.PlanSHA256 {
		return sourceCatalogApplyError()
	}
	if len(in.RetiredArchive) > 0 {
		var archive retiredArchivePayload
		if json.Unmarshal(in.RetiredArchive, &archive) != nil || archive.Owner != b.SourceOwner || archive.Source != snapshot.source || archive.SnapshotSHA256 != b.SnapshotSHA256 || archive.Policy != retiredCatalogPolicy || archive.State != "planned-readonly" {
			return sourceCatalogApplyError()
		}
		for _, p := range archive.Providers {
			if p.Credential != nil {
				if _, err = cipher.Decrypt(p.Credential.Ciphertext); err != nil {
					return sourceCatalogApplyError()
				}
			}
		}
	}
	return nil
}
func sourceCatalogReceipt(snapshot SourceSnapshot, owner string, storage taskstore.SourceConfigsReceipt) SourceCatalogReceipt {
	r := SourceCatalogReceipt{State: "staged", Storage: storage}
	for _, v := range snapshot.suppliers {
		if v.Owner == owner {
			r.Suppliers++
		}
	}
	for _, v := range snapshot.providers {
		if v.Owner == owner {
			r.Providers++
			if v.Ciphertext != "" {
				r.Credentials++
			}
			if retiredCatalogKind(v.Kind) {
				r.RetiredProviders++
			}
		}
	}
	for _, v := range snapshot.entries {
		if v.Owner == owner {
			r.Models++
		}
	}
	if storage.State != "committed" {
		r.State = "unconfirmed"
	}
	return r
}

// Import always needs a genuine verified Source snapshot. Before planning any
// new randomized ciphertext it looks up the exact source/owner/target-key bound
// private intent. Pending retries use those same encrypted bytes across restart.
func (m SourceCatalogImporter) Import(ctx context.Context, snapshot SourceSnapshot, owner, target string, credentials *sourceimport.Credentials) (SourceCatalogReceipt, error) {
	if m.Store == nil || m.Cipher == nil || m.CheckStaging == nil {
		return SourceCatalogReceipt{}, sourceCatalogApplyError()
	}
	b, err := sourceCatalogBinding(snapshot, owner, target, credentials, m.Cipher)
	if err != nil {
		return SourceCatalogReceipt{}, err
	}
	if err = m.CheckStaging(ctx, b); err != nil {
		return SourceCatalogReceipt{}, err
	}
	prior, err := m.Store.SourceCatalogImport(ctx, b)
	if err != nil {
		return SourceCatalogReceipt{}, err
	}
	var input taskstore.SourceCatalogConfigs
	if prior != nil {
		input = prior.Planned()
	} else {
		plan, err := PlanLegacyImport(ctx, snapshot, owner, credentials, m.Cipher)
		if err != nil {
			return SourceCatalogReceipt{}, err
		}
		input, err = sourceCatalogStorage(plan, b)
		if err != nil {
			return SourceCatalogReceipt{}, err
		}
	}
	if err = verifySourceCatalogStorage(input, snapshot, b, m.Cipher); err != nil {
		return SourceCatalogReceipt{}, err
	}
	if err = m.CheckStaging(ctx, b); err != nil {
		return SourceCatalogReceipt{}, err
	}
	if prior != nil && prior.Receipt.State == "committed" {
		receipt := sourceCatalogReceipt(snapshot, owner, prior.Receipt)
		return receipt, m.CheckStaging(ctx, b)
	}
	stored, err := m.Store.ImportConfigsOnce(ctx, input)
	receipt := sourceCatalogReceipt(snapshot, owner, stored)
	if err != nil {
		return receipt, err
	}
	return receipt, m.CheckStaging(ctx, b)
}
