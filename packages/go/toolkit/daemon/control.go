package daemon

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type command struct {
	Action     string `json:"action"`
	Boot       string `json:"boot_id"`
	RootSHA256 string `json:"data_root_sha256"`
	Service    string `json:"service"`
	Instance   string `json:"instance"`
	Discard    bool   `json:"discard,omitempty"`
}

func (c *Control) serveControl(w http.ResponseWriter, r *http.Request, hooks Hooks) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+c.record.Secret)) != 1 {
		fault.Write(w, fault.New(403, "control_forbidden", "服务控制授权无效"))
		return
	}
	body, err := jsonio.Decode[command](w, r, 4096)
	if err != nil {
		fault.Write(w, err)
		return
	}
	if body.Boot != c.record.Boot || body.RootSHA256 != c.record.RootSHA256 || body.Service != c.record.Service || body.Instance != c.record.Instance {
		fault.Write(w, fault.New(409, "control_identity_conflict", "服务运行实例已改变"))
		return
	}
	if body.Action == "status" {
		jsonio.Write(w, 200, c.state(r.Context()))
		return
	}
	if body.Action == "resume" {
		c.commands.Lock()
		defer c.commands.Unlock()
		if c.stopping.Load() {
			fault.Write(w, fault.New(409, "service_stopping", "服务已经开始退出"))
			return
		}
		if hooks.Resume == nil {
			fault.Write(w, fault.New(503, "resume_unavailable", "服务恢复屏障未接入"))
			return
		}
		if err := hooks.Resume(r.Context()); err != nil {
			fault.Write(w, err)
			return
		}
		jsonio.Write(w, 200, c.state(r.Context()))
		return
	}
	if body.Action != "stop" {
		fault.Write(w, fault.New(422, "validation", "未知服务控制操作"))
		return
	}
	if hooks.PrepareStop == nil || hooks.Stop == nil {
		fault.Write(w, fault.New(503, "stop_barrier_unavailable", "服务停止屏障未接入"))
		return
	}
	c.commands.Lock()
	defer c.commands.Unlock()
	if err := c.prepareStop(r.Context(), hooks, body.Discard); err != nil {
		fault.Write(w, err)
		return
	}
	jsonio.Write(w, 200, c.state(r.Context()))
	hooks.Stop()
}

// Called with commands held by both public control and the optional owner watcher.
func (c *Control) prepareStop(ctx context.Context, hooks Hooks, discard bool) error {
	if !c.stopping.Load() {
		operation := "go-stop-" + c.record.Boot
		if discard {
			if hooks.DiscardSaves == nil {
				return fault.New(409, "discard_unavailable", "此服务不支持明确放弃未保存内容")
			}
			if err := hooks.DiscardSaves(ctx, operation); err != nil {
				return err
			}
		}
		c.preparing.Store(true)
		err := hooks.PrepareStop(ctx, operation)
		c.preparing.Store(false)
		if err != nil {
			if hooks.Resume != nil {
				recoverCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if resumeErr := hooks.Resume(recoverCtx); resumeErr != nil {
					return errors.Join(err, resumeErr)
				}
			}
			return err
		}
		c.stopping.Store(true)
	}
	return nil
}

type callOptions struct{ Discard bool }

func call(ctx context.Context, r record, action string, options ...callOptions) (State, error) {
	var out State
	if !validOrigin(r.Origin) {
		return out, fmt.Errorf("服务控制地址无效")
	}
	option := callOptions{}
	if len(options) > 0 {
		option = options[0]
	}
	data, _ := json.Marshal(command{Action: action, Boot: r.Boot, RootSHA256: r.RootSHA256, Service: r.Service, Instance: r.Instance, Discard: option.Discard})
	req, err := http.NewRequestWithContext(ctx, "POST", r.Origin+controlPath, bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+r.Secret)
	req.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return out, fmt.Errorf("服务控制连接未确认；请查询状态，不按 PID 强制结束: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var public fault.Error
		if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&public) != nil {
			return out, fmt.Errorf("服务控制返回非预期状态")
		}
		public.Status = res.StatusCode
		return out, &public
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil || out.Schema != 1 || out.Service != r.Service || out.Runtime != "go" || out.Instance != r.Instance || out.Boot != r.Boot || out.RootSHA256 != r.RootSHA256 || out.Origin != r.Origin || out.PID != r.PID || !out.Running {
		return State{}, fmt.Errorf("运行实例握手不匹配")
	}
	var tail any
	if decoder.Decode(&tail) != io.EOF {
		return State{}, fmt.Errorf("服务控制响应格式无效")
	}
	return out, nil
}

