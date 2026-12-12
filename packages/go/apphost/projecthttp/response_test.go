package projecthttp

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestReadAndConflictRefreshBeforeWritingAnything(t *testing.T) {
	r := httptest.NewRequest("GET", "/projects/one", nil)
	actor := apphost.Principal{} // No identity service is available to confirm the lookup.
	conflict := fmt.Errorf("save: %w", fault.Revision(0, 1, "private"))
	for name, respond := range map[string]func(http.ResponseWriter) error{
		"snapshot": func(w http.ResponseWriter) error { return WriteRead(w, r, actor, "private", nil) },
		"missing": func(w http.ResponseWriter) error {
			return WriteRead(w, r, actor, nil, fault.New(404, "missing", "missing"))
		},
		"edit":   func(w http.ResponseWriter) error { return WriteEdit(w, r, actor, nil, conflict) },
		"delete": func(w http.ResponseWriter) error { return WriteDeletion(w, r, actor, conflict) },
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			var problem *fault.Error
			if err := respond(w); !errors.As(err, &problem) || problem.Code != "core_identity_unavailable" ||
				len(problem.Current) != 0 || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "" {
				t.Fatal("response escaped the authorization check", err)
			}
		})
	}
}

func TestEditPreservesCommitAndPlainValidationErrors(t *testing.T) {
	r := httptest.NewRequest("DELETE", "/projects/one", nil)
	actor := apphost.Principal{}
	w := httptest.NewRecorder()
	invalid := fault.New(422, "validation_error", "missing revision")
	if err := WriteEdit(w, r, actor, nil, invalid); err != invalid || w.Body.Len() != 0 {
		t.Fatal("validation result changed", err)
	}
	if err := WriteDeletion(w, r, actor, nil); err != nil || w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"deleted":true}` {
		t.Fatal("successful transaction was not acknowledged", err, w.Body.String())
	}
}

func TestCollectionRejectsMissingPrincipalBeforeDecodingOrAccessingStorage(t *testing.T) {
	var projects Collection[string, string, string]
	for _, action := range []func(http.ResponseWriter, *http.Request) error{
		projects.List, projects.Get, projects.Create, projects.Patch,
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/projects/one", strings.NewReader("invalid"))
		var problem *fault.Error
		if err := action(w, r); !errors.As(err, &problem) || problem.Status != 401 || w.Body.Len() != 0 {
			t.Fatal("unauthenticated dispatch", err)
		}
	}
}
