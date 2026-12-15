package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/internal/secrets"
	"github.com/future-props-lab/fpl-core/internal/workspacefiles"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// WorkspaceSnapshot is a provider-owned native account snapshot. It never
// starts integrations, broadens an owner scope, or interprets a stored path.
type WorkspaceSnapshot struct {
	workspaceSnapshotPrivacy
	mu       sync.Mutex
	store    *Store
	rows     []sourceImportRow
	files    []workspacefiles.File
	evidence map[string][]byte
	sha      string
}
type WorkspaceSummary struct {
	SHA256     string
	Rows       map[string]int
	SkillFiles int
}
type WorkspaceReceipt struct {
	Version                                        int
	State, SourceSHA256, PlanSHA256, BindingSHA256 string
	Rows                                           map[string]int
	SkillFiles                                     int
}
type workspacePlan struct {
	Version            int
	SourceSHA, Binding string
	Original, Target   []sourceImportRow
	Files              []workspacefiles.File
	Evidence           map[string][]byte
}

const workspacePlanFile = ".workspace-integration-handover.json"

func workspaceError() error {
	return fmt.Errorf("原集成工作空间缺失或变化；未创建空库替代")
}

// Promote redaction to both values and pointers without copying live state.
type workspaceSnapshotPrivacy struct{}

func (workspaceSnapshotPrivacy) Format(w fmt.State, _ rune) {
	io.WriteString(w, "[private native integration workspace]")
}
func (workspaceSnapshotPrivacy) MarshalJSON() ([]byte, error) { return nil, workspaceError() }
func workspaceJSON(x any) []byte                              { b, _ := json.Marshal(x); return b }
func workspaceRows(ctx context.Context, q sourceAccountQuery) ([]sourceImportRow, error) {
	out := []sourceImportRow{}
	var budget int64 = 64 << 20
	for _, table := range sourceTargetTables {
		shape, e := q.QueryContext(ctx, "SELECT * FROM "+sourceImportQuote(table)+" LIMIT 0")
		if e != nil {
			return nil, e
		}
		columns, e := shape.Columns()
		shape.Close()
		if e != nil {
			return nil, e
		}
		projected := make([]string, len(columns))
		sizes := make([]string, len(columns))
		for i, c := range columns {
			quoted := sourceImportQuote(c)
			projected[i] = "CASE WHEN typeof(" + quoted + ")='text' THEN CAST(" + quoted + " AS TEXT) ELSE " + quoted + " END"
			sizes[i] = "coalesce(length(CAST(" + quoted + " AS BLOB)),0)"
		}
		var count, total, largest int64
		if q.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(n),0),coalesce(max(n),0) FROM (SELECT "+strings.Join(sizes, "+")+" AS n FROM "+sourceImportQuote(table)+")").Scan(&count, &total, &largest) != nil || count > 100000 || total > budget || largest > 4<<20 {
			return nil, workspaceError()
		}
		budget -= total
		rows, e := q.QueryContext(ctx, "SELECT "+strings.Join(projected, ",")+" FROM "+sourceImportQuote(table)+" ORDER BY id")
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			values := make([]any, len(columns))
			ptr := make([]any, len(columns))
			for i := range ptr {
				ptr[i] = &values[i]
			}
			if e = rows.Scan(ptr...); e != nil {
				rows.Close()
				return nil, e
			}
			r := sourceImportRow{Table: table, Columns: append([]string(nil), columns...), Values: make([]sourceImportCell, len(columns))}
			for i, v := range values {
				r.Values[i], e = sourceImportCellValue(v)
				if e != nil {
					rows.Close()
					return nil, e
				}
				if columns[i] == "owner_user_id" && r.Values[i] != (sourceImportCell{"text", "local-owner"}) {
					rows.Close()
					return nil, workspaceError()
				}
			}
			out = append(out, r)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}
func workspaceHash(rows []sourceImportRow, files []workspacefiles.File, evidence map[string][]byte) string {
	return sourceImportHash(workspaceJSON(struct {
		Rows     []sourceImportRow
		Files    []workspacefiles.File
		Evidence map[string][]byte
	}{rows, files, evidence}))
}
func ReadWorkspace(ctx context.Context, root string, cipher *secrets.Cipher, binding *SourcePublicationBinding) (*WorkspaceSnapshot, error) {
	return readWorkspace(ctx, root, cipher, binding, false)
}

