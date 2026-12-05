package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

const sourceAccountIntentDirectory = ".source-integration-account-v1"
const sourceAccountIntentMaximum = 96 << 20
const sourceAccountProofPrefix = "FPL-INTEGRATION-SOURCE-INTENT\x00v1:"

type sourceImportWireBinding SourceImportBinding
type sourceAccountBody struct {
	Version       int
	Binding       sourceImportWireBinding
	ArchiveSHA256 string
	Summary       SourcePlanSummary
	Rows          []sourceImportRow
}
type sourceAccountIntent struct {
	Body  sourceAccountBody
	Proof string
}

func sourceAccountBindingSHA(b SourceImportBinding) string {
	raw, _ := jsonio.Bytes(sourceImportWireBinding(b))
	return sourceImportHash(raw)
}
func freezeSourceAccountPlan(p SourcePlan, archiveSHA string, cipher *secrets.Cipher) (sourceAccountIntent, error) {
	if p.state == nil || !sourceImportSHA(archiveSHA) {
		return sourceAccountIntent{}, ErrSourceIntegrations
	}
	p.state.mu.RLock()
	defer p.state.mu.RUnlock()
	if p.state.closed {
		return sourceAccountIntent{}, ErrSourceIntegrations
	}
	b := sourceAccountBody{1, sourceImportWireBinding(p.state.binding), archiveSHA, p.state.summary, cloneSourceImportRows(p.state.rows)}
	raw, e := jsonio.Bytes(b)
	if e != nil || len(raw) > sourceAccountIntentMaximum {
		return sourceAccountIntent{}, ErrSourceIntegrations
	}
	proof, e := cipher.Encrypt(sourceAccountProofPrefix + sourceImportHash(raw))
	if e != nil {
		return sourceAccountIntent{}, e
	}
	out := sourceAccountIntent{b, proof}
	return out, validateSourceAccountIntent(out, cipher)
}
func cloneSourceImportRows(in []sourceImportRow) []sourceImportRow {
	if in == nil {
		return nil
	}
	out := make([]sourceImportRow, len(in))
	for i, r := range in {
		r.Columns = append([]string(nil), r.Columns...)
		r.Values = append([]sourceImportCell(nil), r.Values...)
		out[i] = r
	}
	return out
}
func validateSourceAccountIntent(p sourceAccountIntent, cipher *secrets.Cipher) error {
	b := SourceImportBinding(p.Body.Binding)
	domain, e := cipher.SourceImportDomain()
	if e != nil || b.TargetKeyDomain != domain || p.Body.Version != 1 || b.SourceRevision != SourceIntegrationsRevision || b.SourceOwner == "" || b.TargetAccount == "" || !sourceImportSHA(p.Body.ArchiveSHA256) {
		return ErrSourceIntegrations
	}
	for _, h := range []string{b.ManifestSHA256, b.DatabaseSHA256, b.IdentitySHA256, b.ConfigSHA256} {
		if !sourceImportSHA(h) {
			return ErrSourceIntegrations
		}
	}
	raw, e := jsonio.Bytes(p.Body)
	if e != nil || len(raw) > sourceAccountIntentMaximum {
		return ErrSourceIntegrations
	}
	plain, e := cipher.Decrypt(p.Proof)
	if e != nil || plain != sourceAccountProofPrefix+sourceImportHash(raw) {
		return ErrSourceIntegrations
	}
	counts := map[string]int64{}
	for _, table := range sourceProjectedTables {
		counts[table] = 0
	}
	for _, row := range p.Body.Rows {
		if _, ok := counts[row.Table]; !ok || len(row.Columns) != len(row.Values) || len(row.Columns) == 0 || len(row.Columns) > 128 || !sourceImportSHA(row.SourceSHA256) {
			return ErrSourceIntegrations
		}
		counts[row.Table]++
		cols := map[string]bool{}
		for i, c := range row.Columns {
			if c == "" || cols[c] || !utf8.ValidString(c) {
				return ErrSourceIntegrations
			}
			cols[c] = true
			if validateSourceAccountCell(row.Values[i]) != nil {
				return ErrSourceIntegrations
			}
		}
		if sourceImportText(row, "id") == "" {
			return ErrSourceIntegrations
		}
		if cols["owner_user_id"] && sourceImportText(row, "owner_user_id") != "local-owner" {
			return ErrSourceIntegrations
		}
	}
	s := p.Body.Summary
	if s.FormatVersion != 1 || s.SourceSHA256 != b.DatabaseSHA256 || !s.RequiresMaintenanceArchive || s.RequiresSkillOriginals != (counts["integration_skill_versions"] != 0) || s.SkillVersions != counts["integration_skill_versions"] || !sourceCountsEqual(counts, s.ProjectedRows) {
		return ErrSourceIntegrations
	}
	input, _ := jsonio.Bytes(struct {
		Version int
		Binding sourceImportWireBinding
		Rows    []string
	}{1, p.Body.Binding, sourceRowFingerprints(p.Body.Rows)})
	plan, _ := jsonio.Bytes(struct {
		Version int
		Binding sourceImportWireBinding
		Rows    []sourceImportRow
	}{1, p.Body.Binding, p.Body.Rows})
	if sourceImportHash(input) != s.InputSHA256 || sourceImportHash(plan) != s.PlanSHA256 {
		return ErrSourceIntegrations
	}
	return checkSourceVersionBindings(p.Body.Rows)
}
func sourceCountsEqual(a, b map[string]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if n, ok := b[k]; !ok || n != v {
			return false
		}
	}
	return true
}
func validateSourceAccountCell(c sourceImportCell) error {
	if c.Kind == "text" {
		if utf8.ValidString(c.Value) && len(c.Value) <= 4<<20 {
			return nil
		}
		return ErrSourceIntegrations
	}
	if c.Kind == "real-bits" {
		c.Kind = "real"
	}
	return validateSourceArchiveCell(c)
}
func readSourceAccountIntent(ctx context.Context, rootPath string, cipher *secrets.Cipher) (sourceAccountIntent, string, bool, error) {
	var empty sourceAccountIntent
	root, e := openSourceMaintenanceRoot(rootPath)
	if e != nil {
		return empty, "", false, e
	}
	defer root.Close()
	if _, e = root.Lstat(sourceAccountIntentDirectory); os.IsNotExist(e) {
		return empty, "", false, nil
	} else if e != nil {
		return empty, "", false, ErrSourceIntegrations
	}
	dir, e := sourceMaintenanceChild(root, sourceAccountIntentDirectory)
	if e != nil {
		return empty, "", false, e
	}
	defer dir.Close()
	frozen, e := sourceMaintenanceChild(dir, "frozen")
	if e != nil {
		return empty, "", false, e
	}
	defer frozen.Close()
	f, e := sourceMaintenanceOpen(frozen, "intent.json", sourceAccountIntentMaximum)
	if e != nil {
		return empty, "", false, e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return empty, "", false, e
	}
	raw, e := io.ReadAll(io.NewSectionReader(f, 0, sourceAccountIntentMaximum+1))
	if e != nil || len(raw) > sourceAccountIntentMaximum {
		return empty, "", false, ErrSourceIntegrations
	}
	if e = ctx.Err(); e != nil {
		return empty, "", false, e
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var p sourceAccountIntent
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF || validateSourceAccountIntent(p, cipher) != nil {
		return empty, "", false, ErrSourceIntegrations
	}
	canonical, _ := jsonio.Bytes(p)
	if !bytes.Equal(raw, canonical) {
		return empty, "", false, ErrSourceIntegrations
	}
	if e = sourceMaintenanceCheckFile(frozen, "intent.json", f, before, sourceAccountIntentMaximum); e != nil {
		return empty, "", false, e
	}
	if e = sourceMaintenanceRootCurrent(root, rootPath); e != nil {
		return empty, "", false, e
	}
	return p, sourceImportHash(raw), true, nil
}
func writeSourceAccountIntent(ctx context.Context, rootPath string, p sourceAccountIntent) error {
	root, e := openSourceMaintenanceRoot(rootPath)
	if e != nil {
		return e
	}
	defer root.Close()
	if e = root.Mkdir(sourceAccountIntentDirectory, 0700); e != nil {
		return ErrSourceIntegrations
	}
	dir, e := sourceMaintenanceChild(root, sourceAccountIntentDirectory)
	if e != nil {
		return e
	}
	defer dir.Close()
	if e = dir.Mkdir("frozen", 0700); e != nil {
		return ErrSourceIntegrations
	}
	frozen, e := sourceMaintenanceChild(dir, "frozen")
	if e != nil {
		return e
	}
	defer frozen.Close()
	raw, e := jsonio.Bytes(p)
	if e != nil || len(raw) > sourceAccountIntentMaximum {
		return ErrSourceIntegrations
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if e = sourceMaintenanceWriteExclusive(frozen, "intent.json", raw); e != nil {
		return e
	}
	if e = sourceMaintenanceSync(dir); e != nil {
		return e
	}
	if e = sourceMaintenanceSync(root); e != nil {
		return e
	}
	return sourceMaintenanceRootCurrent(root, rootPath)
}
