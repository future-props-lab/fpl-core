package httpapi

import (
	"context"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/internal/bridges"
	"github.com/future-props-lab/fpl-core/internal/catalog"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"strings"
)

func (api *bridgeAPI) invoke(ctx context.Context, s *bridgeSession, method string, raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if method == "hello" {
		body, err := rpcParams[struct {
			Protocol int `json:"protocol"`
		}](raw)
		if err != nil {
			return nil, err
		}
		if body.Protocol != 1 {
			return nil, fault.New(422, "protocol_version", "连接协议版本不兼容")
		}
		account, err := api.business.Identity.Store.Account(ctx, s.identity.AccountID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"protocol": 1, "version": "0.6.0", "bridge_id": s.identity.ID, "account": account, "providers": []string{"openai", "deepseek", "anthropic"}, "capabilities": catalog.ProviderCapabilities(), "agents": []any{}, "features": []string{"application-catalog", "account-identity", "application-model-options", "application-transcription-parameters"}}, nil
	}
	if method == "applications.sync" || method == "application.register" || method == "application.unregister" {
		s.mu.Lock()
		defer s.mu.Unlock()
		rows := []bridges.Registration{}
		if method == "applications.sync" {
			body, err := rpcParams[struct {
				Applications []bridges.Registration `json:"applications"`
			}](raw)
			if err != nil {
				return nil, err
			}
			rows = body.Applications
		} else if method == "application.register" {
			body, err := rpcParams[bridges.Registration](raw)
			if err != nil {
				return nil, err
			}
			for id, row := range s.applications {
				if id != body.ID {
					rows = append(rows, row)
				}
			}
			rows = append(rows, body)
		} else {
			body, err := rpcParams[struct {
				ID string `json:"id"`
			}](raw)
			if err != nil {
				return nil, err
			}
			for id, row := range s.applications {
				if id != body.ID {
					rows = append(rows, row)
				}
			}
		}
		normalized, err := bridges.Normalize(rows, s.identity.ApplicationID)
		if err != nil {
			return nil, err
		}
		if err := bridges.ReplaceCatalog(ctx, s.tenant.Store, s.identity.ID, normalized); err != nil {
			return nil, err
		}
		s.applications = normalized
		if method == "applications.sync" {
			return map[string]bool{"synchronized": true}, nil
		}
		return map[string]bool{"registered": method == "application.register"}, nil
	}
	if method == "models.publish" {
		body, err := rpcParams[struct {
			Providers []bridgeProvider `json:"providers"`
		}](raw)
		if err != nil {
			return nil, err
		}
		if body.Providers == nil || len(body.Providers) > 200 {
			return nil, fault.New(422, "validation", "模型目录无效")
		}
		ids := map[string]bool{}
		for _, p := range body.Providers {
			if p.ID == "" || len(p.ID) > 120 || len(p.Name) > 500 || ids[p.ID] || len(p.Models) > 500 {
				return nil, fault.New(422, "validation", "模型目录无效")
			}
			ids[p.ID] = true
			models := map[string]bool{}
			for _, m := range p.Models {
				if m.ID == "" || len(m.ID) > 160 || models[m.ID] || len(m.Capabilities) > 32 {
					return nil, fault.New(422, "validation", "模型目录无效")
				}
				models[m.ID] = true
			}
		}
		s.mu.Lock()
		s.models = body.Providers
		s.mu.Unlock()
		return map[string]bool{"accepted": true}, nil
	}
	if method == "capabilities" {
		return api.capabilities(ctx, s)
	}
	return api.invokeApplication(ctx, s, method, raw)
}

func (api *bridgeAPI) capabilities(ctx context.Context, s *bridgeSession) (any, error) {
	connections, err := s.tenant.Store.Config(ctx, "connections", json.RawMessage(`[]`))
	if err != nil {
		return nil, err
	}
	var saved []map[string]json.RawMessage
	if err := json.Unmarshal(connections.Value, &saved); err != nil {
		return nil, err
	}
	public := []map[string]any{}
	for _, row := range saved {
		out := map[string]any{}
		for _, key := range []string{"id", "name", "kind", "enabled", "models"} {
			out[key] = row[key]
		}
		public = append(public, out)
	}
	api.mu.Lock()
	sessions := []*bridgeSession{}
	for _, session := range api.sessions {
		if session.identity.AccountID == s.identity.AccountID {
			sessions = append(sessions, session)
		}
	}
	api.mu.Unlock()
	for _, session := range sessions {
		session.mu.Lock()
		for _, p := range session.models {
			public = append(public, map[string]any{"id": "harness:" + session.identity.ID + ":" + p.ID, "name": p.Name, "kind": "harness", "enabled": true, "models": p.Models})
		}
		session.mu.Unlock()
	}
	defaults, err := s.tenant.Store.Config(ctx, "defaults", json.RawMessage(`{}`))
	if err != nil {
		return nil, err
	}
	return map[string]any{"connections": public, "defaults": defaults}, nil
}

