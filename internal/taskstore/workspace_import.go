package taskstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/future-props-lab/fpl-core/internal/lockset"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const workspacePlanName = ".workspace-handover-v1.json"
const workspaceReceiptKey = "_workspace_handover_v1"
const workspaceObservationKey = "go_workspace_observation"
const workspacePlanLimit = 256 << 20

var workspaceImportLocks lockset.Locker

// WorkspaceImportBinding binds an offline, provider-verified component to one
// account, published application installation and new private key domain.
// It is not an execution permit or a substitute for the coordinator's proof.
type WorkspaceImportBinding struct{ AccountSHA256, PublicationSHA256, TargetKeyDomain string }
type WorkspaceImportReceipt struct {
	State            string `json:"state"`
	SourceSHA256     string `json:"source_sha256"`
	PlanSHA256       string `json:"plan_sha256"`
	Configs          int    `json:"configs"`
	Tasks            int    `json:"tasks"`
	PendingArtifacts int    `json:"pending_artifacts"`
}
type workspaceImportPlan struct {
	Version          int
	Binding          WorkspaceImportBinding
	SourceSHA        string
	Original, Target workspaceState
}

func (p workspaceImportPlan) receipt() WorkspaceImportReceipt {
	raw, _ := json.Marshal(p)
	return WorkspaceImportReceipt{State: "committed_observation_only", SourceSHA256: p.SourceSHA, PlanSHA256: sourceConfigHash(raw), Configs: len(p.Target.Configs), Tasks: len(p.Target.Tasks), PendingArtifacts: len(p.Original.Artifacts)}
}
func hasWorkspaceObservation(t Task) bool { _, ok := t.extra[workspaceObservationKey]; return ok }
func workspaceObservation(raw, sha string) (string, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil || fields == nil {
		return "", workspaceSnapshotConflict()
	}
	if _, exists := fields[workspaceObservationKey]; exists {
		return "", workspaceSnapshotConflict()
	}
	fields[workspaceObservationKey], _ = json.Marshal(sha)
	out, err := json.Marshal(fields)
	return string(out), err
}
func (p workspaceImportPlan) validate() error {
	if p.Version != 1 || !sourceConfigSHA(p.SourceSHA) || !sourceConfigSHA(p.Binding.AccountSHA256) || !sourceConfigSHA(p.Binding.PublicationSHA256) || !sourceConfigSHA(p.Binding.TargetKeyDomain) || sourceConfigHash(mustWorkspaceJSON(p.Original)) != p.SourceSHA {
		return workspaceSnapshotConflict()
	}
	// Only config ciphertext and the explicit observation marker may differ.
	expected := p.Original
	expected.Configs = p.Target.Configs
	if len(expected.Configs) != len(p.Original.Configs) {
		return workspaceSnapshotConflict()
	}
	for i, row := range expected.Configs {
		original := p.Original.Configs[i]
		if row.ID != original.ID || row.Revision != original.Revision || !json.Valid([]byte(row.Value)) {
			return workspaceSnapshotConflict()
		}
	}
	expected.Tasks = slices.Clone(p.Original.Tasks)
	for i := range expected.Tasks {
		raw, err := workspaceObservation(expected.Tasks[i].Value, p.SourceSHA)
		if err != nil {
			return err
		}
		expected.Tasks[i].Value = raw
	}
	if workspaceStateHash(expected) != workspaceStateHash(p.Target) {
		return workspaceSnapshotConflict()
	}
	return nil
}
func mustWorkspaceJSON(v any) []byte { raw, _ := json.Marshal(v); return raw }
func readWorkspacePlan(root string) (*workspaceImportPlan, error) {
	raw, err := privatefile.Read(filepath.Join(root, workspacePlanName), workspacePlanLimit)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p workspaceImportPlan
	if json.Unmarshal(raw, &p) != nil || p.validate() != nil {
		return nil, workspaceSnapshotConflict()
	}
	return &p, nil
}

