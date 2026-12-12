package bridges

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func TestRequestIDReusedWhileReplyFinishes(t *testing.T) {
	for _, disconnect := range []bool{false, true} {
		t.Run(fmt.Sprintf("disconnect=%t", disconnect), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls incomingCalls
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var runs atomic.Int32
				handle := func(context.Context, string, json.RawMessage) (any, error) { return runs.Add(1), nil }
				request := message{ID: json.RawMessage(`"reused"`), Method: "read"}
				replies := make(chan message, 2)
				flushed := make(chan struct{})
				if !calls.dispatch(ctx, request, handle, func(body message) {
					replies <- body // the peer has already read the frame
					<-flushed       // local Write has not yet returned
				}) {
					t.Fatal("first request refused")
				}
				if string((<-replies).Result) != "1" {
					t.Fatal("incorrect first reply")
				}

				accepted := make(chan bool, 1)
				go func() {
					accepted <- calls.dispatch(ctx, request, handle, func(body message) { replies <- body })
				}()
				synctest.Wait()
				if len(accepted) != 0 || runs.Load() != 1 {
					t.Fatal("reuse must wait for the pending write")
				}
				if disconnect {
					cancel()
				}
				close(flushed)
				if <-accepted == disconnect {
					t.Fatal("unexpected admission after pending write")
				}
				calls.wait()
				if disconnect {
					if runs.Load() != 1 || len(replies) != 0 {
						t.Fatal("replayed after disconnect")
					}
				} else if len(replies) != 1 || string((<-replies).Result) != "2" {
					t.Fatal("did not process second request exactly once")
				}
			})
		})
	}
}

func TestActiveDuplicateAndRequestLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls incomingCalls
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var runs atomic.Int32
		handle := func(ctx context.Context, _ string, _ json.RawMessage) (any, error) {
			runs.Add(1)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		replies := make(chan message, 66)
		dispatch := func(id int) bool {
			return calls.dispatch(ctx, message{ID: json.RawMessage(fmt.Sprint(id)), Method: "read"}, handle, func(m message) { replies <- m })
		}
		for i := 0; i < 64; i++ {
			if !dispatch(i) {
				t.Fatal("early refusal", i)
			}
		}
		synctest.Wait()
		if dispatch(0) || !dispatch(64) {
			t.Fatal("active duplicate must disconnect, overload must reply")
		}
		full := <-replies
		if full.Error == nil || full.Error.Code != "bridge_busy" || string(full.ID) != "64" || runs.Load() != 64 {
			t.Fatal("limit ignored")
		}
		calls.cancel("0")
		stopped := <-replies
		if stopped.Error == nil || stopped.Error.Code != "cancelled" || string(stopped.ID) != "0" {
			t.Fatal("requested operation not cancelled")
		}
		if !dispatch(0) {
			t.Fatal("slot after cancellation not released")
		}
		cancel()
		calls.wait()
		if runs.Load() != 65 || len(replies) != 64 {
			t.Fatal("unexpected number of requests")
		}
	})
}