func (api *bridgeAPI) invokeApplication(ctx context.Context, s *bridgeSession, method string, raw json.RawMessage) (any, error) {
	params, err := rpcParams[map[string]json.RawMessage](raw)
	if err != nil || params == nil {
		return nil, fault.New(422, "validation", "需要请求对象")
	}
	var original string
	_ = json.Unmarshal(params["application_id"], &original)
	if original == "" {
		original = "core"
	}
	scope := bridges.Scope(s.identity.ID, original)
	registered := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.applications[original]; !ok {
			return fault.New(403, "application_unregistered", "请先登记调用方应用")
		}
		return nil
	}
	delete(params, "application_id")
	switch method {
	case "task.get", "task.events", "task.cancel":
		var id string
		_ = json.Unmarshal(params["id"], &id)
		task, err := s.tenant.Store.Task(ctx, id)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(task.Request.ApplicationID, "b-"+s.identity.ID+"-") {
			return nil, fault.New(404, "not_found", "任务不存在")
		}
		scope = task.Request.ApplicationID
	case "resource.read", "resource.chunk":
		var id string
		_ = json.Unmarshal(params["id"], &id)
		resource, err := s.tenant.Store.Resource(ctx, id)
		if err != nil {
			return nil, err
		}
		if resource.ApplicationID != "core" && !strings.HasPrefix(resource.ApplicationID, "b-"+s.identity.ID+"-") {
			return nil, fault.New(404, "not_found", "资源不存在")
		}
		scope = resource.ApplicationID
	case "resource.upload.status", "resource.upload.append", "resource.upload.finish", "resource.upload.abort":
		var id string
		_ = json.Unmarshal(params["id"], &id)
		application, err := s.tenant.Resources.UploadApplication(ctx, id)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(application, "b-"+s.identity.ID+"-") {
			return nil, fault.New(404, "not_found", "上传不存在")
		}
		scope = application
	case "task.submit":
		if err := registered(); err != nil {
			return nil, err
		}
		var kind string
		_ = json.Unmarshal(params["kind"], &kind)
		account, err := api.business.Identity.Store.Account(ctx, s.identity.AccountID)
		if err != nil {
			return nil, err
		}
		if kind == "agent" && account.Role != "admin" {
			return nil, fault.New(403, "forbidden", "此操作需要管理员权限")
		}
		s.mu.Lock()
		tools := s.applications[original].Tools
		s.mu.Unlock()
		params["tools"], _ = json.Marshal(tools)
		var connection string
		_ = json.Unmarshal(params["connection_id"], &connection)
		if strings.HasPrefix(connection, "harness:") && strings.Count(connection, ":") == 1 {
			params["connection_id"], _ = json.Marshal("harness:" + s.identity.ID + ":" + strings.TrimPrefix(connection, "harness:"))
		}
	case "task.find", "model.options", "model.transcription-parameters", "resource.put", "resource.upload.begin", "resource.find":
		if err := registered(); err != nil {
			return nil, err
		}
	case "application.lifecycle":
		if err := registered(); err != nil {
			return nil, err
		}
		bodyRaw, _ := json.Marshal(params)
		body, err := rpcParams[struct {
			Action    string `json:"action"`
			Operation string `json:"operation"`
		}](bodyRaw)
		if err != nil {
			return nil, err
		}
		if (body.Action != "stop" && body.Action != "resume") || len(body.Operation) < 1 || len(body.Operation) > 100 {
			return nil, fault.New(422, "validation", "生命周期请求无效")
		}
		return s.tenant.Execution.Coordinate(ctx, scope, body.Action, body.Operation)
	default:
		return nil, fault.New(403, "forbidden", "此连接不允许调用该操作")
	}
	if method == "task.submit" {
		params["application_id"], _ = json.Marshal(scope)
	}
	forwarded, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return invoke(ctx, s.tenant, scope, rpcRequest{Method: method, Params: forwarded})
}
