package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"
)

// LegacySourceEvidence is a declaration from the upstream frozen-snapshot reader.
// DecodeLegacySnapshot alone cannot attest bytes. ReadLegacySnapshot verifies
// the declared manifest and database bytes and attaches a private reader proof.
type LegacySourceEvidence struct {
	ManifestSHA256 string `json:"manifest_sha256"`
	DatabaseSHA256 string `json:"database_sha256"`
	IdentitySHA256 string `json:"identity_sha256"`
	SourceRevision string `json:"source_revision"`
	Service        string `json:"service"`
	SchemaVersion  int    `json:"schema_version"`
}
type legacyCatalogRow struct {
	ID        string  `json:"id"`
	Owner     string  `json:"owner_user_id"`
	Origin    string  `json:"origin"`
	Template  *string `json:"template_key"`
	Order     int64   `json:"sort_order"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}
type legacySupplier struct {
	legacyCatalogRow
	Name string `json:"name"`
}
type legacyProvider struct {
	legacyCatalogRow
	Name       string  `json:"name"`
	SupplierID *string `json:"supplier_id"`
	Kind       string  `json:"kind"`
	BaseURL    string  `json:"base_url"`
	Ciphertext string  `json:"api_key_ciphertext"`
	Enabled    bool    `json:"enabled"`
}
type legacyEntry struct {
	legacyCatalogRow
	ProviderID   string   `json:"provider_id"`
	Slug         string   `json:"slug"`
	Label        string   `json:"label"`
	Description  string   `json:"description"`
	Capabilities []string `json:"capabilities"`
	Categories   []string `json:"categories"`
	Enabled      bool     `json:"enabled"`
}
type legacyCatalogState struct {
	Owner     string `json:"id"`
	Revision  int64  `json:"revision"`
	UpdatedAt string `json:"updated_at"`
}
type legacyDefaults struct {
	Owner     string            `json:"owner_user_id"`
	Models    map[string]string `json:"model_ids"`
	Revision  int64             `json:"revision"`
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
}
type legacySnapshotWire struct {
	FormatVersion int                  `json:"format_version"`
	Source        LegacySourceEvidence `json:"source"`
	Ledger        []LegacyMigration    `json:"ledger"`
	Columns       map[string][]string  `json:"table_columns"`
	Accounts      []string             `json:"account_ids"`
	Suppliers     []json.RawMessage    `json:"model_suppliers"`
	Providers     []json.RawMessage    `json:"model_providers"`
	Entries       []json.RawMessage    `json:"model_entries"`
	States        []json.RawMessage    `json:"model_catalog_state"`
	Defaults      []json.RawMessage    `json:"model_account_defaults"`
}

// SourceSnapshot is immutable after strict decoding. Its default formatting and
// JSON never expose catalog rows or credentials; only the converter can read them.
type SourceSnapshot struct {
	readerVerified bool
	source         LegacySourceEvidence
	digest         string
	accounts       []string
	suppliers      []legacySupplier
	providers      []legacyProvider
	entries        []legacyEntry
	states         []legacyCatalogState
	defaults       []legacyDefaults
}

func (SourceSnapshot) String() string   { return "private Models catalog snapshot" }
func (SourceSnapshot) GoString() string { return "private Models catalog snapshot" }
func (SourceSnapshot) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("来源目录快照不可公开序列化")
}

var legacyUUID = regexp.MustCompile(`^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

func legacyHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func legacyDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func legacyInvalid() error {
	return fmt.Errorf("来源模型目录结构、归属或历史注册表无效")
}

// Reject duplicate keys at every depth. A manifest digest must not bind one
// interpretation while a later decoder uses the last duplicate's interpretation.
func uniqueLegacyJSON(d *json.Decoder, depth int) error {
	if depth > 40 {
		return legacyInvalid()
	}
	token, err := d.Token()
	if err != nil {
		return legacyInvalid()
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return legacyInvalid()
			}
			key, ok := token.(string)
			if !ok || seen[key] {
				return legacyInvalid()
			}
			seen[key] = true
			if err := uniqueLegacyJSON(d, depth+1); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := uniqueLegacyJSON(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return legacyInvalid()
	}
	_, err = d.Token()
	return err
}
func strictLegacyJSON(raw []byte, out any, fields []string) error {
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil || len(keys) != len(fields) {
		return legacyInvalid()
	}
	for _, field := range fields {
		value, ok := keys[field]
		if !ok {
			return legacyInvalid()
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) && field != "template_key" && field != "supplier_id" {
			return legacyInvalid()
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	d.UseNumber()
	if d.Decode(out) != nil {
		return legacyInvalid()
	}
	return nil
}

// DecodeLegacySnapshot accepts the five known source catalog tables, their exact
// columns and full pinned Models ledger. Task/history fields are deliberately not
// part of this DTO and cannot be smuggled into executable state.
func DecodeLegacySnapshot(raw []byte) (SourceSnapshot, error) {
	var out SourceSnapshot
	if len(raw) == 0 || len(raw) > 32<<20 || !utf8.Valid(raw) {
		return out, legacyInvalid()
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if uniqueLegacyJSON(d, 0) != nil {
		return out, legacyInvalid()
	}
	if _, err := d.Token(); err != io.EOF {
		return out, legacyInvalid()
	}
	var wire legacySnapshotWire
	fields := []string{"format_version", "source", "ledger", "table_columns", "account_ids", "model_suppliers", "model_providers", "model_entries", "model_catalog_state", "model_account_defaults"}
	if err := strictLegacyJSON(raw, &wire, fields); err != nil {
		return out, err
	}
	var objects map[string]json.RawMessage
	_ = json.Unmarshal(raw, &objects)
	if strictLegacyJSON(objects["source"], &wire.Source, []string{"manifest_sha256", "database_sha256", "identity_sha256", "source_revision", "service", "schema_version"}) != nil {
		return out, legacyInvalid()
	}
	var ledgerRows []json.RawMessage
	if json.Unmarshal(objects["ledger"], &ledgerRows) != nil || len(ledgerRows) != len(wire.Ledger) {
		return out, legacyInvalid()
	}
	for i, row := range ledgerRows {
		if strictLegacyJSON(row, &wire.Ledger[i], []string{"position", "service", "version", "checksum"}) != nil {
			return out, legacyInvalid()
		}
	}
	if wire.FormatVersion != 1 || wire.Source.Service != "models" || wire.Source.SchemaVersion != LegacyModelsSchemaVersion || wire.Source.SourceRevision != LegacyModelsSourceRevision || !legacyDigest(wire.Source.ManifestSHA256) || !legacyDigest(wire.Source.DatabaseSHA256) || !legacyDigest(wire.Source.IdentitySHA256) || !slices.Equal(wire.Ledger, LegacyModelsLedger()) {
		return out, legacyInvalid()
	}
	columns := LegacyModelsColumns()
	if len(wire.Columns) != len(columns) {
		return out, legacyInvalid()
	}
	for table, expected := range columns {
		if !slices.Equal(wire.Columns[table], expected) {
			return out, legacyInvalid()
		}
	}
	if len(wire.Accounts) == 0 || len(wire.Accounts) > 10000 {
		return out, legacyInvalid()
	}
	owners := map[string]bool{}
	for _, id := range wire.Accounts {
		if !legacyUUID.MatchString(id) || owners[id] {
			return out, legacyInvalid()
		}
		owners[id] = true
	}
	if wire.Suppliers == nil || wire.Providers == nil || wire.Entries == nil || wire.States == nil || wire.Defaults == nil {
		return out, legacyInvalid()
	}
	for _, raw := range wire.Suppliers {
		var row legacySupplier
		if strictLegacyJSON(raw, &row, columns["model_suppliers"]) != nil {
			return out, legacyInvalid()
		}
		out.suppliers = append(out.suppliers, row)
	}
	for _, raw := range wire.Providers {
		var row legacyProvider
		if strictLegacyJSON(raw, &row, columns["model_providers"]) != nil {
			return out, legacyInvalid()
		}
		out.providers = append(out.providers, row)
	}
	for _, raw := range wire.Entries {
		var row legacyEntry
		if strictLegacyJSON(raw, &row, columns["model_entries"]) != nil {
			return out, legacyInvalid()
		}
		out.entries = append(out.entries, row)
	}
	for _, raw := range wire.States {
		var row legacyCatalogState
		if strictLegacyJSON(raw, &row, columns["model_catalog_state"]) != nil {
			return out, legacyInvalid()
		}
		out.states = append(out.states, row)
	}
	for _, raw := range wire.Defaults {
		var row legacyDefaults
		if strictLegacyJSON(raw, &row, columns["model_account_defaults"]) != nil {
			return out, legacyInvalid()
		}
		out.defaults = append(out.defaults, row)
	}
	out.source, out.digest, out.accounts = wire.Source, legacyHash(raw), slices.Clone(wire.Accounts)
	if err := out.validate(); err != nil {
		return SourceSnapshot{}, err
	}
	return out, nil
}

func legacyDate(s string) bool {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999"} {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}
	return false
}
func legacyText(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max
}
func (s SourceSnapshot) validate() error {
	owners := map[string]bool{}
	for _, id := range s.accounts {
		owners[id] = true
	}
	validRow := func(r legacyCatalogRow, originLimit, templateLimit int) bool {
		return legacyUUID.MatchString(r.ID) && owners[r.Owner] && legacyText(r.Origin, originLimit) && (r.Template == nil || legacyText(*r.Template, templateLimit)) && legacyDate(r.CreatedAt) && legacyDate(r.UpdatedAt)
	}
	suppliers := map[string]legacySupplier{}
	templates := map[string]bool{}
	for _, row := range s.suppliers {
		if !validRow(row.legacyCatalogRow, 24, 160) || !legacyText(row.Name, 120) {
			return legacyInvalid()
		}
		if _, ok := suppliers[row.ID]; ok {
			return legacyInvalid()
		}
		if row.Template != nil {
			key := row.Owner + "\x00" + *row.Template
			if templates[key] {
				return legacyInvalid()
			}
			templates[key] = true
		}
		suppliers[row.ID] = row
	}
	providers := map[string]legacyProvider{}
	for _, row := range s.providers {
		if !validRow(row.legacyCatalogRow, 20, 100) || !legacyText(row.Name, 120) || !legacyText(row.Kind, 24) || !legacyText(row.BaseURL, 512) || len(row.Ciphertext) > 65536 {
			return legacyInvalid()
		}
		if _, ok := providers[row.ID]; ok {
			return legacyInvalid()
		}
		if row.SupplierID != nil {
			parent, ok := suppliers[*row.SupplierID]
			if !ok || parent.Owner != row.Owner {
				return legacyInvalid()
			}
		}
		providers[row.ID] = row
	}
	entries := map[string]legacyEntry{}
	slugs := map[string]bool{}
	for _, row := range s.entries {
		parent, ok := providers[row.ProviderID]
		if !ok || parent.Owner != row.Owner || !validRow(row.legacyCatalogRow, 20, 100) || !legacyText(row.Slug, 160) || !legacyText(row.Label, 160) || !legacyText(row.Description, 255) || row.Capabilities == nil || row.Categories == nil {
			return legacyInvalid()
		}
		if _, ok := entries[row.ID]; ok {
			return legacyInvalid()
		}
		key := row.ProviderID + "\x00" + row.Slug
		if slugs[key] {
			return legacyInvalid()
		}
		slugs[key] = true
		entries[row.ID] = row
	}
	seen := map[string]bool{}
	for _, row := range s.states {
		if !owners[row.Owner] || seen[row.Owner] || row.Revision < 0 || !legacyDate(row.UpdatedAt) {
			return legacyInvalid()
		}
		seen[row.Owner] = true
	}
	seen = map[string]bool{}
	for _, row := range s.defaults {
		if !owners[row.Owner] || seen[row.Owner] || row.Revision < 0 || row.Models == nil || !legacyDate(row.CreatedAt) || !legacyDate(row.UpdatedAt) {
			return legacyInvalid()
		}
		seen[row.Owner] = true
		for purpose, id := range row.Models {
			model, ok := entries[id]
			if purpose == "" || !ok || model.Owner != row.Owner {
				return legacyInvalid()
			}
		}
	}
	return nil
}
