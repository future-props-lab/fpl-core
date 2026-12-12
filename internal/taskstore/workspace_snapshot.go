package taskstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

const workspaceSnapshotBytes = 64 << 20

type workspaceConfig struct {
	ID       string
	Revision int64
	Value    string
}
type workspaceTask struct{ ID, Scope, RequestID, Fingerprint, Status, Value string }
type workspaceEvent struct {
	Sequence            int64
	TaskID, Kind, Value string
	Created             float64
}
type workspaceResource struct{ ID, Value string }
type workspaceArtifact struct {
	Name  string
	Bytes []byte
}
type workspaceState struct {
	Application     string
	Configs         []workspaceConfig
	Tasks           []workspaceTask
	Events          []workspaceEvent
	Resources       []workspaceResource
	RecoveryConfigs []workspaceConfig
	Artifacts       []workspaceArtifact
}

// WorkspaceSnapshot is private evidence for an explicit application handover.
// It neither transfers executor ownership nor writes a target, issues a task or
// confirms pending outcomes. The coordinator must authorize the source scope.
type WorkspaceSnapshot struct {
	workspaceSnapshotPrivacy
	mu          sync.Mutex
	source      *Store
	state       workspaceState
	hash        [32]byte
	closeSource func() error
}
type WorkspaceSnapshotSummary struct {
	Application, SHA256                                 string
	Configs, Tasks, Events, Resources, PendingArtifacts int
}

// Promote redaction to both values and pointers without copying live state.
type workspaceSnapshotPrivacy struct{}

