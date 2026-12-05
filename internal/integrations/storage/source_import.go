package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
	"github.com/future-props-lab/fpl-kit/jsonio"
	"strings"
	"sync"
)

var ErrSourceIntegrations = errors.New("集成来源、账号或迁入计划未核验；未写入或执行集成")

type SourceMemberVerifier interface {
	VerifySourceMember(context.Context, string, string, string) error
}
type SourceReadRequest struct {
	Business                                   sourcebusiness.Request
	SourceOwner, TargetAccount, IdentitySHA256 string
}

func (SourceReadRequest) MarshalJSON() ([]byte, error) { return nil, ErrSourceIntegrations }
func (SourceReadRequest) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private integrations source request>")
}

type SourceImportBinding struct {
	SourceOwner, TargetAccount, SourceRevision                                    string
	ManifestSHA256, DatabaseSHA256, IdentitySHA256, ConfigSHA256, TargetKeyDomain string
}

func (SourceImportBinding) MarshalJSON() ([]byte, error) { return nil, ErrSourceIntegrations }
func (SourceImportBinding) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private integrations import binding>")
}

type SourceAccountReader struct {
	Members      SourceMemberVerifier
	Credentials  *sourceimport.Credentials
	TargetCipher *secrets.Cipher
	CheckStaging func(context.Context, SourceImportBinding) error
}

func (SourceAccountReader) MarshalJSON() ([]byte, error) { return nil, ErrSourceIntegrations }
func (SourceAccountReader) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private integrations source reader>")
}

// SourcePlan is provisional, target-encrypted account data. It is not a grant,
// a durable receipt or permission to apply. Full-source archival and the Skill
// manifest/original closure must be confirmed by a later explicit importer.
type SourcePlan struct{ state *sourcePlanState }
type sourcePlanState struct {
	mu      sync.RWMutex
	binding SourceImportBinding
	rows    []sourceImportRow
	summary SourcePlanSummary
	closed  bool
}
type SourcePlanSummary struct {
	FormatVersion              int              `json:"format_version"`
	SourceSHA256               string           `json:"source_sha256"`
	InputSHA256                string           `json:"input_sha256"`
	PlanSHA256                 string           `json:"plan_sha256"`
	ProjectedRows              map[string]int64 `json:"projected_rows"`
	ArchiveRows                map[string]int64 `json:"archive_rows"`
	SkillVersions              int64            `json:"skill_versions"`
	RequiresMaintenanceArchive bool             `json:"requires_maintenance_archive"`
	RequiresSkillOriginals     bool             `json:"requires_skill_originals"`
}
type sourceImportCell struct{ Kind, Value string }
type sourceImportRow struct {
	Table        string
	Columns      []string
	Values       []sourceImportCell
	SourceSHA256 string
}

