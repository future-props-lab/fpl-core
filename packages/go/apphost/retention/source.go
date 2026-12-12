// Package retention coordinates source-owned transactions with the local Assets component.
// It never decides a document mutation or repeats a model/external side effect.
package retention

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/internal/dbwrite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

type AssetReferences interface {
	PrepareLibraryReferences(context.Context, string, string, assets.ReferenceChange) (assets.ReferenceReceipt, error)
	PreparedReference(context.Context, string, string, assets.ReferenceChange) (*assets.ReferenceReceipt, error)
	CommitReferences(context.Context, string, string, string, int64, bool) (assets.ReferenceReceipt, error)
	AbortReferences(context.Context, string, string, string) (assets.ReferenceReceipt, error)
}
type FileAssetReferences interface {
	PrepareFileMutation(context.Context, string, string, assets.ReferenceChange) (assets.ReferenceReceipt, error)
}
type StoryAssetReferences interface {
	PrepareStoryReferences(context.Context, string, assets.ReferenceChange) (assets.ReferenceReceipt, error)
}
type GalgameFileReferences interface {
	PrepareGalgameFileMutation(context.Context, string, assets.ReferenceChange) (assets.ReferenceReceipt, error)
}
type GalgameProjectRemovals interface {
	PrepareGalgameProjectRemoval(context.Context, string, assets.ReferenceChange) (assets.ReferenceReceipt, error)
}
type Source struct {
	db             *sql.DB
	assets         AssetReferences
	table, service string
	mu             sync.Mutex
	policy         assets.ReferencePolicy
}
type Prepared struct {
	Owner, RequestID, Digest, IntentID string
	Change                             assets.ReferenceChange
	Metadata                           *[]assets.Description
	UnavailableAssets                  []string
}
type pending struct {
	Owner, RequestID, Digest, State string
	Change                          json.RawMessage
	Intent                          sql.NullString
	Revision                        sql.NullInt64
	Deleted                         bool
}

func New(db *sql.DB, refs AssetReferences, table, service string) (*Source, error) {
	return newSource(db, refs, table, service, nil)
}

func NewWithPolicy(db *sql.DB, refs AssetReferences, table, service string, policy assets.ReferencePolicy) (*Source, error) {
	if policy == nil {
		return nil, fmt.Errorf("提供方引用策略不可用")
	}
	return newSource(db, refs, table, service, policy)
}
func newSource(db *sql.DB, refs AssetReferences, table, service string, policy assets.ReferencePolicy) (*Source, error) {
	// The table is a provider-owned constant, never request input.
	if db == nil || refs == nil || !regexp.MustCompile(`^[a-z][a-z0-9_]{0,79}$`).MatchString(table) || !regexp.MustCompile(`^[a-z][a-z0-9-]{0,79}$`).MatchString(service) || (policy == nil && service != "annotation" && service != "presentation" && service != "thought" && service != "galgame") {
		return nil, fmt.Errorf("引用协调器声明无效")
	}
	if service == "galgame" {
		if _, ok := refs.(StoryAssetReferences); !ok {
			return nil, fmt.Errorf("剧情引用策略不可用")
		}
	}
	return &Source{db: db, assets: refs, table: table, service: service, policy: policy}, nil
}
func (s *Source) canonical(change assets.ReferenceChange) (assets.ReferenceChange, error) {
	if s.policy != nil {
		return s.policy.Canonical(change)
	}
	return change.Canonical(s.service)
}
func (s *Source) parse(raw json.RawMessage) (assets.ReferenceChange, error) {
	if s.policy != nil {
		return s.policy.Parse(raw)
	}
	return assets.ParseReferenceChange(s.service, raw)
}
func stamp() string {
	return time.Now().UTC().Truncate(time.Microsecond).Format("2006-01-02 15:04:05.000000")
}

type rowQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Source) load(ctx context.Context, q rowQuery, owner, request string) (pending, error) {
	var row pending
	var body string
	err := q.QueryRowContext(ctx, "SELECT owner_user_id,request_id,change_sha256,\"change\",state,asset_intent_id,resource_revision,deleted FROM "+s.table+" WHERE owner_user_id=? AND request_id=?", owner, request).Scan(&row.Owner, &row.RequestID, &row.Digest, &body, &row.State, &row.Intent, &row.Revision, &row.Deleted)
	row.Change = json.RawMessage(body)
	return row, err
}
func (s *Source) Prepare(ctx context.Context, owner string, change assets.ReferenceChange) (Prepared, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prepareLocked(ctx, owner, change)
}
func (s *Source) prepareLocked(ctx context.Context, owner string, change assets.ReferenceChange) (Prepared, error) {
	var result Prepared
	if owner == "" {
		return result, fault.New(403, "forbidden", "需要资源所有者")
	}
	canonical, err := s.canonical(change)
	if err != nil {
		return result, err
	}
	digest, err := canonical.Digest()
	if err != nil {
		return result, err
	}
	result = Prepared{Owner: owner, RequestID: canonical.RequestID, Digest: digest, Change: canonical}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		prior, err := s.load(ctx, tx, owner, canonical.RequestID)
		if err == nil {
			if prior.Digest != digest {
				return fault.New(409, "request_id_conflict", "引用请求 ID 已用于不同修改")
			}
			if prior.State != "preparing" && prior.State != "prepared" {
				return fault.New(409, "retention_outcome_conflict", "引用修改结果已经确定")
			}
			if prior.Intent.Valid {
				result = Prepared{Owner: owner, RequestID: canonical.RequestID, Digest: digest, IntentID: prior.Intent.String, Change: canonical}
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		now := stamp()
		return dbwrite.RequireReference(tx.ExecContext(ctx, "INSERT INTO "+s.table+"(owner_user_id,request_id,change_sha256,\"change\",authority,state,deleted,created_at,updated_at) VALUES(?,?,?,?,'local-go-retention-v1','preparing',0,?,?)", owner, canonical.RequestID, digest, string(raw), now, now))
	})
	if err != nil {
		return result, err
	}
	if result.IntentID != "" {
		if canonical.MetadataAssets == nil && canonical.CarriedAssets == nil && len(canonical.ProviderFields) == 0 {
			return result, nil
		}
		receipt, err := s.assets.PreparedReference(ctx, owner, s.service, canonical)
		if err != nil {
			return result, err
		}
		if receipt == nil {
			return result, fault.New(503, "retention_unconfirmed", "已接受的素材回执缺失")
		}
		return s.preparedReceipt(result, *receipt)
	}
	var receipt assets.ReferenceReceipt
	if len(canonical.ProviderFields) > 0 {
		policy, ok := s.assets.(FileAssetReferences)
		_, declared := s.policy.(assets.FileMutationPolicy)
		if !ok || !declared {
			return result, fault.New(503, "reference_policy_required", "提供方文件策略不可用")
		}
		receipt, err = policy.PrepareFileMutation(ctx, owner, s.service, canonical)
	} else if s.service == "galgame" && canonical.FileMutation != nil {
		policy, ok := s.assets.(GalgameFileReferences)
		if !ok {
			return result, fault.New(503, "reference_policy_required", "项目素材策略不可用")
		}
		receipt, err = policy.PrepareGalgameFileMutation(ctx, owner, canonical)
	} else if s.service == "galgame" && canonical.ProjectRemoval != nil {
		policy, ok := s.assets.(GalgameProjectRemovals)
		if !ok {
			return result, fault.New(503, "reference_policy_required", "项目删除策略不可用")
		}
		receipt, err = policy.PrepareGalgameProjectRemoval(ctx, owner, canonical)
	} else if s.service == "galgame" {
		receipt, err = s.assets.(StoryAssetReferences).PrepareStoryReferences(ctx, owner, canonical)
	} else {
		receipt, err = s.assets.PrepareLibraryReferences(ctx, owner, s.service, canonical)
	}
	if err != nil {
		return result, err
	}
	result, err = s.preparedReceipt(result, receipt)
	if err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		row, err := s.load(ctx, tx, owner, canonical.RequestID)
		if err != nil {
			return err
		}
		if row.Digest != digest || (row.State != "preparing" && row.State != "prepared") {
			return fault.New(409, "retention_outcome_conflict", "引用修改结果已经确定")
		}
		return dbwrite.RequireReference(tx.ExecContext(ctx, "UPDATE "+s.table+" SET asset_intent_id=?,state='prepared',updated_at=? WHERE owner_user_id=? AND request_id=? AND change_sha256=? AND state IN ('preparing','prepared')", receipt.IntentID, stamp(), owner, canonical.RequestID, digest))
	})
	if err != nil {
		return result, err
	}
	return result, nil
}

// Record joins the business transaction. The caller commits both, or rolls back both.
func (s *Source) Record(ctx context.Context, tx *sql.Tx, p Prepared, revision int64, deleted bool) error {
	row, err := s.load(ctx, tx, p.Owner, p.RequestID)
	if err != nil {
		return err
	}
	if row.Digest != p.Digest || !row.Intent.Valid || row.Intent.String != p.IntentID {
		return fault.New(409, "retention_intent_missing", "引用准备不存在")
	}
	stored, err := s.parse(row.Change)
	if err != nil {
		return err
	}
	stored, err = s.canonical(stored)
	if err != nil {
		return err
	}
	storedDigest, err := stored.Digest()
	if err != nil {
		return err
	}
	if storedDigest != row.Digest {
		return fault.New(409, "retention_unconfirmed", "引用变更摘要与源记录不匹配")
	}
	if revision <= stored.Expected || (deleted && len(stored.Assets) > 0) {
		return fault.New(422, "invalid_resource_revision", "引用结果必须推进资源版本，删除后的引用必须为空")
	}
	if row.State == "commit" && row.Revision.Valid && row.Revision.Int64 == revision && row.Deleted == deleted {
		return nil
	}
	if row.State != "prepared" {
		return fault.New(409, "retention_outcome_conflict", "引用修改结果已经确定")
	}
	r, err := tx.ExecContext(ctx, "UPDATE "+s.table+" SET state='commit',resource_revision=?,deleted=?,updated_at=? WHERE owner_user_id=? AND request_id=? AND change_sha256=? AND state='prepared'", revision, deleted, stamp(), p.Owner, p.RequestID, p.Digest)
	return dbwrite.RequireOne(r, err, fault.New(409, "retention_outcome_conflict", "引用修改结果已经确定"))
}