// ReadOrdinaryWorkspace reads definitions and skill files only. Historical
// external execution tables stay in the preserved source and grant no authority.
func ReadOrdinaryWorkspace(ctx context.Context, root string) (*WorkspaceSnapshot, error) {
	return readWorkspace(ctx, root, nil, nil, true)
}
func readWorkspace(ctx context.Context, root string, cipher *secrets.Cipher, binding *SourcePublicationBinding, ordinary bool) (out *WorkspaceSnapshot, resultErr error) {
	db, e := sqlite.Open(ctx, filepath.Join(root, "integrations.sqlite3"), true)
	if e != nil {
		return nil, e
	}
	s := &Store{db: db, root: root}
	defer func() {
		if resultErr != nil {
			db.Close()
		}
	}()
	if e = checkSourceImportTargetMode(ctx, db, ordinary); e != nil {
		return nil, e
	}
	if e = Check(ctx, db); e != nil {
		return nil, e
	}
	if binding != nil {
		ready, e := s.VerifySourceImportPublication(ctx, cipher, *binding)
		if e != nil {
			return nil, e
		}
		if !ready {
			return nil, workspaceError()
		}
	}
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, e
	}
	rows, e := workspaceRows(ctx, tx)
	tx.Rollback()
	if e != nil {
		return nil, e
	}
	files := []workspacefiles.File{}
	var bytes int64
	for _, r := range rows {
		if r.Table != "integration_skill_versions" {
			continue
		}
		id, version := sourceImportText(r, "skill_id"), sourceImportText(r, "version")
		members, e := s.skillArchiveMembers(ctx, id, version)
		if e != nil {
			return nil, e
		}
		var n int64
		for _, m := range members {
			n += m.Bytes
			bytes += m.Bytes
			files = append(files, workspacefiles.File{Path: "accounts/local-owner/integrations/skills/" + id + "/" + version + "/" + m.Path, SHA256: m.SHA256, Bytes: m.Bytes})
		}
		wantCount, e := sourceInteger(r, "file_count")
		if e != nil {
			return nil, e
		}
		wantBytes, e := sourceInteger(r, "expanded_bytes")
		if e != nil || int64(len(members)) != wantCount || n != wantBytes || bytes > 512<<20 || len(files) > 50000 {
			return nil, workspaceError()
		}
	}
	evidence := map[string][]byte{}
	for _, name := range []string{SourceImportPublicationName, ".source-integration-account-v1/intent.json", ".source-integration-account-v1/skill-originals.json", ".source-integration-account-v1/frozen/intent.json"} {
		raw, e := privatefile.Read(filepath.Join(root, name), 96<<20)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		evidence[name] = raw
	}
	// Include the exact old SQL completion receipt as private evidence, not as a
	// newly issued target authority. Old proof ciphertext remains recoverable via
	// the coordinator's target-encrypted source-key capsule.
	present, e := checkSourceImportReceiptTable(ctx, db)
	if e != nil {
		return nil, e
	}
	if present {
		receipt, e := sqlite.JSONRows(ctx, db, "SELECT * FROM "+sourceImportReceiptTable, nil)
		if e != nil {
			return nil, e
		}
		evidence["native-source-sql-receipt.json"] = workspaceJSON(receipt)
	}
	out = &WorkspaceSnapshot{store: s, rows: rows, files: files, evidence: evidence, sha: workspaceHash(rows, files, evidence)}
	if e = out.Check(ctx); e != nil {
		return nil, e
	}
	return out, nil
}
func (s *WorkspaceSnapshot) Check(ctx context.Context) error {
	if s == nil {
		return workspaceError()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.check(ctx)
}
func (s *WorkspaceSnapshot) check(ctx context.Context) error {
	if s.store == nil {
		return workspaceError()
	}
	tx, e := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	rows, e := workspaceRows(ctx, tx)
	tx.Rollback()
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(rows, s.rows) {
		return workspaceError()
	}
	for name, want := range s.evidence {
		if name == "native-source-sql-receipt.json" {
			got, e := sqlite.JSONRows(ctx, s.store.db, "SELECT * FROM "+sourceImportReceiptTable, nil)
			if e != nil || string(workspaceJSON(got)) != string(want) {
				return workspaceError()
			}
			continue
		}
		got, e := privatefile.Read(filepath.Join(s.store.root, name), 96<<20)
		if e != nil || string(got) != string(want) {
			return workspaceError()
		}
	}
	return workspacefiles.Verify(ctx, s.store.root, s.files)
}
func (s *WorkspaceSnapshot) Summary() WorkspaceSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[string]int{}
	for _, r := range s.rows {
		counts[r.Table]++
	}
	return WorkspaceSummary{s.sha, counts, len(s.files)}
}
func (s *WorkspaceSnapshot) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store != nil {
		s.store.Close()
		s.store = nil
	}
}
func workspaceSecret(table, column string) bool {
	return sourceSecretColumns[table][column] || table == "integration_mcp_servers" && column == "headers_ciphertext"
}

