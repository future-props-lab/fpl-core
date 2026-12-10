package apphost

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"net/http"
	"strconv"
	"time"
)

type coreTasksAuthority interface {
	Submit(context.Context, string, protocol.Execution) (protocol.Task, error)
	Tasks(context.Context, string) ([]protocol.Task, error)
	Task(context.Context, string, string) (protocol.Task, error)
	CancelTask(context.Context, string, string) (protocol.Task, error)
	ReconcileTask(context.Context, string, string) (protocol.Task, error)
	ContinueAgent(context.Context, string, string, protocol.AgentInput) (protocol.Task, error)
	TaskEvents(context.Context, string, string, int64) ([]protocol.TaskEvent, error)
}

func (h *Host) coreTaskEndpoint(next func(http.ResponseWriter, *http.Request, Principal, coreTasksAuthority) error) http.HandlerFunc {
	return endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := h.authenticate(r)
		if err != nil {
			return err
		}
		core, ok := h.cfg.Core.(coreTasksAuthority)
		if !ok {
			return fault.New(503, "core_tasks_unavailable", "Core 任务接口未连接")
		}
		if h.cfg.Editors != nil {
			done, err := h.cfg.Editors.admit(p, r)
			if err != nil {
				return err
			}
			defer done()
		}
		return next(w, r, p, core)
	})
}
func (h *Host) installCoreTasks(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/core/tasks", h.coreTaskEndpoint(func(w http.ResponseWriter, r *http.Request, p Principal, core coreTasksAuthority) error {
		items, err := core.Tasks(r.Context(), p.Token)
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		if items == nil {
			items = []protocol.Task{}
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	mux.HandleFunc("POST /v1/core/tasks", h.coreTaskEndpoint(func(w http.ResponseWriter, r *http.Request, p Principal, core coreTasksAuthority) error {
		input, err := jsonio.Decode[protocol.Execution](w, r, 2<<20)
		if err != nil {
			return err
		}
		// Browser requests cannot inject agent tools or choose another application.
		input.ApplicationID = h.cfg.Core.ApplicationID()
		input.Tools = nil
		result, err := core.Submit(r.Context(), p.Token, input)
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET /v1/core/tasks/{id}", h.coreTaskEndpoint(func(w http.ResponseWriter, r *http.Request, p Principal, core coreTasksAuthority) error {
		result, err := core.Task(r.Context(), p.Token, r.PathValue("id"))
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	for _, stream := range []bool{false, true} {
		path := "GET /v1/core/tasks/{id}/events"
		if stream {
			path = "GET /v1/core/tasks/{id}/stream"
		}
		mux.HandleFunc(path, h.coreTaskEndpoint(func(w http.ResponseWriter, r *http.Request, p Principal, core coreTasksAuthority) error {
			after := int64(0)
			if raw := r.URL.Query().Get("after"); raw != "" {
				value, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || value < 0 {
					return fault.New(422, "validation", "事件游标无效")
				}
				after = value
			}
			if _, err := core.Task(r.Context(), p.Token, r.PathValue("id")); err != nil {
				return err
			}
			events, err := core.TaskEvents(r.Context(), p.Token, r.PathValue("id"), after)
			if err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			if !stream {
				if events == nil {
					events = []protocol.TaskEvent{}
				}
				jsonio.Write(w, 200, map[string]any{"items": events})
				return nil
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Accel-Buffering", "no")
			control := http.NewResponseController(w)
			for {
				control.SetWriteDeadline(time.Now().Add(10 * time.Second))
				for _, event := range events {
					raw, err := json.Marshal(event)
					if err != nil {
						return nil
					}
					if _, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.Sequence, event.Kind, raw); err != nil {
						return nil
					}
					after = event.Sequence
				}
				if err = control.Flush(); err != nil {
					return nil
				}
				current, err := core.Task(r.Context(), p.Token, r.PathValue("id"))
				if err != nil {
					return nil
				}
				switch current.Status {
				case "completed", "failed", "cancelled", "interrupted":
					if len(events) < 500 {
						if err = p.Refresh(r.Context()); err != nil {
							return nil
						}
						raw, _ := json.Marshal(current)
						fmt.Fprintf(w, "event: settled\ndata: %s\n\n", raw)
						control.Flush()
						return nil
					}
				}
				timer := time.NewTimer(400 * time.Millisecond)
				select {
				case <-r.Context().Done():
					timer.Stop()
					return nil
				case <-timer.C:
				}
				if err = p.Refresh(r.Context()); err != nil {
					return nil
				}
				events, err = core.TaskEvents(r.Context(), p.Token, r.PathValue("id"), after)
				if err != nil {
					return nil
				}
			}
		}))
	}
	for _, action := range []string{"cancel", "resume", "reconcile", "input"} {
		mux.HandleFunc("POST /v1/core/tasks/{id}/"+action, h.coreTaskEndpoint(func(w http.ResponseWriter, r *http.Request, p Principal, core coreTasksAuthority) error {
			var result protocol.Task
			var err error
			if action == "input" {
				var input protocol.AgentInput
				input, err = jsonio.Decode[protocol.AgentInput](w, r, 2<<20)
				if err == nil {
					result, err = core.ContinueAgent(r.Context(), p.Token, r.PathValue("id"), input)
				}
			} else if action == "cancel" {
				result, err = core.CancelTask(r.Context(), p.Token, r.PathValue("id"))
			} else {
				result, err = core.ReconcileTask(r.Context(), p.Token, r.PathValue("id"))
			}
			if err != nil {
				return err
			}
			if err = p.Refresh(r.Context()); err != nil {
				return err
			}
			jsonio.Write(w, 200, result)
			return nil
		}))
	}
}