// ImportWorkspace runs only on an unpublished, empty target component. The
// entire randomized plan is persisted before any SQL write. Retries inspect
// this same plan and receipt; they never regenerate ciphertext or overwrite.
// Original task/outcome bytes remain in the private plan. Task projections are
// permanently observation-only and pending artifacts never enter live scanners.
func (s *Store) ImportWorkspace(ctx context.Context, source *WorkspaceSnapshot, binding WorkspaceImportBinding, transform func(string, json.RawMessage) (json.RawMessage, error)) (WorkspaceImportReceipt, error) {
	if source == nil || transform == nil || s.root == "" {
		return WorkspaceImportReceipt{}, workspaceSnapshotConflict()
	}
	unlock, err := workspaceImportLocks.Acquire(ctx, s.root)
	if err != nil {
		return WorkspaceImportReceipt{}, err
	}
	defer unlock()
	source.mu.Lock()
	defer source.mu.Unlock()
	if source.source == nil || source.source.root == s.root {
		return WorkspaceImportReceipt{}, workspaceSnapshotConflict()
	}
	check := func() error {
		current, err := source.source.workspaceState(ctx, source.state.Application)
		if err != nil || workspaceStateHash(current) != source.hash {
			return workspaceSnapshotConflict()
		}
		return ctx.Err()
	}
	if err := check(); err != nil {
		return WorkspaceImportReceipt{}, err
	}
	p, err := readWorkspacePlan(s.root)
	if err != nil {
		return WorkspaceImportReceipt{}, err
	}
	sha := sourceConfigHash(mustWorkspaceJSON(source.state))
	if p != nil {
		if p.Binding != binding || p.SourceSHA != sha {
			return WorkspaceImportReceipt{}, workspaceSnapshotConflict()
		}
	} else {
		if err = sourceConfigsUnused(ctx, s.db); err != nil {
			return WorkspaceImportReceipt{}, err
		}
		var original workspaceState
		if json.Unmarshal(mustWorkspaceJSON(source.state), &original) != nil {
			return WorkspaceImportReceipt{}, workspaceSnapshotConflict()
		}
		var target workspaceState
		if json.Unmarshal(mustWorkspaceJSON(original), &target) != nil {
			return WorkspaceImportReceipt{}, workspaceSnapshotConflict()
		}
		for i := range target.Configs {
			row := &target.Configs[i]
			raw, e := transform(row.ID, json.RawMessage(row.Value))
			if e != nil {
				return WorkspaceImportReceipt{}, e
			}
			row.Value = string(raw)
		}
		for i := range target.Tasks {
			target.Tasks[i].Value, err = workspaceObservation(target.Tasks[i].Value, sha)
			if err != nil {
				return WorkspaceImportReceipt{}, err
			}
		}
		p = &workspaceImportPlan{Version: 1, Binding: binding, SourceSHA: sha, Original: original, Target: target}
		if err = p.validate(); err != nil {
			return WorkspaceImportReceipt{}, err
		}
		raw := mustWorkspaceJSON(p)
		if len(raw) > workspacePlanLimit {
			return WorkspaceImportReceipt{}, workspaceSnapshotConflict()
		}
		if err = check(); err != nil {
			return WorkspaceImportReceipt{}, err
		}
		if err = privatefile.Write(filepath.Join(s.root, workspacePlanName), raw); err != nil {
			return WorkspaceImportReceipt{}, err
		}
	}
	receipt := p.receipt()
	uncertain := receipt
	uncertain.State = "unconfirmed"
	if done, e := workspaceStored(ctx, s.db, *p, true); e != nil {
		return uncertain, e
	} else if done {
		return receipt, check()
	}
	if err = sourceConfigsUnused(ctx, s.db); err != nil {
		return uncertain, err
	}
	if err = s.copyWorkspaceResources(ctx, source.source, *p); err != nil {
		return uncertain, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := sourceConfigsUnused(ctx, tx); err != nil {
			return err
		}
		one := func(query string, args ...any) error {
			v, e := tx.ExecContext(ctx, query, args...)
			if e != nil {
				return e
			}
			n, e := v.RowsAffected()
			if e != nil || n != 1 {
				return workspaceSnapshotConflict()
			}
			return nil
		}
		for _, r := range p.Target.Configs {
			if err := one("INSERT INTO configs VALUES(?,?,?)", r.ID, r.Revision, r.Value); err != nil {
				return err
			}
		}
		for _, r := range p.Target.Tasks {
			if err := one("INSERT INTO tasks VALUES(?,?,?,?,?,?)", r.ID, r.Scope, r.RequestID, r.Fingerprint, r.Status, r.Value); err != nil {
				return err
			}
		}
		for _, r := range p.Target.Events {
			if err := one("INSERT INTO events VALUES(?,?,?,?,?)", r.Sequence, r.TaskID, r.Kind, r.Value, r.Created); err != nil {
				return err
			}
		}
		for _, r := range p.Target.Resources {
			if err := one("INSERT INTO resources VALUES(?,?)", r.ID, r.Value); err != nil {
				return err
			}
		}
		if err := one("INSERT INTO configs VALUES(?,0,?)", workspaceReceiptKey, string(mustWorkspaceJSON(receipt))); err != nil {
			return err
		}
		done, e := workspaceStored(ctx, tx, *p, true)
		if e != nil {
			return e
		}
		if !done {
			return workspaceSnapshotConflict()
		}
		return check()
	})
	if err != nil {
		return uncertain, err
	}
	return receipt, check()
}

type workspaceQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func workspaceStored(ctx context.Context, q workspaceQuery, p workspaceImportPlan, configs bool) (bool, error) {
	var revision int64
	var raw string
	err := q.QueryRowContext(ctx, "SELECT revision,value FROM configs WHERE id=?", workspaceReceiptKey).Scan(&revision, &raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if revision != 0 || raw != string(mustWorkspaceJSON(p.receipt())) {
		return false, workspaceSnapshotConflict()
	}
	if configs {
		for _, r := range p.Target.Configs {
			if err = q.QueryRowContext(ctx, "SELECT revision,value FROM configs WHERE id=?", r.ID).Scan(&revision, &raw); err != nil || revision != r.Revision || raw != r.Value {
				return false, workspaceSnapshotConflict()
			}
		}
	}
	for _, r := range p.Target.Tasks {
		var row workspaceTask
		if err = q.QueryRowContext(ctx, "SELECT id,scope,request_id,fingerprint,status,value FROM tasks WHERE id=?", r.ID).Scan(&row.ID, &row.Scope, &row.RequestID, &row.Fingerprint, &row.Status, &row.Value); err != nil || row != r {
			return false, workspaceSnapshotConflict()
		}
		var count int
		if err = q.QueryRowContext(ctx, "SELECT count(*) FROM events WHERE task_id=?", r.ID).Scan(&count); err != nil {
			return false, err
		}
		want := 0
		for _, e := range p.Target.Events {
			if e.TaskID == r.ID {
				want++
			}
		}
		if count != want {
			return false, workspaceSnapshotConflict()
		}
	}
	for _, r := range p.Target.Events {
		var row workspaceEvent
		if err = q.QueryRowContext(ctx, "SELECT seq,task_id,kind,value,created FROM events WHERE seq=?", r.Sequence).Scan(&row.Sequence, &row.TaskID, &row.Kind, &row.Value, &row.Created); err != nil || row != r {
			return false, workspaceSnapshotConflict()
		}
	}
	if configs {
		for table, want := range map[string]int{"configs": len(p.Target.Configs) + 1, "tasks": len(p.Target.Tasks), "events": len(p.Target.Events), "resources": len(p.Target.Resources)} {
			var count int
			if err = q.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
				return false, err
			}
			if count != want {
				return false, workspaceSnapshotConflict()
			}
		}
	}
	return true, nil
}

// VerifiedWorkspaceObservations distinguishes immutable imported evidence from
// live workers. It grants no execution permission and does not settle a task.
// Missing/changed proofs fail closed, including when stopping an unopened store.
func (s *Store) VerifiedWorkspaceObservations(ctx context.Context) (map[string]bool, error) {
	return workspaceObservations(ctx, s.root, s.db)
}
func workspaceObservations(ctx context.Context, root string, q workspaceQuery) (map[string]bool, error) {
	p, err := readWorkspacePlan(root)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	if p != nil {
		done, e := workspaceStored(ctx, q, *p, false)
		if e != nil {
			return nil, e
		}
		if !done {
			return nil, workspaceSnapshotConflict()
		}
		for _, r := range p.Target.Tasks {
			ids[r.ID] = true
		}
	}
	if err := mergedObservations(ctx, q, ids); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, "SELECT id FROM tasks WHERE json_type(value,'$."+workspaceObservationKey+"') IS NOT NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		if !ids[id] {
			return nil, workspaceSnapshotConflict()
		}
		count++
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if count != len(ids) {
		return nil, workspaceSnapshotConflict()
	}
	if p == nil {
		var n int
		if err = q.QueryRowContext(ctx, "SELECT count(*) FROM configs WHERE id=?", workspaceReceiptKey).Scan(&n); err != nil {
			return nil, err
		}
		if n != 0 {
			return nil, workspaceSnapshotConflict()
		}
	}
	return ids, nil
}

func workspaceImportError() error {
	return fmt.Errorf("原应用任务仅保留供核对；不能在新进程重放、确认或改写")
}
