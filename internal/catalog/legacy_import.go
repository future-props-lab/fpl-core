package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type LegacyDecrypter interface{ Decrypt(string) (string, error) }

// LegacyImportSummary is safe for progress and review. It contains no account ID,
// catalog contents, credential plaintext or ciphertext, and claims no import.
type LegacyImportSummary struct {
	State                string                `json:"state"`
	Scope                string                `json:"scope"`
	Source               LegacySourceEvidence  `json:"source"`
	SnapshotSHA256       string                `json:"snapshot_sha256"`
	OwnerSHA256          string                `json:"owner_sha256"`
	SelectionSHA256      string                `json:"selection_sha256"`
	PlanSHA256           string                `json:"plan_sha256"`
	CatalogRevision      int64                 `json:"catalog_revision"`
	Suppliers            int                   `json:"supplier_count"`
	Providers            int                   `json:"provider_count"`
	Models               int                   `json:"model_count"`
	Credentials          int                   `json:"credential_count"`
	ActiveProviders      int                   `json:"active_provider_count"`
	ActiveModels         int                   `json:"active_model_count"`
	ActiveCredentials    int                   `json:"active_credential_count"`
	RetiredProviders     int                   `json:"retired_provider_count"`
	RetiredModels        int                   `json:"retired_model_count"`
	RetiredCredentials   int                   `json:"retired_credential_count"`
	RetiredDefaults      int                   `json:"retired_default_count"`
	RetiredArchiveSHA256 string                `json:"retired_archive_sha256,omitempty"`
	ExcludedSuppliers    int                   `json:"excluded_supplier_count"`
	ExcludedProviders    int                   `json:"excluded_provider_count"`
	ExcludedModels       int                   `json:"excluded_model_count"`
	Blockers             []LegacyImportBlocker `json:"blockers"`
}
type LegacyImportBlocker struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}
type legacyImportConfig struct {
	ID       string          `json:"id"`
	Revision int64           `json:"revision"`
	Value    json.RawMessage `json:"value"`
}
type legacyImportPayload struct {
	FormatVersion   int                  `json:"format_version"`
	State           string               `json:"state"`
	Owner           string               `json:"owner_user_id"`
	Source          LegacySourceEvidence `json:"source"`
	SnapshotSHA256  string               `json:"snapshot_sha256"`
	SelectionSHA256 string               `json:"selection_sha256"`
	Configs         []legacyImportConfig `json:"configs"`
	RetiredArchive  json.RawMessage      `json:"retired_catalog_archive,omitempty"`
	// Original known fields, including source ordering/revisions/timestamps, are
	// retained inside the catalog's extension storage rather than discarded.
}

// LegacyImportPlan contains only detached, immutable encoded output. It has no
// Store, queue or destination-root reference and cannot execute or persist tasks.
type LegacyImportPlan struct {
	summary  LegacyImportSummary
	document []byte
	payload  []byte
	archive  RetiredCatalogArchive
}

func (p *LegacyImportPlan) String() string               { return "private planned Models catalog import" }
func (p *LegacyImportPlan) GoString() string             { return p.String() }
func (p *LegacyImportPlan) MarshalJSON() ([]byte, error) { return json.Marshal(p.Summary()) }
func (p *LegacyImportPlan) Summary() LegacyImportSummary {
	if p == nil {
		return LegacyImportSummary{}
	}
	out := p.summary
	out.Blockers = slices.Clone(out.Blockers)
	return out
}

// Document returns the detached active projection without any credential material.
// Retired providers remain exclusively in the immutable archive. This review
// projection is not permission to publish an account or execute its models.
func (p *LegacyImportPlan) Document() (Document, error) {
	var out Document
	if p == nil || len(p.document) == 0 {
		return out, fmt.Errorf("目录迁入计划不可用")
	}
	err := json.Unmarshal(p.document, &out)
	return out, err
}

