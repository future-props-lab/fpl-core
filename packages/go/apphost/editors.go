package apphost

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type editorLease struct {
	Owner string `json:"owner"`
	Ack   string `json:"ack"`
	Error string `json:"error"`
}
type editorState struct {
	// LocalStop finishes after saving. Older and explicitly coordinated operations may have paused Core.
	LocalStop   bool                        `json:"local_stop,omitempty"`
	Schema      int                         `json:"schema_version"`
	Phase       string                      `json:"phase"`
	Operation   string                      `json:"operation"`
	Sessions    map[string]editorLease      `json:"sessions"`
	Blocked     []protocol.LifecycleBlocker `json:"blockers"`
	LastDiscard *editorDiscard              `json:"last_discard,omitempty"`
}
type editorDiscard struct {
	Operation string `json:"operation"`
	At        string `json:"at"`
	Sessions  int    `json:"sessions"`
}
type editorInput struct {
	ID        string `json:"id"`
	Operation string `json:"operation"`
	Saved     *bool  `json:"saved"`
	Error     string `json:"error"`
	Close     bool   `json:"close"`
	Idle      bool   `json:"idle,omitempty"`
}
type EditorSummary struct {
	Phase     string                      `json:"phase"`
	Operation string                      `json:"operation"`
	Sessions  int                         `json:"sessions"`
	Blocked   []protocol.LifecycleBlocker `json:"blocked"`
}

// EditorBarrier retains editor identities until they explicitly close. Missing
// heartbeats cannot prove that a crashed or disconnected window saved its draft.
type EditorBarrier struct {
	mu          sync.Mutex
	commands    sync.Mutex
	root, token string
	state       editorState
	inflight    int
	// Closed IDs are sealed for this server boot. An HTTP request from the old
	// boot cannot survive restart; a new client lifecycle uses a new lease ID.
	closed           map[string]string
	coordinate       func(context.Context, string, string) (protocol.LifecycleReceipt, error)
	settle           func(context.Context) ([]protocol.LifecycleBlocker, error)
	flush            func(string, string) bool
	lastEditorClosed func(context.Context, string) error
}

func initializeEditors(root string) error {
	if err := privatefile.JSON(filepath.Join(root, "hub-control.json"), map[string]string{"token": rand.Text() + rand.Text()}); err != nil {
		return err
	}
	return privatefile.JSON(filepath.Join(root, "hub-lifecycle.json"), editorState{Schema: 1, Phase: "idle", Sessions: map[string]editorLease{}, Blocked: []protocol.LifecycleBlocker{}})
}
func openEditors(root string, coordinate func(context.Context, string, string) (protocol.LifecycleReceipt, error)) (*EditorBarrier, error) {
	raw, err := privatefile.Read(filepath.Join(root, "hub-control.json"), 4096)
	if err != nil {
		return nil, err
	}
	var control struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &control) != nil || len(control.Token) < 32 {
		return nil, fmt.Errorf("保存屏障控制凭据无效")
	}
	raw, err = privatefile.Read(filepath.Join(root, "hub-lifecycle.json"), 4<<20)
	if err != nil {
		return nil, err
	}
	var state editorState
	if json.Unmarshal(raw, &state) != nil || state.Schema != 1 || state.Sessions == nil {
		return nil, fmt.Errorf("保存屏障状态无效，不能丢弃已有编辑会话")
	}
	switch state.Phase {
	case "idle", "saving", "blocked", "stopping", "ready", "failed":
	default:
		return nil, fmt.Errorf("保存屏障阶段无效")
	}
	return &EditorBarrier{root: root, token: control.Token, state: state, coordinate: coordinate, closed: map[string]string{}}, nil
}

