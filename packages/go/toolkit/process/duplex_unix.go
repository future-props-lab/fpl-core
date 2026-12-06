//go:build darwin || linux

package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"
)

var ErrDuplexCleanup = errors.New("工具进程回收未确认")

// DuplexOptions describes an explicitly configured, shell-free protocol process.
// A nil Env selects a minimal environment; it never means os.Environ().
type DuplexOptions struct {
	Executable string
	Args       []string
	Dir        string
	Env        []string
	// GracePeriod bounds both EOF shutdown and SIGTERM shutdown. Zero uses
	// 250 ms. Values above 5 s are rejected before starting a process.
	GracePeriod time.Duration
}

// DuplexSession owns one process group and its protocol pipes. Callers must
// defer Close, including after Wait. No PID or caller-supplied kill target exists.
type DuplexSession struct {
	command   *exec.Cmd
	input     *os.File
	output    *os.File
	grace     time.Duration
	exited    *duplexLeader
	once      sync.Once
	done      chan struct{}
	result    Result
	err       error
	stopWatch func() bool
}

type duplexLeader struct {
	done chan struct{}
	err  error
}

func StartDuplex(ctx context.Context, options DuplexOptions) (*DuplexSession, error) {
	if !filepath.IsAbs(options.Executable) || options.GracePeriod < 0 || options.GracePeriod > 5*time.Second || options.Dir != "" && !filepath.IsAbs(options.Dir) {
		return nil, fmt.Errorf("工具执行路径或关闭期限无效")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	input, childInput, err := pipeInput()
	if err != nil {
		return nil, fmt.Errorf("无法准备工具输入")
	}
	output, childOutput, err := os.Pipe()
	if err != nil {
		input.Close()
		childInput.Close()
		return nil, fmt.Errorf("无法准备工具输出")
	}
	command := exec.Command(options.Executable, slices.Clone(options.Args)...)
	command.Dir = options.Dir
	command.Env = slices.Clone(options.Env)
	if command.Env == nil {
		command.Env = []string{"PATH=" + filepath.Dir(options.Executable) + ":/usr/bin:/bin", "LANG=en_US.UTF-8"}
	}
	command.Stdin, command.Stdout, command.Stderr = childInput, childOutput, io.Discard
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		input.Close()
		childInput.Close()
		output.Close()
		childOutput.Close()
		return nil, fmt.Errorf("无法启动已配置的协议工具")
	}
	childInput.Close()
	childOutput.Close()
	exited := watchDuplexLeader(command.Process.Pid)
	session := &DuplexSession{command: command, input: input, output: output, grace: options.GracePeriod, exited: exited, done: make(chan struct{}), result: Result{ExitCode: -1}}
	if session.grace == 0 {
		session.grace = 250 * time.Millisecond
	}
	// Assign the cancellation watcher before starting the natural-exit watcher.
	// finish does not read stopWatch; Close/Wait retire it after done instead.
	session.stopWatch = context.AfterFunc(ctx, func() { session.shutdown(ctx.Err()); session.output.Close() })
	go func() {
		<-exited.done
		session.shutdown(exited.err)
	}()
	return session, nil
}

func pipeInput() (*os.File, *os.File, error) {
	reader, writer, err := os.Pipe()
	return writer, reader, err
}

func (s *DuplexSession) Stdin() io.WriteCloser { return s.input }
func (s *DuplexSession) Stdout() io.ReadCloser { return s.output }

func (s *DuplexSession) shutdown(cause error) {
	s.once.Do(func() { go s.finish(cause) })
}

func (s *DuplexSession) finish(cause error) {
	defer close(s.done)
	s.input.Close() // also releases blocked concurrent writes
	// Never reap the leader before the last group signal. Even when it has
	// already exited, its unreaped PID prevents a reused PGID becoming a target.
	timer := time.NewTimer(s.grace)
	select {
	case <-s.exited.done:
		timer.Stop()
	case <-timer.C:
	}
	termErr := signalDuplexGroup(s.command.Process.Pid, syscall.SIGTERM)
	if termErr == nil {
		timer = time.NewTimer(s.grace)
		<-timer.C
	}
	killErr := signalDuplexGroup(s.command.Process.Pid, syscall.SIGKILL)
	s.err = duplexSignalError(termErr, killErr)
	waited := make(chan error, 1)
	go func() { waited <- s.command.Wait() }()
	err, confirmed := awaitDuplexReap(waited, time.After(5*time.Second))
	if confirmed {
		s.result.ExitCode = s.command.ProcessState.ExitCode()
		if s.err == nil && cause != nil {
			s.err = cause
		}
		if s.err == nil && err != nil {
			s.err = fmt.Errorf("协议工具退出状态 %d", s.result.ExitCode)
		}
	} else {
		s.err = errors.Join(s.err, ErrDuplexCleanup)
	}
}

func duplexSignalError(termErr, killErr error) error {
	// The leader is still unreaped. A final empty-group observation proves no
	// live members remain even if TERM raced an earlier exit transition.
	// Successful KILL alone never excuses a previous permission error.
	if errors.Is(killErr, syscall.ESRCH) {
		return nil
	}
	if termErr != nil && !errors.Is(termErr, syscall.ESRCH) || killErr != nil {
		return fmt.Errorf("%w: %v", ErrDuplexCleanup, errors.Join(termErr, killErr))
	}
	return nil
}

func awaitDuplexReap(waited <-chan error, deadline <-chan time.Time) (error, bool) {
	select {
	case err := <-waited:
		return err, true
	case <-deadline:
		// A scheduler pause may make both events ready. Accept actual completed
		// Wait evidence; the deadline itself never proves process cleanup.
		select {
		case err := <-waited:
			return err, true
		default:
			return nil, false
		}
	}
}

// Wait observes termination and group cleanup. Read protocol output before
// calling Wait; buffered final output remains readable until Close.
func (s *DuplexSession) Wait() (Result, error) {
	<-s.done
	s.stopWatch()
	return s.result, s.err
}

// Close unblocks protocol I/O, requests EOF shutdown, then terminates only this
// session's owned group. Concurrent/repeated Close calls await the same result.
func (s *DuplexSession) Close() error {
	s.output.Close()
	s.shutdown(nil)
	_, err := s.Wait()
	if errors.Is(err, ErrDuplexCleanup) {
		return err
	}
	return nil
}
