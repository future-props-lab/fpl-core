package taskstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func legacyModelProblem(code string) error {
	return fault.New(409, code, "旧模型回执需要显式核验；原件保留，不会重新执行")
}
func (s *Store) legacyModelFile(id string) (string, error) {
	if _, err := s.outcomePath(id); err != nil {
		return "", err
	}
	return legacyModelPrefix + id + ".json", nil
}
func (s *Store) legacyModelDirectory() (*privatefile.Directory, error) {
	return privatefile.OpenDirectory(filepath.Dir(s.root), filepath.Base(s.root), false)
}
func (s *Store) legacyModelReadDB(ctx context.Context) (*sql.DB, error) {
	db, err := sqlite.Open(ctx, filepath.Join(s.root, "core.sqlite3"), true)
	if err != nil {
		return nil, err
	}
	var v int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil || v != 1 {
		db.Close()
		return nil, legacyModelProblem("legacy_model_store_conflict")
	}
	return db, nil
}
func legacyModelTaskRow(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string) (Task, []byte, error) {
	var task Task
	var status string
	var raw sql.NullString
	err := q.QueryRowContext(ctx, "SELECT status,CASE WHEN length(CAST(value AS BLOB))<=? THEN value ELSE NULL END FROM tasks WHERE id=?", maxLegacyModelTask, id).Scan(&status, &raw)
	if err != nil {
		return task, nil, err
	}
	if !raw.Valid || json.Unmarshal([]byte(raw.String), &task) != nil || task.ID != id || status != task.Status {
		return task, nil, legacyModelProblem("legacy_model_task_conflict")
	}
	return task, []byte(raw.String), nil
}
func legacyModelEligible(task Task) string {
	if task.ExecutionProtocol != 2 || ExecutionOwner(task) != ModelOwner {
		return "legacy_model_owner_required"
	}
	if hasOutcomePrecisionReview(task) {
		return "legacy_model_precision_review"
	}
	if len(task.extra[legacyModelConversionKey]) > 0 {
		return "legacy_model_already_converted"
	}
	if len(task.extra[modelUnissuedCancellation]) > 0 {
		return "legacy_model_issue_conflict"
	}
	switch task.Status {
	case "cancelled", "interrupted":
	default:
		return "legacy_model_stopped_record_required"
	}
	if task.Outcome == nil || task.Outcome.Status != "interrupted" || task.Outcome.RecordedAt <= 0 || validateOutcome(*task.Outcome) != nil {
		return "legacy_model_unknown_outcome_required"
	}
	binding, err := outcomeBinding(task)
	if err != nil || binding == "" {
		return "legacy_model_binding_required"
	}
	// Genuine pre-marker records are eligible for explicit maintenance. This
	// frozen full task hash binds the proposal; it never proves a new live issue.
	if modelEverIssued(task) {
		if actual, err := modelIssueBinding(task); err != nil || actual != binding {
			return "legacy_model_binding_conflict"
		}
	}
	return ""
}
func legacyModelRecord(raw []byte) (legacyModelArchive, error) {
	var task Task
	if json.Unmarshal(raw, &task) != nil {
		return legacyModelArchive{}, legacyModelProblem("legacy_model_task_conflict")
	}
	if code := legacyModelEligible(task); code != "" {
		return legacyModelArchive{}, legacyModelProblem(code)
	}
	binding, err := outcomeBinding(task)
	if err != nil {
		return legacyModelArchive{}, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return legacyModelArchive{}, legacyModelProblem("legacy_model_task_conflict")
	}
	outcome := fields["execution_outcome"]
	if !json.Valid(outcome) {
		return legacyModelArchive{}, legacyModelProblem("legacy_model_outcome_conflict")
	}
	return legacyModelArchive{Version: 1, TaskID: task.ID, Binding: binding, TaskSHA256: legacyModelHash(raw), OutcomeSHA256: legacyModelHash(outcome), OriginalTask: append([]byte(nil), raw...), OriginalOutcome: append([]byte(nil), outcome...)}, nil
}
func validateLegacyModelArchive(record legacyModelArchive) error {
	if record.Version != 1 || record.TaskSHA256 != legacyModelHash(record.OriginalTask) || record.OutcomeSHA256 != legacyModelHash(record.OriginalOutcome) {
		return legacyModelProblem("legacy_model_archive_conflict")
	}
	actual, err := legacyModelRecord(record.OriginalTask)
	if err != nil {
		return err
	}
	if actual.TaskID != record.TaskID || actual.Binding != record.Binding || !bytes.Equal(actual.OriginalOutcome, record.OriginalOutcome) {
		return legacyModelProblem("legacy_model_archive_conflict")
	}
	return nil
}
func readLegacyModelArchive(ctx context.Context, dir *privatefile.Directory, name string) (legacyModelArchive, []byte, error) {
	file, err := dir.Open(name, maxLegacyModelArchive)
	if err != nil {
		return legacyModelArchive{}, nil, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || before.Mode().Perm() != 0600 {
		return legacyModelArchive{}, nil, legacyModelProblem("legacy_model_archive_permissions")
	}
	raw, err := io.ReadAll(io.LimitReader(legacyModelContextReader{ctx, file}, maxLegacyModelArchive+1))
	if err != nil {
		return legacyModelArchive{}, nil, err
	}
	if len(raw) > maxLegacyModelArchive {
		return legacyModelArchive{}, nil, legacyModelProblem("legacy_model_archive_conflict")
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return legacyModelArchive{}, nil, legacyModelProblem("legacy_model_archive_conflict")
	}
	var record legacyModelArchive
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&record) != nil || decoder.Decode(new(any)) != io.EOF {
		return record, nil, legacyModelProblem("legacy_model_archive_conflict")
	}
	if err = validateLegacyModelArchive(record); err != nil {
		return record, nil, err
	}
	canonical, _, err := legacyModelEncode(record)
	if err != nil || !bytes.Equal(canonical, raw) {
		return record, nil, legacyModelProblem("legacy_model_archive_conflict")
	}
	if ctx.Err() != nil {
		return record, nil, ctx.Err()
	}
	return record, raw, nil
}
func (s *Store) legacyModelNoActiveReceipt(id string) error {
	path, err := s.outcomePath(id)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(path); err == nil {
		return legacyModelProblem("legacy_model_active_receipt_pending")
	}
	if !os.IsNotExist(err) {
		return err
	}
	return nil
}

