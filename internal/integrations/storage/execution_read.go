package storage

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrations/toolapi"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// LoadExecution finishes all row reads before returning. Its caller may then
// decrypt/compile/contact a tool without holding a SQL transaction or Store lock.
func (s *Store) LoadExecution(ctx context.Context, kind, id, toolName string) (out integrations.ExecutionSnapshot, err error) {
	out.ID, out.Kind, out.ToolName = id, kind, toolName
	switch kind {
	case "tool_api":
		if toolName != "" {
			return out, fault.New(422, "invalid_integration", "工具 API 不接受 MCP 工具名")
		}
		d := new(toolapi.Definition)
		var schema, query string
		var body sql.NullString
		err = s.db.QueryRowContext(ctx, `SELECT name,revision,enabled,method,url,auth_kind,auth_header_name,parameters_schema,query_template,body_template,sensitive_result,secret_ciphertext FROM integration_tool_apis WHERE owner_user_id=? AND id=?`, "local-owner", id).Scan(&out.Name, &out.Revision, &out.Enabled, &d.Method, &d.URL, &d.AuthKind, &d.AuthHeaderName, &schema, &query, &body, &d.SensitiveResult, &out.SecretCiphertext)
		d.ParametersSchema, d.QueryTemplate = json.RawMessage(schema), json.RawMessage(query)
		if body.Valid {
			d.BodyTemplate = json.RawMessage(body.String)
		}
		out.Tool = d
	case "mcp":
		d := new(integrations.McpDefinition)
		var arguments string
		err = s.db.QueryRowContext(ctx, `SELECT name,revision,enabled,transport,url,command,arguments,cwd,timeout_ms,sensitive_result,bearer_ciphertext,headers_ciphertext,environment_ciphertext FROM integration_mcp_servers WHERE owner_user_id=? AND id=?`, "local-owner", id).Scan(&out.Name, &out.Revision, &out.Enabled, &d.Transport, &d.URL, &d.Command, &arguments, &d.CWD, &d.TimeoutMS, &d.SensitiveResult, &out.BearerCiphertext, &out.HeadersCiphertext, &out.EnvironmentCiphertext)
		if err == nil && json.Unmarshal([]byte(arguments), &d.Arguments) != nil {
			return out, fault.New(503, "integration_corrupt", "MCP 参数不可读")
		}
		out.MCP = d
		if err == nil && toolName != "" {
			var schema string
			err = s.db.QueryRowContext(ctx, `SELECT t.input_schema FROM integration_mcp_tools t JOIN integration_mcp_servers s ON s.id=t.server_id WHERE s.owner_user_id=? AND s.id=? AND t.name=?`, "local-owner", id, toolName).Scan(&schema)
			out.ToolSchema = json.RawMessage(schema)
		}
	default:
		return out, fault.New(422, "invalid_integration", "集成执行类型无效")
	}
	if err == sql.ErrNoRows {
		return out, fault.New(404, "not_found", "集成或已发现工具不存在")
	}
	if err != nil {
		return out, err
	}
	if out.Revision < 0 {
		return out, fault.New(503, "integration_corrupt", "集成修订不可读")
	}
	return out, nil
}

func (s *Store) CheckExecution(ctx context.Context, snapshot integrations.ExecutionSnapshot, requireEnabled bool) error {
	current, err := s.LoadExecution(ctx, snapshot.Kind, snapshot.ID, snapshot.ToolName)
	if err != nil {
		return err
	}
	if current.Revision != snapshot.Revision {
		return fault.New(409, "revision_conflict", "集成配置已改变，请核对原任务；不会重新提交")
	}
	if requireEnabled && !current.Enabled {
		return fault.New(409, "integration_disabled", "集成已停用")
	}
	return nil
}
