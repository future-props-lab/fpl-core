// Package bridges owns bounded JSON-RPC socket lifetimes. It does not own the
// Core service or the lifetime of durable business tasks.
package bridges

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

type Handler func(context.Context, string, json.RawMessage) (any, error)
type Authorize func(context.Context) error
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}
type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}
type Hub struct {
	mu     sync.Mutex
	online map[string]*Connection
	closed bool
}

func New() *Hub                         { return &Hub{online: map[string]*Connection{}} }
func (h *Hub) Connected(id string) bool { h.mu.Lock(); defer h.mu.Unlock(); return h.online[id] != nil }
func (h *Hub) Disconnect(id string) {
	h.mu.Lock()
	c := h.online[id]
	h.mu.Unlock()
	if c != nil {
		c.close()
	}
}
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	connections := make([]*Connection, 0, len(h.online))
	for _, c := range h.online {
		if c != nil {
			connections = append(connections, c)
		}
	}
	h.mu.Unlock()
	for _, c := range connections {
		c.close()
	}
}

type Connection struct {
	socket   *websocket.Conn
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	requests map[string]context.CancelFunc
	pending  map[string]chan message
	wg       sync.WaitGroup
}

func (c *Connection) close() { c.cancel(); c.socket.CloseNow() }
func (c *Connection) send(v message) error {
	v.JSONRPC = "2.0"
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	return c.socket.Write(ctx, websocket.MessageText, raw)
}
func rpcFailure(err error) *rpcError {
	var safe *fault.Error
	if errors.As(err, &safe) {
		return &rpcError{Code: safe.Code, Message: safe.Detail}
	}
	if errors.Is(err, context.Canceled) {
		return &rpcError{Code: "cancelled", Message: "请求已取消"}
	}
	return &rpcError{Code: "bridge_error", Message: "连接请求失败"}
}
func validID(id json.RawMessage) bool {
	if len(id) == 0 || len(id) > 256 || bytes.Equal(id, []byte("null")) {
		return false
	}
	var value any
	d := json.NewDecoder(bytes.NewReader(id))
	d.UseNumber()
	if d.Decode(&value) != nil {
		return false
	}
	switch value.(type) {
	case string, json.Number:
		return true
	}
	return false
}

// Serve reserves the bridge before the upgrade, preventing concurrent sockets
// from sharing one callback/request namespace. Authorization is checked again
// for every message, not merely during the HTTP handshake.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, id string, authorize Authorize, connect func(*Connection) Handler) {
	h.mu.Lock()
	_, exists := h.online[id]
	if h.closed || exists {
		h.mu.Unlock()
		fault.Write(w, fault.New(409, "bridge_connected", "连接已在线或服务正在停止"))
		return
	}
	h.online[id] = nil
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(h.online, id); h.mu.Unlock() }()
	socket, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		return
	}
	socket.SetReadLimit(32 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	c := &Connection{socket: socket, ctx: ctx, cancel: cancel, requests: map[string]context.CancelFunc{}, pending: map[string]chan message{}}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		c.close()
		return
	}
	h.online[id] = c
	h.mu.Unlock()
	defer func() { c.close(); c.wg.Wait() }()
	handler := connect(c)
	for {
		kind, raw, err := socket.Read(ctx)
		if err != nil {
			return
		}
		if err := authorize(ctx); err != nil {
			return
		}
		if kind != websocket.MessageText {
			return
		}
		var body message
		if json.Unmarshal(raw, &body) != nil || body.JSONRPC != "2.0" {
			return
		}
		if body.Method == "" {
			c.mu.Lock()
			receiver := c.pending[string(body.ID)]
			c.mu.Unlock()
			if receiver != nil {
				select {
				case receiver <- body:
				default:
				}
			}
			continue
		}
		if body.Method == "$/cancelRequest" {
			var params struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(body.Params, &params) == nil {
				c.mu.Lock()
				stop := c.requests[string(params.ID)]
				c.mu.Unlock()
				if stop != nil {
					stop()
				}
			}
			continue
		}
		if !validID(body.ID) {
			continue
		}
		key := string(body.ID)
		c.mu.Lock()
		if c.requests[key] != nil {
			c.mu.Unlock()
			return
		}
		if len(c.requests) >= 64 {
			c.mu.Unlock()
			_ = c.send(message{ID: body.ID, Error: &rpcError{Code: "bridge_busy", Message: "连接请求过多，请稍后重试"}})
			continue
		}
		requestCtx, stop := context.WithCancel(ctx)
		c.requests[key] = stop
		c.wg.Add(1)
		c.mu.Unlock()
		go func(body message) {
			defer c.wg.Done()
			defer stop()
			defer func() { c.mu.Lock(); delete(c.requests, string(body.ID)); c.mu.Unlock() }()
			result, err := handler(requestCtx, body.Method, body.Params)
			response := message{ID: body.ID}
			if err != nil {
				response.Error = rpcFailure(err)
			} else {
				response.Result, err = json.Marshal(result)
				if err != nil {
					response.Error = rpcFailure(err)
				}
			}
			if err := c.send(response); err != nil {
				c.cancel()
			}
		}(body)
	}
}

// Call routes a host callback without retrying it. A disconnect or lost reply is
// uncertain; callers must preserve any already produced output and reconcile.
func (c *Connection) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	id, _ := json.Marshal(uuid.NewString())
	key := string(id)
	receiver := make(chan message, 1)
	c.mu.Lock()
	if len(c.pending) >= 64 {
		c.mu.Unlock()
		return nil, fault.New(503, "bridge_busy", "宿主回调过多，请稍后重试")
	}
	c.pending[key] = receiver
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, key); c.mu.Unlock() }()
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	if err := c.send(message{ID: id, Method: method, Params: raw}); err != nil {
		return nil, err
	}
	select {
	case response := <-receiver:
		if response.Error != nil {
			return nil, fault.New(502, "host_failed", "宿主调用失败")
		}
		return response.Result, nil
	case <-ctx.Done():
		cancelRaw, _ := json.Marshal(map[string]json.RawMessage{"id": id})
		_ = c.send(message{Method: "host.cancel", Params: cancelRaw})
		return nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, fault.New(503, "bridge_disconnected", "DSH 连接已断开，已有输出已保留")
	}
}