func (SourcePlan) MarshalJSON() ([]byte, error) { return nil, ErrSourceIntegrations }
func (*SourcePlan) UnmarshalJSON([]byte) error  { return ErrSourceIntegrations }
func (SourcePlan) Format(s fmt.State, _ rune)   { fmt.Fprint(s, "<private integrations source plan>") }
func (p SourcePlan) Close() error {
	if p.state != nil {
		p.state.mu.Lock()
		defer p.state.mu.Unlock()
		p.state.rows = nil
		p.state.closed = true
	}
	return nil
}
func (p SourcePlan) Summary() (SourcePlanSummary, error) {
	if p.state == nil {
		return SourcePlanSummary{}, ErrSourceIntegrations
	}
	p.state.mu.RLock()
	defer p.state.mu.RUnlock()
	if p.state.closed {
		return SourcePlanSummary{}, ErrSourceIntegrations
	}
	s := p.state.summary
	s.ProjectedRows = cloneSourceCounts(s.ProjectedRows)
	s.ArchiveRows = cloneSourceCounts(s.ArchiveRows)
	return s, nil
}
func cloneSourceCounts(in map[string]int64) map[string]int64 {
	out := map[string]int64{}
	for k, v := range in {
		out[k] = v
	}
	return out
}
func sourceImportHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func sourceImportSHA(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func sourceImportQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

var sourceProjectedTables = []string{"integration_tool_apis", "integration_mcp_servers", "integration_skills", "integration_external_connections", "integration_checks", "integration_mcp_tools", "integration_skill_versions"}
var sourceSecretColumns = map[string]map[string]bool{
	"integration_tool_apis":            {"secret_ciphertext": true},
	"integration_mcp_servers":          {"bearer_ciphertext": true, "environment_ciphertext": true},
	"integration_external_connections": {"secret_ciphertext": true},
}

func (r SourceAccountReader) Plan(ctx context.Context, q SourceReadRequest) (SourcePlan, error) {
	if r.Members == nil || r.Credentials == nil || r.TargetCipher == nil || r.CheckStaging == nil || !validSkillSegment(q.SourceOwner) || q.TargetAccount == "" || len(q.TargetAccount) > 160 || !sourceImportSHA(q.IdentitySHA256) {
		return SourcePlan{}, ErrSourceIntegrations
	}
	f := r.Credentials.Fingerprint()
	domain, e := r.TargetCipher.SourceImportDomain()
	if e != nil || f.SourceRevision != SourceIntegrationsRevision || f.ManifestSHA256 != q.Business.Manifest.SHA256 || !sourceImportSHA(f.ConfigSHA256) {
		return SourcePlan{}, ErrSourceIntegrations
	}
	b := SourceImportBinding{q.SourceOwner, q.TargetAccount, SourceIntegrationsRevision, q.Business.Manifest.SHA256, q.Business.Database.SHA256, q.IdentitySHA256, f.ConfigSHA256, domain}
	check := func() error {
		if e := r.Members.VerifySourceMember(ctx, q.SourceOwner, b.ManifestSHA256, b.IdentitySHA256); e != nil {
			return e
		}
		return r.CheckStaging(ctx, b)
	}
	if e = check(); e != nil {
		return SourcePlan{}, e
	}
	state := &sourcePlanState{binding: b, summary: SourcePlanSummary{FormatVersion: 1, SourceSHA256: b.DatabaseSHA256, ProjectedRows: map[string]int64{}, ArchiveRows: map[string]int64{}, RequiresMaintenanceArchive: true}}
	reader := sourcebusiness.Reader{Contract: sourcebusiness.Contract{Provider: "integrations", SourceRevision: SourceIntegrationsRevision, DatabasePath: SourceIntegrationsPath, MaximumBytes: 2 << 30}}
	e = reader.WithVerifiedDatabase(ctx, q.Business, func(db *sql.DB, proof sourcebusiness.Binding) error {
		if proof.Validate() != nil {
			return ErrSourceIntegrations
		}
		known, e := checkSourceIntegrationSchema(ctx, db)
		if e != nil {
			return e
		}
		if e = readSourceTableCounts(ctx, db, state.summary.ArchiveRows); e != nil {
			return e
		}
		var remaining int64 = 64 << 20
		for _, table := range sourceProjectedTables {
			rows, e := r.readSourceProjection(ctx, db, table, q.SourceOwner, &remaining)
			if e != nil {
				return e
			}
			state.rows = append(state.rows, rows...)
			state.summary.ProjectedRows[table] = int64(len(rows))
		}
		_ = known // All known and unknown rows remain required in one maintenance archive.
		state.summary.SkillVersions = state.summary.ProjectedRows["integration_skill_versions"]
		state.summary.RequiresSkillOriginals = state.summary.SkillVersions != 0
		if e = checkSourceVersionBindings(state.rows); e != nil {
			return e
		}
		return check()
	})
	if e != nil {
		return SourcePlan{}, e
	}
	if e = check(); e != nil {
		return SourcePlan{}, e
	}
	type wireBinding SourceImportBinding
	input, _ := jsonio.Bytes(struct {
		Version int
		Binding wireBinding
		Rows    []string
	}{1, wireBinding(b), sourceRowFingerprints(state.rows)})
	state.summary.InputSHA256 = sourceImportHash(input)
	raw, e := jsonio.Bytes(struct {
		Version int
		Binding wireBinding
		Rows    []sourceImportRow
	}{1, wireBinding(b), state.rows})
	if e != nil || len(raw) > 64<<20 {
		return SourcePlan{}, ErrSourceIntegrations
	}
	state.summary.PlanSHA256 = sourceImportHash(raw)
	return SourcePlan{state}, nil
}
func sourceRowFingerprints(rows []sourceImportRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.SourceSHA256)
	}
	return out
}
