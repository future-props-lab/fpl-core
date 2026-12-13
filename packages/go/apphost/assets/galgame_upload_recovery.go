package assets

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (s *Store) settleGalgameUpload(ctx context.Context, owner, request string) error {
	var project, fingerprint, state, raw string
	err := s.db.QueryRowContext(ctx, "SELECT project_id,fingerprint,state,storage_keys FROM asset_galgame_upload_stages WHERE owner_user_id=? AND request_id=?", owner, request).Scan(&project, &fingerprint, &state, &raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if err := uploadScope(owner, project, request, fingerprint); err != nil {
		return err
	}
	if _, found, err := galgameReceipt(ctx, s.db, owner, project, request, fingerprint); err != nil {
		return err
	} else if found {
		return requireGalgameUploadWrite(s.db.ExecContext(ctx, "DELETE FROM asset_galgame_upload_stages WHERE owner_user_id=? AND request_id=? AND project_id=? AND fingerprint=?", owner, request, project, fingerprint))
	}
	if state == "aborted" {
		return nil
	}
	if state != "open" {
		return fault.New(503, "upload_unconfirmed", "素材暂存状态需要原属策略核对")
	}
	var keys []string
	if json.Unmarshal([]byte(raw), &keys) != nil || len(keys) > 500 {
		return fault.New(503, "upload_unconfirmed", "素材暂存记录不可读，原件未删除")
	}
	for _, key := range keys {
		if !uploadRequestID.MatchString(key) {
			return fault.New(503, "upload_unconfirmed", "素材暂存原件范围无效")
		}
		if err := s.removeOriginal(ctx, owner, removedAsset{Owner: owner, Key: key, Version: 2, Galgame: &project}); err != nil {
			return err
		}
	}
	return requireGalgameUploadWrite(s.db.ExecContext(ctx, "UPDATE asset_galgame_upload_stages SET state='aborted',storage_keys='[]' WHERE owner_user_id=? AND request_id=? AND project_id=? AND fingerprint=? AND state='open'", owner, request, project, fingerprint))
}

// RecoverGalgameUploadsExclusive runs only under the owning application's
// startup process lock. It never resumes input streams or calls a model.
func (s *Store) RecoverGalgameUploadsExclusive(ctx context.Context) error {
	select {
	case s.uploadGate <- struct{}{}:
		defer func() { <-s.uploadGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	for {
		rows, err := s.db.QueryContext(ctx, "SELECT owner_user_id,request_id FROM asset_galgame_upload_stages WHERE state='open' ORDER BY owner_user_id,request_id LIMIT 100")
		if err != nil {
			return err
		}
		keys := [][2]string{}
		for rows.Next() {
			var key [2]string
			if err := rows.Scan(&key[0], &key[1]); err != nil {
				rows.Close()
				return err
			}
			keys = append(keys, key)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			return nil
		}
		for _, key := range keys {
			if err := s.settleGalgameUpload(ctx, key[0], key[1]); err != nil {
				return err
			}
		}
	}
}
