package storage

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/lockset"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

var sourceAccountImportLocks lockset.Locker

type SourceAccountImporter struct {
	Store   *Store
	Reader  SourceAccountReader
	Archive SourceMaintenanceReceipt
}

func (SourceAccountImporter) MarshalJSON() ([]byte, error) { return nil, ErrSourceIntegrations }
func (SourceAccountImporter) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "<private source integration account importer>")
}

type SourceAccountReceipt struct {
	State         string `json:"state"`
	InputSHA256   string `json:"input_sha256"`
	IntentSHA256  string `json:"intent_sha256"`
	ArchiveSHA256 string `json:"archive_sha256"`
	Rows          int64  `json:"rows"`
	PlannedRows   int64  `json:"planned_rows"`
	SkillVersions int64  `json:"skill_versions"`
}

func sourceAccountResult(p sourceAccountIntent, intentSHA, state string) SourceAccountReceipt {
	var rows int64
	for _, n := range p.Body.Summary.ProjectedRows {
		rows += n
	}
	confirmed := int64(0)
	if state == "staged" {
		confirmed = rows
	}
	return SourceAccountReceipt{state, p.Body.Summary.InputSHA256, intentSHA, p.Body.ArchiveSHA256, confirmed, rows, p.Body.Summary.SkillVersions}
}

// Import first looks up the same source/owner/target-key-domain intent. Retry
// never invokes Plan or source decryption again. Skill versions without a file
// closure remain explicitly prepared_blocked; no business rows are inserted.
func (m SourceAccountImporter) Import(ctx context.Context, q SourceReadRequest) (SourceAccountReceipt, error) {
	return m.importAccount(ctx, q, false)
}

