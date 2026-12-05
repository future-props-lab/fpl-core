package providerresult

import (
	"context"
	"io"
	"time"
)

// Source httpx timeout is a per-I/O timeout, not a total media-transfer deadline.
// A task-bound streaming GET protects headers and each underlying body read;
// decoding/fsync/owner observations do not reset or invent execution authority.
type IdleBody struct {
	io.ReadCloser
	timer   *time.Timer
	timeout time.Duration
}

func (b *IdleBody) Read(p []byte) (int, error) {
	b.timer.Reset(b.timeout)
	n, e := b.ReadCloser.Read(p)
	b.timer.Stop()
	return n, e
}
func (b *IdleBody) Close() error { b.timer.Stop(); return b.ReadCloser.Close() }
func IOContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc, *time.Timer) {
	ctx, cancel := context.WithCancel(parent)
	timer := time.AfterFunc(timeout, cancel)
	return ctx, func() { timer.Stop(); cancel() }, timer
}

func ProtectReads(body io.ReadCloser, timer *time.Timer, timeout time.Duration) io.ReadCloser {
	return &IdleBody{body, timer, timeout}
}

type progressBody struct {
	io.ReadCloser
	timer   *time.Timer
	timeout time.Duration
}

func (b *progressBody) Read(p []byte) (int, error) {
	b.timer.Reset(b.timeout)
	n, e := b.ReadCloser.Read(p)
	if n > 0 {
		b.timer.Reset(b.timeout)
	}
	return n, e
}

// ProtectUpload keeps the same I/O-idle deadline while net/http consumes a
// streaming request. Stalled network writes/response headers still time out.
func ProtectUpload(body io.ReadCloser, timer *time.Timer, timeout time.Duration) io.ReadCloser {
	return &progressBody{body, timer, timeout}
}
