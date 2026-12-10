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

	"github.com/future-props-lab/fpl-core/internal/assistant"
	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
)

func (i Issuer) ExecuteAssistantOperation(ctx context.Context, s identity.Session, owned assistant.OwnedAction) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	receipt, body, err := i.issueAssistantWrite(ctx, s, owned)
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
	client := http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, "POST", receipt.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+receipt.Token)
	request.Header.Set("X-Core-Peer-Path", protocol.AssistantOperationWritePath)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	uncertain := func() (json.RawMessage, error) {
		return nil, fault.New(503, "operation_unconfirmed", "业务结果未确认；保留原操作编号核对，不要重新执行")
	}
	if err = owned.CheckRunning(ctx); err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return uncertain()
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil || len(data) > 2<<20 {
		return uncertain()
	}
	resource := strings.SplitN(strings.TrimPrefix(owned.ToolName(), "fpl_operation:"), ".", 2)[0]
	if _, _, err = i.Verify(ctx, Services[resource], receipt.Token); err != nil {
		return uncertain()
	}
	if err = owned.CheckRunning(ctx); err != nil {
		return uncertain()
	}
	if response.StatusCode != 200 {
		// 5xx, redirects, cancellation and unreadable replies may follow a commit.
		if response.StatusCode < 400 || response.StatusCode >= 500 {
			return uncertain()
		}
		var problem fault.Error
		if json.Unmarshal(data, &problem) != nil || problem.Code == "" {
			return uncertain()
		}
		problem.Status = response.StatusCode
		return nil, &problem
	}
	var result protocol.AssistantOperationResult
	if json.Unmarshal(data, &result) != nil || result.Status < 200 || result.Status >= 300 || len(result.Result) == 0 || !json.Valid(result.Result) {
		return uncertain()
	}
	return data, nil
}
