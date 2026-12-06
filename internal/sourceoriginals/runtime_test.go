package sourceoriginals

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/internal/custody"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"os"
	"path/filepath"
	"testing"
)

func TestAttachedApplicationsShareLeaseButNeverOriginalAuthority(t *testing.T) {
	ctx := context.Background()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(root, 0700)
	store, e := custody.Initialize(ctx, filepath.Join(root, "custody"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	base := &Runtime{custody: store, MaximumBytes: 1024, check: func(context.Context) error { return nil }}
	for _, app := range []string{"dsh-video-editor", "dsh-presentation-workshop", "dsh-thought-workshop"} {
		r, e := OpenAttachedRuntime(ctx, base, publication.Provider{Version: 1, State: "verified_stopped", Application: app, AccountID: "original"}, 1024, func(context.Context) error { return nil })
		if e != nil {
			t.Fatal(e)
		}
		if r.custody != base.custody || r.ownsStore {
			t.Fatal("borrowed lease replaced")
		}
		for _, foreign := range []Scope{{AccountID: "foreign", Application: app, Authorize: func(context.Context) error { return nil }}, {AccountID: "original", Application: "dsh-visual-workshop", Authorize: func(context.Context) error { return nil }}} {
			if _, e = r.Service().OpenReader(ctx, foreign); e == nil {
				t.Fatal("foreign application/owner admitted")
			}
		}
		if e = r.Close(); e != nil {
			t.Fatal(e)
		}
	}
	base.check = func(context.Context) error { return errors.New("revoked") }
	if _, e := OpenAttachedRuntime(ctx, base, publication.Provider{Version: 1, State: "verified_stopped", Application: "dsh-video-editor", AccountID: "original"}, 1024, func(context.Context) error { return nil }); e == nil {
		t.Fatal("revoked lease lent")
	}
}
