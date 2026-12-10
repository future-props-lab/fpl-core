package apphost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func installAssistantProjectReads(mux *http.ServeMux, operations map[string]ReadOperation, peers []*PeerRoutes) error {
	if len(peers) == 0 {
		return nil
	}
	if len(peers) != 1 || peers[0] == nil {
		return fmt.Errorf("项目引用核验需要提供方交接端口")
	}
	projects := map[string]ReadOperation{}
	for _, op := range operations {
		if op.Project {
			matches := operationParameter.FindAllStringSubmatch(op.Path, -1)
			if len(matches) != 1 || matches[0][1] != "project_id" || len(op.RequiredQuery) > 0 {
				return fmt.Errorf("项目读取声明须有唯一project_id且没有必填查询")
			}
			if _, ok := projects[op.Resource]; ok {
				return fmt.Errorf("提供方项目读取重复")
			}
			projects[op.Resource] = op
		}
	}
	if len(projects) == 0 {
		return fmt.Errorf("提供方未声明实际项目读取")
	}
	peers[0].Handle("GET", protocol.AssistantProjectPath+"{resource}/{project_id}", protocol.AssistantProjectPurpose, []string{"core"}, 0, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := Current(r.Context())
		if err != nil {
			return err
		}
		g, ok := PeerGrant(r.Context())
		if !ok || g.Purpose != protocol.AssistantProjectPurpose {
			return fault.New(403, "peer_scope_mismatch", "项目引用核验需要专用授权")
		}
		op, ok := projects[r.PathValue("resource")]
		if !ok {
			return fault.New(422, "invalid_arguments", "本提供方没有该项目读取")
		}
		args, _ := json.Marshal(map[string]any{"path_params": map[string]string{"project_id": r.PathValue("project_id")}})
		target, err := operationTarget(op, args)
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		child, err := http.NewRequestWithContext(r.Context(), "GET", target, nil)
		if err != nil {
			return err
		}
		child.Host = r.Host
		child.Header.Set("Accept", "application/json")
		capture := &projectAccessResponse{header: make(http.Header)}
		mux.ServeHTTP(capture, child)
		if err = capture.result(); err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		// Return an access fact, never the project's private document.
		jsonio.Write(w, 200, map[string]bool{"allowed": true})
		return nil
	}))
	return nil
}

// Successful project bodies are discarded, so a large saved document does not
// turn a permission check into an unbounded read or a false denial.
type projectAccessResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *projectAccessResponse) Header() http.Header { return w.header }
func (w *projectAccessResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *projectAccessResponse) Write(value []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	if w.status >= 400 && w.body.Len() < 65536 {
		w.body.Write(value[:min(len(value), 65536-w.body.Len())])
	}
	return len(value), nil
}
func (w *projectAccessResponse) result() error {
	if w.status >= 200 && w.status < 300 {
		return nil
	}
	f := &fault.Error{}
	_ = json.Unmarshal(w.body.Bytes(), f)
	f.Status = w.status
	if f.Status < 400 || f.Status > 599 {
		f.Status = 503
	}
	if f.Code == "" {
		f.Code = "operation_failed"
	}
	if f.Detail == "" {
		f.Detail = "项目读取未完成"
	}
	return f
}