// ImportWorkspace targets an unpublished account only. The randomized plan is
// persisted before SQL. Current editable rows and immutable original evidence
// remain separate; no historical transfer or integration job is executed.
func (s *Store) ImportWorkspace(ctx context.Context, source *WorkspaceSnapshot, oldCipher, newCipher *secrets.Cipher, binding string) (WorkspaceReceipt, error) {
	if source == nil || !sourceImportSHA(binding) || oldCipher == nil || newCipher == nil {
		return WorkspaceReceipt{}, workspaceError()
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	if e := source.check(ctx); e != nil {
		return WorkspaceReceipt{}, e
	}
	oldDomain, e := oldCipher.SourceImportDomain()
	if e != nil {
		return WorkspaceReceipt{}, e
	}
	newDomain, e := newCipher.SourceImportDomain()
	if e != nil || newDomain == oldDomain {
		return WorkspaceReceipt{}, workspaceError()
	}
	p := workspacePlan{Version: 1, SourceSHA: source.sha, Binding: binding, Original: source.rows, Files: source.files, Evidence: source.evidence}
	raw, e := privatefile.Read(filepath.Join(s.root, workspacePlanFile), 128<<20)
	if e == nil {
		if json.Unmarshal(raw, &p) != nil || p.Version != 1 || p.SourceSHA != source.sha || p.Binding != binding || !reflect.DeepEqual(p.Original, source.rows) || !reflect.DeepEqual(p.Files, source.files) || !reflect.DeepEqual(p.Evidence, source.evidence) {
			return WorkspaceReceipt{}, workspaceError()
		}
	}
	if e != nil && !os.IsNotExist(e) {
		return WorkspaceReceipt{}, e
	}
	if os.IsNotExist(e) {
		if e = s.RequireEmpty(ctx); e != nil {
			return WorkspaceReceipt{}, e
		}
		if json.Unmarshal(workspaceJSON(source.rows), &p.Target) != nil {
			return WorkspaceReceipt{}, workspaceError()
		}
		for ri := range p.Target {
			r := &p.Target[ri]
			for i, c := range r.Columns {
				if !workspaceSecret(r.Table, c) {
					continue
				}
				cell := &r.Values[i]
				if cell.Kind != "text" {
					return WorkspaceReceipt{}, workspaceError()
				}
				if cell.Value != "" {
					plain, e := oldCipher.Decrypt(cell.Value)
					if e != nil {
						return WorkspaceReceipt{}, e
					}
					cell.Value, e = newCipher.Encrypt(plain)
					if e != nil {
						return WorkspaceReceipt{}, e
					}
				}
			}
		}
		if e = privatefile.JSON(filepath.Join(s.root, workspacePlanFile), p); e != nil {
			return WorkspaceReceipt{}, e
		}
	}
	// Validate that only known secret ciphertext changed in a persisted retry.
	if len(p.Original) != len(p.Target) {
		return WorkspaceReceipt{}, workspaceError()
	}
	for ri, original := range p.Original {
		target := p.Target[ri]
		if original.Table != target.Table || !reflect.DeepEqual(original.Columns, target.Columns) || len(original.Values) != len(target.Values) {
			return WorkspaceReceipt{}, workspaceError()
		}
		for i, c := range original.Columns {
			a, b := original.Values[i], target.Values[i]
			if !workspaceSecret(original.Table, c) || a.Value == "" {
				if a != b {
					return WorkspaceReceipt{}, workspaceError()
				}
				continue
			}
			plain, e := oldCipher.Decrypt(a.Value)
			if e != nil {
				return WorkspaceReceipt{}, e
			}
			back, e := newCipher.Decrypt(b.Value)
			if e != nil || back != plain {
				return WorkspaceReceipt{}, workspaceError()
			}
		}
	}
	archive := filepath.Join(s.root, "workspace-originals")
	if e = os.MkdirAll(archive, 0700); e != nil {
		return WorkspaceReceipt{}, e
	}
	if e = workspacefiles.Copy(ctx, source.store.root, archive, p.Files); e != nil {
		return WorkspaceReceipt{}, e
	}
	if e = workspacefiles.Copy(ctx, source.store.root, s.root, p.Files); e != nil {
		return WorkspaceReceipt{}, e
	}
	current, e := workspaceRows(ctx, s.db)
	if e != nil {
		return WorkspaceReceipt{}, e
	}
	if len(current) == 0 {
		e = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
			if e := sourceImportTargetUnused(ctx, tx); e != nil {
				return e
			}
			for _, r := range p.Target {
				if e := checkSourceAccountColumns(ctx, tx, r); e != nil {
					return e
				}
				columns := make([]string, len(r.Columns))
				marks := make([]string, len(columns))
				values := make([]any, len(columns))
				for i, c := range r.Columns {
					columns[i] = sourceImportQuote(c)
					marks[i] = "?"
					var e error
					values[i], e = sourceAccountSQLValue(r.Values[i])
					if e != nil {
						return e
					}
				}
				result, e := tx.ExecContext(ctx, "INSERT INTO "+sourceImportQuote(r.Table)+"("+strings.Join(columns, ",")+") VALUES("+strings.Join(marks, ",")+")", values...)
				if e != nil {
					return e
				}
				n, e := result.RowsAffected()
				if e != nil || n != 1 {
					return workspaceError()
				}
			}
			got, e := workspaceRows(ctx, tx)
			if e != nil {
				return e
			}
			if !reflect.DeepEqual(got, p.Target) {
				return workspaceError()
			}
			return source.check(ctx)
		})
	} else if !reflect.DeepEqual(current, p.Target) {
		return WorkspaceReceipt{}, workspaceError()
	}
	if e != nil {
		return WorkspaceReceipt{}, e
	}
	if e = source.check(ctx); e != nil {
		return WorkspaceReceipt{}, e
	}
	got, e := workspaceRows(ctx, s.db)
	if e != nil || !reflect.DeepEqual(got, p.Target) {
		return WorkspaceReceipt{}, workspaceError()
	}
	counts := map[string]int{}
	for _, r := range p.Target {
		counts[r.Table]++
	}
	return WorkspaceReceipt{Version: 1, State: "verified_unpublished", SourceSHA256: p.SourceSHA, PlanSHA256: sourceImportHash(workspaceJSON(p)), BindingSHA256: p.Binding, Rows: counts, SkillFiles: len(p.Files)}, nil
}

// VerifyWorkspaceArchive verifies the immutable handover witness and archived
// original files. Enabled users may subsequently edit/delete native rows/files.
func VerifyWorkspaceArchive(ctx context.Context, root, expectedPlan string) error {
	raw, e := privatefile.Read(filepath.Join(root, workspacePlanFile), 128<<20)
	if e != nil {
		return e
	}
	var p workspacePlan
	if json.Unmarshal(raw, &p) != nil || p.Version != 1 || sourceImportHash(workspaceJSON(p)) != expectedPlan || workspaceHash(p.Original, p.Files, p.Evidence) != p.SourceSHA {
		return workspaceError()
	}
	return workspacefiles.Verify(ctx, filepath.Join(root, "workspace-originals"), p.Files)
}
