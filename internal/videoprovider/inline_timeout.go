package videoprovider

import (
	"context"
	"io"
	"time"
)

// Source httpx timeout is a per-I/O timeout, not a total media-transfer deadline.
// A task-bound streaming GET protects headers and each underlying body read;
// decoding/fsync/owner observations do not reset or invent execution authority.
type idleInlineBody struct {
	io.ReadCloser
	timer   *time.Timer
	timeout time.Duration
}

func (b *idleInlineBody) Read(p []byte) (int, error) {
	b.timer.Reset(b.timeout)
	n, e := b.ReadCloser.Read(p)
	b.timer.Stop()
	return n, e
}
func (b *idleInlineBody) Close() error { b.timer.Stop(); return b.ReadCloser.Close() }
func inlineContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc, *time.Timer) {
	ctx, cancel := context.WithCancel(parent)
	timer := time.AfterFunc(timeout, cancel)
	return ctx, func() { timer.Stop(); cancel() }, timer
}