// AbortAfterRollback may be called only after a confirmed source rollback, never after a CommitError.
func (s *Source) AbortAfterRollback(ctx context.Context, p Prepared) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.abortLocked(ctx, p)
	return err
}

// Report whether this exact attempt has a durable abort to deliver. In
// particular, stale cleanup must not dispatch another attempt's commit.
func (s *Source) abortLocked(ctx context.Context, p Prepared) (bool, error) {
	var deliver bool
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		row, err := s.load(ctx, tx, p.Owner, p.RequestID)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		// Never change the outcome of a different or already settled attempt.
		if row.Digest != p.Digest {
			return nil
		}
		if row.State != "preparing" && row.State != "prepared" {
			deliver = row.State == "abort"
			return nil
		}
		deliver = true
		return dbwrite.RequireReference(tx.ExecContext(ctx, "UPDATE "+s.table+" SET state='abort',updated_at=? WHERE owner_user_id=? AND request_id=? AND change_sha256=? AND state IN ('preparing','prepared')", stamp(), p.Owner, p.RequestID, p.Digest))
	})
	return deliver && err == nil, err
}

func (s *Source) deliverLocked(ctx context.Context, owner, request string) error {
	row, err := s.load(ctx, s.db, owner, request)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if row.State != "commit" && row.State != "abort" {
		return nil
	}
	change, err := s.parse(row.Change)
	if err != nil {
		return err
	}
	canonical, err := s.canonical(change)
	if err != nil {
		return err
	}
	digest, err := canonical.Digest()
	if err != nil {
		return err
	}
	if digest != row.Digest {
		return fault.New(409, "retention_unconfirmed", "引用变更摘要与源记录不匹配")
	}
	identity := row.Intent.String
	if identity == "" {
		if row.State != "abort" {
			return fault.New(409, "retention_intent_missing", "源提交没有对应素材准备")
		}
		prior, err := s.assets.PreparedReference(ctx, owner, s.service, canonical)
		if err != nil {
			return err
		}
		if prior != nil {
			identity = prior.IntentID
		}
	}
	var receipt any = map[string]string{"state": "not_prepared"}
	if identity != "" {
		if row.State == "commit" {
			if !row.Revision.Valid {
				return fault.New(409, "retention_unconfirmed", "源提交缺少资源版本")
			}
			receipt, err = s.assets.CommitReferences(ctx, owner, s.service, identity, row.Revision.Int64, row.Deleted)
		} else {
			receipt, err = s.assets.AbortReferences(ctx, owner, s.service, identity)
		}
		if err != nil {
			return err
		}
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	var storedIdentity any
	if identity != "" {
		storedIdentity = identity
	}
	return dbwrite.RequireReference(s.db.ExecContext(ctx, "UPDATE "+s.table+" SET state='delivered',asset_intent_id=?,delivered_result=?,updated_at=? WHERE owner_user_id=? AND request_id=? AND state=?", storedIdentity, string(raw), stamp(), owner, request, row.State))
}
func (s *Source) Deliver(ctx context.Context, owner, request string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deliverLocked(ctx, owner, request)
}

// RecoverExclusive is a startup-only operation under the source application's process lock.
// A prior source transaction cannot still commit, and its outcome marker shares the business transaction.
func (s *Source) RecoverExclusive(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, "UPDATE "+s.table+" SET state='abort',updated_at=? WHERE state IN ('preparing','prepared')", stamp())
	return err
}
func (s *Source) preparedReceipt(prepared Prepared, receipt assets.ReferenceReceipt) (Prepared, error) {
	if len(prepared.Change.ProviderFields) > 0 {
		probe := prepared.Change
		probe.ProviderFields = receipt.ProviderFields
		raw, e := json.Marshal(probe)
		if e != nil {
			return prepared, e
		}
		parsed, e := s.parse(raw)
		if e != nil {
			return prepared, e
		}
		parsed, e = s.canonical(parsed)
		if e != nil {
			return prepared, e
		}
		digest, e := parsed.Digest()
		if e != nil {
			return prepared, e
		}
		if digest != prepared.Digest {
			return prepared, fault.New(503, "retention_unconfirmed", "原件回执范围不符")
		}
	}
	return preparedMetadata(prepared, receipt)
}
