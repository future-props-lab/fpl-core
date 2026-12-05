package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync/atomic"

	"github.com/future-props-lab/fpl-core/internal/integrations/redact"
	"github.com/future-props-lab/fpl-kit/jsonio"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func call(ctx context.Context, session *mcp.ClientSession, name string, input map[string]any, config Configuration, dispatched *atomic.Bool) (out Observation) {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	out.Dispatched = dispatched.Load()
	if err != nil {
		out.ErrorCode = "mcp_result_unconfirmed"
		// Exclude the SDK's local transport/session errors. A transport Do
		// failure may mean the tool already ran, despite ErrRejected's name.
		var wire *jsonrpc.Error
		if errors.As(err, &wire) && wire.Code != -32005 && wire.Code != -32003 && wire.Code != -32004 && wire.Code != -32001 {
			out.Complete, out.IsError = true, true
			out.ErrorCode = "mcp_protocol_error"
			raw, _ := json.Marshal(map[string]any{"error": wire})
			out.Result, _ = safeResult(raw, config)
		}
		return
	}
	if unsafeNumber(result.StructuredContent, 0) {
		out.ErrorCode = "mcp_numeric_precision_unavailable"
		return
	}
	raw, err := json.Marshal(result)
	if err != nil {
		out.ErrorCode = "invalid_mcp_result"
		return
	}
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&decoded) != nil || unsafeNumber(decoded, 0) {
		out.ErrorCode = "mcp_numeric_precision_unavailable"
		return
	}
	out.Result, err = safeResult(raw, config)
	if err != nil {
		out.ErrorCode = "mcp_result_too_large_or_invalid"
		return
	}
	out.Complete, out.IsError = true, result.IsError
	if result.NeedsInput() {
		out.Complete = false
		out.ErrorCode = "mcp_input_required"
	}
	return
}

func safeResult(raw []byte, config Configuration) (json.RawMessage, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	// The source checks json.dumps' default ASCII representation before redaction.
	ascii, err := jsonio.PythonJSONASCII(value)
	if err != nil {
		return nil, err
	}
	if len(ascii) > ResultLimit {
		return nil, errFrameLimit
	}
	if config.SensitiveResult {
		return json.RawMessage(`"敏感结果已隐藏"`), nil
	}
	return redact.JSON(raw, config.Secrets)
}

// The official client's interface-valued schemas/results currently decode JSON
// numbers to float64. Refuse potentially rounded integers rather than publish
// fabricated IDs or constraints. This explicit limit stays until a raw-result
// port can preserve such values end to end.
func unsafeNumber(value any, depth int) bool {
	if depth > 128 {
		return true
	}
	switch v := value.(type) {
	case json.Number:
		number, err := v.Float64()
		return err != nil || math.Abs(number) >= 1<<53
	case float64:
		return math.Abs(v) >= 1<<53
	case map[string]any:
		for _, item := range v {
			if unsafeNumber(item, depth+1) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if unsafeNumber(item, depth+1) {
				return true
			}
		}
	}
	return false
}

func discover(ctx context.Context, session *mcp.ClientSession, config Configuration, dispatched bool) (out Observation) {
	out.Dispatched = dispatched
	discovery := &Discovery{Tools: []Tool{}}
	if info := session.InitializeResult(); info != nil {
		discovery.ProtocolVersion = info.ProtocolVersion
		if info.ServerInfo != nil {
			discovery.ServerName, discovery.ServerVersion = info.ServerInfo.Name, info.ServerInfo.Version
		}
	}
	names, cursors := map[string]bool{}, map[string]bool{}
	bytesUsed := 0
	cursor := ""
	for range 100 {
		page, err := session.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			out.ErrorCode = "mcp_discovery_unconfirmed"
			return
		}
		for _, tool := range page.Tools {
			if tool == nil || tool.Name == "" || names[tool.Name] || len(discovery.Tools) >= 1000 || unsafeNumber(tool.InputSchema, 0) {
				out.ErrorCode = "invalid_or_unrepresentable_mcp_catalog"
				return
			}
			names[tool.Name] = true
			schema, err := json.Marshal(tool.InputSchema)
			if err != nil {
				out.ErrorCode = "invalid_mcp_catalog"
				return
			}
			bytesUsed += len(tool.Name) + len(tool.Description) + len(schema)
			if bytesUsed > ResultLimit {
				out.ErrorCode = "mcp_catalog_too_large"
				return
			}
			discovery.Tools = append(discovery.Tools, Tool{tool.Name, tool.Description, schema})
		}
		if page.NextCursor == "" {
			raw, err := json.Marshal(discovery)
			if err != nil || len(raw) > ResultLimit {
				out.ErrorCode = "mcp_catalog_too_large"
				return
			}
			clean, err := redact.JSON(raw, config.Secrets)
			if err != nil {
				out.ErrorCode = "invalid_mcp_catalog"
				return
			}
			if json.Unmarshal(clean, discovery) != nil {
				out.ErrorCode = "invalid_mcp_catalog"
				return
			}
			out.Complete, out.Discovery = true, discovery
			return
		}
		if cursors[page.NextCursor] {
			out.ErrorCode = "mcp_cursor_repeated"
			return
		}
		cursors[page.NextCursor] = true
		cursor = page.NextCursor
	}
	out.ErrorCode = "mcp_catalog_too_many_pages"
	return
}