// AuditLegacyModelInterruption is read-only. It must be used by explicit offline
// maintenance with this Store's exclusive process lock and no running workers.
func (s *Store) AuditLegacyModelInterruption(ctx context.Context, id string) (LegacyModelAudit, error) {
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	if _, err := s.legacyModelFile(id); err != nil {
		return LegacyModelAudit{}, err
	}
	db, err := s.legacyModelReadDB(ctx)
	if err != nil {
		return LegacyModelAudit{}, err
	}
	defer db.Close()
	task, raw, err := legacyModelTaskRow(ctx, db, id)
	if err != nil {
		return LegacyModelAudit{}, err
	}
	state := &legacyModelAuditState{root: s.root, id: id, code: legacyModelEligible(task)}
	if state.code != "" {
		return LegacyModelAudit{state}, nil
	}
	if err = s.legacyModelNoActiveReceipt(id); err != nil {
		var p *fault.Error
		if errors.As(err, &p) {
			state.code = p.Code
			return LegacyModelAudit{state}, nil
		}
		return LegacyModelAudit{}, err
	}
	state.record, err = legacyModelRecord(raw)
	if err != nil {
		return LegacyModelAudit{}, err
	}
	state.raw, state.sha, err = legacyModelEncode(state.record)
	if err != nil || len(state.raw) > maxLegacyModelArchive {
		return LegacyModelAudit{}, legacyModelProblem("legacy_model_archive_limit")
	}
	dir, err := s.legacyModelDirectory()
	if err != nil {
		return LegacyModelAudit{}, err
	}
	defer dir.Close()
	name, _ := s.legacyModelFile(id)
	prior, priorRaw, err := readLegacyModelArchive(ctx, dir, name)
	if err == nil {
		if prior.TaskSHA256 != state.record.TaskSHA256 || !bytes.Equal(priorRaw, state.raw) {
			return LegacyModelAudit{}, legacyModelProblem("legacy_model_archive_conflict")
		}
	} else if !os.IsNotExist(err) {
		return LegacyModelAudit{}, err
	}
	return LegacyModelAudit{state}, nil
}

type legacyModelContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r legacyModelContextReader) Read(p []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, r.ctx.Err()
	}
	return r.r.Read(p)
}