// ImportWithSkillOriginals additionally verifies and copies every selected
// version file from the approved manifest. It remains stopped maintenance;
// enabled flags are historical facts, never authority to start a process.
func (m SourceAccountImporter) ImportWithSkillOriginals(ctx context.Context, q SourceReadRequest) (SourceAccountReceipt, error) {
	return m.importAccount(ctx, q, true)
}
func (m SourceAccountImporter) importAccount(ctx context.Context, q SourceReadRequest, originals bool) (SourceAccountReceipt, error) {
	if m.Store == nil || m.Store.db == nil {
		return SourceAccountReceipt{}, ErrSourceIntegrations
	}
	b, e := m.Reader.sourceBinding(ctx, q)
	if e != nil {
		return SourceAccountReceipt{}, e
	}
	if m.Archive.scope.Source != (SourceMaintenanceEvidence{b.SourceRevision, b.ManifestSHA256, b.DatabaseSHA256, q.Business.Database.Bytes}) || m.Archive.scope.KeyDomain == b.TargetKeyDomain || sourceMaintenanceInside(m.Store.root, m.Archive.archive.Root) || sourceMaintenanceInside(m.Archive.archive.Root, m.Store.root) {
		return SourceAccountReceipt{}, ErrSourceIntegrations
	}
	if _, e = m.Archive.Verify(ctx); e != nil {
		return SourceAccountReceipt{}, e
	}
	unlock, e := sourceAccountImportLocks.Acquire(ctx, m.Store.root)
	if e != nil {
		return SourceAccountReceipt{}, e
	}
	defer unlock()
	if e = checkSourceImportTarget(ctx, m.Store.db); e != nil {
		return SourceAccountReceipt{}, e
	}
	present, e := checkSourceImportReceiptTable(ctx, m.Store.db)
	if e != nil || !present {
		return SourceAccountReceipt{}, ErrSourceIntegrations
	}
	p, intentSHA, found, e := readSourceAccountIntent(ctx, m.Store.root, m.Reader.TargetCipher)
	if e != nil {
		return SourceAccountReceipt{}, e
	}
	if !found {
		if e = sourceImportTargetUnused(ctx, m.Store.db); e != nil {
			return SourceAccountReceipt{}, e
		}
		var count int
		if m.Store.db.QueryRowContext(ctx, "SELECT count(*) FROM "+sourceImportReceiptTable).Scan(&count) != nil || count != 0 {
			return SourceAccountReceipt{}, ErrSourceIntegrations
		}
		plan, e := m.Reader.Plan(ctx, q)
		if e != nil {
			return SourceAccountReceipt{}, e
		}
		defer plan.Close()
		p, e = freezeSourceAccountPlan(plan, m.Archive.sha, m.Reader.TargetCipher)
		if e != nil {
			return SourceAccountReceipt{}, e
		}
		if e = m.Reader.checkSourceBinding(ctx, b); e != nil {
			return SourceAccountReceipt{}, e
		}
		if e = writeSourceAccountIntent(ctx, m.Store.root, p); e != nil {
			return SourceAccountReceipt{}, e
		}
		p, intentSHA, found, e = readSourceAccountIntent(ctx, m.Store.root, m.Reader.TargetCipher)
		if e != nil || !found {
			return SourceAccountReceipt{}, ErrSourceIntegrations
		}
	}
	if SourceImportBinding(p.Body.Binding) != b || p.Body.ArchiveSHA256 != m.Archive.sha {
		return SourceAccountReceipt{}, ErrSourceIntegrations
	}
	result := sourceAccountResult(p, intentSHA, "prepared_blocked")
	if e = m.Reader.checkSourceBinding(ctx, b); e != nil {
		return result, e
	}
	if p.Body.Summary.SkillVersions != 0 {
		if !originals {
			return result, nil
		}
		if e = m.stageSourceSkillOriginals(ctx, q, p, intentSHA); e != nil {
			return result, e
		}
	}
	e = m.Store.applySourceAccount(ctx, p, intentSHA)
	if e != nil {
		result = sourceAccountResult(p, intentSHA, "unconfirmed")
		return result, e
	}
	result = sourceAccountResult(p, intentSHA, "staged")
	if p.Body.Summary.SkillVersions != 0 {
		if e = m.verifySourceSkillOriginals(ctx, q, p, intentSHA); e != nil {
			return result, e
		}
	}
	if _, e = m.Archive.Verify(ctx); e != nil {
		return result, e
	}
	return result, m.Reader.checkSourceBinding(ctx, b)
}
func sourceAccountReceiptJSON(p sourceAccountIntent, intentSHA string) []byte {
	raw, _ := jsonio.Bytes(sourceAccountResult(p, intentSHA, "staged"))
	return raw
}
func (s *Store) applySourceAccount(ctx context.Context, p sourceAccountIntent, intentSHA string) error {
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if e := checkSourceImportTarget(ctx, tx); e != nil {
			return e
		}
		present, e := checkSourceImportReceiptTable(ctx, tx)
		if e != nil || !present {
			return ErrSourceIntegrations
		}
		done, e := readSourceAccountSQLReceipt(ctx, tx, p, intentSHA)
		if e != nil {
			return e
		}
		if done {
			return verifySourceAccountRows(ctx, tx, p)
		}
		if e = sourceImportTargetUnused(ctx, tx); e != nil {
			return e
		}
		for _, row := range p.Body.Rows {
			if e = checkSourceAccountColumns(ctx, tx, row); e != nil {
				return e
			}
			columns := make([]string, 0, len(row.Columns))
			args := make([]any, 0, len(row.Values))
			for i, c := range row.Columns {
				columns = append(columns, sourceImportQuote(c))
				value, e := sourceAccountSQLValue(row.Values[i])
				if e != nil {
					return e
				}
				args = append(args, value)
			}
			query := "INSERT INTO " + sourceImportQuote(row.Table) + "(" + strings.Join(columns, ",") + ") VALUES(" + strings.TrimSuffix(strings.Repeat("?,", len(args)), ",") + ")"
			r, e := tx.ExecContext(ctx, query, args...)
			if e != nil {
				return e
			}
			n, e := r.RowsAffected()
			if e != nil || n != 1 {
				return ErrSourceIntegrations
			}
		}
		if e = verifySourceAccountRows(ctx, tx, p); e != nil {
			return e
		}
		r, e := tx.ExecContext(ctx, "INSERT INTO "+sourceImportReceiptTable+" VALUES(1,1,?,?,?,?,?)", sourceAccountBindingSHA(SourceImportBinding(p.Body.Binding)), intentSHA, p.Body.ArchiveSHA256, p.Body.Summary.PlanSHA256, string(sourceAccountReceiptJSON(p, intentSHA)))
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e != nil || n != 1 {
			return ErrSourceIntegrations
		}
		done, e = readSourceAccountSQLReceipt(ctx, tx, p, intentSHA)
		if e != nil || !done {
			return ErrSourceIntegrations
		}
		return verifySourceAccountRows(ctx, tx, p)
	})
}
func readSourceAccountSQLReceipt(ctx context.Context, q sourceAccountQuery, p sourceAccountIntent, intentSHA string) (bool, error) {
	var count int
	if q.QueryRowContext(ctx, "SELECT count(*) FROM "+sourceImportReceiptTable).Scan(&count) != nil || count < 0 || count > 1 {
		return false, ErrSourceIntegrations
	}
	if count == 0 {
		return false, nil
	}
	var id, version int
	var binding, intent, archive, content, result string
	if q.QueryRowContext(ctx, "SELECT id,version,binding_sha256,intent_sha256,archive_sha256,content_sha256,result FROM "+sourceImportReceiptTable).Scan(&id, &version, &binding, &intent, &archive, &content, &result) != nil || id != 1 || version != 1 || binding != sourceAccountBindingSHA(SourceImportBinding(p.Body.Binding)) || intent != intentSHA || archive != p.Body.ArchiveSHA256 || content != p.Body.Summary.PlanSHA256 || result != string(sourceAccountReceiptJSON(p, intentSHA)) {
		return false, ErrSourceIntegrations
	}
	return true, nil
}
func checkSourceAccountColumns(ctx context.Context, q sourceAccountQuery, row sourceImportRow) error {
	shape, e := sourceImportPragma(ctx, q, "table_info", row.Table)
	if e != nil {
		return e
	}
	if len(shape) != len(row.Columns) {
		return ErrSourceIntegrations
	}
	names := map[string]bool{}
	for _, r := range shape {
		if len(r) < 2 {
			return ErrSourceIntegrations
		}
		name, ok := r[1].(string)
		if !ok {
			return ErrSourceIntegrations
		}
		names[name] = true
	}
	for _, name := range row.Columns {
		if !names[name] {
			return ErrSourceIntegrations
		}
	}
	return nil
}
func sourceAccountSQLValue(c sourceImportCell) (any, error) {
	if e := validateSourceAccountCell(c); e != nil {
		return nil, e
	}
	switch c.Kind {
	case "null":
		return nil, nil
	case "text":
		return c.Value, nil
	case "integer":
		return strconv.ParseInt(c.Value, 10, 64)
	case "blob":
		return base64.StdEncoding.DecodeString(c.Value)
	case "real-bits":
		b, e := hex.DecodeString(c.Value)
		if e != nil || len(b) != 8 {
			return nil, ErrSourceIntegrations
		}
		bits, e := strconv.ParseUint(c.Value, 16, 64)
		if e != nil {
			return nil, e
		}
		return math.Float64frombits(bits), nil
	}
	return nil, ErrSourceIntegrations
}
func verifySourceAccountRows(ctx context.Context, q sourceAccountQuery, p sourceAccountIntent) error {
	for _, table := range sourceTargetTables {
		var count int64
		if q.QueryRowContext(ctx, "SELECT count(*) FROM "+sourceImportQuote(table)).Scan(&count) != nil || count != p.Body.Summary.ProjectedRows[table] {
			return ErrSourceIntegrations
		}
	}
	for _, row := range p.Body.Rows {
		if e := checkSourceAccountColumns(ctx, q, row); e != nil {
			return e
		}
		var columns []string
		for _, c := range row.Columns {
			qc := sourceImportQuote(c)
			columns = append(columns, "CASE WHEN typeof("+qc+")='text' THEN CAST("+qc+" AS TEXT) ELSE "+qc+" END")
		}
		values := make([]any, len(columns))
		ptr := make([]any, len(columns))
		for i := range values {
			ptr[i] = &values[i]
		}
		if q.QueryRowContext(ctx, "SELECT "+strings.Join(columns, ",")+" FROM "+sourceImportQuote(row.Table)+" WHERE id=?", sourceImportText(row, "id")).Scan(ptr...) != nil {
			return ErrSourceIntegrations
		}
		for i, v := range values {
			got, e := sourceImportCellValue(v)
			if e != nil || got != row.Values[i] {
				return ErrSourceIntegrations
			}
		}
	}
	return nil
}
