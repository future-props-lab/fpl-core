package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// This policy records the already-authorized pre-Go Core retirement contract:
// python/dsh_core_worker/retired_providers.py and docs/decisions.md (2026-11-24).
// The frozen monolith still contains these kinds. Its rows/ledger stay unchanged;
// retirement governs the runnable projection, not whether history is preserved.
const retiredCatalogPolicy = "core-senseaudio-retirement-2026-11-24-v1"

func retiredCatalogKind(kind string) bool {
	switch kind {
	case "senseaudio_image", "senseaudio_video", "senseaudio_asr", "senseaudio_asr_pro", "senseaudio_realtime", "senseaudio_music", "senseaudio_sfx":
		return true
	default:
		return false
	}
}

type RetiredCatalogArchiveSummary struct {
	State       string `json:"state"`
	Policy      string `json:"policy"`
	SHA256      string `json:"sha256"`
	Providers   int    `json:"provider_count"`
	Models      int    `json:"model_count"`
	Credentials int    `json:"credential_count"`
	Defaults    int    `json:"retired_default_count"`
}

// RetiredCatalogArchive is an immutable, private historical proposal. It has no
// execution/config-store handle or editing/export method. Only the enclosing
// Plan.WritePrivate can freeze its target-encrypted bytes with the active plan.
type RetiredCatalogArchive struct {
	summary RetiredCatalogArchiveSummary
	payload []byte
}

func (RetiredCatalogArchive) Format(s fmt.State, _ rune) {
	io.WriteString(s, "private retired catalog archive")
}
func (RetiredCatalogArchive) String() string                          { return "private retired catalog archive" }
func (RetiredCatalogArchive) GoString() string                        { return "private retired catalog archive" }
func (a RetiredCatalogArchive) MarshalJSON() ([]byte, error)          { return json.Marshal(a.Summary()) }
func (a RetiredCatalogArchive) Summary() RetiredCatalogArchiveSummary { return a.summary }
func (p *LegacyImportPlan) RetiredArchive() RetiredCatalogArchive {
	if p == nil {
		return RetiredCatalogArchive{}
	}
	return p.archive
}

// Source credentials are intentionally replaced, not mislabeled as empty or
// retained under an executable credential:* reference. Metadata keeps every
// original non-secret provider column; SourceCredentialPresent records absence.
type retiredArchiveProvider struct {
	legacyCatalogRow
	Name                    string                    `json:"name"`
	SupplierID              *string                   `json:"supplier_id"`
	Kind                    string                    `json:"kind"`
	BaseURL                 string                    `json:"base_url"`
	Enabled                 bool                      `json:"enabled"`
	SourceCredentialPresent bool                      `json:"source_credential_present"`
	Credential              *retiredArchiveCredential `json:"account_credential,omitempty"`
	Models                  []legacyEntry             `json:"models"`
}
type retiredArchiveCredential struct {
	Encryption string `json:"encryption"`
	Ciphertext string `json:"ciphertext"`
}
type retiredArchivePayload struct {
	FormatVersion   int                      `json:"format_version"`
	State           string                   `json:"state"`
	Policy          string                   `json:"policy"`
	Owner           string                   `json:"owner_user_id"`
	Source          LegacySourceEvidence     `json:"source"`
	SnapshotSHA256  string                   `json:"snapshot_sha256"`
	Suppliers       []legacySupplier         `json:"model_suppliers"`
	Providers       []retiredArchiveProvider `json:"model_providers"`
	CatalogStates   []legacyCatalogState     `json:"model_catalog_state"`
	DefaultRows     []legacyDefaults         `json:"source_account_defaults"`
	RetiredDefaults map[string]string        `json:"retired_default_model_ids"`
}

func planRetiredCatalogArchive(ctx context.Context, snapshot SourceSnapshot, owner string, suppliers []legacySupplier, providers []legacyProvider, grouped map[string][]legacyEntry, source LegacyDecrypter, target *secrets.Cipher) (RetiredCatalogArchive, map[string]bool, error) {
	a := retiredArchivePayload{FormatVersion: 1, State: "planned-readonly", Policy: retiredCatalogPolicy, Owner: owner, Source: snapshot.source, SnapshotSHA256: snapshot.digest, Suppliers: []legacySupplier{}, Providers: []retiredArchiveProvider{}, CatalogStates: []legacyCatalogState{}, DefaultRows: []legacyDefaults{}, RetiredDefaults: map[string]string{}}
	summary := RetiredCatalogArchiveSummary{State: "planned-readonly", Policy: retiredCatalogPolicy}
	modelIDs := map[string]bool{}
	supplierIDs := map[string]bool{}
	for _, p := range providers {
		if p.Owner != owner || !retiredCatalogKind(p.Kind) {
			continue
		}
		if ctx.Err() != nil {
			return RetiredCatalogArchive{}, nil, ctx.Err()
		}
		out := retiredArchiveProvider{legacyCatalogRow: p.legacyCatalogRow, Name: p.Name, SupplierID: p.SupplierID, Kind: p.Kind, BaseURL: p.BaseURL, Enabled: p.Enabled, SourceCredentialPresent: p.Ciphertext != "", Models: slices.Clone(grouped[p.ID])}
		if p.SupplierID != nil {
			supplierIDs[*p.SupplierID] = true
		}
		if p.Ciphertext != "" {
			if source == nil || target == nil {
				return RetiredCatalogArchive{}, nil, fmt.Errorf("迁入凭据的源解密器或目标账号密钥不可用")
			}
			encoded, err := legacyReencrypt(source, target, p.Ciphertext)
			if err != nil {
				return RetiredCatalogArchive{}, nil, err
			}
			out.Credential = &retiredArchiveCredential{Encryption: "fpl-account-fernet-v1", Ciphertext: encoded}
			summary.Credentials++
		}
		for _, m := range out.Models {
			modelIDs[m.ID] = true
			summary.Models++
		}
		a.Providers = append(a.Providers, out)
		summary.Providers++
	}
	if summary.Providers == 0 {
		return RetiredCatalogArchive{}, modelIDs, nil
	}
	for _, s := range suppliers {
		if s.Owner == owner && supplierIDs[s.ID] {
			a.Suppliers = append(a.Suppliers, s)
		}
	}
	for _, s := range snapshot.states {
		if s.Owner == owner {
			a.CatalogStates = append(a.CatalogStates, s)
		}
	}
	for _, d := range snapshot.defaults {
		if d.Owner != owner {
			continue
		}
		a.DefaultRows = append(a.DefaultRows, d)
		for capability, id := range d.Models {
			if modelIDs[id] {
				a.RetiredDefaults[capability] = id
				summary.Defaults++
			}
		}
	}
	encoded, err := jsonio.Bytes(a)
	if err != nil {
		return RetiredCatalogArchive{}, nil, legacyInvalid()
	}
	summary.SHA256 = legacyHash(encoded)
	return RetiredCatalogArchive{summary: summary, payload: encoded}, modelIDs, nil
}
