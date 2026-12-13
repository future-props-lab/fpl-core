package projecthttp

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestOpenFolderRequiresLocalSessionBeforeLookup(t *testing.T) {
	var actor apphost.Principal
	r := httptest.NewRequest("POST", "/projects/one/open-folder", nil)
	r.SetPathValue("project", "one")
	for _, tc := range []struct {
		kind  string
		local bool
		code  string
	}{
		{"management_api_key", true, "browser_session_required"},
		{"session", false, "local_access_required"},
		{"session", true, "folder_open_unavailable"},
	} {
		actor.Actor.AuthKind, actor.Actor.Local = tc.kind, tc.local
		w := httptest.NewRecorder()
		var issue *fault.Error
		if err := OpenFolder(w, r, actor, nil, nil); !errors.As(err, &issue) || issue.Code != tc.code || w.Body.Len() != 0 {
			t.Fatal(tc, err)
		}
	}
}

func TestOpenFolderDoesNotRevealAfterLookupFailureOrCancellation(t *testing.T) {
	var actor apphost.Principal
	actor.Actor.AuthKind, actor.Actor.Local = "session", true
	actor.OwnerID = "local-owner"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "POST", "/projects/one/open-folder", nil)
	r.SetPathValue("project", "one")
	w := httptest.NewRecorder()
	missing := fault.New(404, "not_found", "missing")
	lookup := func(_ context.Context, owner, id string) (string, error) {
		if owner != "local-owner" || id != "one" {
			t.Fatal("incorrect project scope")
		}
		return "", missing
	}
	reveal := func(context.Context, string) error { t.Fatal("opened"); return nil }
	var issue *fault.Error
	if err := OpenFolder(w, r, actor, nil, reveal); !errors.As(err, &issue) || issue.Code != "folder_open_unavailable" {
		t.Fatal("missing resolver", err)
	}
	if err := OpenFolder(w, r, actor, lookup, reveal); err != missing {
		t.Fatal(err)
	}
	cancel()
	if err := OpenFolder(w, r, actor, lookup, reveal); !errors.Is(err, context.Canceled) || w.Body.Len() != 0 {
		t.Fatal(err)
	}
}
