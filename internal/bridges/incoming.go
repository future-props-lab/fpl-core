package bridges

import (
	"context"
	"encoding/json"
	"sync"
)

// Only the socket reader dispatches requests. Workers remove their own IDs once
// the reply is written. Callback responses have a separate namespace.
type incomingCalls struct {
	mu      sync.Mutex
	active  map[string]incomingCall
	workers sync.WaitGroup
}

type incomingCall struct {
	cancel  context.CancelFunc
	written <-chan struct{}
}

func (calls *incomingCalls) wait() { calls.workers.Wait() }

func (calls *incomingCalls) cancel(key string) {
	calls.mu.Lock()
	cancel := calls.active[key].cancel
	calls.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// A duplicate ID during execution is a protocol error. Once a reply is being
// written, the peer can see it and reuse the ID before Write returns locally.
// Wait for that reply without holding a lock across network I/O.
func (calls *incomingCalls) dispatch(ctx context.Context, body message, handle Handler, reply func(message)) bool {
	key := string(body.ID)
	calls.mu.Lock()
	if prior, ok := calls.active[key]; ok {
		calls.mu.Unlock()
		if prior.written == nil {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-prior.written:
		}
		calls.mu.Lock()
	}
	if ctx.Err() != nil {
		calls.mu.Unlock()
		return false
	}
	if len(calls.active) >= 64 {
		calls.mu.Unlock()
		reply(message{ID: body.ID, Error: &rpcError{Code: "bridge_busy", Message: "连接请求过多，请稍后重试"}})
		return true
	}
	if calls.active == nil {
		calls.active = make(map[string]incomingCall)
	}
	requestCtx, stop := context.WithCancel(ctx)
	calls.active[key] = incomingCall{cancel: stop}
	calls.mu.Unlock()
	calls.workers.Go(func() {
		defer stop()
		response := responseFor(requestCtx, body, handle)
		written := make(chan struct{})
		calls.mu.Lock()
		calls.active[key] = incomingCall{written: written}
		calls.mu.Unlock()

		reply(response)

		calls.mu.Lock()
		delete(calls.active, key)
		close(written)
		calls.mu.Unlock()
	})
	return true
}

func responseFor(ctx context.Context, body message, handle Handler) message {
	result, err := handle(ctx, body.Method, body.Params)
	out := message{ID: body.ID}
	if err == nil {
		out.Result, err = json.Marshal(result)
	}
	if err != nil {
		out.Error = rpcFailure(err)
	}
	return out
}
