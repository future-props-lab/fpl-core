package httpapi

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/internal/taskstore"
)

func modelTaskMethod(method string) bool {
	return method == "task.submit" || method == "task.resume" || method == "task.reconcile"
}
func modelSessionContext(ctx context.Context, session identity.Session) (context.Context, error) {
	id, err := identity.ModelTaskCredential(session)
	if err != nil {
		return ctx, err
	}
	return taskstore.WithCredential(ctx, id), nil
}
func (b Business) modelCoreContext(r *http.Request) (context.Context, error) {
	if _, err := r.Cookie("core_session"); err != nil {
		return r.Context(), nil
	}
	session, err := b.Identity.Current(r, false)
	if err != nil {
		return r.Context(), err
	}
	return modelSessionContext(r.Context(), session)
}
