package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func (b Business) installTasks(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/tasks/{id}/input", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[protocol.AgentInput](w, r, 2<<20)
		if err != nil {
			return err
		}
		ctx, err := b.modelCoreContext(r)
		if err != nil {
			return err
		}
		task, err := t.Execution.ContinueAgent(ctx, r.PathValue("id"), input)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, task.Public())
		return nil
	}))
	mux.HandleFunc("POST /v1/tasks", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[protocol.Execution](w, r, 2<<20)
		if err != nil {
			return err
		}
		input.ApplicationID = "core"
		input.Tools = nil
		ctx, err := b.modelCoreContext(r)
		if err != nil {
			return err
		}
		result, err := t.Execution.Submit(ctx, input)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result.Public())
		return nil
	}))
	mux.HandleFunc("GET /v1/tasks", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		tasks, err := t.Store.Tasks(r.Context(), false)
		if err != nil {
			return err
		}
		rows := make([]protocol.Task, 0, len(tasks))
		for _, task := range tasks {
			rows = append(rows, task.Public())
		}
		jsonio.Write(w, 200, map[string]any{"items": rows})
		return nil
	}))
	mux.HandleFunc("GET /v1/tasks/{id}", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		v, err := t.Store.Task(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, v.Public())
		return nil
	}))
	mux.HandleFunc("POST /v1/tasks/{id}/cancel", handle(func(w http.ResponseWriter, r *http.Request) error {
		t, err := b.tenant(r)
		if err != nil {
			return err
		}
		v, err := t.Execution.Cancel(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, v.Public())
		return nil
	}))
	for _, route := range []string{"POST /v1/tasks/{id}/resume", "POST /v1/tasks/{id}/reconcile"} {
		mux.HandleFunc(route, handle(func(w http.ResponseWriter, r *http.Request) error {
			t, err := b.tenant(r)
			if err != nil {
				return err
			}
			ctx, err := b.modelCoreContext(r)
			if err != nil {
				return err
			}
			out, err := t.Execution.Reconcile(ctx, r.PathValue("id"))
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out.Public())
			return nil
		}))
	}
	for _, stream := range []bool{false, true} {
		path := "GET /v1/tasks/{id}/events"
		if stream {
			path = "GET /v1/tasks/{id}/stream"
		}
		mux.HandleFunc(path, handle(func(w http.ResponseWriter, r *http.Request) error {
			t, err := b.tenant(r)
			if err != nil {
				return err
			}
			id := r.PathValue("id")
			if _, err := t.Store.Task(r.Context(), id); err != nil {
				return err
			}
			var after int64
			if raw := r.URL.Query().Get("after"); raw != "" {
				after, err = strconv.ParseInt(raw, 10, 64)
				if err != nil || after < 0 {
					return fault.New(422, "validation", "事件游标无效")
				}
			}
			if !stream {
				rows, err := t.Store.Events(r.Context(), id, after)
				if err != nil {
					return err
				}
				jsonio.Write(w, 200, map[string]any{"items": rows})
				return nil
			}
			if _, ok := w.(http.Flusher); !ok {
				return fault.New(500, "stream_unavailable", "无法打开任务事件流")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Accel-Buffering", "no")
			controller := http.NewResponseController(w)
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				if _, err := b.accountAccess(r, false); err != nil {
					return nil
				}
				rows, err := t.Store.Events(r.Context(), id, after)
				if err != nil {
					return nil
				}
				controller.SetWriteDeadline(time.Now().Add(10 * time.Second))
				for _, row := range rows {
					raw, err := json.Marshal(row)
					if err != nil {
						return nil
					}
					if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", row.Sequence, row.Kind, raw); err != nil {
						return nil
					}
					after = row.Sequence
				}
				value, err := t.Store.Task(r.Context(), id)
				if err != nil {
					return nil
				}
				if taskstore.Terminal(value.Status) && len(rows) < 500 {
					raw, _ := json.Marshal(value.Public())
					fmt.Fprintf(w, "event: settled\ndata: %s\n\n", raw)
					controller.Flush()
					return nil
				}
				if len(rows) == 0 {
					if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
						return nil
					}
				}
				if err := controller.Flush(); err != nil {
					return nil
				}
				select {
				case <-r.Context().Done():
					return nil
				case <-ticker.C:
				}
			}
		}))
	}
}
