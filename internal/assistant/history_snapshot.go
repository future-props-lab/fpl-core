package assistant

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/internal/workspacefiles"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type HistoryArchiveConfig struct {
	Root, SourceOwner, Account, TempDir string
	Receipt                             sourcebusiness.TreeArchiveReceipt
}
type historyWorkspace struct {
	Conversation, SourceRoot string
	Files                    []workspacefiles.File
}
type HistorySnapshot struct {
	artifacts           map[string][]byte
	rows, evidence      []historyRow
	workspaces          []historyWorkspace
	owner, account, sha string
	check               func(context.Context) error
}
type HistorySummary struct {
	SHA256      string
	Rows        map[string]int
	Files       int
	UnknownJobs int
}

func (HistorySnapshot) Format(w fmt.State, _ rune) {
	io.WriteString(w, "[private assistant history snapshot]")
}
func (HistorySnapshot) MarshalJSON() ([]byte, error) { return nil, historyConflict() }
func historyConflict() error {
	return fmt.Errorf("助手历史来源、账号或文件闭包未确认；原记录与未知任务保持保留")
}
func historyHash(v any) string { h := sha256.Sum256(historyBytes(v)); return hex.EncodeToString(h[:]) }
func (s *HistorySnapshot) Summary() HistorySummary {
	out := HistorySummary{SHA256: s.sha, Rows: map[string]int{}}
	for _, r := range s.rows {
		out.Rows[r.Table]++
		if r.Table == "amadeus_native_jobs" && r.text("status") == "unknown" {
			out.UnknownJobs++
		}
	}
	for _, w := range s.workspaces {
		out.Files += len(w.Files)
	}
	return out
}
func (s *HistorySnapshot) Check(ctx context.Context) error {
	if s == nil || s.check == nil {
		return historyConflict()
	}
	return s.check(ctx)
}
func historyWorkspaces(ctx context.Context, root, prefix string, rows []historyRow, complete bool) ([]historyWorkspace, error) {
	out := []historyWorkspace{}
	allowed := map[string]bool{}
	for _, row := range rows {
		if row.Table == "amadeus_conversations" {
			allowed[row.text("id")] = true
		}
	}
	exists, err := privatefile.DirectoryExists(root, prefix)
	if err != nil {
		return nil, err
	}
	if exists && complete {
		entries, err := os.ReadDir(filepath.Join(root, prefix))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !allowed[entry.Name()] {
				return nil, historyConflict()
			}
		}
	}
	for _, r := range rows {
		if r.Table != "amadeus_conversations" {
			continue
		}
		id := r.text("id")
		if _, e := workspacePath(id); e != nil {
			return nil, e
		}
		source := filepath.Join(root, prefix, id)
		exists, e := privatefile.DirectoryExists(root, filepath.ToSlash(filepath.Join(prefix, id)))
		if e != nil {
			return nil, e
		}
		w := historyWorkspace{Conversation: id, SourceRoot: source, Files: []workspacefiles.File{}}
		if exists {
			entries, e := os.ReadDir(source)
			if e != nil {
				return nil, e
			}
			for _, entry := range entries {
				name := entry.Name()
				if name != "imports" && name != "outputs" && name != "scripts" && name != "skills" {
					return nil, historyConflict()
				}
				files, e := workspacefiles.Snapshot(ctx, source, name, 10000, 512<<20, 64<<20)
				if e != nil {
					return nil, e
				}
				w.Files = append(w.Files, files...)
			}
		}
		out = append(out, w)
	}
	return out, nil
}
func historyValidate(rows []historyRow, owner string) error {
	conversations := map[string]bool{}
	runs := map[string]bool{}
	for _, r := range rows {
		if r.text("owner_user_id") != owner {
			return historyConflict()
		}
		if u := r.text("user_id"); u != "" && u != owner {
			return historyConflict()
		}
		if r.Table == "amadeus_conversations" {
			conversations[r.text("id")] = true
		}
		if r.Table == "amadeus_runs" {
			runs[r.text("id")] = true
		}
	}
	for _, r := range rows {
		if id := r.text("conversation_id"); id != "" && !conversations[id] {
			return historyConflict()
		}
		if id := r.text("run_id"); id != "" && r.Table != "amadeus_import_receipts" && !runs[id] {
			return historyConflict()
		}
	}
	return nil
}
func ReadArchivedHistory(ctx context.Context, q HistoryArchiveConfig) (*HistorySnapshot, error) {
	if q.SourceOwner == "" || strings.ContainsAny(q.SourceOwner, "/\\\x00") || q.Account != q.SourceOwner || q.Receipt.Provider != "fpl-core-amadeus-history" || len(q.Receipt.ManifestSHA256) != 64 {
		return nil, historyConflict()
	}
	s := &HistorySnapshot{owner: q.SourceOwner, account: q.Account}
	e := sourcebusiness.WithArchivedDatabase(ctx, sourcebusiness.ArchivedDatabaseRequest{Root: q.Root, Receipt: q.Receipt, Database: "service.db", TempDir: q.TempDir}, func(db *sql.DB, _ sourcebusiness.Binding) error {
		if e := sqlite.Check(ctx, db, "amadeus", SourceMigrations()); e != nil {
			return e
		}
		var e error
		s.rows, e = historyRows(ctx, db, q.SourceOwner, historyTables)
		return e
	})
	if e != nil {
		return nil, e
	}
	if e = historyValidate(s.rows, q.SourceOwner); e != nil {
		return nil, e
	}
	s.workspaces, e = historyWorkspaces(ctx, filepath.Join(q.Root, "files"), "accounts/"+q.SourceOwner+"/amadeus", s.rows, true)
	if e != nil {
		return nil, e
	}
	s.sha = historyHash(struct {
		Rows    []historyRow
		Files   []historyWorkspace
		Receipt sourcebusiness.TreeArchiveReceipt
	}{s.rows, s.workspaces, q.Receipt})
	s.check = func(ctx context.Context) error {
		actual, e := sourcebusiness.VerifyTree(ctx, q.Root, q.Receipt.PlanSHA256)
		if e != nil || actual != q.Receipt {
			return historyConflict()
		}
		for _, w := range s.workspaces {
			if len(w.Files) > 0 {
				if e = workspacefiles.Verify(ctx, w.SourceRoot, w.Files); e != nil {
					return e
				}
			}
		}
		return ctx.Err()
	}
	if e = s.Check(ctx); e != nil {
		return nil, e
	}
	return s, nil
}

