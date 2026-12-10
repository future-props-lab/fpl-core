package peer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/httpguard"
)

// ReadAssistantProject returns only a current access fact. Missing or forbidden
// projects are filtered; a missing capability, broken provider or timeout stops
// the fork, preserving its original retry path instead of losing references.
func (i Issuer) ReadAssistantProject(ctx context.Context, s identity.Session, resource, id string) (bool, error) {
	if Services[resource] == "" || !protocol.AssistantProjectKey(resource, id) {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	receipt, err := i.IssueAssistantProject(ctx, s, resource, id)
	if err != nil {
		var f *fault.Error
		if errors.As(err, &f) && f.Status == 403 {
			return false, nil
		}
		return false, err
	}
	u, err := url.Parse(receipt.Endpoint)
	if err != nil {
		return false, err
	}
	if _, err = httpguard.Origin(u.Scheme + "://" + u.Host); err != nil || u.User != nil || u.Path != "/__core_peer" || u.RawQuery != "" || u.Fragment != "" {
		return false, fault.New(503, "project_reader_unavailable", "项目提供方地址无效")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := http.NewRequestWithContext(ctx, "POST", receipt.Endpoint, nil)
	if err != nil {
		return false, err
	}
	r.Header.Set("Authorization", "Bearer "+receipt.Token)
	r.Header.Set("X-Core-Peer-Path", protocol.AssistantProjectPath+resource+"/"+id)
	response, err := client.Do(r)
	if err != nil {
		return false, fault.New(503, "project_reader_unavailable", "项目提供方暂不可用，未创建分叉")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(data) > 65536 {
		return false, fault.New(503, "project_reader_unavailable", "项目核验回执不可读")
	}
	if response.StatusCode != 200 {
		var problem fault.Error
		if json.Unmarshal(data, &problem) != nil || problem.Code == "" {
			return false, fault.New(503, "project_reader_unavailable", "项目核验错误回执无效")
		}
		if response.StatusCode == 403 || (response.StatusCode == 404 && problem.Code != "peer_route_missing") {
			return false, nil
		}
		return false, fault.New(503, "project_reader_unavailable", "项目提供方未完成引用核验")
	}
	var out struct {
		Allowed *bool `json:"allowed"`
	}
	if json.Unmarshal(data, &out) != nil || out.Allowed == nil {
		return false, fault.New(503, "project_reader_unavailable", "项目核验回执无效")
	}
	return *out.Allowed, nil
}
