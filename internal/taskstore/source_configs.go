package taskstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"

	"github.com/future-props-lab/fpl-core/internal/lockset"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const sourceCatalogReceiptKey = "_go_source_catalog_import_v1"
const sourceCatalogArchiveKey = "_go_source_catalog_retired_v1"
const sourceCatalogIntentDirectory = ".source-catalog-import-v1"
const sourceCatalogMaxBytes = 64 << 20

var sourceCatalogLocks lockset.Locker
var sourceCredentialKey = regexp.MustCompile(`^credential:PROVIDER_[a-f0-9]{8}_[a-f0-9]{4}_[a-f0-9]{4}_[a-f0-9]{4}_[a-f0-9]{12}$`)

// SourceCatalogBinding is private migration metadata, not an account/grant or
// permission to read credentials. Its fingerprint is independent of randomized
// target ciphertext. The caller must separately prove its source and staging.
type SourceCatalogBinding struct {
	SourceOwner, TargetAccount                                                                                                        string
	SourceRevision, ManifestSHA256, ModelsSHA256, IdentitySHA256, SnapshotSHA256, SelectionSHA256, CredentialsSHA256, TargetKeyDomain string
}

func (SourceCatalogBinding) MarshalJSON() ([]byte, error) { return nil, sourceConfigsInvalid() }
func (SourceCatalogBinding) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private catalog import binding>")
}
func (b SourceCatalogBinding) Fingerprint() (string, error) {
	if b.SourceOwner == "" || b.TargetAccount == "" || len(b.SourceOwner) > 160 || len(b.TargetAccount) > 160 || len(b.SourceRevision) != 40 {
		return "", sourceConfigsInvalid()
	}
	for _, v := range []string{b.ManifestSHA256, b.ModelsSHA256, b.IdentitySHA256, b.SnapshotSHA256, b.SelectionSHA256, b.CredentialsSHA256, b.TargetKeyDomain} {
		if !sourceConfigSHA(v) {
			return "", sourceConfigsInvalid()
		}
	}
	type plain SourceCatalogBinding
	raw, err := json.Marshal(plain(b))
	if err != nil {
		return "", sourceConfigsInvalid()
	}
	return sourceConfigHash(raw), nil
}

type SourceCatalogConfig struct {
	ID       string          `json:"id"`
	Revision int64           `json:"revision"`
	Value    json.RawMessage `json:"value"`
}
type SourceCatalogConfigs struct {
	Binding        SourceCatalogBinding
	PlanSHA256     string
	Rows           []SourceCatalogConfig
	RetiredArchive json.RawMessage
}

func (SourceCatalogConfigs) MarshalJSON() ([]byte, error) { return nil, sourceConfigsInvalid() }
func (SourceCatalogConfigs) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private source catalog configs>")
}

type SourceConfigsReceipt struct {
	State         string `json:"state"`
	InputSHA256   string `json:"input_sha256"`
	ContentSHA256 string `json:"content_sha256"`
	PlanSHA256    string `json:"plan_sha256"`
	ConfigCount   int    `json:"config_count"`
}
type SourceConfigsState struct {
	Receipt SourceConfigsReceipt
	input   SourceCatalogConfigs
}

func (s SourceConfigsState) Planned() SourceCatalogConfigs { return cloneSourceConfigs(s.input) }
func (SourceConfigsState) MarshalJSON() ([]byte, error)    { return nil, sourceConfigsInvalid() }
func (SourceConfigsState) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private source catalog import state>")
}

type sourceConfigWireBinding SourceCatalogBinding
type sourceConfigIntent struct {
	Version    int                     `json:"version"`
	Kind       string                  `json:"kind"`
	Binding    sourceConfigWireBinding `json:"binding"`
	InputSHA   string                  `json:"input_sha256"`
	ContentSHA string                  `json:"content_sha256"`
	PlanSHA    string                  `json:"plan_sha256"`
	Rows       []SourceCatalogConfig   `json:"rows"`
	Retired    json.RawMessage         `json:"retired_archive"`
}

