package operations

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// ProjectCreationReplay binds an authorized receipt to the exact project
// created by the request. Each provider supplies its own model, deletion lookup
// and delivery check. No saved outcome may fall through to a second create.
func ProjectCreationReplay[T any](ctx context.Context, scope Scope, refresh func(context.Context) error,
	removed func(context.Context, Query, string, string) (bool, error),
	confirmed func(Query) error, identity func(T) string,
) func(Query) (T, bool, error) {
	return AuthorizedReplay(ctx, scope, refresh, func(ctx context.Context, q Query, scope Scope) (T, bool, error) {
		var zero, result T
		raw, found, err := Lookup(ctx, q, scope)
		if err != nil || !found {
			return zero, found, err
		}
		deleted, err := removed(ctx, q, scope.Owner, scope.Resource)
		if err != nil {
			return zero, true, err
		}
		if deleted {
			return zero, true, fault.New(410, "project_deleted", "此创建操作对应的项目已删除")
		}
		if json.Unmarshal(raw, &result) != nil || identity(result) != scope.Resource {
			return zero, true, errors.New("项目创建回执身份无效")
		}
		if err := confirmed(q); err != nil {
			return zero, true, err
		}
		return result, true, nil
	})
}
