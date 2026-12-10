package assets

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

func galgameProjectOriginals(ctx context.Context, tx *sql.Tx, owner, project string) ([]Asset, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+assetColumns+" FROM visual_assets WHERE owner_user_id=? AND galgame_project_id=? ORDER BY id", owner, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Asset{}
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		if a.ProjectID.Valid || a.VideoProjectID.Valid || a.MotionProjectID.Valid {
			return nil, referenceError("asset_scope_conflict", "项目原件存在冲突归属")
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func protectGalgameProjectRemoval(ctx context.Context, tx *sql.Tx, owner, project, set, intent string) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_galgame_upload_stages WHERE owner_user_id=? AND project_id=? AND state='open'", owner, project).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return referenceError("project_upload_pending", "项目素材尚未确认")
	}
	originals, err := galgameProjectOriginals(ctx, tx, owner, project)
	if err != nil {
		return err
	}
	for _, a := range originals {
		for _, check := range []struct {
			query string
			args  []any
		}{
			{"SELECT count(*) FROM asset_reference_pins WHERE asset_id=? AND reference_set_id<>?", []any{a.ID, set}},
			{"SELECT count(*) FROM asset_prepared_pins WHERE asset_id=? AND intent_id<>?", []any{a.ID, intent}},
			{"SELECT count(*) FROM asset_visual_project_links WHERE asset_id=?", []any{a.ID}},
			{"SELECT count(*) FROM asset_dedupe_canonical_pins WHERE asset_id=?", []any{a.ID}},
		} {
			if err := tx.QueryRowContext(ctx, check.query, check.args...).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return referenceError("asset_in_use", "项目原件仍被其他业务引用")
			}
		}
	}
	return nil
}

// PrepareGalgameProjectRemoval fences new uploads and references until the
// owning application's durable delete decision is committed or aborted.
func (s *Store) PrepareGalgameProjectRemoval(ctx context.Context, owner string, change ReferenceChange) (ReferenceReceipt, error) {
	var result ReferenceReceipt
	if owner == "" {
		return result, fault.New(403, "forbidden", "需要资源所有者")
	}
	canonical, err := change.Canonical("galgame")
	if err != nil {
		return result, err
	}
	if canonical.ProjectRemoval == nil {
		return result, referenceError("reference_policy_required", "需要显式项目删除范围")
	}
	if canonical.Expected == math.MaxInt64 {
		return result, fault.New(422, "invalid_resource_revision", "故事版本超出存储范围")
	}
	digest, err := canonical.Digest()
	if err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var prior, raw string
		err := tx.QueryRowContext(ctx, "SELECT payload_sha256,prepared_result FROM asset_reference_intents WHERE owner_user_id=? AND service_id='galgame' AND request_id=?", owner, canonical.RequestID).Scan(&prior, &raw)
		if err == nil {
			if prior != digest {
				return referenceError("request_id_conflict", "请求 ID 已用于不同项目变更")
			}
			return json.Unmarshal([]byte(raw), &result)
		}
		if err != sql.ErrNoRows {
			return err
		}
		if err := storyProjectScope(ctx, tx, owner, canonical.ResourceID); err != nil {
			return err
		}
		var set refSet
		err = tx.QueryRowContext(ctx, "SELECT id,resource_revision,revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id='galgame' AND resource_kind='story' AND resource_id=?", owner, canonical.ResourceID).Scan(&set.ID, &set.ResourceRevision, &set.Revision, &set.Deleted)
		if err != nil {
			return err
		}
		if set.ResourceRevision != canonical.Expected {
			return referenceError("resource_revision_conflict", "故事引用版本尚未核验")
		}
		var pending int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_intents WHERE owner_user_id=? AND reference_set_id=? AND state='prepared'", owner, set.ID).Scan(&pending); err != nil {
			return err
		}
		if pending > 0 {
			return referenceError("reference_mutations_pending", "故事仍有未完成的素材变更")
		}
		if err := protectGalgameProjectRemoval(ctx, tx, owner, canonical.ResourceID, set.ID, ""); err != nil {
			return err
		}
		originals, err := galgameProjectOriginals(ctx, tx, owner, canonical.ResourceID)
		if err != nil {
			return err
		}
		set.Revision++
		flag := true
		result = ReferenceReceipt{IntentID: uuid.NewString(), State: "prepared", Revision: set.Revision, ProjectRemoval: &flag}
		encoded, err := json.Marshal(result)
		if err != nil {
			return err
		}
		stamp := refTime()
		if _, err := tx.ExecContext(ctx, "UPDATE asset_reference_sets SET revision=?,updated_at=? WHERE owner_user_id=? AND id=?", set.Revision, stamp, owner, set.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO asset_reference_intents(id,owner_user_id,service_id,request_id,reference_set_id,expected_resource_revision,payload_sha256,state,prepared_result,created_at,updated_at) VALUES(?,?,'galgame',?,?,?,?,'prepared',?,?,?)", result.IntentID, owner, canonical.RequestID, set.ID, canonical.Expected, digest, string(encoded), stamp, stamp); err != nil {
			return err
		}
		for _, a := range originals {
			if _, err := tx.ExecContext(ctx, "INSERT INTO asset_prepared_pins(intent_id,asset_id,owner_user_id) VALUES(?,?,?)", result.IntentID, a.ID, owner); err != nil {
				return err
			}
		}
		return nil
	})
	return result, err
}

func (s *Store) commitGalgameProjectRemoval(ctx context.Context, tx *sql.Tx, owner, id string, intent refIntent, revision int64, deleted bool) error {
	if !deleted || intent.Expected == math.MaxInt64 || revision != intent.Expected+1 {
		return fault.New(422, "invalid_resource_revision", "项目删除回执版本无效")
	}
	if intent.State != "prepared" {
		return referenceError("reference_policy_required", "项目删除状态需要原属业务核对")
	}
	set, err := readSet(ctx, tx, owner, "galgame", intent.SetID)
	if err != nil {
		return err
	}
	if set.Deleted || set.ResourceRevision != intent.Expected {
		return referenceError("resource_revision_conflict", "故事引用版本已变化")
	}
	if err := protectGalgameProjectRemoval(ctx, tx, owner, intent.ResourceID, set.ID, id); err != nil {
		return err
	}
	originals, err := galgameProjectOriginals(ctx, tx, owner, intent.ResourceID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM asset_prepared_pins WHERE owner_user_id=? AND intent_id=?", owner, id); err != nil {
		return err
	}
	// Drop this project's current/history pins, including library files. Other
	// consumers retain their own independent pins and originals.
	if _, err := tx.ExecContext(ctx, "DELETE FROM asset_reference_pins WHERE owner_user_id=? AND reference_set_id=?", owner, set.ID); err != nil {
		return err
	}
	for _, a := range originals {
		if err := scheduleDeletion(ctx, tx, a); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM visual_assets WHERE owner_user_id=? AND id=?", owner, a.ID); err != nil {
			return err
		}
	}
	return nil
}
