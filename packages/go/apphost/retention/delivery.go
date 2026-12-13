package retention

import (
	"context"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

// The journal stores ReferenceChange JSON. Both read-only replay checks and
// targeted delivery must use its wire names and the source decision columns.
func (s *Source) committedRequests() string {
	return `SELECT owner_user_id,request_id FROM ` + s.table + `
        WHERE owner_user_id=? AND state='commit' AND resource_revision=? AND deleted=?
          AND json_extract("change",'$.resource_id')=? AND json_extract("change",'$.resource_kind')=?`
}

// CheckInitialDelivery protects a creation receipt while a revision-zero
// reference decision is awaiting delivery. It reads through the caller's
// transaction without acquiring the worker lock or issuing any writes.
func (s *Source) CheckInitialDelivery(ctx context.Context, q rowQuery, owner, resource string, kinds ...string) error {
	return s.CheckDelivery(ctx, q, owner, resource, 0, kinds...)
}

// CheckDelivery checks only the resource revision named by a saved result.
// A later edit must not block an older receipt. Deletions are separate.
func (s *Source) CheckDelivery(ctx context.Context, q rowQuery, owner, resource string, revision int64, kinds ...string) error {
	if s == nil || q == nil || owner == "" || resource == "" || revision < 0 || len(kinds) == 0 {
		return fault.New(503, "retention_unconfirmed", "缺少素材引用确认信息")
	}
	for _, kind := range kinds {
		if kind == "" {
			return fault.New(503, "retention_unconfirmed", "缺少素材引用类型")
		}
		var pending bool
		if err := q.QueryRowContext(ctx, "SELECT EXISTS("+s.committedRequests()+")", owner, revision, false, resource, kind).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return fault.New(503, "retention_unconfirmed", "项目已保存，素材引用仍待确认，请稍后重试")
		}
	}
	return nil
}

// DeliverInitial is for providers that retry initial delivery on a creation
// replay. Call it outside the business transaction, after verifying identity.
func (s *Source) DeliverInitial(ctx context.Context, owner, kind, resource string) error {
	return s.resume(ctx, s.committedRequests(), owner, 0, false, resource, kind)
}

// DeliverRemoval completes only the committed release for this resource
// revision. A replay never resumes unrelated projects or other task states.
func (s *Source) DeliverRemoval(ctx context.Context, owner, kind, resource string, revision int64) error {
	return s.resume(ctx, s.committedRequests(), owner, revision, true, resource, kind)
}

// RecoverBeforeServing is the startup sequence under the application's
// exclusive lock. No delivery starts if interrupted prepares cannot be marked.
func (s *Source) RecoverBeforeServing(ctx context.Context) error {
	if err := s.RecoverExclusive(ctx); err != nil {
		return err
	}
	return s.ResumePending(ctx)
}

func (s *Source) ResumePending(ctx context.Context) error {
	return s.resume(ctx, "SELECT owner_user_id,request_id FROM "+s.table+" WHERE state IN ('commit','abort') ORDER BY created_at,request_id LIMIT 100")
}

func (s *Source) resume(ctx context.Context, statement string, args ...any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys, err := sqlite.StringPairs(ctx, s.db, statement, args...)
	if err != nil {
		return err
	}
	var result error
	for _, key := range keys {
		if err := s.deliverLocked(ctx, key[0], key[1]); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}
