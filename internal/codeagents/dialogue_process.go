package codeagents

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

// DialoguePlan contains only isolated adapter inputs. Core sessions, account
// database paths, bridge tokens and Go-owned run lease tokens are absent.
type DialoguePlan struct {
	RuntimePath      string   `json:"runtime_path"`
	AgentID          string   `json:"agent_id"`
	Executable       string   `json:"executable"`
	Model            string   `json:"model"`
	Prompt           string   `json:"prompt"`
	ReasoningEffort  *string  `json:"reasoning_effort"`
	ModelVariant     *string  `json:"model_variant"`
	HarnessEffort    *string  `json:"harness_effort"`
	ServiceTier      *string  `json:"service_tier"`
	ImageAttachments []string `json:"image_attachments"`
	ImageGeneration  bool     `json:"image_generation_enabled"`
}
type DialogueToolResult struct {
	Result json.RawMessage `json:"result"`
	Paused bool            `json:"paused"`
}
type DialogueCallbacks struct {
	Event              func(context.Context, json.RawMessage) error
	Tool               func(context.Context, string, json.RawMessage) (DialogueToolResult, error)
	Heartbeat          func(context.Context) error
	ClaimInstruction   func(context.Context, bool) (json.RawMessage, error)
	InstructionReceipt func(context.Context, json.RawMessage) error
	SaveImage          func(context.Context, string, io.Reader, int64) (json.RawMessage, error)
	ImageReceipt       func(context.Context, string) (json.RawMessage, error)
}
type DialogueOutcome struct {
	Status string `json:"status"`
}

func (p ProcessProbe) DialogueAvailable() bool {
	if runtime.GOOS != "darwin" || !p.Available() {
		return false
	}
	info, err := os.Lstat(filepath.Join(filepath.Dir(p.Script), "dialogue.py"))
	return err == nil && info.Mode().IsRegular()
}

