package apphost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/google/uuid"
)

// WriteOperation is explicitly declared by its provider. The installed business
// handler remains responsible for CAS, authorization and transactional receipts.
// Only routes honoring X-FPL-Operation-ID may be declared here.
type WriteOperation struct {
	ID, Resource, Method, Path, Summary string
	BodySchema                          map[string]any
}

func installAssistantWrites(mux *http.ServeMux, writes []WriteOperation, reads map[string]ReadOperation, peers []*PeerRoutes) ([]OperationDescriptor, error) {
	catalog := []OperationDescriptor{}
	registered := map[string]WriteOperation{}
	for _, op := range writes {
		if !operationIdentity.MatchString(op.ID) || strings.SplitN(op.ID, ".", 2)[0] != op.Resource || !strings.HasPrefix(op.Path, "/v1/") || strings.HasPrefix(op.Path, "/v1/amadeus/") || path.Clean(op.Path) != op.Path || strings.ContainsAny(op.Path, "?%#\\") {
			return nil, fmt.Errorf("批准写入操作声明无效")
		}
		switch op.Method {
		case "POST", "PUT", "PATCH", "DELETE":
		default:
			return nil, fmt.Errorf("批准写入方法无效")
		}
		if _, ok := reads[op.ID]; ok {
			return nil, fmt.Errorf("读写操作编号重复")
		}
		if _, ok := registered[op.ID]; ok {
			return nil, fmt.Errorf("批准写入操作编号重复")
		}
		probe := operationParameter.ReplaceAllString(op.Path, "fpl-operation-route-probe")
		_, pattern := mux.Handler(&http.Request{Method: op.Method, URL: &url.URL{Path: probe}})
		if operationParameter.ReplaceAllString(pattern, "{}") != op.Method+" "+operationParameter.ReplaceAllString(op.Path, "{}") {
			return nil, fmt.Errorf("批准写入没有对应业务路由: %s", op.ID)
		}
		if op.BodySchema == nil {
			return nil, fmt.Errorf("提供方未声明批准请求结构")
		}
		raw, err := json.Marshal(op.BodySchema)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &op.BodySchema); err != nil {
			return nil, err
		}
		schema := readOperationSchema(ReadOperation{Path: op.Path})
		schema["properties"].(map[string]any)["body"] = op.BodySchema
		required := schema["required"].([]string)
		schema["required"] = append(required, "body")
		parameters := []OperationParameter{}
		for _, m := range operationParameter.FindAllStringSubmatch(op.Path, -1) {
			parameters = append(parameters, OperationParameter{Name: m[1], In: "path", Required: true})
		}
		catalog = append(catalog, OperationDescriptor{ID: op.ID, Resource: op.Resource, Method: op.Method, Path: op.Path, Summary: op.Summary, Parameters: parameters, RequestSchema: schema})
		registered[op.ID] = op
	}
	if len(writes) == 0 {
		return catalog, nil
	}
	if len(peers) != 1 || peers[0] == nil {
		return nil, fmt.Errorf("批准写入需要唯一Core交接端口")
	}
	peers[0].Handle("POST", protocol.AssistantOperationWritePath, protocol.AssistantOperationWritePurpose, []string{"core"}, 1<<20, endpoint(func(w http.ResponseWriter, r *http.Request) error {
		p, err := Current(r.Context())
		if err != nil {
			return err
		}
		grant, ok := PeerGrant(r.Context())
		if !ok || grant.Purpose != protocol.AssistantOperationWritePurpose || grant.Source != "core" {
			return fault.New(403, "peer_scope_mismatch", "业务写入需要专用批准授权")
		}
		input, err := jsonio.Decode[protocol.AssistantOperationExecution](w, r, 1<<20)
		if err != nil {
			return err
		}
		id, err := uuid.Parse(input.RequestID)
		if err != nil || id.String() != input.RequestID {
			return fault.New(422, "invalid_arguments", "批准操作回执编号无效")
		}
		op, ok := registered[input.Operation]
		if !ok || op.Resource != grant.TargetService {
			return fault.New(422, "unsupported_tool", "提供方未声明此批准写操作")
		}
		target, body, err := writeOperationTarget(op, input.Arguments)
		if err != nil {
			return err
		}
		if err = p.Refresh(r.Context()); err != nil {
			return err
		}
		child, err := http.NewRequestWithContext(r.Context(), op.Method, target, bytes.NewReader(body))
		if err != nil {
			return err
		}
		child.Host = r.Host
		child.Header.Set("Content-Type", "application/json")
		child.Header.Set("Accept", "application/json")
		child.Header.Set("X-FPL-Operation-ID", input.RequestID)
		capture := &operationResponse{header: make(http.Header)}
		mux.ServeHTTP(capture, child)
		// A late revocation may follow a committed business transaction. Withhold
		// result bytes and report uncertainty; never claim that it was not written.
		if err = p.Refresh(r.Context()); err != nil {
			return fault.New(503, "operation_unconfirmed", "业务结果需核对，未自动重放")
		}
		result, status, err := capture.result()
		if err != nil {
			// The business handler already ran. A successful/redirected or
			// unreadable reply cannot prove its mutation failed. Only an actual
			// bounded structured 4xx response is a definite provider rejection.
			observedStatus := capture.status
			if observedStatus == 0 {
				observedStatus = http.StatusOK
			}
			var rejected fault.Error
			encoding := capture.header.Get("Content-Encoding")
			confirmedRejection := observedStatus >= 400 && observedStatus < 500 && !capture.overflow && (encoding == "" || encoding == "identity") && json.Unmarshal(capture.body.Bytes(), &rejected) == nil && rejected.Code != ""
			if !confirmedRejection {
				return fault.New(503, "operation_unconfirmed", "业务结果回执未确认；保留原操作编号核对，不要重新执行")
			}
			return err
		}
		jsonio.Write(w, 200, protocol.AssistantOperationResult{Status: status, Result: result})
		return nil
	}))
	return catalog, nil
}
func writeOperationTarget(op WriteOperation, raw json.RawMessage) (string, json.RawMessage, error) {
	invalid := func() (string, json.RawMessage, error) {
		return "", nil, fault.New(422, "invalid_arguments", "批准参数不符合提供方结构")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return invalid()
	}
	body, ok := fields["body"]
	if !ok || len(body) == 0 {
		return invalid()
	}
	// Reuse the finite path/query parser; payload never picks method or URL.
	fields["body"] = json.RawMessage(`null`)
	structural, err := json.Marshal(fields)
	if err != nil {
		return invalid()
	}
	target, err := operationTarget(ReadOperation{Path: op.Path}, structural)
	if err != nil {
		return "", nil, err
	}
	if !json.Valid(body) {
		return invalid()
	}
	return target, body, nil
}
