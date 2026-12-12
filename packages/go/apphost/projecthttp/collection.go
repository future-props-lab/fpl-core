package projecthttp

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// Collection binds the common unpaginated project protocol. The host mounts
// each operation and supplies its own request types and validated writes.
type Collection[Project, Creation, Update any] struct {
	Repository interface {
		List(context.Context, string) ([]Project, error)
		Get(context.Context, string, string) (Project, error)
	}
	Service interface {
		Create(context.Context, string, string, Creation, func(context.Context) error) (Project, error)
		Patch(context.Context, string, string, Update, func(context.Context) error) (Project, error)
	}
}

func (c Collection[P, C, U]) List(w http.ResponseWriter, r *http.Request) error {
	actor, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	items, err := c.Repository.List(r.Context(), actor.OwnerID)
	return WriteRead(w, r, actor, map[string]any{"items": items}, err)
}

func (c Collection[P, C, U]) Get(w http.ResponseWriter, r *http.Request) error {
	actor, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	item, err := c.Repository.Get(r.Context(), actor.OwnerID, r.PathValue("project"))
	return WriteRead(w, r, actor, item, err)
}

func (c Collection[P, C, U]) Create(w http.ResponseWriter, r *http.Request) error {
	actor, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	input, err := jsonio.Decode[C](w, r, 4096)
	if err != nil {
		return err
	}
	request, err := operations.ProjectRequestIDOrNew(r.Header)
	if err != nil {
		return err
	}
	item, err := c.Service.Create(r.Context(), actor.OwnerID, request, input, actor.Refresh)
	return WriteEdit(w, r, actor, item, err)
}

func (c Collection[P, C, U]) Patch(w http.ResponseWriter, r *http.Request) error {
	actor, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	input, err := jsonio.Decode[U](w, r, 4096)
	if err != nil {
		return err
	}
	item, err := c.Service.Patch(r.Context(), actor.OwnerID, r.PathValue("project"), input, actor.Refresh)
	return WriteEdit(w, r, actor, item, err)
}
