package taskstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

var errLegacyModelArchiveExists = errors.New("same legacy model archive already retained")

func writeLegacyModelArchive(ctx context.Context, dir *privatefile.Directory, name string, raw []byte) error {
	_, err := dir.Replace(ctx, name, bytes.NewReader(raw), maxLegacyModelArchive, func(prior *os.File) error {
		if prior == nil {
			return nil
		}
		info, err := prior.Stat()
		if err != nil || info.Mode().Perm() != 0600 {
			return legacyModelProblem("legacy_model_archive_conflict")
		}
		old, err := io.ReadAll(legacyModelContextReader{ctx, io.NewSectionReader(prior, 0, maxLegacyModelArchive+1)})
		if err != nil || !bytes.Equal(old, raw) {
			return legacyModelProblem("legacy_model_archive_conflict")
		}
		return errLegacyModelArchiveExists
	})
	if errors.Is(err, errLegacyModelArchiveExists) {
		return nil
	}
	return err
}
func legacyModelMarkerFor(record legacyModelArchive, archiveSHA string) legacyModelMarker {
	return legacyModelMarker{Version: 1, Binding: record.Binding, ArchiveSHA256: archiveSHA, TaskSHA256: record.TaskSHA256, OutcomeSHA256: record.OutcomeSHA256}
}
func legacyModelConverted(task Task, record legacyModelArchive, archiveSHA string) bool {
	raw, err := json.Marshal(legacyModelMarkerFor(record, archiveSHA))
	if err != nil || !bytes.Equal(task.extra[legacyModelConversionKey], raw) || hasOutcomePrecisionReview(task) {
		return false
	}
	binding, err := modelIssueBinding(task)
	if err != nil || binding != record.Binding {
		return false
	}
	switch task.Status {
	case "interrupted", "cancelled":
	default:
		return false
	}
	return task.Outcome == nil || task.Outcome.RecordedAt > 0 && (task.Outcome.Status == "completed" || task.Outcome.Status == "failed") && validateOutcome(*task.Outcome) == nil
}

