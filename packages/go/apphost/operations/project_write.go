package operations

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// AuthorizedReplay rechecks access after a possibly blocking receipt read.
// A miss continues to the provider's own write authorization and transaction.
// The provider validates the decoded record, including any deletion markers.
func AuthorizedReplay[T any](ctx context.Context, scope Scope, refresh func(context.Context) error,
	read func(context.Context, Query, Scope) (T, bool, error)) func(Query) (T, bool, error) {
	return func(q Query) (T, bool, error) {
		var zero T
		if refresh == nil {
			return zero, false, fault.New(503, "project_authorization_unavailable", "项目操作授权不可用")
		}
		value, found, err := read(ctx, q, scope)
		if found || err != nil {
			if denied := refresh(ctx); denied != nil {
				return zero, false, denied
			}
		}
		return value, found, err
	}
}

// RequireProjectInsert checks each row of a project and its initial content.
func RequireProjectInsert(result sql.Result, err error) error {
	return requireOneRow(result, err, fault.New(503, "project_create_unconfirmed", "项目及初始内容未能完整写入"))
}

// RequireProjectUpdate guards a revision-conditional update before publishing
// the new revision. Callers still own the initial read and conflict snapshot.
func RequireProjectUpdate(result sql.Result, err error) error {
	return requireOneRow(result, err, fault.New(409, "revision_conflict", "项目未能更新，请重新读取当前版本"))
}

func requireOneRow(result sql.Result, err error, mismatch error) error {
	if err != nil {
		return err
	}
	if result == nil {
		return mismatch
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return mismatch
	}
	return nil
}
