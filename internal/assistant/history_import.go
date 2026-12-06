package assistant

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/workspacefiles"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"strings"
)

const historyPlanName = ".public-history-import.json"
const historyMarkerDDL = `CREATE TABLE amadeus_go_history_conversations(id TEXT PRIMARY KEY,owner_user_id TEXT NOT NULL,plan_sha256 TEXT NOT NULL);`
const historyJobsDDL = `CREATE TABLE amadeus_go_history_jobs(id TEXT PRIMARY KEY,owner_user_id TEXT NOT NULL,plan_sha256 TEXT NOT NULL);`
const historyReceiptDDL = `CREATE TABLE amadeus_go_history_receipt(id TEXT PRIMARY KEY,binding TEXT NOT NULL,plan_sha256 TEXT NOT NULL);`

type HistoryReceipt struct {
	Version                          int
	State, BindingSHA256, PlanSHA256 string
	Sources                          []string
	Rows                             map[string]int
	Files, UnknownJobs               int
}
type historyImportPlan struct {
	Version             int
	Binding, Account    string
	Sources             []string
	Original, Projected []historyRow
	Workspaces          []historyWorkspace
	Evidence            []historyRow
	Artifacts           map[string][]byte
}

func (s *Store) HistoryReadOnly(id string) bool { return s.historical[id] }
func (r Records) requireWritableHistory(id string) error {
	if r.store.HistoryReadOnly(id) {
		return fault.New(409, "historical_readonly", "这段已迁入历史仅供核对；原状态与未知任务保留，请新建对话继续使用")
	}
	return nil
}
func (s *Store) loadHistory(ctx context.Context) error {
	s.historical = map[string]bool{}
	s.historyImported = false
	var n int
	if e := s.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='amadeus_go_history_conversations'").Scan(&n); e != nil {
		return e
	}
	if n == 0 {
		return nil
	}
	s.historyImported = true
	for _, ddl := range []string{historyMarkerDDL, historyJobsDDL, historyReceiptDDL} {
		name := strings.Fields(ddl)[2]
		name = strings.Split(name, "(")[0]
		var got string
		if e := s.db.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&got); e != nil || strings.TrimSuffix(got, ";") != strings.TrimSuffix(ddl, ";") {
			return historyConflict()
		}
	}
	rows, e := s.db.QueryContext(ctx, "SELECT id FROM amadeus_go_history_conversations")
	if e != nil {
		return e
	}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		s.historical[id] = true
	}
	e = rows.Err()
	rows.Close()
	return e
}
func historyPlan(root string) (historyImportPlan, string, error) {
	var out historyImportPlan
	raw, e := privatefile.Read(filepath.Join(root, historyPlanName), 128<<20)
	if e != nil {
		return out, "", e
	}
	if json.Unmarshal(raw, &out) != nil || !bytes.Equal(raw, historyBytes(out)) || out.Version != 1 || out.Account == "" || len(out.Binding) != 64 {
		return out, "", historyConflict()
	}
	return out, historyHash(out), nil
}
func historyReceipt(p historyImportPlan, sha string) HistoryReceipt {
	r := HistoryReceipt{Version: 1, State: "committed_observation_only", BindingSHA256: p.Binding, PlanSHA256: sha, Sources: p.Sources, Rows: map[string]int{}}
	for _, x := range p.Projected {
		r.Rows[x.Table]++
		if x.Table == "amadeus_native_jobs" && x.text("status") == "unknown" {
			r.UnknownJobs++
		}
	}
	for _, w := range p.Workspaces {
		r.Files += len(w.Files)
	}
	return r
}
func (s *Store) ImportHistory(ctx context.Context, sources []*HistorySnapshot, binding, account string) (HistoryReceipt, error) {
	var empty HistoryReceipt
	if len(binding) != 64 || account == "" || len(sources) < 1 {
		return empty, historyConflict()
	}
	p := historyImportPlan{Version: 1, Binding: binding, Account: account, Sources: []string{}, Original: []historyRow{}, Projected: []historyRow{}, Workspaces: []historyWorkspace{}, Evidence: []historyRow{}, Artifacts: map[string][]byte{}}
	seen := map[string]bool{}
	for _, source := range sources {
		if source.account != account {
			return empty, historyConflict()
		}
		if e := source.Check(ctx); e != nil {
			return empty, e
		}
		p.Sources = append(p.Sources, source.sha)
		for _, r := range source.rows {
			key := r.Table + ":" + r.text("id")
			if r.Table == "amadeus_import_receipts" || r.Table == "amadeus_fork_receipts" {
				key = string(historyBytes(r))
			}
			if seen[key] {
				return empty, historyConflict()
			}
			seen[key] = true
			p.Original = append(p.Original, r)
			projected := historyRow{Table: r.Table, Columns: append([]string{}, r.Columns...), Values: append([]historyCell{}, r.Values...)}
			if r.Table == "amadeus_runs" {
				for i, c := range projected.Columns {
					if c == "active_owner_key" {
						projected.Values[i] = historyCell{Kind: "null"}
					}
				}
			}
			p.Projected = append(p.Projected, projected)
		}
		p.Workspaces = append(p.Workspaces, source.workspaces...)
		p.Evidence = append(p.Evidence, source.evidence...)
		for name, raw := range source.artifacts {
			key := source.sha + "/" + name
			if _, found := p.Artifacts[key]; found {
				return empty, historyConflict()
			}
			p.Artifacts[key] = raw
		}
	}
	sha := historyHash(p)
	path := filepath.Join(s.root, historyPlanName)
	if raw, e := privatefile.Read(path, 128<<20); e == nil {
		if !bytes.Equal(raw, historyBytes(p)) {
			return empty, historyConflict()
		}
		var n int
		e = s.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='amadeus_go_history_receipt'").Scan(&n)
		if e != nil {
			return empty, e
		}
		if n == 1 {
			var got string
			e = s.db.QueryRowContext(ctx, "SELECT plan_sha256 FROM amadeus_go_history_receipt WHERE id='source'").Scan(&got)
			if e == nil {
				if got != sha {
					return empty, historyConflict()
				}
				if e = VerifyHistory(ctx, s.root, binding, sha); e != nil {
					return empty, e
				}
				return historyReceipt(p, sha), nil
			}
			if e != sql.ErrNoRows {
				return empty, e
			}
		}
	} else if !os.IsNotExist(e) {
		return empty, e
	} else {
		for _, r := range p.Projected {
			if r.Table == "amadeus_conversations" {
				var n int
				if e = s.db.QueryRowContext(ctx, "SELECT count(*) FROM amadeus_conversations WHERE id=?", r.text("id")).Scan(&n); e != nil || n != 0 {
					return empty, historyConflict()
				}
				exists, e := privatefile.DirectoryExists(s.root, "workspaces/"+r.text("id"))
				if e != nil || exists {
					return empty, historyConflict()
				}
			}
		}
		if e = privatefile.Write(path, historyBytes(p)); e != nil {
			return empty, e
		}
	}
	for _, w := range p.Workspaces {
		if len(w.Files) == 0 {
			continue
		}
		dir, e := privatefile.OpenDirectory(s.root, "workspaces/"+w.Conversation, true)
		if e != nil {
			return empty, e
		}
		dir.Close()
		target := filepath.Join(s.root, "workspaces", w.Conversation)
		if e = workspacefiles.Copy(ctx, w.SourceRoot, target, w.Files); e != nil {
			return empty, e
		}
		archive, e := privatefile.OpenDirectory(s.root, "history-originals/"+w.Conversation, true)
		if e != nil {
			return empty, e
		}
		archive.Close()
		if e = workspacefiles.Copy(ctx, w.SourceRoot, filepath.Join(s.root, "history-originals", w.Conversation), w.Files); e != nil {
			return empty, e
		}
	}
	for _, source := range sources {
		if e := source.Check(ctx); e != nil {
			return empty, e
		}
	}
	e := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); e != nil {
			return e
		}
		for _, ddl := range []string{historyMarkerDDL, historyJobsDDL, historyReceiptDDL} {
			name := strings.Split(strings.Fields(ddl)[2], "(")[0]
			var n int
			if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&n); e != nil {
				return e
			}
			if n == 0 {
				if _, e := tx.ExecContext(ctx, ddl); e != nil {
					return e
				}
			}
		}
		for _, r := range p.Projected {
			if e := historyInsert(ctx, tx, r); e != nil {
				return e
			}
		}
		for _, r := range p.Projected {
			table := ""
			if r.Table == "amadeus_conversations" {
				table = "amadeus_go_history_conversations"
			}
			if r.Table == "amadeus_native_jobs" {
				table = "amadeus_go_history_jobs"
			}
			if table != "" {
				if _, e := tx.ExecContext(ctx, "INSERT INTO "+table+" VALUES(?,?,?)", r.text("id"), account, sha); e != nil {
					return e
				}
			}
		}
		if e := historyTriggers(ctx, tx); e != nil {
			return e
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO amadeus_go_history_receipt VALUES('source',?,?)", binding, sha); e != nil {
			return e
		}
		for _, source := range sources {
			if e := source.Check(ctx); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		return empty, e
	}
	if e = s.loadHistory(ctx); e != nil {
		return empty, e
	}
	if e = VerifyHistory(ctx, s.root, binding, sha); e != nil {
		return empty, e
	}
	return historyReceipt(p, sha), nil
}
func historyTriggers(ctx context.Context, tx *sql.Tx) error {
	for _, table := range historyTables {
		if table == "amadeus_import_receipts" {
			continue
		}
		key := "conversation_id"
		switch table {
		case "amadeus_conversations":
			key = "id"
		case "amadeus_native_jobs":
			key = "id"
		case "amadeus_run_events", "amadeus_run_instructions":
			key = "run_id"
		}
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			row := "NEW"
			if op != "INSERT" {
				row = "OLD"
			}
			condition := "EXISTS(SELECT 1 FROM amadeus_go_history_conversations WHERE id=" + row + "." + key + ")"
			if table == "amadeus_native_jobs" {
				condition = "EXISTS(SELECT 1 FROM amadeus_go_history_jobs WHERE id=" + row + ".id)"
			} else if key == "run_id" {
				condition = "EXISTS(SELECT 1 FROM amadeus_go_history_conversations h JOIN amadeus_runs r ON r.conversation_id=h.id WHERE r.id=" + row + ".run_id)"
			}
			name := table + "_historical_" + strings.ToLower(op)
			sql := "CREATE TRIGGER IF NOT EXISTS " + name + " BEFORE " + op + " ON " + table + " WHEN " + condition + " BEGIN SELECT RAISE(ABORT,'historical_readonly'); END"
			if _, e := tx.ExecContext(ctx, sql); e != nil {
				return e
			}
		}
	}
	return nil
}
func VerifyHistory(ctx context.Context, root, binding, expectedSHA string) error {
	p, sha, e := historyPlan(root)
	if e != nil || sha != expectedSHA || p.Binding != binding {
		return historyConflict()
	}
	db, e := sqlite.Open(ctx, filepath.Join(root, "amadeus.sqlite3"), true)
	if e != nil {
		return e
	}
	defer db.Close()
	var got string
	if e = db.QueryRowContext(ctx, "SELECT plan_sha256 FROM amadeus_go_history_receipt WHERE id='source' AND binding=?", binding).Scan(&got); e != nil || got != sha {
		return historyConflict()
	}

	for _, row := range p.Projected {
		conditions := []string{}
		args := []any{}
		for i, column := range row.Columns {
			cell := row.Values[i]
			value, err := cell.sql()
			if err != nil {
				return err
			}
			conditions = append(conditions, "typeof("+historyQuote(column)+")=? AND "+historyQuote(column)+" IS ?")
			args = append(args, cell.Kind, value)
		}
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+historyQuote(row.Table)+" WHERE "+strings.Join(conditions, " AND "), args...).Scan(&count); err != nil || count != 1 {
			return historyConflict()
		}
	}

	for _, prefix := range []string{"workspaces", "history-originals"} {
		current, err := historyWorkspaces(ctx, root, prefix, p.Projected, prefix == "history-originals")
		if err != nil {
			return err
		}
		for _, w := range current {
			for _, expected := range p.Workspaces {
				if w.Conversation == expected.Conversation && string(historyBytes(w.Files)) != string(historyBytes(expected.Files)) {
					return historyConflict()
				}
			}
		}
	}
	for _, w := range p.Workspaces {
		if len(w.Files) > 0 {
			if e = workspacefiles.Verify(ctx, filepath.Join(root, "workspaces", w.Conversation), w.Files); e != nil {
				return e
			}
			if e = workspacefiles.Verify(ctx, filepath.Join(root, "history-originals", w.Conversation), w.Files); e != nil {
				return e
			}
		}
	}
	return nil
}
func (s *Store) HistorySummary(ctx context.Context) (HistoryReceipt, error) {
	p, sha, e := historyPlan(s.root)
	if e != nil {
		return HistoryReceipt{}, e
	}
	if e = VerifyHistory(ctx, s.root, p.Binding, sha); e != nil {
		return HistoryReceipt{}, e
	}
	return historyReceipt(p, sha), nil
}
