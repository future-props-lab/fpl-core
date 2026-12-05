package videoprovider

import (
	"context"
	"github.com/future-props-lab/fpl-core/internal/providerresult"
	"io"
	"time"
)

type idleInlineBody struct {
	io.ReadCloser
	timer   *time.Timer
	timeout time.Duration
}

func (b *idleInlineBody) Read(p []byte) (int, error) {
	return providerresult.ProtectReads(b.ReadCloser, b.timer, b.timeout).Read(p)
}
func (b *idleInlineBody) Close() error { b.timer.Stop(); return b.ReadCloser.Close() }
func inlineContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc, *time.Timer) {
	return providerresult.IOContext(parent, timeout)
}
