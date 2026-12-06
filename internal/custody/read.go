package custody

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (s *Store) status(ctx context.Context, owner, request string) (Receipt, error) {
	var state, fingerprint, id string
	var raw, input []byte
	err := s.db.QueryRowContext(ctx, "SELECT state,fingerprint,asset_id,receipt,input FROM custody_imports WHERE owner=? AND request_id=?", owner, request).Scan(&state, &fingerprint, &id, &raw, &input)
	if err == sql.ErrNoRows {
		return Receipt{}, fault.New(404, "not_found", "迁入回执不存在")
	}
	if err != nil {
		return Receipt{}, err
	}
	var original ImportRequest
	if digest(input) != fingerprint || json.Unmarshal(input, &original) != nil || original.Owner != owner || original.RequestID != request || original.AssetID != id {
		return Receipt{}, fault.New(409, "custody_receipt_conflict", "来源请求绑定已变化")
	}
	if _, actual, _, err := original.freeze(); err != nil || actual != fingerprint {
		return Receipt{}, fault.New(409, "custody_receipt_conflict", "来源请求摘要无效")
	}
	r := Receipt{Owner: owner, RequestID: request, AssetID: id, Fingerprint: fingerprint, State: state, MigrationHold: true}
	if state == "committed" {
		if json.Unmarshal(raw, &r) != nil || r.Owner != owner || r.RequestID != request || r.AssetID != id || r.Fingerprint != fingerprint || r.State != state || !r.MigrationHold || r.Blob != (Blob{original.Owner, original.SHA256, original.ByteSize}) {
			return Receipt{}, fault.New(409, "custody_receipt_conflict", "迁入回执不符")
		}
		alias, err := s.alias(ctx, owner, id)
		if err != nil {
			return Receipt{}, err
		}
		actual, _ := json.Marshal(alias)
		expected, _ := json.Marshal(original.alias())
		if !bytes.Equal(actual, expected) {
			return Receipt{}, fault.New(409, "custody_alias_conflict", "已发布别名与来源绑定不符")
		}
	}
	return r, nil
}

// ImportStatus only queries an existing receipt; it never reopens a source FD.
func (s *Store) ImportStatus(ctx context.Context, owner, request string) (Receipt, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Receipt{}, os.ErrClosed
	}
	if s.uncertain.Load() {
		return s.stableStatus(ctx, owner, request)
	}
	return s.status(ctx, owner, request)
}

// InspectAlias is for trusted maintenance/source reconciliation, not application
// file access. No application grants are created by this component.
func (s *Store) InspectAlias(ctx context.Context, owner, id string) (Alias, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return Alias{}, os.ErrClosed
	}
	if s.uncertain.Load() {
		db, err := s.stableDB(ctx)
		if err != nil {
			return Alias{}, err
		}
		defer db.Close()
		return (&Store{db: db}).alias(ctx, owner, id)
	}
	return s.alias(ctx, owner, id)
}

// AliasIDs enumerates committed aliases for stopped maintenance. Returned IDs
// confer no read scope; InspectAlias/validation remain required for each use.
func (s *Store) AliasIDs(ctx context.Context, owner string) ([]string, error) {
	if s == nil || !segment(owner) {
		return nil, invalid("明确迁入账号缺失")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, os.ErrClosed
	}
	db, err := s.stableDB(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT asset_id FROM custody_aliases WHERE owner=? ORDER BY asset_id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil || !validAssetID(id) || len(ids) >= 1_000_000 {
			return nil, invalid("原件别名目录无效或超限")
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (s *Store) alias(ctx context.Context, owner, id string) (Alias, error) {
	return aliasFrom(ctx, s.db, owner, id)
}
func aliasFrom(ctx context.Context, db projectionReader, owner, id string) (Alias, error) {
	var raw, input []byte
	var binding string
	var sha, actualOwner, manifest string
	var size int64
	err := db.QueryRowContext(ctx, `SELECT a.value,a.blob_sha256,b.byte_size,v.owner_user_id,h.manifest_sha256,i.input,i.fingerprint FROM custody_aliases a JOIN custody_blobs b ON b.owner=a.owner AND b.sha256=a.blob_sha256 JOIN visual_assets v ON v.id=b.asset_id JOIN custody_holds h ON h.owner=a.owner AND h.asset_id=a.asset_id AND h.kind='migration' JOIN custody_imports i ON i.owner=a.owner AND i.asset_id=a.asset_id AND i.request_id=h.request_id AND i.state='committed' WHERE a.owner=? AND a.asset_id=? AND v.byte_size=b.byte_size AND v.storage_version=2 AND v.project_id IS NULL AND v.galgame_project_id IS NULL AND v.video_editor_project_id IS NULL AND v.motion_compositor_project_id IS NULL AND v.folder_id IS NULL`, owner, id).Scan(&raw, &sha, &size, &actualOwner, &manifest, &input, &binding)
	if err == sql.ErrNoRows {
		return Alias{}, fault.New(404, "not_found", "原件别名不存在")
	}
	if err != nil {
		return Alias{}, err
	}
	var result Alias
	if err = json.Unmarshal(raw, &result); err != nil {
		return Alias{}, err
	}
	if result.Owner != owner || result.ID != id || actualOwner != owner || result.Blob != (Blob{owner, sha, size}) || result.Source.ManifestSHA256 != manifest || digest(result.RawPlacement) != result.Source.PlacementSHA256 || digest(result.RawHistory) != result.Source.HistorySHA256 {
		return Alias{}, fault.New(409, "custody_alias_conflict", "原件别名归属不符")
	}
	var original ImportRequest
	if digest(input) != binding || json.Unmarshal(input, &original) != nil {
		return Alias{}, fault.New(409, "custody_alias_conflict", "来源请求证据不符")
	}
	if _, actual, _, err := original.freeze(); err != nil || actual != binding {
		return Alias{}, fault.New(409, "custody_alias_conflict", "来源请求摘要不符")
	}
	expected, _ := json.Marshal(original.alias())
	actual, _ := json.Marshal(result)
	if !bytes.Equal(expected, actual) {
		return Alias{}, fault.New(409, "custody_alias_conflict", "别名不再匹配原始请求")
	}
	return result, nil
}

func (s *Store) stableDB(ctx context.Context) (*sql.DB, error) {
	db, err := sqlite.Open(ctx, filepath.Join(s.root, "custody.sqlite3"), true)
	if err != nil {
		return nil, err
	}
	if err = check(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
func (s *Store) stableStatus(ctx context.Context, owner, request string) (Receipt, error) {
	db, err := s.stableDB(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer db.Close()
	return (&Store{db: db}).status(ctx, owner, request)
}
