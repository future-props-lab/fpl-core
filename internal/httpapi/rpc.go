package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/future-props-lab/fpl-core/internal/taskstore"
	"github.com/future-props-lab/fpl-core/internal/tenants"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type rpcRequest struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func rpcParams[T any](raw json.RawMessage) (T, error) {
	var result T
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	d.UseNumber()
	if err := d.Decode(&result); err != nil {
		return result, fault.New(422, "validation", "请求字段不符合接口要求")
	}
	var trailing any
	if err := d.Decode(&trailing); err != io.EOF {
		return result, fault.New(422, "validation", "需要单个请求对象")
	}
	return result, nil
}
func (b Business) installRPC(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/rpc", handle(func(w http.ResponseWriter, r *http.Request) error {
		body, err := jsonio.Decode[rpcRequest](w, r, 24<<20)
		if err != nil {
			return err
		}
		t, err := b.tenantAccess(r, !readOnlyRPC(body.Method))
		if err != nil {
			return err
		}
		if err := b.authorizeResourceCatalog(r.Context(), t.AccountID, body.Method); err != nil {
			return err
		}
		if b.AdmitRPC != nil {
			if err := b.AdmitRPC(r.Context(), t.AccountID, "core", body.Method); err != nil {
				return err
			}
		}
		// CLI connection operations retain the original browser identity even
		// though this transport also accepts read-only management keys.
		if strings.HasPrefix(body.Method, "code-agents.") {
			s, err := b.Identity.Current(r, false)
			if err != nil {
				return err
			}
			out, _, err := b.codeAgentsRPC(r.Context(), body, s)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}
		if assistantTurnMethod(body.Method) {
			s, err := b.Identity.Current(r, false)
			if err != nil {
				return err
			}
			q, err := rpcParams[protocol.AssistantRequest](body.Params)
			if err != nil {
				return err
			}
			out, err := b.assistantTurn(r.Context(), t, s, body.Method, q)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}
		ctx := r.Context()
		if modelTaskMethod(body.Method) {
			ctx, err = b.modelCoreContext(r)
			if err != nil {
				return err
			}
		}
		if strings.HasPrefix(body.Method, "assistant.") {
			ctx = withAssistantAuthorization(ctx, b.assistantHTTPAuthorizer(r, t))
			if body.Method == "assistant.fork" || body.Method == "assistant.instruction" {
				s, err := b.Identity.Current(r, false)
				if err != nil {
					return err
				}
				ctx = context.WithValue(ctx, assistantProjectReaderKey{}, b.assistantProjectReader(s))
			}
		}
		result, err := invoke(ctx, t, "core", body)
		if err != nil {
			return err
		}
		if body.Method == "model.generation-selection" || body.Method == "model.generation-options" {
			current, err := b.tenantAccess(r, false)
			if err != nil {
				return err
			}
			if current.AccountID != t.AccountID {
				return fault.New(403, "forbidden", "模型规划账号已变化")
			}
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST /v1/applications/{application}/rpc", handle(func(w http.ResponseWriter, r *http.Request) error {
		application := r.PathValue("application")
		if err := b.Identity.applicationCredential(r, application); err != nil {
			return err
		}
		body, err := jsonio.Decode[struct {
			Session string `json:"session"`
			rpcRequest
		}](w, r, 24<<20)
		if err != nil {
			return err
		}
		session, err := b.Identity.Store.Session(r.Context(), body.Session, application)
		if err != nil {
			return err
		}
		allowed, err := b.Identity.Store.HasGrant(r.Context(), session.AccountID, application)
		if err != nil {
			return err
		}
		if !allowed {
			return fault.New(403, "forbidden", "应用授权已撤销")
		}
		a, err := b.Identity.Store.Account(r.Context(), session.AccountID)
		if err != nil {
			return err
		}
		if err := b.authorizeResourceCatalog(r.Context(), a.ID, body.Method); err != nil {
			return err
		}
		if b.AdmitRPC != nil {
			if err := b.AdmitRPC(r.Context(), a.ID, application, body.Method); err != nil {
				return err
			}
		}
		t, err := b.Tenants.Open(r.Context(), a)
		if err != nil {
			return err
		}
		if out, handled, err := b.codeAgentsRPC(r.Context(), body.rpcRequest, session); handled {
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}
		if assistantTurnMethod(body.Method) {
			q, err := rpcParams[protocol.AssistantRequest](body.Params)
			if err != nil {
				return err
			}
			out, err := b.assistantTurn(r.Context(), t, session, body.Method, q)
			if err != nil {
				return err
			}
			jsonio.Write(w, 200, out)
			return nil
		}
		ctx := r.Context()
		if modelTaskMethod(body.Method) {
			ctx, err = modelSessionContext(ctx, session)
			if err != nil {
				return err
			}
		}
		if strings.HasPrefix(body.Method, "assistant.") {
			if body.Method == "assistant.fork" || body.Method == "assistant.instruction" {
				ctx = context.WithValue(ctx, assistantProjectReaderKey{}, b.assistantProjectReader(session))
			}
			ctx = withAssistantAuthorization(ctx, func(ctx context.Context) error {
				current, err := b.Identity.Store.Session(ctx, body.Session, application)
				if err != nil {
					return err
				}
				if current.AccountID != t.AccountID {
					return fault.New(403, "forbidden", "助手账号已改变")
				}
				allowed, err := b.Identity.Store.HasGrant(ctx, current.AccountID, application)
				if err != nil {
					return err
				}
				if !allowed {
					return fault.New(403, "forbidden", "应用授权已撤销")
				}
				return nil
			})
		}
		result, err := invoke(ctx, t, application, body.rpcRequest)
		if err != nil {
			return err
		}
		if body.Method == "model.generation-selection" || body.Method == "model.generation-options" {
			current, err := b.Identity.Store.Session(r.Context(), body.Session, application)
			if err != nil {
				return err
			}
			if current.AccountID != t.AccountID {
				return fault.New(403, "forbidden", "模型规划账号已变化")
			}
			allowed, err := b.Identity.Store.HasGrant(r.Context(), current.AccountID, application)
			if err != nil {
				return err
			}
			if !allowed {
				return fault.New(403, "forbidden", "应用授权已撤销")
			}
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}

func readOnlyRPC(method string) bool {
	if method == "model.config.export" {
		return true
	}
	if method == "resource-library.sources" || method == "resource-library.catalog" || method == "resource-library.detail" || method == "resource-library.file" {
		return true
	}
	if protocol.AssistantRead(method) {
		return true
	}
	switch method {
	case "file-library.export-plan", "file-library.content", "file-library.entry", "resource-library.imports", "integrations.catalog", "integrations.validation-attempts", "file-library.page", "file-library.folders", "model.catalog", "model.categories":
		return true
	case "transcription.source", "task.list", "task.find", "resource.find", "model.transcription-parameters", "model.generation-selection", "model.generation-options", "model.options", "model.reference", "model.resolve-reference", "task.get", "task.events", "resource.chunk", "resource.read", "resource.upload.status":
		return true
	default:
		return false
	}
}

func invoke(ctx context.Context, t *tenants.Tenant, application string, r rpcRequest) (any, error) {
	if strings.HasPrefix(r.Method, "resource-library.") && r.Method != "resource-library.imports" {
		return resourceCatalogRPC(ctx, t, r)
	}
	if strings.HasPrefix(r.Method, "assistant.") {
		return assistantRPC(ctx, t, r)
	}
	if r.Method == "resource-library.imports" {
		if _, err := rpcParams[struct{}](r.Params); err != nil {
			return nil, err
		}
		items, err := t.Store.ResourceImports(ctx)
		return map[string]any{"items": items}, err
	}
	if out, handled, err := integrationsUIRPC(ctx, t, r); handled {
		return out, err
	}
	if out, handled, err := fileBrowserRPC(ctx, t, r); handled {
		return out, err
	}
	if r.Method == "model.catalog" || r.Method == "model.categories" || r.Method == "model.catalog.mutate" || r.Method == "model.catalog.defaults" || r.Method == "model.config.export" || r.Method == "model.config.import" {
		return catalogRPC(ctx, t, r)
	}
	if r.Method == "transcription.source" {
		body, err := rpcParams[struct {
			ID string `json:"id"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		return transcriptionSource(ctx, t, application, body.ID)
	}
	if r.Method == "task.find" {
		body, err := rpcParams[struct {
			Session string `json:"session_id"`
			Request string `json:"request_id"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		v, err := t.Store.Find(ctx, application, body.Session, body.Request)
		var absent *fault.Error
		if errors.As(err, &absent) && absent.Status == 404 {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return v.Public(), nil
	}
	if r.Method == "resource.find" {
		body, err := rpcParams[struct {
			Name  string `json:"name"`
			MIME  string `json:"mime_type"`
			SHA   string `json:"sha256"`
			Bytes int64  `json:"byte_size"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		return t.Store.FindResource(ctx, application, body.Name, body.MIME, body.SHA, body.Bytes)
	}
	if r.Method == "model.transcription-parameters" {
		body, err := rpcParams[protocol.TranscriptionParameterRequest](r.Params)
		if err != nil {
			return nil, err
		}
		return t.Catalog.TranscriptionParameters(ctx, body)
	}
	if r.Method == "model.generation-options" {
		if _, err := rpcParams[struct{}](r.Params); err != nil {
			return nil, err
		}
		return t.Catalog.GenerationOptions(ctx)
	}
	if r.Method == "model.generation-selection" {
		body, err := rpcParams[protocol.GenerationModelRequest](r.Params)
		if err != nil {
			return nil, err
		}
		return t.Catalog.GenerationModel(ctx, body)
	}
	if r.Method == "model.options" {
		if _, err := rpcParams[struct{}](r.Params); err != nil {
			return nil, err
		}
		return t.Catalog.Options(ctx)
	}
	if r.Method == "model.reference" {
		body, err := rpcParams[struct {
			ID string `json:"id"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		return t.Catalog.ModelReference(ctx, body.ID)
	}
	if r.Method == "model.resolve-reference" {
		body, err := rpcParams[protocol.ModelReference](r.Params)
		if err != nil {
			return nil, err
		}
		return t.Catalog.ResolveModelReference(ctx, body)
	}
	if r.Method == "task.list" {
		if _, err := rpcParams[struct{}](r.Params); err != nil {
			return nil, err
		}
		var tasks []taskstore.Task
		var err error
		if application == "core" {
			tasks, err = t.Store.Tasks(ctx, false)
		} else {
			tasks, err = t.Store.ApplicationTasks(ctx, application)
		}
		if err != nil {
			return nil, err
		}
		result := make([]protocol.Task, 0, len(tasks))
		for _, task := range tasks {
			result = append(result, task.Public())
		}
		return map[string]any{"items": result}, nil
	}
	if r.Method == "task.submit" {
		body, err := rpcParams[protocol.Execution](r.Params)
		if err != nil {
			return nil, err
		}
		body.ApplicationID = application
		if application == "core" {
			body.Tools = nil
		}
		v, err := t.Execution.Submit(ctx, body)
		return v.Public(), err
	}
	if r.Method == "task.input" {
		body, err := rpcParams[struct {
			ID    string              `json:"id"`
			Input protocol.AgentInput `json:"input"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		v, err := t.Store.Task(ctx, body.ID)
		if err != nil {
			return nil, err
		}
		if application != "core" && v.Request.ApplicationID != application {
			return nil, fault.New(404, "not_found", "任务不存在")
		}
		v, err = t.Execution.ContinueAgent(ctx, body.ID, body.Input)
		return v.Public(), err
	}
	if r.Method == "task.get" || r.Method == "task.events" || r.Method == "task.cancel" || r.Method == "task.resume" || r.Method == "task.reconcile" {
		body, err := rpcParams[struct {
			ID         string `json:"id"`
			After      int64  `json:"after,omitempty"`
			QueuedOnly bool   `json:"queued_only,omitempty"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		v, err := t.Store.Task(ctx, body.ID)
		if err != nil {
			return nil, err
		}
		if application != "core" && v.Request.ApplicationID != application {
			return nil, fault.New(404, "not_found", "任务不存在")
		}
		if r.Method == "task.events" {
			if body.After < 0 {
				return nil, fault.New(422, "validation", "事件游标无效")
			}
			return t.Store.Events(ctx, body.ID, body.After)
		}
		if r.Method == "task.cancel" {
			if body.QueuedOnly {
				v, err = t.Execution.CancelQueued(ctx, body.ID)
			} else {
				v, err = t.Execution.Cancel(ctx, body.ID)
			}
		}
		if r.Method == "task.resume" || r.Method == "task.reconcile" {
			v, err = t.Execution.Reconcile(ctx, body.ID)
		}
		return v.Public(), err
	}
	if r.Method == "resource.put" {
		body, err := rpcParams[struct {
			Name        string `json:"name"`
			MIME        string `json:"mime_type"`
			Data        string `json:"data_base64"`
			Application string `json:"application_id,omitempty"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.Strict().DecodeString(body.Data)
		if err != nil {
			return nil, fault.New(422, "validation", "文件编码无效")
		}
		if len(data) > 16<<20 {
			return nil, fault.New(413, "resource_too_large", "单次上传超过 16 MB")
		}
		return t.Resources.Put(ctx, bytes.NewReader(data), body.Name, body.MIME, application, "")
	}
	if r.Method == "resource.chunk" || r.Method == "resource.read" {
		body, err := rpcParams[struct {
			ID     string `json:"id"`
			Offset int64  `json:"offset,omitempty"`
			Limit  *int64 `json:"limit,omitempty"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		limit := int64(1 << 20)
		if body.Limit != nil {
			limit = *body.Limit
		}
		if limit < 1 || limit > 1<<20 {
			return nil, fault.New(422, "validation", "读取分段大小无效")
		}
		if r.Method == "resource.chunk" {
			return t.Resources.Chunk(ctx, body.ID, body.Offset, int(limit))
		}
		f, info, err := t.Resources.Content(ctx, body.ID)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if info.ByteSize > 16<<20 {
			return nil, fault.New(413, "resource_too_large", "请使用分段读取接口")
		}
		data, err := io.ReadAll(io.LimitReader(f, 16<<20+1))
		if err != nil {
			return nil, err
		}
		return struct {
			protocol.Resource
			Data string `json:"data_base64"`
		}{info, base64.StdEncoding.EncodeToString(data)}, nil
	}
	if r.Method == "resource.upload.begin" {
		body, err := rpcParams[struct {
			Name        string `json:"name"`
			MIME        string `json:"mime_type"`
			Bytes       int64  `json:"byte_size"`
			Application string `json:"application_id,omitempty"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		return t.Resources.Begin(ctx, body.Name, body.MIME, application, body.Bytes)
	}
	if r.Method == "resource.upload.append" {
		body, err := rpcParams[struct {
			ID     string `json:"id"`
			Offset int64  `json:"offset"`
			Data   string `json:"data_base64"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.Strict().DecodeString(body.Data)
		if err != nil {
			return nil, fault.New(422, "validation", "文件编码无效")
		}
		return t.Resources.Append(ctx, body.ID, application, body.Offset, data)
	}
	if r.Method == "resource.upload.status" || r.Method == "resource.upload.finish" || r.Method == "resource.upload.abort" {
		body, err := rpcParams[struct {
			ID string `json:"id"`
		}](r.Params)
		if err != nil {
			return nil, err
		}
		switch r.Method {
		case "resource.upload.status":
			return t.Resources.UploadStatus(ctx, body.ID, application)
		case "resource.upload.finish":
			return t.Resources.Finish(ctx, body.ID, application)
		default:
			aborted, err := t.Resources.Abort(ctx, body.ID, application)
			return map[string]bool{"aborted": aborted}, err
		}
	}
	return nil, fault.New(403, "forbidden", "操作未开放")
}