func legacyExtras(r legacyCatalogRow) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for key, value := range map[string]any{"owner_user_id": r.Owner, "sort_order": r.Order, "created_at": r.CreatedAt, "updated_at": r.UpdatedAt} {
		out[key], _ = json.Marshal(value)
	}
	return out
}

// PlanLegacyImport preserves the source account's identifiers and settings;
// it never calls Catalog.Save (whose new-provider rules differ from history).
// Only selected credentials are decrypted, re-encrypted and round-trip checked.
// Raw source keys/ciphertexts and errors from cipher implementations are not kept.
func PlanLegacyImport(ctx context.Context, snapshot SourceSnapshot, owner string, source LegacyDecrypter, target *secrets.Cipher) (*LegacyImportPlan, error) {
	if !legacyDigest(snapshot.digest) || !slices.Contains(snapshot.accounts, owner) || snapshot.validate() != nil {
		return nil, legacyInvalid()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc := Document{Providers: []Provider{}, Suppliers: []Supplier{}, Defaults: map[string]string{}, extra: map[string]json.RawMessage{}}
	summary := LegacyImportSummary{State: "planned", Scope: "models-catalog-and-retired-archive", Source: snapshot.source, SnapshotSHA256: snapshot.digest, OwnerSHA256: legacyHash([]byte(owner)), Blockers: []LegacyImportBlocker{}}
	selection, _ := jsonio.Bytes(struct {
		Version         int
		Snapshot, Owner string
	}{2, snapshot.digest, owner})
	summary.SelectionSHA256 = legacyHash(selection)
	blockers := map[string]int{"account_full_import_gate_required": 1}
	if !snapshot.readerVerified {
		blockers["source_reader_attestation_required"] = 1
	}
	var revision, defaultsRevision int64
	for _, state := range snapshot.states {
		if state.Owner == owner {
			revision = state.Revision
			doc.extra["source_catalog_state"], _ = json.Marshal(state)
		}
	}
	for _, defaults := range snapshot.defaults {
		if defaults.Owner == owner {
			defaultsRevision = defaults.Revision
			for key, value := range defaults.Models {
				doc.Defaults[key] = value
			}
			doc.extra["source_account_defaults"], _ = json.Marshal(defaults)
		}
	}
	suppliers := slices.Clone(snapshot.suppliers)
	sort.SliceStable(suppliers, func(i, j int) bool {
		a, b := suppliers[i], suppliers[j]
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID < b.ID
	})
	for _, row := range suppliers {
		if row.Owner != owner {
			summary.ExcludedSuppliers++
			continue
		}
		managed := []string{}
		if row.Origin == "role_template" {
			managed = []string{"name"}
		}
		doc.Suppliers = append(doc.Suppliers, Supplier{ID: row.ID, Name: row.Name, Origin: row.Origin, TemplateKey: row.Template, ManagedFields: managed, extra: legacyExtras(row.legacyCatalogRow)})
	}
	providers := slices.Clone(snapshot.providers)
	sort.SliceStable(providers, func(i, j int) bool {
		a, b := providers[i], providers[j]
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Name < b.Name
	})
	entries := slices.Clone(snapshot.entries)
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Slug < b.Slug
	})
	grouped := map[string][]legacyEntry{}
	for _, row := range entries {
		if row.Owner != owner {
			summary.ExcludedModels++
			continue
		}
		grouped[row.ProviderID] = append(grouped[row.ProviderID], row)
	}
	archive, retiredModels, err := planRetiredCatalogArchive(ctx, snapshot, owner, suppliers, providers, grouped, source, target)
	if err != nil {
		return nil, err
	}
	a := archive.Summary()
	summary.RetiredProviders, summary.RetiredModels, summary.RetiredCredentials, summary.RetiredDefaults = a.Providers, a.Models, a.Credentials, a.Defaults
	summary.RetiredArchiveSHA256 = a.SHA256
	summary.Credentials = a.Credentials
	if a.Providers > 0 {
		blockers["retired_archive_publication_required"] = a.Providers
		// Match retire_providers: remove only retired model references from the
		// active default map. Original maps/revisions stay frozen in the archive.
		for purpose, id := range doc.Defaults {
			if retiredModels[id] {
				delete(doc.Defaults, purpose)
			}
		}
	}
	configs := map[string]legacyImportConfig{}
	connections := []Connection{}
	selections := map[string]Selection{}
	for _, row := range providers {
		if row.Owner != owner {
			summary.ExcludedProviders++
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if retiredCatalogKind(row.Kind) {
			continue
		}
		if row.Kind == "autodl_video" || row.Kind == "zealman_video" {
			blockers["video_provider_driver_migration_required"]++
			if len(grouped[row.ID]) > 0 {
				blockers["video_model_driver_migration_required"] += len(grouped[row.ID])
			}
		}
		managed := []string{}
		if row.Origin == "role_template" {
			managed = []string{"name", "kind", "base_url", "api_key", "supplier_id"}
		}
		provider := Provider{ID: row.ID, Name: row.Name, Kind: row.Kind, BaseURL: row.BaseURL, Enabled: row.Enabled, SupplierID: row.SupplierID, Models: []Model{}, Origin: row.Origin, TemplateKey: row.Template, ManagedFields: managed, extra: legacyExtras(row.legacyCatalogRow)}
		ref := credentialReference(row.ID)
		connection := Connection{ID: row.ID, Name: row.Name, Kind: row.Kind, BaseURL: row.BaseURL, CredentialRef: ref, Enabled: row.Enabled, Models: []connectionModel{}}
		if strings.HasPrefix(row.Kind, "local_") {
			blockers["native_runtime_attestation_required"]++
			connection.CredentialRef = ""
			if row.BaseURL != "" {
				blockers["provider_endpoint_review_required"]++
			}
			if row.Ciphertext != "" {
				blockers["local_credential_review_required"]++
			}
		} else if normalized, err := NormalizeURL(row.BaseURL); err != nil || normalized != row.BaseURL {
			blockers["provider_endpoint_review_required"]++
		}
		if _, supported := capabilities[row.Kind]; !supported {
			blockers["provider_protocol_unsupported"]++
		}
		if strings.TrimSpace(row.Name) == "" {
			blockers["provider_descriptor_review_required"]++
		}
		if len(grouped[row.ID]) > 500 {
			blockers["provider_model_limit_review_required"]++
		}
		if row.Ciphertext != "" {
			if source == nil || target == nil {
				return nil, fmt.Errorf("迁入凭据的源解密器或目标账号密钥不可用")
			}
			encoded, err := legacyReencrypt(source, target, row.Ciphertext)
			if err != nil {
				return nil, err
			}
			data, _ := json.Marshal(encoded)
			configs["credential:"+ref] = legacyImportConfig{ID: "credential:" + ref, Revision: revision, Value: data}
			summary.Credentials++
			summary.ActiveCredentials++
		}
		for _, entry := range grouped[row.ID] {
			summary.ActiveModels++
			if strings.TrimSpace(entry.Slug) == "" {
				blockers["model_descriptor_review_required"]++
			}
			for _, capability := range entry.Capabilities {
				if !slices.Contains(capabilities[row.Kind], capability) {
					blockers["model_capability_review_required"]++
				}
			}
			for _, category := range entry.Categories {
				if !slices.ContainsFunc(categories, func(c Category) bool { return c.ID == category }) {
					blockers["model_category_review_required"]++
				}
			}
			managed := []string{}
			if entry.Origin == "role_template" {
				managed = []string{"slug", "label", "description", "capabilities", "categories"}
			}
			model := Model{ID: entry.ID, ProviderID: entry.ProviderID, Slug: entry.Slug, Label: entry.Label, Description: entry.Description, Capabilities: slices.Clone(entry.Capabilities), Categories: slices.Clone(entry.Categories), Enabled: entry.Enabled, Origin: entry.Origin, ManagedFields: managed, TemplateKey: entry.Template, extra: legacyExtras(entry.legacyCatalogRow)}
			// Readiness is computed by runtime providers, never inferred from an
			// installation snapshot. Keep raw empty categories rather than silently
			// replacing stored source values with present-day catalog defaults.
			provider.Models = append(provider.Models, model)
			connection.Models = append(connection.Models, connectionModel{ID: entry.Slug, Label: entry.Label, Capabilities: slices.Clone(entry.Capabilities), Enabled: entry.Enabled})
			for purpose, id := range doc.Defaults {
				if id == entry.ID {
					kind := "model"
					if strings.HasPrefix(row.Kind, "local_") {
						kind = "local"
					}
					selections[purpose] = Selection{Kind: kind, ConnectionID: row.ID, Model: entry.Slug}
					if !row.Enabled || !entry.Enabled || !slices.Contains(entry.Capabilities, purpose) {
						blockers["historical_default_unavailable"]++
					}
				}
			}
		}
		doc.Providers = append(doc.Providers, provider)
		connections = append(connections, connection)
	}
	summary.CatalogRevision = revision
	summary.Suppliers = len(doc.Suppliers)
	summary.ActiveProviders = len(doc.Providers)
	summary.Providers = summary.ActiveProviders + summary.RetiredProviders
	summary.Models = len(entries) - summary.ExcludedModels
	document, err := jsonio.Bytes(doc)
	if err != nil {
		return nil, fmt.Errorf("目录迁入投影编码失败")
	}
	configs["catalog"] = legacyImportConfig{ID: "catalog", Revision: revision, Value: document}
	for key, value := range map[string]any{"connections": connections, "defaults": selections} {
		raw, err := jsonio.Bytes(value)
		if err != nil {
			return nil, fmt.Errorf("目录迁入投影编码失败")
		}
		r := revision
		if key == "defaults" {
			r = defaultsRevision
		}
		configs[key] = legacyImportConfig{ID: key, Revision: r, Value: raw}
	}
	keys := make([]string, 0, len(configs))
	for key := range configs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	payload := legacyImportPayload{FormatVersion: 2, State: "planned", Owner: owner, Source: snapshot.source, SnapshotSHA256: snapshot.digest, SelectionSHA256: summary.SelectionSHA256, Configs: []legacyImportConfig{}, RetiredArchive: archive.payload}
	for _, key := range keys {
		payload.Configs = append(payload.Configs, configs[key])
	}
	encoded, err := jsonio.Bytes(payload)
	if err != nil {
		return nil, fmt.Errorf("目录迁入计划编码失败")
	}
	summary.PlanSHA256 = legacyHash(encoded)
	keys = keys[:0]
	for code := range blockers {
		keys = append(keys, code)
	}
	sort.Strings(keys)
	for _, code := range keys {
		summary.Blockers = append(summary.Blockers, LegacyImportBlocker{Code: code, Count: blockers[code]})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &LegacyImportPlan{summary: summary, document: document, payload: encoded, archive: archive}, nil
}

func legacyReencrypt(source LegacyDecrypter, target *secrets.Cipher, ciphertext string) (encoded string, err error) {
	// A zero-value/typed-nil cipher is invalid input, not permission to panic or
	// leak a decryptor's raw error. Target encryption always uses the real Core
	// Fernet implementation; an arbitrary identity encryptor cannot be injected.
	defer func() {
		if recover() != nil {
			encoded = ""
			err = fmt.Errorf("目录迁入加密组件无效；未保存计划")
		}
	}()
	plain, e := source.Decrypt(ciphertext)
	if e != nil || !utf8.ValidString(plain) || len(plain) > 65536 {
		return "", fmt.Errorf("来源目录凭据无法核对；未保存计划")
	}
	encoded, e = target.Encrypt(plain)
	if e != nil || encoded == "" {
		return "", fmt.Errorf("目标账号凭据重加密失败；未保存计划")
	}
	verified, e := target.Decrypt(encoded)
	if e != nil || verified != plain {
		return "", fmt.Errorf("目标账号凭据核验失败；未保存计划")
	}
	return encoded, nil
}