func sourceConfigsInvalid() error {
	return fmt.Errorf("模型目录迁入范围、目标或持久回执不可核对；未覆盖既有数据")
}
func sourceConfigHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func sourceConfigSHA(v string) bool {
	b, err := hex.DecodeString(v)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == v
}
func cloneSourceConfigs(in SourceCatalogConfigs) SourceCatalogConfigs {
	out := in
	out.Rows = slices.Clone(in.Rows)
	for i := range out.Rows {
		out.Rows[i].Value = slices.Clone(in.Rows[i].Value)
	}
	out.RetiredArchive = slices.Clone(in.RetiredArchive)
	return out
}
func sourceConfigContent(rows []SourceCatalogConfig, retired json.RawMessage) (string, error) {
	raw, err := jsonio.Bytes(struct {
		Rows    []SourceCatalogConfig
		Retired json.RawMessage
	}{rows, retired})
	if err != nil {
		return "", sourceConfigsInvalid()
	}
	return sourceConfigHash(raw), nil
}
func validateSourceConfigs(in SourceCatalogConfigs) (sourceConfigIntent, error) {
	fp, err := in.Binding.Fingerprint()
	if err != nil || !sourceConfigSHA(in.PlanSHA256) || len(in.Rows) < 3 || len(in.Rows) > 10000 {
		return sourceConfigIntent{}, sourceConfigsInvalid()
	}
	rows := cloneSourceConfigs(in).Rows
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Revision < 0 || !json.Valid(r.Value) || seen[r.ID] || r.ID != "catalog" && r.ID != "connections" && r.ID != "defaults" && !sourceCredentialKey.MatchString(r.ID) {
			return sourceConfigIntent{}, sourceConfigsInvalid()
		}
		seen[r.ID] = true
	}
	if !seen["catalog"] || !seen["connections"] || !seen["defaults"] {
		return sourceConfigIntent{}, sourceConfigsInvalid()
	}
	if len(in.RetiredArchive) > 0 && !json.Valid(in.RetiredArchive) {
		return sourceConfigIntent{}, sourceConfigsInvalid()
	}
	if bytes.Equal(bytes.TrimSpace(in.RetiredArchive), []byte("null")) {
		in.RetiredArchive = nil
	}
	content, err := sourceConfigContent(rows, in.RetiredArchive)
	if err != nil {
		return sourceConfigIntent{}, err
	}
	return sourceConfigIntent{1, "source-catalog-import", sourceConfigWireBinding(in.Binding), fp, content, in.PlanSHA256, rows, slices.Clone(in.RetiredArchive)}, nil
}
func intentSourceConfigs(p sourceConfigIntent) SourceCatalogConfigs {
	return SourceCatalogConfigs{Binding: SourceCatalogBinding(p.Binding), PlanSHA256: p.PlanSHA, Rows: p.Rows, RetiredArchive: p.Retired}
}
func receiptSourceConfigs(p sourceConfigIntent, state string) SourceConfigsReceipt {
	n := len(p.Rows)
	if len(p.Retired) > 0 {
		n++
	}
	return SourceConfigsReceipt{state, p.InputSHA, p.ContentSHA, p.PlanSHA, n}
}

