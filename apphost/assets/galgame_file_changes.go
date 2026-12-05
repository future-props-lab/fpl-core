package assets

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"math"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

func decodeFileMutation(raw json.RawMessage, out *GalgameFileMutation) error {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return referenceError("reference_policy_required", "素材变更的原始范围不可读")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return referenceError("reference_policy_required", "素材变更的原始范围不可读")
	}
	return nil
}
func galgameOriginal(ctx context.Context, tx *sql.Tx, owner, project, id string) (Asset, error) {
	a, err := describe(ctx, tx, owner, id)
	if err != nil {
		return a, err
	}
	if !a.GalgameProjectID.Valid || a.GalgameProjectID.String != project || a.ProjectID.Valid || a.VideoProjectID.Valid || a.MotionProjectID.Valid {
		return Asset{}, fault.New(404, "not_found", "工程素材不存在")
	}
	return a, nil
}

// PrepareGalgameFileMutation reserves an app-owned original. Metadata changes
// remain the source application's decision; this component owns the file CAS.
func (s *Store) PrepareGalgameFileMutation(ctx context.Context, owner string, change ReferenceChange) (ReferenceReceipt, error) {
	var result ReferenceReceipt
	if owner == "" {
		return result, fault.New(403, "forbidden", "需要资源所有者")
	}
	canonical, err := change.Canonical("galgame")
	if err != nil {
		return result, err
	}
	if canonical.FileMutation == nil {
		return result, referenceError("reference_policy_required", "项目素材变更必须声明项目范围")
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
				return referenceError("request_id_conflict", "请求 ID 已用于不同素材变更")
			}
			return json.Unmarshal([]byte(raw), &result)
		}
		if err != sql.ErrNoRows {
			return err
		}
		if err := storyProjectScope(ctx, tx, owner, canonical.FileMutation.ProjectID); err != nil {
			return err
		}
		a, err := galgameOriginal(ctx, tx, owner, canonical.FileMutation.ProjectID, canonical.ResourceID)
		if err != nil {
			return err
		}
		if a.Revision != canonical.Expected {
			return referenceError("resource_revision_conflict", "素材已更新")
		}
		if canonical.Expected == math.MaxInt64 {
			return fault.New(422, "invalid_resource_revision", "素材版本超出存储范围")
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_intents i JOIN asset_reference_sets r ON r.id=i.reference_set_id WHERE i.owner_user_id=? AND i.service_id='galgame' AND i.state='prepared' AND r.resource_kind IN ('file-name','file-removal') AND r.resource_id=?", owner, a.ID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return referenceError("reference_mutations_pending", "素材正在更新")
		}
		if canonical.Kind == "file-removal" {
			if err := protectDeletion(ctx, tx, a.ID); err != nil {
				return err
			}
		}
		var set refSet
		err = tx.QueryRowContext(ctx, "SELECT id,resource_revision,revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id='galgame' AND resource_kind=? AND resource_id=?", owner, canonical.Kind, a.ID).Scan(&set.ID, &set.ResourceRevision, &set.Revision, &set.Deleted)
		if err == sql.ErrNoRows {
			set = refSet{ID: uuid.NewString(), ResourceRevision: a.Revision}
			if _, err := tx.ExecContext(ctx, "INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,deleted,updated_at) VALUES(?,?,'galgame',?,?,?,0,0,?)", set.ID, owner, canonical.Kind, a.ID, a.Revision, refTime()); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if set.Deleted {
			return fault.New(404, "not_found", "源素材已删除")
		}
		if set.ResourceRevision > canonical.Expected {
			return referenceError("resource_revision_conflict", "素材版本已过期")
		}
		set.Revision++
		result = ReferenceReceipt{IntentID: uuid.NewString(), State: "prepared", Revision: set.Revision, FileMutation: canonical.FileMutation}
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
		_, err = tx.ExecContext(ctx, "INSERT INTO asset_prepared_pins(intent_id,asset_id,owner_user_id) VALUES(?,?,?)", result.IntentID, a.ID, owner)
		return err
	})
	return result, err
}

func (s *Store) commitGalgameFile(ctx context.Context, tx *sql.Tx, owner, id string, intent refIntent, revision int64, deleted bool) error {
	removing := intent.Kind == "file-removal"
	if intent.Expected == math.MaxInt64 || revision != intent.Expected+1 || deleted != removing {
		return fault.New(422, "invalid_resource_revision", "素材变更回执版本无效")
	}
	if intent.State != "prepared" {
		return referenceError("reference_policy_required", "素材变更状态需要原属业务核对")
	}
	a, err := galgameOriginal(ctx, tx, owner, intent.FileMutation.ProjectID, intent.ResourceID)
	if err != nil {
		return err
	}
	if a.Revision != intent.Expected {
		return referenceError("resource_revision_conflict", "素材已更新")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM asset_prepared_pins WHERE owner_user_id=? AND intent_id=?", owner, id); err != nil {
		return err
	}
	if removing {
		if err := scheduleDeletion(ctx, tx, a); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM visual_assets WHERE owner_user_id=? AND id=? AND revision=?", owner, a.ID, a.Revision)
		return err
	}
	name := a.DisplayName
	if intent.FileMutation.DisplayName != nil {
		name = *intent.FileMutation.DisplayName
	}
	_, err = tx.ExecContext(ctx, "UPDATE visual_assets SET display_name=?,revision=?,updated_at=? WHERE owner_user_id=? AND id=? AND revision=?", name, revision, now(), owner, a.ID, a.Revision)
	return err
}
