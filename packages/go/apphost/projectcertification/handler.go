// Package projectcertification supplies the certification boundary and durable
// business audit format. Project data and its transaction belong to the caller.
package projectcertification

import (
	"context"
	"errors"
	"math"
	"net/http"
	"regexp"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Command is dispatched by Handler after browser authorization. Validate only
// checks its shape; it does not authorize arbitrary commands constructed by Go
// callers. Apply implementations must not expose an alternate unauthenticated path.
type Command struct {
	Kind, ProjectID, OwnerID, ActorID, SessionID, RequestID string
	IsOfficial                                              bool
	ExpectedRevision                                        int64
	Refresh                                                 func(context.Context) error
}

type Result struct {
	ID         string `json:"id"`
	IsOfficial bool   `json:"is_official"`
	Revision   int64  `json:"revision"`
}

func (c Command) Validate() error {
	if (c.Kind != "visual" && c.Kind != "galgame") || !identifier.MatchString(c.ProjectID) || !identifier.MatchString(c.RequestID) || c.OwnerID == "" || c.ActorID == "" || c.SessionID == "" || c.Refresh == nil || c.ExpectedRevision < 0 || c.ExpectedRevision == math.MaxInt64 {
		return fault.New(422, "invalid_certification", "项目认证参数无效")
	}
	return nil
}

type Handler struct {
	Kind  string
	Apply func(context.Context, Command) (Result, error)
}

// Install belongs on the business mux wrapped by apphost.Host.Handler. A provider
// installs its own kind only; neither a request nor a plugin chooses a database.
func (h Handler) Install(mux *http.ServeMux) {
	if (h.Kind != "visual" && h.Kind != "galgame") || h.Apply == nil {
		panic("incomplete project certification provider")
	}
	mux.HandleFunc("PATCH /v1/account/project-certification/{kind}/{project_id}", func(w http.ResponseWriter, r *http.Request) {
		if err := h.serve(w, r); err != nil {
			fault.WriteProblem(w, r, err)
		}
	})
}

func (h Handler) serve(w http.ResponseWriter, r *http.Request) error {
	p, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	permissions := protocol.PermissionKeys(p.Account.Role)
	if !slices.Contains(permissions, "projects.certify") || !slices.Contains(permissions, "content.write") {
		return fault.New(403, "forbidden", "当前账号无作品认证权限")
	}
	if err = p.RefreshBrowserWrite(r.Context()); err != nil {
		return err
	}
	if r.PathValue("kind") != h.Kind {
		return fault.New(404, "not_found", "此工坊不提供该类型的作品认证")
	}
	body, err := jsonio.Decode[struct {
		IsOfficial       *bool             `json:"is_official"`
		ExpectedRevision *jsonio.Integer64 `json:"expected_revision"`
	}](w, r, 32<<10)
	if err != nil {
		return err
	}
	if body.IsOfficial == nil || body.ExpectedRevision == nil {
		return fault.New(422, "invalid_certification", "需要目标标记和预期修订号")
	}
	request := r.Header.Get("X-FPL-Operation-ID")
	if request == "" {
		request = uuid.NewString()
	}
	c := Command{Kind: h.Kind, ProjectID: r.PathValue("project_id"), OwnerID: p.OwnerID, ActorID: p.Account.ID, SessionID: *p.Actor.SessionID, RequestID: request, IsOfficial: *body.IsOfficial, ExpectedRevision: int64(*body.ExpectedRevision), Refresh: p.RefreshBrowserWrite}
	if err = c.Validate(); err != nil {
		return err
	}
	w.Header().Set("X-FPL-Operation-ID", request)
	result, err := h.Apply(r.Context(), c)
	if err != nil {
		var commit *sqlite.CommitError
		if errors.As(err, &commit) {
			return fault.New(503, "project_certification_commit_unknown", "提交结果未确认，请先刷新项目核对；请勿更换操作标识直接重试")
		}
		return err
	}
	jsonio.Write(w, 200, result)
	return nil
}
