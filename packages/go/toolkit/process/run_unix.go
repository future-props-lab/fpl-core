//go:build darwin || linux

// Package process runs bounded, cancellable one-shot native tools without a shell.
package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

var ErrOutputLimit = errors.New("工具输出超过大小限制")

type Options struct {
	Executable string
	Args       []string
	Dir        string
	Env        []string
	Input      io.Reader
	Files      []*os.File
	// Zero discards stdout. Stderr is always discarded; it may contain private input details.
	MaxStdout int64
	Timeout   time.Duration
}
type Result struct {
	Output   []byte
	ExitCode int
}
type bounded struct {
	buffer   bytes.Buffer
	maximum  int64
	exceeded bool
}

func (b *bounded) Write(value []byte) (int, error) {
	remaining := b.maximum - int64(b.buffer.Len())
	if int64(len(value)) > remaining {
		b.exceeded = true
		if remaining > 0 {
			b.buffer.Write(value[:int(remaining)])
		}
		return int(max(0, remaining)), ErrOutputLimit
	}
	return b.buffer.Write(value)
}
func Run(ctx context.Context, o Options) (Result, error) {
	var result Result
	if !filepath.IsAbs(o.Executable) || o.MaxStdout < 0 || o.MaxStdout > 256<<20 {
		return result, fmt.Errorf("工具执行路径或输出限制无效")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.Command(o.Executable, o.Args...)
	cmd.Dir = o.Dir
	cmd.Stdin = o.Input
	cmd.ExtraFiles = o.Files
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = o.Env
	if cmd.Env == nil {
		cmd.Env = []string{"PATH=" + filepath.Dir(o.Executable) + ":/usr/bin:/bin", "LANG=en_US.UTF-8"}
	}
	cmd.Stderr = io.Discard
	output := &bounded{maximum: o.MaxStdout}
	cmd.Stdout = io.Discard
	if o.MaxStdout > 0 {
		cmd.Stdout = output
	}
	if err := cmd.Start(); err != nil {
		return result, fmt.Errorf("无法启动已配置的本地工具: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var executionErr error
	select {
	case executionErr = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-done:
			timer.Stop()
		case <-timer.C:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
		result.ExitCode = cmd.ProcessState.ExitCode()
		return result, ctx.Err()
	}
	result.ExitCode = cmd.ProcessState.ExitCode()
	result.Output = output.buffer.Bytes()
	if output.exceeded {
		return result, ErrOutputLimit
	}
	if executionErr != nil {
		return result, fmt.Errorf("本地工具执行失败，退出状态 %d", result.ExitCode)
	}
	return result, nil
}
