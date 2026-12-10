// Package client is the public Go SDK for independently maintained FPL applications.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type Client struct {
	origin, application, credential string
	http                            *http.Client
}
type Error struct {
	Code             string          `json:"code"`
	Detail           string          `json:"detail"`
	Status           int             `json:"-"`
	Current          json.RawMessage `json:"current,omitempty"`
	ExpectedRevision *int64          `json:"expected_revision,omitempty"`
	CurrentRevision  *int64          `json:"current_revision,omitempty"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("Core 请求失败 (%d/%s): %s", e.Status, e.Code, e.Detail)
}

// Unwrap preserves Core's public error contract when an application writes a problem response.
func (e *Error) Unwrap() error {
	if e.Status < 400 || e.Status > 599 {
		return nil
	}
	return &fault.Error{Status: e.Status, Code: e.Code, Detail: e.Detail, Current: e.Current, ExpectedRevision: e.ExpectedRevision, CurrentRevision: e.CurrentRevision}
}

var applicationPattern = regexp.MustCompile(`^[a-z0-9-]{3,80}$`)

func New(origin, application, credential string) (*Client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("Core 端点必须是明确的本机回环 HTTP 地址")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("Core 端点缺少有效端口")
	}
	if !applicationPattern.MatchString(application) || len(credential) < 32 || len(credential) > 256 {
		return nil, fmt.Errorf("Core 应用身份配置无效")
	}
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, MaxIdleConns: 8, IdleConnTimeout: 90 * time.Second, ExpectContinueTimeout: time.Second}
	return &Client{origin: strings.TrimRight(origin, "/"), application: application, credential: credential, http: &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }
func (c *Client) ApplicationID() string { return c.application }

// invoke intentionally does not retry. A disconnected write may already have committed.
func (c *Client) invoke(ctx context.Context, path string, input, output any) error {
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	if len(data) > 24<<20 {
		return fmt.Errorf("Core 请求超过大小限制")
	}
	r, err := http.NewRequestWithContext(ctx, "POST", c.origin+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+c.credential)
	response, err := c.http.Do(r)
	if err != nil {
		return fmt.Errorf("Core 连接中断，请查询原请求状态；没有自动重试: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		problem := Error{Status: response.StatusCode, Code: "core_error", Detail: "Core 返回错误"}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		return &problem
	}
	if output == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 32<<20+1))
	if err != nil || len(raw) > 32<<20 {
		return fmt.Errorf("Core 响应超过大小限制或连接中断")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("Core 响应格式无效")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("Core 响应包含无效尾随内容")
	}
	return nil
}

type Credentials struct {
	Token   string           `json:"token"`
	CSRF    string           `json:"csrf"`
	Account protocol.Account `json:"account"`
}
type Session struct {
	Account  protocol.Account `json:"account"`
	ID       string           `json:"session_id"`
	Expires  int64            `json:"expires"`
	Kind     string           `json:"kind"`
	Audience string           `json:"audience"`
}

func (c *Client) Exchange(ctx context.Context, code string) (Credentials, error) {
	var out Credentials
	err := c.invoke(ctx, "/v1/identity/exchange", map[string]string{"application_id": c.application, "code": code}, &out)
	return out, err
}
func (c *Client) Introspect(ctx context.Context, session string) (Session, error) {
	var out Session
	err := c.invoke(ctx, "/v1/identity/introspect", map[string]string{"application_id": c.application, "session": session}, &out)
	return out, err
}
func (c *Client) Revoke(ctx context.Context, session string) error {
	return c.invoke(ctx, "/v1/identity/revoke", map[string]string{"application_id": c.application, "session": session}, nil)
}

// DelegatePlugin is used only after explicit approval in the application's
// browser session. The delegated Core token stays in the application data root.
func (c *Client) DelegatePlugin(ctx context.Context, session string) (Credentials, error) {
	var out Credentials
	err := c.invoke(ctx, "/v1/identity/plugin-session", map[string]string{"application_id": c.application, "session": session}, &out)
	return out, err
}

type DirectoryAccount struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Active      bool   `json:"active"`
}
type DirectoryCaller struct {
	DirectoryAccount
	PlatformRole string `json:"platform_role"`
	Revision     int64  `json:"revision"`
}
type Directory struct {
	Caller   DirectoryCaller    `json:"caller"`
	Profiles []DirectoryAccount `json:"profiles"`
}

func (c *Client) Directory(ctx context.Context, owner string, ids, usernames []string) (Directory, error) {
	if ids == nil {
		ids = []string{}
	}
	if usernames == nil {
		usernames = []string{}
	}
	var out Directory
	err := c.invoke(ctx, "/v1/identity/directory", map[string]any{"application_id": c.application, "owner_user_id": owner, "ids": ids, "usernames": usernames}, &out)
	return out, err
}
func (c *Client) Allowed(ctx context.Context, owner, permission string) (bool, error) {
	var out struct {
		Allowed bool `json:"allowed"`
	}
	err := c.invoke(ctx, "/v1/identity/task-account", map[string]string{"application_id": c.application, "owner_user_id": owner, "permission": permission}, &out)
	return out.Allowed, err
}
func (c *Client) PeerGrant(ctx context.Context, request protocol.PeerGrantRequest) (protocol.PeerGrantReceipt, error) {
	var out protocol.PeerGrantReceipt
	request.ApplicationID = c.application
	err := c.invoke(ctx, "/v1/identity/peer-grant", request, &out)
	return out, err
}
func (c *Client) VerifyPeer(ctx context.Context, grant string) (protocol.PeerGrant, protocol.Account, error) {
	var out struct {
		protocol.PeerGrant
		Account protocol.Account `json:"account"`
	}
	err := c.invoke(ctx, "/v1/identity/peer-verify", map[string]string{"application_id": c.application, "grant": grant}, &out)
	return out.PeerGrant, out.Account, err
}
