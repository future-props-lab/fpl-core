package apphost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// ReadOperation is declared by its business provider. It exposes an existing
// GET route; the shared host never guesses application storage or write policy.
type ReadOperation struct {
	ID, Resource, Path, Summary string
	Project                     bool
	RequiredQuery               []string
	Query                       []string
}
type OperationParameter = protocol.AssistantOperationParameter
type OperationDescriptor = protocol.AssistantOperationDescriptor

var operationIdentity = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}\.[a-z][a-z0-9_]{0,79}$`)
var operationParameter = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)

// InstallAssistantOperations validates the provider's finite read allowlist
// against its installed router before publishing metadata or accepting calls.
func InstallAssistantOperations(mux *http.ServeMux, operations []ReadOperation, peers ...*PeerRoutes) error {
	return InstallAssistantCapabilities(mux, operations, nil, peers...)
}

// InstallAssistantCapabilities combines provider-owned reads and approved writes.
func InstallAssistantCapabilities(mux *http.ServeMux, operations []ReadOperation, writes []WriteOperation, peers ...*PeerRoutes) error {
	if len(operations) == 0 {
		return fmt.Errorf("助手读取目录必须包含实际提供方能力")
	}
	catalog := []OperationDescriptor{}
	registered := map[string]ReadOperation{}
	for _, op := range operations {
		if !operationIdentity.MatchString(op.ID) || strings.SplitN(op.ID, ".", 2)[0] != op.Resource || !strings.HasPrefix(op.Path, "/v1/") || strings.HasPrefix(op.Path, "/v1/amadeus/") || path.Clean(op.Path) != op.Path || strings.ContainsAny(op.Path, "?%#\\") {
			return fmt.Errorf("助手读取操作声明无效")
		}
		if _, ok := registered[op.ID]; ok {
			return fmt.Errorf("助手读取操作重复")
		}
		parameters := []OperationParameter{}
		seen := map[string]bool{}
		for _, match := range operationParameter.FindAllStringSubmatch(op.Path, -1) {
			if seen[match[1]] {
				return fmt.Errorf("助手读取路径参数重复")
			}
			seen[match[1]] = true
			parameters = append(parameters, OperationParameter{Name: match[1], In: "path", Required: true})
		}
		probe := operationParameter.ReplaceAllString(op.Path, "fpl-operation-route-probe")
		_, pattern := mux.Handler(&http.Request{Method: "GET", URL: &url.URL{Path: probe}})
		if operationParameter.ReplaceAllString(strings.TrimPrefix(pattern, "GET "), "{}") == "" || operationParameter.ReplaceAllString(strings.TrimPrefix(pattern, "GET "), "{}") != operationParameter.ReplaceAllString(op.Path, "{}") {
			return fmt.Errorf("助手读取声明没有对应已安装GET路由: %s", op.ID)
		}
		seen = map[string]bool{}
		for _, name := range op.Query {
			if name == "" || seen[name] || strings.ContainsAny(name, "&=?#\\") {
				return fmt.Errorf("助手查询参数声明无效")
			}
			seen[name] = true
			parameters = append(parameters, OperationParameter{Name: name, In: "query", Required: slices.Contains(op.RequiredQuery, name)})
		}
		for _, name := range op.RequiredQuery {
			if !seen[name] {
				return fmt.Errorf("必填查询参数未声明")
			}
		}
		op.Query = slices.Clone(op.Query)
		op.RequiredQuery = slices.Clone(op.RequiredQuery)
		registered[op.ID] = op
		catalog = append(catalog, OperationDescriptor{ID: op.ID, Resource: op.Resource, Method: "GET", Path: op.Path, Summary: op.Summary, Parameters: parameters, RequestSchema: readOperationSchema(op)})
	}
	writeCatalog, err := installAssistantWrites(mux, writes, registered, peers)
	if err != nil {
		return err
	}
	catalog = append(catalog, writeCatalog...)
	if err := installAssistantProjectReads(mux, registered, peers); err != nil {
		return err
	}
	if err := installAssistantOperationPeers(mux, registered, catalog, peers); err != nil {
		return err
	}
	mux.HandleFunc("GET /v1/amadeus/operations", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := operationPrincipal(r)
		if err != nil {
			return err
		}
		filter := r.URL.Query().Get("resource")
		if len(filter) > 40 {
			return fault.New(422, "validation_error", "资源标识过长")
		}
		items := []OperationDescriptor{}
		for _, op := range catalog {
			if filter == "" || op.Resource == filter {
				items = append(items, op)
			}
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, map[string]any{"items": items})
		return nil
	}))
	mux.HandleFunc("POST /v1/amadeus/operations/read", endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := operationPrincipal(r)
		if err != nil {
			return err
		}
		input, err := jsonio.Decode[struct {
			Operation string          `json:"operation"`
			Arguments json.RawMessage `json:"arguments"`
		}](w, r, 1<<20)
		if err != nil {
			return err
		}
		op, ok := registered[input.Operation]
		if !ok {
			return fault.New(422, "unsupported_tool", "本提供方未登记此读取操作")
		}
		result, err := readRegisteredOperation(mux, r, p, op, input.Arguments)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	return nil
}

// Both browser and specialized Core readers re-enter the exact registered GET
// with an authenticated principal. Arguments never select a URL or method.
func readRegisteredOperation(mux *http.ServeMux, r *http.Request, p Principal, op ReadOperation, args json.RawMessage) (protocol.AssistantOperationResult, error) {
	target, err := operationTarget(op, args)
	if err != nil {
		return protocol.AssistantOperationResult{}, err
	}
	if err = p.Refresh(r.Context()); err != nil {
		return protocol.AssistantOperationResult{}, err
	}
	child, err := http.NewRequestWithContext(r.Context(), "GET", target, nil)
	if err != nil {
		return protocol.AssistantOperationResult{}, fault.New(422, "invalid_arguments", "读取地址无效")
	}
	child.Host = r.Host
	child.Header.Set("Accept", "application/json")
	capture := &operationResponse{header: make(http.Header)}
	mux.ServeHTTP(capture, child)
	if err = p.Refresh(r.Context()); err != nil {
		return protocol.AssistantOperationResult{}, err
	}
	result, status, err := capture.result()
	return protocol.AssistantOperationResult{Status: status, Result: result}, err
}
func operationPrincipal(r *http.Request) (Principal, error) {
	p, err := Current(r.Context())
	if err != nil {
		return p, err
	}
	if p.plugin != nil || p.peer != nil {
		return p, fault.New(403, "browser_session_required", "助手读取需要原应用浏览器身份")
	}
	if !slices.Contains(p.Actor.Scopes, "studio:private_read") {
		return p, fault.New(403, "insufficient_permission", "缺少私人内容读取权限")
	}
	return p, nil
}
func operationTarget(op ReadOperation, raw json.RawMessage) (string, error) {
	invalid := func() (string, error) {
		return "", fault.New(422, "invalid_arguments", "路径或查询参数不符合已登记读取接口")
	}
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return invalid()
	}
	var args struct {
		Path  map[string]string          `json:"path_params"`
		Query map[string]json.RawMessage `json:"query"`
		Body  json.RawMessage            `json:"body"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&args) != nil {
		return invalid()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return invalid()
	}
	for _, name := range []string{"path_params", "query"} {
		if value, ok := fields[name]; ok && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return invalid()
		}
	}
	if len(args.Body) > 0 && !bytes.Equal(bytes.TrimSpace(args.Body), []byte("null")) {
		return invalid()
	}
	matches := operationParameter.FindAllStringSubmatch(op.Path, -1)
	if len(args.Path) != len(matches) {
		return invalid()
	}
	target := op.Path
	for _, match := range matches {
		value := args.Path[match[1]]
		if value == "" || len(value) > 1024 || value == "." || value == ".." || strings.ContainsAny(value, "/\\") {
			return invalid()
		}
		target = strings.ReplaceAll(target, match[0], url.PathEscape(value))
	}
	values := url.Values{}
	for _, name := range op.RequiredQuery {
		if _, ok := args.Query[name]; !ok {
			return invalid()
		}
	}
	for name, raw := range args.Query {
		if !slices.Contains(op.Query, name) {
			return invalid()
		}
		var v any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if d.Decode(&v) != nil {
			return invalid()
		}
		switch v := v.(type) {
		case string:
			values.Add(name, v)
		case bool:
			values.Add(name, fmt.Sprint(v))
		case json.Number:
			values.Add(name, v.String())
		case nil:
			values.Add(name, "")
		default:
			return invalid()
		}
	}
	if len(values) > 0 {
		target += "?" + values.Encode()
	}
	return target, nil
}
