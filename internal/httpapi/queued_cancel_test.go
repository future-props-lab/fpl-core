package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/core-client"
)

func TestApplicationSDKQueueOnlyCancelPreservesIssuedImageRequest(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f := newNativeImageFixture(t, func(w http.ResponseWriter, r *http.Request, f *nativeImageFixture) {
		once.Do(func() { close(started) })
		select {
		case <-release:
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"b64_json": base64.StdEncoding.EncodeToString(f.original)}}})
		case <-r.Context().Done():
		}
	})
	ctx := context.Background()
	native := f.input
	native.ApplicationID = f.app.ID
	queued, _, err := f.tenant.Store.Admit(ctx, native, json.RawMessage(`{"kind":"volcengine_image"}`))
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.sdk.CancelQueuedTask(ctx, f.session.Token, queued.ID)
	if err != nil || done.Status != "cancelled" || f.calls.Load() != 0 {
		t.Fatal(done.Status, err)
	}
	private := f.input
	private.ApplicationID = "core"
	private.RequestID = "private"
	other, _, err := f.tenant.Store.Admit(ctx, private, json.RawMessage(`{"kind":"volcengine_image"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.sdk.CancelQueuedTask(ctx, f.session.Token, other.ID); err == nil {
		t.Fatal("application cancelled another audience")
	}
	f.input.RequestID = "active"
	task, err := f.sdk.Submit(ctx, f.session.Token, f.input)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	_, err = f.sdk.CancelQueuedTask(ctx, f.session.Token, task.ID)
	var p *client.Error
	if err == nil || !errors.As(err, &p) || p.Status != 409 {
		close(release)
		t.Fatal("already issued image accepted as queued cancel", err)
	}
	close(release)
	if final := f.settled(t, task.ID, true); final.Status != "completed" || f.calls.Load() != 1 {
		t.Fatal(final.Status, f.calls.Load())
	}
}
