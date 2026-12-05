package assets

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// StoryFiles lists the owner's project originals and explicitly declared
// library files. It never returns another project's files, even if requested.
func (s *Store) StoryFiles(ctx context.Context, owner, project string, referenced []string) ([]Asset, error) {
	if owner == "" || !referenceID.MatchString(project) || len(referenced) > 10000 {
		return nil, fault.New(422, "validation_error", "剧情素材范围无效")
	}
	ids := slices.Clone(referenced)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for _, id := range ids {
		if !referenceID.MatchString(id) {
			return nil, fault.New(422, "validation_error", "素材标识无效")
		}
	}
	query := "SELECT " + assetColumns + " FROM visual_assets WHERE owner_user_id=? AND project_id IS NULL AND video_editor_project_id IS NULL AND motion_compositor_project_id IS NULL AND (galgame_project_id=?"
	args := []any{owner, project}
	if len(ids) > 0 {
		query += " OR (galgame_project_id IS NULL AND id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ") AND id IN (SELECT p.asset_id FROM asset_reference_pins p JOIN asset_reference_sets r ON r.id=p.reference_set_id WHERE r.owner_user_id=? AND r.service_id='galgame' AND r.resource_kind='story' AND r.resource_id=? AND r.deleted=0 UNION SELECT p.asset_id FROM asset_prepared_pins p JOIN asset_reference_intents i ON i.id=p.intent_id JOIN asset_reference_sets r ON r.id=i.reference_set_id WHERE r.owner_user_id=? AND r.service_id='galgame' AND r.resource_kind='story' AND r.resource_id=? AND r.deleted=0 AND i.state='prepared'))"
		for _, id := range ids {
			args = append(args, id)
		}
		args = append(args, owner, project, owner, project)
	}
	query += ") ORDER BY (galgame_project_id=?) DESC,created_at ASC,id ASC"
	args = append(args, project)
	out := []Asset{}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := storyProjectScope(ctx, tx, owner, project); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAsset(rows)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// StoryCatalog is the project-owned subset used by the catalog UI. Search uses
// the existing SQLite LIKE semantics; it cannot widen the project scope.
func (s *Store) StoryCatalog(ctx context.Context, owner, project, search string) ([]Asset, error) {
	if owner == "" || !referenceID.MatchString(project) || utf8.RuneCountInString(search) > 255 {
		return nil, fault.New(422, "validation_error", "剧情素材范围无效")
	}
	out := []Asset{}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := storyProjectScope(ctx, tx, owner, project); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+assetColumns+" FROM visual_assets WHERE owner_user_id=? AND galgame_project_id=? AND project_id IS NULL AND video_editor_project_id IS NULL AND motion_compositor_project_id IS NULL AND lower(display_name) LIKE lower(?) ORDER BY updated_at DESC,created_at DESC", owner, project, "%"+search+"%")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			a, err := scanAsset(rows)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

func storyProjectScope(ctx context.Context, q rowQuery, owner, project string) error {
	var id string
	var deleted bool
	err := q.QueryRowContext(ctx, "SELECT id,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id='galgame' AND resource_kind='story' AND resource_id=?", owner, project).Scan(&id, &deleted)
	if err == sql.ErrNoRows {
		return fault.New(503, "project_scope_unverified", "项目文件范围尚未核验")
	}
	if err != nil {
		return err
	}
	if deleted {
		return fault.New(404, "not_found", "项目已删除")
	}
	var pending int
	if err := q.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_intents WHERE owner_user_id=? AND reference_set_id=? AND state='prepared' AND json_extract(prepared_result,'$.galgame_project_removal')=1", owner, id).Scan(&pending); err != nil {
		return err
	}
	if pending > 0 {
		return referenceError("project_deletion_pending", "项目正在删除")
	}
	return nil
}

// StoryReplacement admits a new owner library file or this project's original;
// unlike StoryFiles it does not require an already retained library reference.
func (s *Store) StoryReplacement(ctx context.Context, owner, project, id string) (Description, error) {
	var out Description
	if owner == "" || !referenceID.MatchString(project) || !referenceID.MatchString(id) {
		return out, fault.New(404, "not_found", "替换文件不存在或不属于当前工程")
	}
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := storyProjectScope(ctx, tx, owner, project); err != nil {
			return err
		}
		a, err := describe(ctx, tx, owner, id)
		if err != nil {
			return err
		}
		if err := storyScope(a, project); err != nil {
			return fault.New(404, "not_found", "替换文件不存在或不属于当前工程")
		}
		out = a.Description()
		return nil
	})
	return out, err
}