// Status does not create files or trust a PID. If a lock is held but its
// authenticated endpoint cannot be reached, it returns uncertainty as an error.
func Status(ctx context.Context, root string, id Identity) (State, error) {
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return State{}, err
	}
	if !validIdentity(id) {
		return State{}, fmt.Errorf("服务身份不完整")
	}
	r, err := load(root, id)
	if err == nil {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		out, callErr := call(probe, r, "status")
		cancel()
		if callErr == nil {
			return out, nil
		}
		locked, lockErr := lifecycle.Locked(root)
		if lockErr != nil {
			return State{}, lockErr
		}
		if locked {
			return State{}, callErr
		}
	} else if !os.IsNotExist(err) {
		return State{}, err
	}
	locked, err := lifecycle.Locked(root)
	if err != nil {
		return State{}, err
	}
	if locked {
		return State{}, fmt.Errorf("服务仍持有数据目录，但控制端点不可核实")
	}
	return State{Schema: 1, Service: id.Service, Runtime: "go", Instance: id.Instance, RootSHA256: rootDigest(root)}, nil
}

// StopOptions selects an explicit recovery path. Discard is only set after the
// user authorizes abandoning unconfirmed editor saves; the provider records it.
type StopOptions struct{ Discard bool }

// Stop requests the provider's own save/task barrier and waits for its lock
// to be released. It never sends an OS signal, including on timeout.
func Stop(ctx context.Context, root string, id Identity, options ...StopOptions) (State, error) {
	option := StopOptions{}
	if len(options) > 0 {
		option = options[0]
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return State{}, err
	}
	lock, err := acquireLaunch(ctx, root)
	if err != nil {
		return State{}, err
	}
	defer lock.Close()
	state, err := Status(ctx, root, id)
	if err != nil || !state.Running {
		return state, err
	}
	r, err := load(root, id)
	if err != nil {
		return State{}, err
	}
	if _, err = call(ctx, r, "stop", callOptions{Discard: option.Discard}); err != nil {
		return State{}, err
	}
	timer := time.NewTicker(50 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return State{}, fmt.Errorf("服务停止结果未确认；请查询状态，没有强制结束: %w", ctx.Err())
		case <-timer.C:
			locked, err := lifecycle.Locked(root)
			if err != nil {
				return State{}, err
			}
			if !locked {
				state.Running = false
				state.Ready = false
				state.PID = 0
				state.Origin = ""
				state.Boot = ""
				return state, nil
			}
			current, err := load(root, id)
			if err == nil && current.Boot != r.Boot {
				return State{}, fmt.Errorf("停止期间服务实例已改变")
			}
		}
	}
}

// Resume explicitly releases a failed save/stop barrier through its provider;
// it cannot turn an unknown paid result into a retry or start a stopped service.
func Resume(ctx context.Context, root string, id Identity) (State, error) {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	root, err := privatefile.CheckRoot(root)
	if err != nil {
		return State{}, err
	}
	lock, err := acquireLaunch(ctx, root)
	if err != nil {
		return State{}, err
	}
	defer lock.Close()
	state, err := Status(ctx, root, id)
	if err != nil {
		return State{}, err
	}
	if !state.Running {
		return State{}, fault.New(409, "service_stopped", "服务尚未启动")
	}
	r, err := load(root, id)
	if err != nil {
		return State{}, err
	}
	return call(ctx, r, "resume")
}

// Redact avoids exposing the owner-only bearer in errors or status output.
func (r record) String() string { return strings.Join([]string{r.Service, r.Instance, r.Boot}, ":") }
