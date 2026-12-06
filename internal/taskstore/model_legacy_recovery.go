package taskstore

import (
	"context"
	"errors"
	"strings"
)

// CheckLegacyModelConversions is a read-only startup fence BEFORE FlushOutcomes.
// It neither completes a pending conversion nor overwrites an old immutable
// result. Only explicit offline Resume may continue an acknowledged intent.
func (s *Store) CheckLegacyModelConversions(ctx context.Context) error {
	observations, err := s.VerifiedWorkspaceObservations(ctx)
	if err != nil {
		return err
	}
	s.outcomeMu.Lock()
	defer s.outcomeMu.Unlock()
	dir, err := s.legacyModelDirectory()
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := dir.Names()
	if err != nil {
		return err
	}
	db, err := s.legacyModelReadDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	retained := map[string]bool{}
	for _, name := range names {
		if !strings.HasPrefix(name, legacyModelPrefix) {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		id := strings.TrimSuffix(strings.TrimPrefix(name, legacyModelPrefix), ".json")
		expected, err := s.legacyModelFile(id)
		if err != nil || expected != name {
			return legacyModelProblem("legacy_model_archive_conflict")
		}
		record, raw, err := readLegacyModelArchive(ctx, dir, name)
		if err != nil {
			return err
		}
		if record.TaskID != id {
			return legacyModelProblem("legacy_model_archive_conflict")
		}
		task, _, err := legacyModelTaskRow(ctx, db, id)
		if err != nil {
			return err
		}
		if !legacyModelConverted(task, record, legacyModelHash(raw)) {
			return legacyModelProblem("legacy_model_conversion_pending")
		}
		retained[id] = true
	}
	rows, err := db.QueryContext(ctx, "SELECT id FROM tasks WHERE json_type(value,'$.go_legacy_model_interruption_v1') IS NOT NULL")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
		if observations[id] {
			continue
		}
		if !retained[id] {
			return legacyModelProblem("legacy_model_archive_missing")
		}
	}

	return errors.Join(rows.Err(), ctx.Err())
}
