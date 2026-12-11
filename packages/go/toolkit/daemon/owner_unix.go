//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// WatchOwner is opt-in process supervision. Losing a development owner requests
// the same provider save/task barrier as Stop; it never discards or kills. A
// refused stop resumes the provider so the original draft can be recovered.
func (c *Control) WatchOwner(ctx context.Context, pid int, hooks Hooks, report func(error)) {
	c.watchOwner(ctx, pid, hooks, report, func() bool {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	}, 250*time.Millisecond)
}
func (c *Control) watchOwner(ctx context.Context, pid int, hooks Hooks, report func(error), gone func() bool, interval time.Duration) {
	if pid <= 1 || pid == os.Getpid() || hooks.PrepareStop == nil || hooks.Stop == nil {
		if report != nil {
			report(fmt.Errorf("开发控制器监护参数无效"))
		}
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !gone() {
				continue
			}
			attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
			c.commands.Lock()
			err := c.prepareStop(attempt, hooks, false)
			c.commands.Unlock()
			cancel()
			if err != nil {
				if report != nil {
					report(fmt.Errorf("开发控制器已退出，保存或任务确认未完成；后端已保留供恢复: %w", err))
				}
			} else {
				hooks.Stop()
			}
			return
		}
	}
}