// Configure is called by the provider before serving. Only the provider knows
// its writable document paths and owned recovery ledgers; Core does not inspect them.
func (b *EditorBarrier) Configure(flush func(string, string) bool, settle func(context.Context) ([]protocol.LifecycleBlocker, error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.flush = flush
	b.settle = settle
}

// OnLastEditorClosed lets the provider discard its own account-scoped transient
// state. Only an authenticated, confirmed close reaches this hook.
func (b *EditorBarrier) OnLastEditorClosed(cleanup func(context.Context, string) error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lastEditorClosed = cleanup
}
func (b *EditorBarrier) cleanupClosedEditor(ctx context.Context, id, canonical, owner string, idle bool) error {
	// Releasing a saved lease is not a window close. In particular it must not
	// expire provider-owned idempotency results while the editor stays mounted.
	if idle {
		return nil
	}
	b.mu.Lock()
	cleanup := b.lastEditorClosed
	eligible := b.closed[id] == canonical && !b.paused()
	for _, lease := range b.state.Sessions {
		if lease.Owner == canonical {
			eligible = false
		}
	}
	b.mu.Unlock()
	// Provider I/O runs outside the editor lock; account mapping comes from the
	// authenticated principal rather than from untrusted request JSON.
	if eligible && cleanup != nil {
		return cleanup(ctx, owner)
	}
	return nil
}

func (b *EditorBarrier) paused() bool { return b.state.Phase != "idle" && b.state.Phase != "failed" }
func (b *EditorBarrier) summary() EditorSummary {
	return EditorSummary{b.state.Phase, b.state.Operation, len(b.state.Sessions), append([]protocol.LifecycleBlocker{}, b.state.Blocked...)}
}
func (b *EditorBarrier) persist(next editorState) error {
	if err := privatefile.JSON(filepath.Join(b.root, "hub-lifecycle.json"), next); err != nil {
		return err
	}
	b.state = next
	return nil
}
func (b *EditorBarrier) copy() editorState {
	next := b.state
	next.Sessions = make(map[string]editorLease, len(b.state.Sessions))
	for id, row := range b.state.Sessions {
		next.Sessions[id] = row
	}
	next.Blocked = append([]protocol.LifecycleBlocker{}, b.state.Blocked...)
	if b.state.LastDiscard != nil {
		last := *b.state.LastDiscard
		next.LastDiscard = &last
	}
	return next
}
func (b *EditorBarrier) session(ctx context.Context, owner string, input editorInput) (EditorSummary, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return EditorSummary{}, err
	}
	if len(input.ID) < 16 || len(input.ID) > 100 || utf8.RuneCountInString(input.Error) > 300 {
		return EditorSummary{}, fault.New(422, "editor_session_invalid", "编辑会话或保存回执无效")
	}
	if previous, ok := b.closed[input.ID]; ok {
		if previous != owner {
			return EditorSummary{}, fault.New(403, "editor_owner_mismatch", "编辑会话不属于当前账号")
		}
		if input.Close {
			return b.summary(), nil
		}
		return EditorSummary{}, fault.New(409, "editor_session_closed", "此编辑会话已经关闭，请为新窗口登记新的会话")
	}
	next := b.copy()
	row, exists := next.Sessions[input.ID]
	if !exists {
		if len(next.Sessions) >= 10000 {
			return EditorSummary{}, fault.New(409, "editor_sessions_full", "本次运行的编辑会话过多，请完成保存后正常重启")
		}
		// Close may arrive before its first in-flight registration. It must
		// seal that ID without manufacturing a new editor or a save claim.
		if input.Close {
			b.closed[input.ID] = owner
			return b.summary(), nil
		}
		if b.paused() {
			return EditorSummary{}, fault.New(409, "application_stopping", "应用正在停止，暂不接受新编辑会话")
		}
		row.Owner = owner
	}
	if row.Owner != owner {
		return EditorSummary{}, fault.New(403, "editor_owner_mismatch", "编辑会话不属于当前账号")
	}
	if input.Operation != "" && input.Operation == next.Operation && input.Saved != nil {
		row.Ack = ""
		row.Error = input.Error
		if *input.Saved {
			row.Ack = next.Operation
			row.Error = ""
		}
	}
	next.Sessions[input.ID] = row
	// A clean close is independent of a stop operation: the stop may begin
	// between the window's final save and its close request. A close without
	// this explicit save receipt must still retain an unacknowledged lease.
	confirmedClose := input.Close && input.Saved != nil && *input.Saved && input.Error == "" &&
		(input.Operation == "" || input.Operation == next.Operation)
	if input.Close && (!b.paused() || confirmedClose) {
		delete(next.Sessions, input.ID)
	}
	// Unchanged polling performs no disk write; successful saves are durable.
	if before, err := json.Marshal(b.state); err == nil {
		after, _ := json.Marshal(next)
		if string(before) == string(after) {
			return b.summary(), nil
		}
	}
	if err := b.persist(next); err != nil {
		return EditorSummary{}, err
	}
	if input.Close && (!b.paused() || confirmedClose) {
		b.closed[input.ID] = owner
	}
	return b.summary(), nil
}
func (b *EditorBarrier) admit(p Principal, r *http.Request) (func(), error) {
	if r.Method == "GET" || r.Method == "HEAD" || r.Method == "OPTIONS" {
		return func() {}, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused() {
		row, exists := b.state.Sessions[r.Header.Get("X-FPL-Editor-Session")]
		if !exists || row.Owner != p.Account.ID || p.plugin != nil || b.state.Phase != "saving" || b.flush == nil || !b.flush(r.Method, r.URL.Path) {
			return nil, fault.New(409, "application_stopping", "应用正在保存并停止任务")
		}
	}
	b.inflight++
	return func() { b.mu.Lock(); b.inflight--; b.mu.Unlock() }, nil
}
func (b *EditorBarrier) command(ctx context.Context, action, operation string) (EditorSummary, error) {
	return b.runCommand(ctx, action, operation, false)
}

func (b *EditorBarrier) runCommand(ctx context.Context, action, operation string, localStop bool) (EditorSummary, error) {
	b.commands.Lock()
	defer b.commands.Unlock()
	if len(operation) < 1 || len(operation) > 100 {
		return EditorSummary{}, fault.New(422, "validation", "操作编号无效")
	}
	b.mu.Lock()
	if b.paused() && b.state.Operation != operation {
		b.mu.Unlock()
		return EditorSummary{}, fault.New(409, "revision_conflict", "另一停止操作尚未完成")
	}
	next := b.copy()
	switch action {
	case "begin":
		if !b.paused() {
			next.Phase = "saving"
			next.LocalStop = localStop
			next.Operation = operation
			next.Blocked = []protocol.LifecycleBlocker{}
			for id, row := range next.Sessions {
				row.Ack = ""
				row.Error = ""
				next.Sessions[id] = row
			}
			if err := b.persist(next); err != nil {
				b.mu.Unlock()
				return EditorSummary{}, err
			}
		}
		out := b.summary()
		b.mu.Unlock()
		return out, nil
	case "resume":
		if !next.LocalStop {
			b.mu.Unlock()
			if b.coordinate == nil {
				return EditorSummary{}, fault.New(503, "lifecycle_unavailable", "Core 生命周期接口未连接")
			}
			if _, err := b.coordinate(ctx, "resume", operation); err != nil {
				return EditorSummary{}, err
			}
			b.mu.Lock()
		}
		defer b.mu.Unlock()
		next = b.copy()
		if next.Phase == "ready" {
			next.Sessions = map[string]editorLease{}
		}
		next.Phase = "idle"
		next.Operation = ""
		next.LocalStop = false
		next.Blocked = []protocol.LifecycleBlocker{}
		if err := b.persist(next); err != nil {
			return EditorSummary{}, err
		}
		return b.summary(), nil
	case "finish":
		if !b.paused() {
			b.mu.Unlock()
			return EditorSummary{}, fault.New(409, "revision_conflict", "停止操作尚未开始")
		}
		blocked := []protocol.LifecycleBlocker{}
		for _, row := range next.Sessions {
			if row.Ack != operation {
				blocked = append(blocked, protocol.LifecycleBlocker{Kind: "editor_not_saved", Error: row.Error})
			}
		}
		if b.inflight != 0 {
			blocked = append(blocked, protocol.LifecycleBlocker{Kind: "writes_inflight"})
		}
		if len(blocked) > 0 {
			next.Blocked = blocked
			for _, block := range blocked {
				if block.Error != "" {
					next.Phase = "blocked"
				}
			}
			err := b.persist(next)
			out := b.summary()
			b.mu.Unlock()
			return out, err
		}
		if next.LocalStop {
			defer b.mu.Unlock()
			next.Phase = "ready"
			next.Blocked = nil
			err := b.persist(next)
			return b.summary(), err
		}
		next.Phase = "stopping"
		if err := b.persist(next); err != nil {
			b.mu.Unlock()
			return EditorSummary{}, err
		}
		b.mu.Unlock()
		blocked = []protocol.LifecycleBlocker{}
		if b.coordinate == nil || b.settle == nil {
			blocked = append(blocked, protocol.LifecycleBlocker{Kind: "lifecycle_provider_unavailable"})
		} else {
			result, err := b.coordinate(ctx, "stop", operation)
			if err != nil {
				return b.blockFailure(err)
			}
			blocked = append(blocked, result.Blocked...)
			local, err := b.settle(ctx)
			if err != nil {
				return b.blockFailure(err)
			}
			blocked = append(blocked, local...)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		next = b.copy()
		next.Phase = "ready"
		if len(blocked) > 0 {
			next.Phase = "blocked"
		}
		next.Blocked = blocked
		if err := b.persist(next); err != nil {
			return EditorSummary{}, err
		}
		return b.summary(), nil
	default:
		b.mu.Unlock()
		return EditorSummary{}, fault.New(422, "validation", "未知生命周期操作")
	}
}
func (b *EditorBarrier) blockFailure(cause error) (EditorSummary, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.copy()
	next.Phase = "blocked"
	next.Blocked = []protocol.LifecycleBlocker{{Kind: "lifecycle_check_failed"}}
	if err := b.persist(next); err != nil {
		return EditorSummary{}, err
	}
	return b.summary(), cause
}

func (h *Host) installEditors(mux *http.ServeMux) {
	if h.cfg.Editors == nil {
		return
	}
	b := h.cfg.Editors
	mux.HandleFunc("POST /v1/app/editor-session", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		if p.plugin != nil {
			return fault.New(403, "editor_browser_required", "需要浏览器编辑会话")
		}
		input, err := jsonio.Decode[editorInput](w, r, 4096)
		if err != nil {
			return err
		}
		out, err := b.session(r.Context(), p.Account.ID, input)
		if err != nil {
			return err
		}
		if input.Close {
			if err := b.cleanupClosedEditor(r.Context(), input.ID, p.Account.ID, p.OwnerID, input.Idle); err != nil {
				return err
			}
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	mux.HandleFunc("POST /__hub/lifecycle", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		if r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-FPL-Hub-Control")), []byte(b.token)) != 1 {
			return fault.New(403, "hub_control_required", "本机控制凭据无效")
		}
		input, err := jsonio.Decode[struct {
			Action    string `json:"action"`
			Operation string `json:"operation"`
		}](w, r, 4096)
		if err != nil {
			return err
		}
		out, err := b.command(r.Context(), input.Action, input.Operation)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
}
