//go:build darwin || linux

// Package engine runs explicitly configured local engines over bounded JSON lines.
// It owns transport and process lifetime; request schemas and resource permissions stay with the provider.
package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type Options struct {
	Executable       string
	Arguments        []string
	Environment      []string
	Directory        string
	IdleTimeout      time.Duration
	MaxRequestBytes  int
	MaxResponseBytes int
	Stderr           io.Writer
}
type Process struct {
	options Options
	serial  chan struct{}
	mu      sync.Mutex
	child   *child
	idle    *time.Timer
	busy    bool
	closed  bool
}
type child struct {
	cmd     *exec.Cmd
	input   *os.File
	output  *os.File
	scanner *bufio.Scanner
	done    chan struct{}
	err     error
	once    sync.Once
}

func New(options Options) (*Process, error) {
	if !filepath.IsAbs(options.Executable) {
		return nil, fmt.Errorf("执行引擎必须使用显式绝对路径")
	}
	if options.Directory != "" && !filepath.IsAbs(options.Directory) {
		return nil, fmt.Errorf("引擎工作目录必须为绝对路径")
	}
	if options.MaxRequestBytes <= 0 {
		options.MaxRequestBytes = 16 << 20
	}
	if options.MaxResponseBytes <= 0 {
		options.MaxResponseBytes = 4 << 20
	}
	if options.IdleTimeout <= 0 {
		options.IdleTimeout = 300 * time.Second
	}
	if options.Environment == nil {
		options.Environment = []string{"PATH=/usr/bin:/bin", "LANG=en_US.UTF-8"}
	}
	if options.Stderr == nil {
		options.Stderr = io.Discard
	}
	return &Process{options: options, serial: make(chan struct{}, 1)}, nil
}
func (p *Process) start() (*child, error) {
	inputReader, inputWriter, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outputReader, outputWriter, err := os.Pipe()
	if err != nil {
		inputReader.Close()
		inputWriter.Close()
		return nil, err
	}
	cmd := exec.Command(p.options.Executable, p.options.Arguments...)
	cmd.Env = p.options.Environment
	cmd.Dir = p.options.Directory
	cmd.Stdin = inputReader
	cmd.Stdout = outputWriter
	cmd.Stderr = p.options.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		inputReader.Close()
		inputWriter.Close()
		outputReader.Close()
		outputWriter.Close()
		return nil, fmt.Errorf("本地引擎启动失败")
	}
	inputReader.Close()
	outputWriter.Close()
	c := &child{cmd: cmd, input: inputWriter, output: outputReader, done: make(chan struct{})}
	c.scanner = bufio.NewScanner(outputReader)
	c.scanner.Buffer(make([]byte, 4096), p.options.MaxResponseBytes)
	go func() { c.err = cmd.Wait(); close(c.done) }()
	return c, nil
}
func (c *child) stop() {
	c.once.Do(func() {
		c.input.Close()
		c.output.Close()
		select {
		case <-c.done:
			return
		default:
		}
		_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-c.done:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL)
			<-c.done
		}
	})
}

// Exchange serializes complete requests, preserving association even for legacy workers without request IDs.
// consume returns true for the terminal message. Failure or cancellation discards the process; requests are never retried.
func (p *Process) Exchange(ctx context.Context, input any, consume func(json.RawMessage) (bool, error)) error {
	select {
	case p.serial <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-p.serial }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if consume == nil {
		return fmt.Errorf("缺少引擎响应处理器")
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return err
	}
	if len(encoded) > p.options.MaxRequestBytes {
		return fmt.Errorf("引擎输入超过大小限制")
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errors.New("本地引擎已关闭")
	}
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	p.busy = true
	c := p.child
	if c != nil {
		select {
		case <-c.done:
			p.child = nil
			go c.stop()
			c = nil
		default:
		}
	}
	if c == nil {
		c, err = p.start()
		if err == nil {
			p.child = c
		}
	}
	if err != nil {
		p.busy = false
		p.mu.Unlock()
		return err
	}
	p.mu.Unlock()
	finished := make(chan error, 1)
	go func() {
		if _, err := c.input.Write(append(encoded, '\n')); err != nil {
			finished <- fmt.Errorf("本地引擎输入已中断")
			return
		}
		for c.scanner.Scan() {
			line := append(json.RawMessage(nil), c.scanner.Bytes()...)
			if !json.Valid(line) {
				finished <- fmt.Errorf("本地引擎响应不是有效 JSON")
				return
			}
			done, err := consume(line)
			if err != nil {
				finished <- err
				return
			}
			if done {
				finished <- nil
				return
			}
		}
		finished <- fmt.Errorf("本地引擎响应中断或超过大小限制")
	}()
	select {
	case err = <-finished:
	case <-ctx.Done():
		c.stop()
		<-finished
		err = ctx.Err()
	}
	p.mu.Lock()
	p.busy = false
	if err != nil || p.closed {
		if p.child == c {
			p.child = nil
		}
		p.mu.Unlock()
		c.stop()
		return err
	}
	p.idle = time.AfterFunc(p.options.IdleTimeout, func() {
		p.mu.Lock()
		if p.child == c && !p.busy {
			p.child = nil
			p.mu.Unlock()
			c.stop()
			return
		}
		p.mu.Unlock()
	})
	p.mu.Unlock()
	return nil
}

func (p *Process) Call(ctx context.Context, input, output any) error {
	return p.Exchange(ctx, input, func(raw json.RawMessage) (bool, error) { return true, json.Unmarshal(raw, output) })
}
func (p *Process) Close() error {
	p.mu.Lock()
	p.closed = true
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	c := p.child
	p.child = nil
	p.mu.Unlock()
	if c != nil {
		c.stop()
	}
	return nil
}
