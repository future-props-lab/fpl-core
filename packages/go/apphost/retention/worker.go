package retention

import (
	"context"
	"time"
)

// Run settles only durable commit/abort records. It never starts business mutations.
func (s *Source) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.ResumePending(ctx)
		}
	}
}