func (p ProcessProbe) RunDialogue(ctx context.Context, plan DialoguePlan, callbacks DialogueCallbacks) (DialogueOutcome, error) {
	var out DialogueOutcome
	if !p.DialogueAvailable() || callbacks.Event == nil || callbacks.Tool == nil || callbacks.Heartbeat == nil || callbacks.ClaimInstruction == nil || callbacks.InstructionReceipt == nil {
		return out, unavailableError()
	}
	if plan.ImageGeneration && (callbacks.SaveImage == nil || callbacks.ImageReceipt == nil) {
		return out, unavailableError()
	}
	if !filepath.IsAbs(plan.RuntimePath) {
		return out, unavailableError()
	}
	if _, err := privatefile.CheckRoot(plan.RuntimePath); err != nil {
		return out, unavailableError()
	}
	if !filepath.IsAbs(plan.Executable) || len(plan.Prompt) == 0 || len([]rune(plan.Prompt)) > 400000 {
		return out, unavailableError()
	}
	if info, err := os.Lstat(filepath.Join(filepath.Dir(p.Script), "dialogue.py")); err != nil || !info.Mode().IsRegular() {
		return out, unavailableError()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	bridge, err := newDialogueBridge(runCtx, callbacks)
	if err != nil {
		return out, unavailableError()
	}
	defer bridge.Close()
	if plan.ImageAttachments == nil {
		plan.ImageAttachments = []string{}
	}
	input := struct {
		DialoguePlan
		Schema    int    `json:"schema_version"`
		Operation string `json:"operation"`
		Socket    string `json:"callback_socket"`
		Token     string `json:"callback_token"`
	}{plan, 1, "dialogue", bridge.path, bridge.token}
	encoded, err := json.Marshal(input)
	if err != nil || len(encoded) > 2<<20 {
		return out, unavailableError()
	}
	result, err := process.Run(runCtx, process.Options{Executable: p.Python, Args: []string{"-I", p.Script}, Dir: plan.RuntimePath, Env: probeEnvironment(), Input: bytes.NewReader(encoded), MaxStdout: 8 << 20, Timeout: 930 * time.Second})
	if err != nil || result.ExitCode != 0 {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return DialogueOutcome{Status: "unknown"}, nil
	}
	var envelope struct {
		Schema int             `json:"schema_version"`
		Result DialogueOutcome `json:"result"`
		Error  string          `json:"error"`
	}
	d := json.NewDecoder(bytes.NewReader(result.Output))
	d.DisallowUnknownFields()
	if d.Decode(&envelope) != nil || envelope.Schema != 1 || envelope.Error != "" {
		return DialogueOutcome{Status: "unknown"}, nil
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return DialogueOutcome{Status: "unknown"}, nil
	}
	switch envelope.Result.Status {
	case "completed", "paused", "failed", "unknown":
		return envelope.Result, nil
	}
	return DialogueOutcome{Status: "unknown"}, nil
}

type dialogueBridge struct {
	ctx               context.Context
	cancel            context.CancelFunc
	listener          net.Listener
	root, path, token string
	callbacks         DialogueCallbacks
	mu                sync.Mutex
	connections       map[net.Conn]bool
	workers           sync.WaitGroup
	acceptDone        chan struct{}
	slots             chan struct{}
	once              sync.Once
}

func newDialogueBridge(ctx context.Context, callbacks DialogueCallbacks) (*dialogueBridge, error) {
	root, err := os.MkdirTemp("/tmp", "fpl-agent-callback-")
	if err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	root = canonical
	path := filepath.Join(root, "s")
	listener, err := net.Listen("unix", path)
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		listener.Close()
		os.RemoveAll(root)
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		cancel()
		listener.Close()
		os.RemoveAll(root)
		return nil, err
	}
	b := &dialogueBridge{ctx: ctx, cancel: cancel, listener: listener, root: root, path: path, token: hex.EncodeToString(secret), callbacks: callbacks, connections: map[net.Conn]bool{}, acceptDone: make(chan struct{}), slots: make(chan struct{}, 16)}
	go b.accept()
	return b, nil
}
func (b *dialogueBridge) accept() {
	defer close(b.acceptDone)
	for {
		connection, err := b.listener.Accept()
		if err != nil {
			return
		}
		select {
		case b.slots <- struct{}{}:
		default:
			connection.Close()
			continue
		}
		b.mu.Lock()
		b.connections[connection] = true
		b.workers.Add(1)
		b.mu.Unlock()
		go func() {
			defer func() {
				connection.Close()
				b.mu.Lock()
				delete(b.connections, connection)
				b.mu.Unlock()
				<-b.slots
				b.workers.Done()
			}()
			b.serve(connection)
		}()
	}
}
func (b *dialogueBridge) Close() {
	b.once.Do(func() {
		b.cancel()
		b.listener.Close()
		<-b.acceptDone
		b.mu.Lock()
		for c := range b.connections {
			c.Close()
		}
		b.mu.Unlock()
		b.workers.Wait()
		os.RemoveAll(b.root)
	})
}
func (b *dialogueBridge) serve(connection net.Conn) {
	connection.SetDeadline(time.Now().Add(120 * time.Second))
	reader := bufio.NewReaderSize(connection, (2<<20)+1)
	line, err := reader.ReadSlice('\n')
	if err != nil || len(line) > 2<<20 {
		return
	}
	var input struct {
		Token     string          `json:"token"`
		Operation string          `json:"operation"`
		Arguments json.RawMessage `json:"arguments"`
		Binary    int64           `json:"binary_bytes"`
	}
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || subtle.ConstantTimeCompare([]byte(input.Token), []byte(b.token)) != 1 {
		return
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 120*time.Second)
	defer cancel()
	var result any
	var failure error
	if input.Binary < 0 || input.Binary > 50<<20 || input.Binary != 0 && input.Operation != "image.save" {
		failure = fault.New(422, "validation", "回调二进制范围无效")
	} else {
		result, failure = b.invoke(ctx, input.Operation, input.Arguments, reader, input.Binary)
	}
	response := map[string]any{"ok": failure == nil, "result": result}
	if failure != nil {
		problem := fault.New(503, "callback_unconfirmed", "执行回调未确认")
		var public *fault.Error
		if errors.As(failure, &public) && public.Status >= 400 && public.Status <= 599 {
			problem = public
		}
		response = map[string]any{"ok": false, "error": map[string]any{"code": problem.Code, "status": problem.Status, "current": problem.Current}}
	}
	encoded, err := json.Marshal(response)
	if err != nil || len(encoded) > 2<<20 {
		return
	}
	connection.Write(append(encoded, '\n'))
}
func callbackInput[T any](raw json.RawMessage) (out T, err error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil {
		return out, fault.New(422, "validation", "执行回调字段无效")
	}
	var tail any
	if d.Decode(&tail) != io.EOF {
		return out, fault.New(422, "validation", "执行回调字段无效")
	}
	return out, nil
}
func (b *dialogueBridge) invoke(ctx context.Context, operation string, arguments json.RawMessage, reader io.Reader, binary int64) (any, error) {
	switch operation {
	case "event":
		if b.callbacks.Event == nil {
			break
		}
		return nil, b.callbacks.Event(ctx, arguments)
	case "heartbeat":
		if b.callbacks.Heartbeat == nil {
			break
		}
		if _, err := callbackInput[struct{}](arguments); err != nil {
			return nil, err
		}
		return nil, b.callbacks.Heartbeat(ctx)
	case "tool":
		if b.callbacks.Tool == nil {
			break
		}
		input, err := callbackInput[struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}](arguments)
		if err != nil {
			return nil, err
		}
		return b.callbacks.Tool(ctx, input.Name, input.Arguments)
	case "instruction.claim":
		if b.callbacks.ClaimInstruction == nil {
			break
		}
		input, err := callbackInput[struct {
			Ready *bool `json:"ready"`
		}](arguments)
		if err != nil {
			return nil, err
		}
		if input.Ready == nil {
			return nil, fault.New(422, "validation", "缺少输入就绪状态")
		}
		return b.callbacks.ClaimInstruction(ctx, *input.Ready)
	case "instruction.receipt":
		if b.callbacks.InstructionReceipt == nil {
			break
		}
		return nil, b.callbacks.InstructionReceipt(ctx, arguments)
	case "image.save", "image.receipt":
		input, err := callbackInput[struct {
			Item string `json:"item_id"`
		}](arguments)
		if err != nil {
			return nil, err
		}
		if input.Item == "" || len(input.Item) > 200 {
			return nil, fault.New(422, "validation", "图片回执标识无效")
		}
		if operation == "image.receipt" && b.callbacks.ImageReceipt != nil {
			return b.callbacks.ImageReceipt(ctx, input.Item)
		}
		if operation == "image.save" && b.callbacks.SaveImage != nil && binary > 0 {
			return b.callbacks.SaveImage(ctx, input.Item, io.LimitReader(reader, binary), binary)
		}
	}
	return nil, fault.New(503, "callback_unavailable", "执行回调端口未连接")
}