// SourceCatalogImport checks only this reserved offline intent. Missing/corrupt
// artifacts are never treated as an empty live account or a successful import.
func (s *Store) SourceCatalogImport(ctx context.Context, b SourceCatalogBinding) (*SourceConfigsState, error) {
	if s == nil || s.db == nil || s.root == "" {
		return nil, sourceConfigsInvalid()
	}
	unlock, err := sourceCatalogLocks.Acquire(ctx, s.root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return s.sourceCatalogImport(ctx, b)
}
func (s *Store) sourceCatalogImport(ctx context.Context, b SourceCatalogBinding) (*SourceConfigsState, error) {
	fp, err := b.Fingerprint()
	if err != nil {
		return nil, err
	}
	p, found, err := s.readSourceConfigIntent(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		var n int
		if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM configs WHERE id=?`, sourceCatalogReceiptKey).Scan(&n); err != nil {
			return nil, err
		}
		if n != 0 {
			return nil, sourceConfigsInvalid()
		}
		return nil, nil
	}
	if p.InputSHA != fp {
		return nil, sourceConfigsInvalid()
	}
	completed, err := sourceConfigReceipt(ctx, s.db, p)
	if err != nil {
		return nil, err
	}
	state := "pending"
	if completed {
		state = "committed"
	}
	return &SourceConfigsState{Receipt: receiptSourceConfigs(p, state), input: cloneSourceConfigs(intentSourceConfigs(p))}, nil
}

type sourceConfigQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func sourceConfigReceipt(ctx context.Context, q sourceConfigQuery, p sourceConfigIntent) (bool, error) {
	var revision int64
	var raw string
	err := q.QueryRowContext(ctx, `SELECT revision,value FROM configs WHERE id=?`, sourceCatalogReceiptKey).Scan(&revision, &raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	want, _ := json.Marshal(receiptSourceConfigs(p, "committed"))
	if revision != 0 || raw != string(want) {
		return false, sourceConfigsInvalid()
	}
	for _, r := range sourceConfigRows(p) {
		var rev int64
		var value string
		if err = q.QueryRowContext(ctx, `SELECT revision,value FROM configs WHERE id=?`, r.ID).Scan(&rev, &value); err != nil || rev != r.Revision || value != string(r.Value) {
			return false, sourceConfigsInvalid()
		}
	}
	return true, nil
}
func sourceConfigRows(p sourceConfigIntent) []SourceCatalogConfig {
	out := slices.Clone(p.Rows)
	if len(p.Retired) > 0 {
		out = append(out, SourceCatalogConfig{ID: sourceCatalogArchiveKey, Revision: 0, Value: p.Retired})
	}
	return out
}

// ImportConfigsOnce accepts only the Models catalog's fixed runtime keys and
// reserved archive/receipt namespace. The complete encrypted intent is frozen
// first. Rows retain their original revision; no public Create/Save runs here.
func (s *Store) ImportConfigsOnce(ctx context.Context, input SourceCatalogConfigs) (SourceConfigsReceipt, error) {
	if s == nil || s.db == nil || s.root == "" {
		return SourceConfigsReceipt{}, sourceConfigsInvalid()
	}
	unlock, err := sourceCatalogLocks.Acquire(ctx, s.root)
	if err != nil {
		return SourceConfigsReceipt{}, err
	}
	defer unlock()
	p, err := validateSourceConfigs(input)
	if err != nil {
		return SourceConfigsReceipt{}, err
	}
	prior, err := s.sourceCatalogImport(ctx, input.Binding)
	if err != nil {
		return SourceConfigsReceipt{}, err
	}
	if prior != nil {
		if prior.Receipt.State == "committed" {
			return prior.Receipt, nil
		}
		p, err = validateSourceConfigs(prior.input)
		if err != nil {
			return SourceConfigsReceipt{}, err
		}
	} else {
		if err = sourceConfigsUnused(ctx, s.db); err != nil {
			return SourceConfigsReceipt{}, err
		}
		if err = s.writeSourceConfigIntent(ctx, p); err != nil {
			return receiptSourceConfigs(p, "unconfirmed"), err
		}
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		done, err := sourceConfigReceipt(ctx, tx, p)
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		if err = sourceConfigsUnused(ctx, tx); err != nil {
			return err
		}
		for _, r := range sourceConfigRows(p) {
			v, err := tx.ExecContext(ctx, `INSERT INTO configs(id,revision,value) VALUES(?,?,?)`, r.ID, r.Revision, string(r.Value))
			if err != nil {
				return err
			}
			n, err := v.RowsAffected()
			if err != nil || n != 1 {
				return sourceConfigsInvalid()
			}
		}
		raw, _ := json.Marshal(receiptSourceConfigs(p, "committed"))
		v, err := tx.ExecContext(ctx, `INSERT INTO configs(id,revision,value) VALUES(?,0,?)`, sourceCatalogReceiptKey, string(raw))
		if err != nil {
			return err
		}
		n, err := v.RowsAffected()
		if err != nil || n != 1 {
			return sourceConfigsInvalid()
		}
		done, err = sourceConfigReceipt(ctx, tx, p)
		if err != nil {
			return err
		}
		if !done {
			return sourceConfigsInvalid()
		}
		for _, table := range []string{"configs", "tasks", "resources", "events"} {
			var n int
			if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
				return err
			}
			want := 0
			if table == "configs" {
				want = len(sourceConfigRows(p)) + 1
			}
			if n != want {
				return sourceConfigsInvalid()
			}
		}
		return nil
	})
	if err != nil {
		return receiptSourceConfigs(p, "unconfirmed"), err
	}
	return receiptSourceConfigs(p, "committed"), nil
}

func sourceConfigsUnused(ctx context.Context, q sourceConfigQuery) error {
	for _, table := range []string{"configs", "tasks", "resources", "events"} {
		var n int
		if err := q.QueryRowContext(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return sourceConfigsInvalid()
		}
	}
	return nil
}