// ConvertLegacyModelInterruption changes only unknown representation. It sends
// no network request and returns no running Task/live execution capability.
func (s *Store) ConvertLegacyModelInterruption(ctx context.Context, audit LegacyModelAudit) (LegacyModelConversion, error) {
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	if audit.state == nil || audit.state.root != s.root || audit.state.code != "" {
		return LegacyModelConversion{}, legacyModelProblem("legacy_model_audit_required")
	}
	return s.convertLegacyModelLocked(ctx, audit.state.record, audit.state.raw, audit.state.sha)
}
func (s *Store) convertLegacyModelLocked(ctx context.Context, record legacyModelArchive, raw []byte, archiveSHA string) (LegacyModelConversion, error) {
	result := LegacyModelConversion{TaskID: record.TaskID, ArchiveSHA256: archiveSHA, State: "pending"}
	if validateLegacyModelArchive(record) != nil || legacyModelHash(raw) != archiveSHA {
		return result, legacyModelProblem("legacy_model_archive_conflict")
	}
	db, err := s.legacyModelReadDB(ctx)
	if err != nil {
		return result, err
	}
	current, currentRaw, readErr := legacyModelTaskRow(ctx, db, record.TaskID)
	db.Close()
	if readErr != nil {
		return result, readErr
	}
	if legacyModelConverted(current, record, archiveSHA) {
		dir, err := s.legacyModelDirectory()
		if err != nil {
			return result, err
		}
		defer dir.Close()
		name, _ := s.legacyModelFile(record.TaskID)
		_, retained, err := readLegacyModelArchive(ctx, dir, name)
		if err != nil || legacyModelHash(retained) != archiveSHA {
			return result, errors.Join(err, legacyModelProblem("legacy_model_archive_missing"))
		}
		result.State = "converted"
		return result, nil
	}
	if !bytes.Equal(currentRaw, record.OriginalTask) {
		return result, legacyModelProblem("legacy_model_task_changed")
	}
	if err = s.legacyModelNoActiveReceipt(record.TaskID); err != nil {
		return result, err
	}
	dir, err := s.legacyModelDirectory()
	if err != nil {
		return result, err
	}
	defer dir.Close()
	name, err := s.legacyModelFile(record.TaskID)
	if err != nil {
		return result, err
	}
	if err = writeLegacyModelArchive(ctx, dir, name, raw); err != nil {
		return result, err
	}
	// Never acknowledge a write whose actual retained bytes cannot be reread.
	_, retained, err := readLegacyModelArchive(ctx, dir, name)
	if err != nil || !bytes.Equal(retained, raw) {
		return result, errors.Join(err, legacyModelProblem("legacy_model_archive_unconfirmed"))
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		task, prior, err := legacyModelTaskRow(ctx, tx, record.TaskID)
		if err != nil {
			return err
		}
		if legacyModelConverted(task, record, archiveSHA) {
			return nil
		}
		if !bytes.Equal(prior, record.OriginalTask) || legacyModelEligible(task) != "" {
			return legacyModelProblem("legacy_model_task_changed")
		}
		if err = s.legacyModelNoActiveReceipt(record.TaskID); err != nil {
			return err
		}
		task.Outcome = nil
		if task.extra == nil {
			task.extra = map[string]json.RawMessage{}
		}
		task.extra[legacyModelConversionKey], err = json.Marshal(legacyModelMarkerFor(record, archiveSHA))
		if err != nil {
			return err
		}
		task.extra[modelIssuedOnce], err = json.Marshal(struct {
			Version int    `json:"version"`
			Binding string `json:"binding"`
		}{1, record.Binding})
		if err != nil {
			return err
		}
		task.Error = &TaskError{Code: "legacy_model_result_unconfirmed", Message: "旧模型未知结果已保留原始回执；仅允许核对后交付确认结果，不会重新执行"}
		task.UpdatedAt = s.timestamp()
		projected, err := jsonio.Bytes(task)
		if err != nil {
			return err
		}
		if err = outcomeWriteOne(ctx, tx, "UPDATE tasks SET status=?,value=? WHERE id=? AND value=?", task.Status, string(projected), task.ID, string(record.OriginalTask)); err != nil {
			return err
		}
		event, _ := json.Marshal(map[string]string{"code": "legacy_model_unknown_preserved", "archive_sha256": archiveSHA})
		return outcomeWriteOne(ctx, tx, "INSERT INTO events(task_id,kind,value,created) VALUES(?,?,?,?)", task.ID, "task_legacy_model_review", string(event), s.timestamp())
	})
	if err != nil {
		return result, err
	}
	// A fresh connection distinguishes a durable commit from connection-local state.
	db, err = s.legacyModelReadDB(ctx)
	if err != nil {
		return result, err
	}
	current, _, readErr = legacyModelTaskRow(ctx, db, record.TaskID)
	db.Close()
	if readErr != nil {
		return result, readErr
	}
	if !legacyModelConverted(current, record, archiveSHA) {
		return result, legacyModelProblem("legacy_model_conversion_unconfirmed")
	}
	_, retained, err = readLegacyModelArchive(ctx, dir, name)
	if err != nil || legacyModelHash(retained) != archiveSHA {
		return result, errors.Join(err, legacyModelProblem("legacy_model_archive_unconfirmed"))
	}
	result.State = "converted"
	return result, nil
}

// ResumeLegacyModelInterruption is explicit maintenance, never startup recovery.
// The retained audit digest is required after restart; no fresh execution occurs.
func (s *Store) ResumeLegacyModelInterruption(ctx context.Context, id, expectedArchiveSHA string) (LegacyModelConversion, error) {
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	dir, err := s.legacyModelDirectory()
	if err != nil {
		return LegacyModelConversion{}, err
	}
	defer dir.Close()
	name, err := s.legacyModelFile(id)
	if err != nil {
		return LegacyModelConversion{}, err
	}
	record, raw, err := readLegacyModelArchive(ctx, dir, name)
	if err != nil {
		return LegacyModelConversion{}, err
	}
	if record.TaskID != id || legacyModelHash(raw) != expectedArchiveSHA {
		return LegacyModelConversion{}, legacyModelProblem("legacy_model_archive_conflict")
	}
	return s.convertLegacyModelLocked(ctx, record, raw, expectedArchiveSHA)
}