func (workspaceSnapshotPrivacy) Format(w fmt.State, _ rune) {
	io.WriteString(w, "[private application workspace snapshot]")
}
func (workspaceSnapshotPrivacy) MarshalJSON() ([]byte, error) {
	return nil, workspaceSnapshotConflict()
}
func workspaceSnapshotConflict() error {
	return fmt.Errorf("应用任务与配置快照缺失、变化或超出可核范围；未转移执行权")
}
func workspaceStateHash(s workspaceState) [32]byte {
	raw, _ := json.Marshal(s)
	return sha256.Sum256(raw)
}
func (s *WorkspaceSnapshot) Summary() WorkspaceSnapshotSummary {
	if s == nil {
		return WorkspaceSnapshotSummary{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.source == nil {
		return WorkspaceSnapshotSummary{}
	}
	return WorkspaceSnapshotSummary{Application: s.state.Application, SHA256: hex.EncodeToString(s.hash[:]), Configs: len(s.state.Configs), Tasks: len(s.state.Tasks), Events: len(s.state.Events), Resources: len(s.state.Resources), PendingArtifacts: len(s.state.Artifacts)}
}
func (s *WorkspaceSnapshot) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closeSource != nil {
		_ = s.closeSource()
		s.closeSource = nil
	}
	s.source = nil
	s.state = workspaceState{}
	s.hash = [32]byte{}
}

// ReadWorkspaceSnapshot is read-only native export by the Core provider.
// It never borrows the running worker lock, resumes a queue or repairs journals.
func ReadWorkspaceSnapshot(ctx context.Context, root, application string) (*WorkspaceSnapshot, error) {
	if _, err := privatefile.CheckRoot(root); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, filepath.Join(root, "core.sqlite3"), true)
	if err != nil {
		return nil, err
	}
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		db.Close()
		return nil, workspaceSnapshotConflict()
	}
	s := &Store{root: root, db: db}
	snapshot, err := s.SnapshotWorkspace(ctx, application)
	if err != nil {
		db.Close()
		return nil, err
	}
	snapshot.closeSource = db.Close
	return snapshot, nil
}
func (s *WorkspaceSnapshot) Check(ctx context.Context) error {
	if s == nil {
		return workspaceSnapshotConflict()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.source == nil {
		return workspaceSnapshotConflict()
	}
	current, err := s.source.workspaceState(ctx, s.state.Application)
	if err != nil || workspaceStateHash(current) != s.hash {
		return workspaceSnapshotConflict()
	}
	return nil
}
func (s *Store) SnapshotWorkspace(ctx context.Context, application string) (*WorkspaceSnapshot, error) {
	if !strings.HasPrefix(application, "dsh-") || len(application) > 100 || strings.Trim(application, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return nil, workspaceSnapshotConflict()
	}
	state, err := s.workspaceState(ctx, application)
	if err != nil {
		return nil, err
	}
	result := &WorkspaceSnapshot{source: s, state: state, hash: workspaceStateHash(state)}
	if err = result.Check(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

// Every query belongs to this account store. Only the application's task and
// event namespace is selected; a busy peer application does not invalidate it.
func (s *Store) workspaceState(ctx context.Context, application string) (out workspaceState, resultErr error) {
	out = workspaceState{Application: application, Configs: []workspaceConfig{}, Tasks: []workspaceTask{}, Events: []workspaceEvent{}, Resources: []workspaceResource{}, Artifacts: []workspaceArtifact{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	budget := 0
	spend := func(n int) error {
		budget += n
		if n > 32<<20 || budget > workspaceSnapshotBytes {
			return workspaceSnapshotConflict()
		}
		return ctx.Err()
	}
	// COUNT/LENGTH preflight bounds driver allocations before scanning cells.
	preflight := func(query string, args ...any) error {
		var rows, total, largest int64
		if err := tx.QueryRowContext(ctx, query, args...).Scan(&rows, &total, &largest); err != nil {
			return err
		}
		if rows > 100000 || total > workspaceSnapshotBytes || largest > 32<<20 {
			return workspaceSnapshotConflict()
		}
		return nil
	}
	configWhere := `id IN ('catalog','connections','defaults','settings','_go_source_catalog_retired_v1') OR id GLOB 'credential:*' OR id GLOB '_standard_retired_v1:*' OR EXISTS (SELECT 1 FROM tasks WHERE json_extract(tasks.value,'$.request.application_id')=? AND (configs.id GLOB 'agent-input:' || tasks.id || ':*' OR configs.id = 'agent-cancel:' || tasks.id))`
	if err = preflight(`SELECT count(*),COALESCE(sum(length(CAST(value AS BLOB))),0),COALESCE(max(length(CAST(value AS BLOB))),0) FROM configs WHERE `+configWhere, application); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,revision,value FROM configs WHERE `+configWhere+` ORDER BY id`, application)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var row workspaceConfig
		if err = rows.Scan(&row.ID, &row.Revision, &row.Value); err == nil {
			err = spend(len(row.ID) + len(row.Value))
		}
		if err != nil {
			rows.Close()
			return out, err
		}
		if row.Revision < 0 || !json.Valid([]byte(row.Value)) {
			rows.Close()
			return out, workspaceSnapshotConflict()
		}
		out.Configs = append(out.Configs, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	taskWhere := `json_extract(value,'$.request.application_id')=?`
	if err = preflight(`SELECT count(*),COALESCE(sum(length(CAST(value AS BLOB))),0),COALESCE(max(length(CAST(value AS BLOB))),0) FROM tasks WHERE `+taskWhere, application); err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,scope,request_id,fingerprint,status,value FROM tasks WHERE `+taskWhere+` ORDER BY id`, application)
	if err != nil {
		return out, err
	}
	wanted := map[string]bool{}
	for rows.Next() {
		var row workspaceTask
		if err = rows.Scan(&row.ID, &row.Scope, &row.RequestID, &row.Fingerprint, &row.Status, &row.Value); err == nil {
			err = spend(len(row.Value) + len(row.Scope) + len(row.RequestID))
		}
		if err != nil {
			rows.Close()
			return out, err
		}
		var task Task
		if json.Unmarshal([]byte(row.Value), &task) != nil || task.ID != row.ID || task.Request.ApplicationID != application || task.Request.RequestID != row.RequestID || task.Status != row.Status {
			rows.Close()
			return out, workspaceSnapshotConflict()
		}
		for _, id := range task.Request.ResourceIDs {
			wanted[id] = true
		}
		out.Tasks = append(out.Tasks, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	eventsWhere := `task_id IN (SELECT id FROM tasks WHERE ` + taskWhere + `)`
	if err = preflight(`SELECT count(*),COALESCE(sum(length(CAST(value AS BLOB))),0),COALESCE(max(length(CAST(value AS BLOB))),0) FROM events WHERE `+eventsWhere, application); err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT seq,task_id,kind,value,created FROM events WHERE `+eventsWhere+` ORDER BY seq`, application)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var row workspaceEvent
		if err = rows.Scan(&row.Sequence, &row.TaskID, &row.Kind, &row.Value, &row.Created); err == nil {
			err = spend(len(row.Value))
		}
		if err != nil {
			rows.Close()
			return out, err
		}
		if !json.Valid([]byte(row.Value)) {
			rows.Close()
			return out, workspaceSnapshotConflict()
		}
		out.Events = append(out.Events, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if err = preflight(`SELECT count(*),COALESCE(sum(length(CAST(value AS BLOB))),0),COALESCE(max(length(CAST(value AS BLOB))),0) FROM resources`); err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,value FROM resources ORDER BY id`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var row workspaceResource
		if err = rows.Scan(&row.ID, &row.Value); err != nil {
			rows.Close()
			return out, err
		}
		var resource protocol.Resource
		if json.Unmarshal([]byte(row.Value), &resource) != nil || resource.ID != row.ID {
			rows.Close()
			return out, workspaceSnapshotConflict()
		}
		if resource.ApplicationID == application || wanted[row.ID] {
			if err = spend(len(row.Value)); err != nil {
				rows.Close()
				return out, err
			}
			out.Resources = append(out.Resources, row)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	// Preserve pending per-task bytes as opaque, explicitly unconfirmed evidence.
	// They cannot be projected as successful outcomes by this read-only method.
	for _, task := range out.Tasks {
		key, e := integrationAttemptKey(task.ID)
		if e != nil {
			return out, e
		}
		if err = preflight(`SELECT count(*),COALESCE(sum(length(CAST(value AS BLOB))),0),COALESCE(max(length(CAST(value AS BLOB))),0) FROM configs WHERE id=?`, key); err != nil {
			return out, err
		}
		var journal workspaceConfig
		err = tx.QueryRowContext(ctx, `SELECT id,revision,value FROM configs WHERE id=?`, key).Scan(&journal.ID, &journal.Revision, &journal.Value)
		if err != nil && err != sql.ErrNoRows {
			return out, err
		}
		if err == nil {
			if journal.Revision < 0 || !json.Valid([]byte(journal.Value)) {
				return out, workspaceSnapshotConflict()
			}
			if err = spend(len(journal.Value)); err != nil {
				return out, err
			}
			out.RecoveryConfigs = append(out.RecoveryConfigs, journal)
		}
		paths := []func(string) (string, error){s.outcomePath, s.modelObservationsPath, s.integrationObservationPath, func(id string) (string, error) {
			name, e := s.legacyModelFile(id)
			return filepath.Join(s.root, name), e
		}}
		for _, pathFor := range paths {
			path, err := pathFor(task.ID)
			if err != nil {
				return out, err
			}
			raw, err := privatefile.Read(path, 32<<20)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return out, err
			}
			if err = spend(len(raw)); err != nil {
				return out, err
			}
			out.Artifacts = append(out.Artifacts, workspaceArtifact{Name: filepath.Base(path), Bytes: raw})
		}
	}
	return out, ctx.Err()
}
