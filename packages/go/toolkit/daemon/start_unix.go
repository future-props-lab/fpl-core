//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type StartOptions struct {
	Root       string
	Identity   Identity
	Executable string
	Args       []string
	// Nil preserves the provider's installed engine/tool environment. No
	// credential or control bearer is ever placed in process arguments.
	Env []string
}

func acquireLaunch(ctx context.Context, root string) (*lifecycle.Lock, error) {
	timer := time.NewTicker(50 * time.Millisecond)
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lock, err := lifecycle.AcquireNamed(root, ".go-launch.lock")
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// Start serializes local launches and reuses an authenticated running
// instance. Child startup is detached, but ownership remains in the provider
// through its data lock and control channel, never in a JS PID registry.
func Start(ctx context.Context, o StartOptions) (State, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	root, err := privatefile.CheckRoot(o.Root)
	if err != nil {
		return State{}, err
	}
	if !validIdentity(o.Identity) || !filepath.IsAbs(o.Executable) {
		return State{}, fmt.Errorf("服务启动参数不完整")
	}
	info, err := os.Stat(o.Executable)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return State{}, fmt.Errorf("原生服务载荷不可执行")
	}
	lock, err := acquireLaunch(ctx, root)
	if err != nil {
		return State{}, err
	}
	defer lock.Close()
	state, err := Status(ctx, root, o.Identity)
	if err != nil {
		return State{}, err
	}
	if state.Running {
		return state, nil
	}
	fd, err := syscall.Open(filepath.Join(root, "go-service.log"), syscall.O_WRONLY|syscall.O_CREAT|syscall.O_APPEND|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return State{}, err
	}
	log := os.NewFile(uintptr(fd), "go-service.log")
	defer log.Close()
	info, err = log.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return State{}, fmt.Errorf("服务日志类型或权限无效")
	}
	cmd := exec.Command(o.Executable, o.Args...)
	cmd.Env = o.Env
	cmd.Stdin = nil
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	if err = cmd.Start(); err != nil {
		return State{}, fmt.Errorf("无法启动原生服务载荷")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return State{}, fmt.Errorf("启动结果未确认；服务可能仍在启动，请查询状态，没有重复启动或结束进程: %w", ctx.Err())
		case <-done:
			return State{}, fmt.Errorf("服务启动已退出；请查看数据目录内 go-service.log")
		case <-ticker.C:
			state, err := Status(ctx, root, o.Identity)
			if err == nil && state.Running {
				return state, nil
			}
		}
	}
}