type historyNativeState struct {
	Rows, Evidence []historyRow
	Artifacts      map[string][]byte
}

func ReadNativeHistory(ctx context.Context, root, account string) (*HistorySnapshot, error) {
	if account == "" || strings.ContainsAny(account, "/\\\x00") {
		return nil, historyConflict()
	}
	read := func(ctx context.Context) (historyNativeState, error) {
		var out historyNativeState
		db, e := sqlite.Open(ctx, filepath.Join(root, "amadeus.sqlite3"), true)
		if e != nil {
			return out, e
		}
		defer db.Close()
		if e = Check(ctx, db); e != nil {
			return out, e
		}
		tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			return out, e
		}
		defer tx.Rollback()
		out.Rows, e = historyRows(ctx, tx, account, historyTables)
		if e != nil {
			return out, e
		}
		out.Evidence, e = historyRows(ctx, tx, account, []string{"amadeus_go_workspace_deletions", "amadeus_go_run_ownership", "amadeus_go_action_ownership"})
		if e != nil {
			return out, e
		}
		out.Artifacts = map[string][]byte{}
		entries, e := os.ReadDir(root)
		if e != nil {
			return out, e
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), actionOutcomePrefix) {
				continue
			}
			raw, e := privatefile.Read(filepath.Join(root, entry.Name()), 16<<20)
			if e != nil {
				return out, e
			}
			var receipt actionOutcomeReceipt
			if json.Unmarshal(raw, &receipt) != nil || receipt.Schema != actionOutcomeSchema || receipt.Owner != account || receipt.User != account {
				return out, historyConflict()
			}
			out.Artifacts[entry.Name()] = raw
		}
		return out, nil
	}
	state, e := read(ctx)
	if e != nil {
		return nil, e
	}
	if e = historyValidate(state.Rows, account); e != nil {
		return nil, e
	}
	files, e := historyWorkspaces(ctx, root, "workspaces", state.Rows, true)
	if e != nil {
		return nil, e
	}
	s := &HistorySnapshot{rows: state.Rows, evidence: state.Evidence, artifacts: state.Artifacts, workspaces: files, owner: account, account: account}
	s.sha = historyHash(struct {
		State historyNativeState
		Files []historyWorkspace
	}{state, files})
	s.check = func(ctx context.Context) error {
		now, e := read(ctx)
		if e != nil || historyHash(now) != historyHash(state) {
			return historyConflict()
		}
		current, e := historyWorkspaces(ctx, root, "workspaces", state.Rows, true)
		if e != nil || historyHash(current) != historyHash(files) {
			return historyConflict()
		}
		return ctx.Err()
	}
	return s, nil
}
