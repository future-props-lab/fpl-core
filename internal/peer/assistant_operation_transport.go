package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
)

func (i Issuer) assistantOperationBytes(ctx context.Context, s identity.Session, resource string, call *protocol.AssistantOperationCall) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	receipt, body, err := i.IssueAssistantOperation(ctx, s, resource, call)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(receipt.Endpoint)
	if err != nil {
		return nil, err
	}
	if _, err = httpguard.Origin(u.Scheme + "://" + u.Host); err != nil || u.User != nil || u.Path != "/__core_peer" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fault.New(503, "operation_provider_unavailable", "提供方地址无效")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := http.NewRequestWithContext(ctx, "POST", receipt.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	path := protocol.AssistantOperationsPath
	if call != nil {
		path = protocol.AssistantOperationReadPath
	}
	r.Header.Set("Authorization", "Bearer "+receipt.Token)
	r.Header.Set("X-Core-Peer-Path", path)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	response, err := client.Do(r)
	if err != nil {
		return nil, fault.New(503, "operation_provider_unavailable", "业务提供方暂不可用，没有切换数据来源")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil || len(data) > 2<<20 {
		return nil, fault.New(503, "operation_provider_unavailable", "业务读取回执超过限制或不可读")
	}
	if _, _, err = i.Verify(ctx, Services[resource], receipt.Token); err != nil {
		return nil, err
	}
	if response.StatusCode != 200 {
		var problem fault.Error
		if json.Unmarshal(data, &problem) != nil || problem.Code == "" || response.StatusCode < 400 || response.StatusCode > 599 {
			return nil, fault.New(503, "operation_provider_unavailable", "业务提供方未返回有效读取回执")
		}
		if problem.Code == "peer_route_missing" {
			return nil, fault.New(503, "operation_provider_unavailable", "业务提供方未开放助手读取端口")
		}
		problem.Status = response.StatusCode
		return nil, &problem
	}
	if !json.Valid(data) {
		return nil, fault.New(503, "operation_provider_unavailable", "业务提供方读取回执不是JSON")
	}
	return data, nil
}

func (i Issuer) AssistantOperations(ctx context.Context, s identity.Session, resource string) ([]protocol.AssistantOperationDescriptor, error) {
	raw, err := i.assistantOperationBytes(ctx, s, resource, nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Items []protocol.AssistantOperationDescriptor `json:"items"`
	}
	if json.Unmarshal(raw, &out) != nil || len(out.Items) == 0 || len(out.Items) > 500 {
		return nil, fault.New(503, "operation_catalog_unavailable", "提供方读取目录缺失或无效")
	}
	seen := map[string]bool{}
	for _, item := range out.Items {
		if item.Resource != resource || !strings.HasPrefix(item.ID, resource+".") || seen[item.ID] || !assistantCatalogMethod(item.Method) || !strings.HasPrefix(item.Path, "/v1/") || len(item.RequestSchema) == 0 {
			return nil, fault.New(503, "operation_catalog_unavailable", "提供方未返回可用的读取契约")
		}
		seen[item.ID] = true
	}
	return out.Items, nil
}

func (i Issuer) ReadAssistantOperation(ctx context.Context, s identity.Session, call protocol.AssistantOperationCall) (protocol.AssistantOperationResult, error) {
	parts := strings.SplitN(call.Operation, ".", 2)
	if len(parts) != 2 {
		return protocol.AssistantOperationResult{}, fault.New(422, "invalid_arguments", "读取操作名称无效")
	}
	raw, err := i.assistantOperationBytes(ctx, s, parts[0], &call)
	if err != nil {
		return protocol.AssistantOperationResult{}, err
	}
	var result protocol.AssistantOperationResult
	if json.Unmarshal(raw, &result) != nil || result.Status < 200 || result.Status >= 300 || len(result.Result) == 0 || !json.Valid(result.Result) {
		return result, fault.New(503, "operation_provider_unavailable", "提供方读取结果不符合契约")
	}
	return result, nil
}

func assistantCatalogMethod(method string) bool {
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}
