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

// PrepareFileMutation freezes one provider-owned original without changing its
// bytes, label or revision. Only a durable source outcome may settle this pin.
func (s *Store) PrepareFileMutation(ctx context.Context, owner, service string, change ReferenceChange) (ReferenceReceipt, error) {
	var result ReferenceReceipt
	if owner == "" {
		return result, fault.New(403, "forbidden", "需要资源所有者")
	}
	c, spec, policy, e := s.providerFileCommand(service, change)
	if e != nil {
		return result, e
	}
	if c.Expected == math.MaxInt64 {
		return result, fault.New(422, "invalid_resource_revision", "素材版本超出存储范围")
	}
	digest, e := c.Digest()
	if e != nil {
		return result, e
	}
	e = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var identity, prior, raw string
		e := tx.QueryRowContext(ctx, "SELECT id,payload_sha256,prepared_result FROM asset_reference_intents WHERE owner_user_id=? AND service_id=? AND request_id=?", owner, service, c.RequestID).Scan(&identity, &prior, &raw)
		if e == nil {
			if prior != digest {
				return referenceError("request_id_conflict", "请求 ID 已用于不同素材变更")
			}
			if e = json.Unmarshal([]byte(raw), &result); e != nil {
				return e
			}
			if result.IntentID != identity {
				return referenceError("reference_policy_required", "准备回执标识不符")
			}
			_, e = s.readIntent(ctx, tx, owner, service, identity)
			return e
		}
		if e != sql.ErrNoRows {
			return e
		}
		a, e := describe(ctx, tx, owner, c.ResourceID)
		if e != nil {
			return e
		}
		if e = policy.ValidateFileMutation(ctx, fileMutationFacts{tx, owner, service}, c, a); e != nil {
			return e
		}
		var pending int
		if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM asset_reference_intents i JOIN asset_reference_sets r ON r.id=i.reference_set_id WHERE i.owner_user_id=? AND i.state='prepared' AND r.resource_kind IN ('file-name','file-removal') AND r.resource_id=?", owner, a.ID).Scan(&pending); e != nil {
			return e
		}
		if pending > 0 {
			return referenceError("reference_mutations_pending", "素材正在更新")
		}
		if spec.Operation == RemoveFile {
			if e = protectDeletion(ctx, tx, a.ID); e != nil {
				return e
			}
		}
		var set refSet
		e = tx.QueryRowContext(ctx, "SELECT id,resource_revision,revision,deleted FROM asset_reference_sets WHERE owner_user_id=? AND service_id=? AND resource_kind=? AND resource_id=?", owner, service, c.Kind, a.ID).Scan(&set.ID, &set.ResourceRevision, &set.Revision, &set.Deleted)
		if e == sql.ErrNoRows {
			set = refSet{ID: uuid.NewString(), ResourceRevision: -1}
			_, e = tx.ExecContext(ctx, "INSERT INTO asset_reference_sets(id,owner_user_id,service_id,resource_kind,resource_id,resource_revision,revision,deleted,updated_at) VALUES(?,?,?,?,?,-1,0,0,?)", set.ID, owner, service, c.Kind, a.ID, refTime())
		}
		if e != nil {
			return e
		}
		if set.Deleted {
			return fault.New(404, "not_found", "源素材已删除")
		}
		if set.ResourceRevision > c.Expected {
			return referenceError("resource_revision_conflict", "源素材版本已过期")
		}
		if set.Revision == math.MaxInt64 {
			return referenceError("invalid_resource_revision", "引用版本超出存储范围")
		}
		set.Revision++
		fields, e := cloneProviderFields(c.ProviderFields)
		if e != nil {
			return e
		}
		result = ReferenceReceipt{IntentID: uuid.NewString(), State: "prepared", Revision: set.Revision, ProviderFields: fields}
		encoded, e := json.Marshal(result)
		if e != nil {
			return e
		}
		stamp := refTime()
		if _, e = tx.ExecContext(ctx, "UPDATE asset_reference_sets SET revision=?,updated_at=? WHERE owner_user_id=? AND id=?", set.Revision, stamp, owner, set.ID); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO asset_reference_intents(id,owner_user_id,service_id,request_id,reference_set_id,expected_resource_revision,payload_sha256,state,prepared_result,created_at,updated_at) VALUES(?,?,?,?,?,?,?,'prepared',?,?,?)", result.IntentID, owner, service, c.RequestID, set.ID, c.Expected, digest, string(encoded), stamp, stamp); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, "INSERT INTO asset_prepared_pins(intent_id,asset_id,owner_user_id) VALUES(?,?,?)", result.IntentID, a.ID, owner)
		return e
	})
	return result, e
}
func (s *Store) commitProviderFile(ctx context.Context, tx *sql.Tx, owner, service, id string, intent refIntent, revision int64, deleted bool) error {
	if intent.ProviderChange == nil || intent.ProviderMutation == nil || intent.Expected == math.MaxInt64 || revision != intent.Expected+1 || deleted != (intent.ProviderMutation.Operation == RemoveFile) {
		return fault.New(422, "invalid_resource_revision", "素材变更回执版本无效")
	}
	if intent.State != "prepared" {
		return referenceError("reference_policy_required", "素材变更状态需要原属业务核对")
	}
	policy, ok := s.policies[service].(FileMutationPolicy)
	if !ok {
		return referenceError("reference_policy_required", "提供方文件策略不可用")
	}
	a, e := describe(ctx, tx, owner, intent.ResourceID)
	if e != nil {
		return e
	}
	if e = policy.ValidateFileMutation(ctx, fileMutationFacts{tx, owner, service}, *intent.ProviderChange, a); e != nil {
		return e
	}
	pins, e := refPins(ctx, tx, owner, id, true)
	if e != nil {
		return e
	}
	if len(pins) != 1 || pins[0] != a.ID {
		return referenceError("reference_policy_required", "原件冻结范围不符")
	}
	set, e := readSet(ctx, tx, owner, service, intent.SetID)
	if e != nil {
		return e
	}
	if set.Deleted || set.ResourceRevision >= revision {
		return referenceError("source_revision_conflict", "原件来源版本已更新")
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM asset_prepared_pins WHERE owner_user_id=? AND intent_id=?", owner, id); e != nil {
		return e
	}
	if deleted {
		if e = scheduleDeletion(ctx, tx, a); e != nil {
			return e
		}
		result, e := tx.ExecContext(ctx, "DELETE FROM visual_assets WHERE owner_user_id=? AND id=? AND revision=? AND storage_version=?", owner, a.ID, a.Revision, a.StorageVersion)
		return changedOriginal(result, e)
	}
	// This changes the display label only. The source-owned metadata revision
	// lives in its transaction/marker; original bytes/version remain unchanged.
	result, e := tx.ExecContext(ctx, "UPDATE visual_assets SET display_name=?,updated_at=? WHERE owner_user_id=? AND id=? AND revision=? AND storage_version=?", *intent.ProviderMutation.DisplayName, now(), owner, a.ID, a.Revision, a.StorageVersion)
	return changedOriginal(result, e)
}

func changedOriginal(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, e := result.RowsAffected()
	if e != nil {
		return e
	}
	if count != 1 {
		return referenceError("resource_revision_conflict", "原件事务状态不符")
	}
	return nil
}
