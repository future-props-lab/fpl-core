package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

// RecordValidation commits only observed facts. It never contacts a service or
// acquires execution ownership. The controller retains the full observation in
// its task journal until this account-local projection is acknowledged.
func (s *Store) RecordValidation(ctx context.Context, fact integrations.ValidationFact) (out protocol.IntegrationCheck, err error) {
	out, err = validationCheck(fact)
	if err != nil {
		return out, err
	}
	kind := fact.Kind
	if kind == "tool_api" {
		kind = "tool-apis"
	}
	table, _, err := integrationTable(kind)
	if err != nil {
		return out, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		previous, err := readValidationCheck(ctx, tx, fact.CheckID)
		if err == nil {
			if !reflect.DeepEqual(previous, out) {
				return fault.New(409, "validation_conflict", "验证回执与已有检查记录不一致")
			}
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		current, err := readRecord(ctx, tx, kind, fact.ResourceID)
		if err != nil {
			return err
		}
		if err = checkIntegrationRevision(current, fact.ExpectedRevision, false); err != nil {
			return err
		}
		if current["name"] != fact.ResourceName || current["sensitive_result"] != fact.SensitiveResult {
			return fault.New(409, "validation_conflict", "验证快照与当前配置不一致")
		}
		// Reconciliation may arrive after a newer check. Preserve its history,
		// without rolling the current status or discovered tools backwards.
		newer := true
		if last, ok := current["last_checked_at"].(string); ok {
			parsed, err := time.Parse(time.RFC3339Nano, last)
			if err != nil {
				return err
			}
			newer = fact.At.Truncate(time.Microsecond).After(parsed)
		}
		if newer {
			if err = projectValidation(ctx, tx, table, fact, out); err != nil {
				return err
			}
		}
		stamp := fact.At.UTC().Format("2006-01-02 15:04:05.000000")
		result, err := tx.ExecContext(ctx, `INSERT INTO integration_checks(id,owner_user_id,resource_kind,resource_id,resource_name,ok,status_code,latency_ms,summary,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, out.ID, "local-owner", out.ResourceKind, out.ResourceID, out.ResourceName, out.OK, out.StatusCode, out.LatencyMS, out.Summary, stamp)
		if err != nil {
			return err
		}
		if err = validationRowWritten(result); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM integration_checks WHERE owner_user_id=? AND resource_kind=? AND id IN (SELECT id FROM integration_checks WHERE owner_user_id=? AND resource_kind=? ORDER BY created_at DESC,id DESC LIMIT -1 OFFSET 200)`, "local-owner", fact.Kind, "local-owner", fact.Kind)
		return err
	})
	return out, err
}

func validationCheck(fact integrations.ValidationFact) (protocol.IntegrationCheck, error) {
	parsed, err := uuid.Parse(fact.CheckID)
	if err != nil || parsed.String() != fact.CheckID || parsed == uuid.Nil || fact.ResourceID == "" || fact.ExpectedRevision < 0 || fact.At.IsZero() || (fact.Kind != "tool_api" && fact.Kind != "mcp") {
		return protocol.IntegrationCheck{}, fault.New(422, "invalid_validation", "验证事实无效")
	}
	if fact.Kind == "tool_api" && fact.Discovery != nil || fact.Kind == "mcp" && (fact.StatusCode != nil || fact.OK != (fact.Discovery != nil)) {
		return protocol.IntegrationCheck{}, fault.New(422, "invalid_validation", "验证结果与集成类型不一致")
	}
	summary := fact.Summary
	if fact.SensitiveResult {
		if fact.Kind == "mcp" {
			summary = "敏感 MCP 连接验证失败，详情已隐藏"
			if fact.OK {
				summary = "敏感 MCP 连接验证完成"
			}
		} else {
			summary = "敏感工具验证失败，详情已隐藏"
			if fact.OK {
				summary = "敏感工具验证完成"
			}
		}
	}
	runes := []rune(summary)
	if len(runes) > 500 {
		summary = string(runes[:500])
	}
	latency := max(int64(0), fact.LatencyMS)
	out := protocol.IntegrationCheck{ID: fact.CheckID, ResourceKind: fact.Kind, ResourceID: fact.ResourceID, ResourceName: fact.ResourceName, OK: fact.OK, LatencyMS: latency, Summary: summary, CreatedAt: Timestamp(fact.At.Truncate(time.Microsecond))}
	if fact.StatusCode != nil {
		code := *fact.StatusCode
		out.StatusCode = &code
	}
	return out, nil
}

func readValidationCheck(ctx context.Context, db recordReader, id string) (out protocol.IntegrationCheck, err error) {
	var stamp string
	err = db.QueryRowContext(ctx, `SELECT id,resource_kind,resource_id,resource_name,ok,status_code,latency_ms,summary,CAST(created_at AS TEXT) FROM integration_checks WHERE owner_user_id=? AND id=?`, "local-owner", id).Scan(&out.ID, &out.ResourceKind, &out.ResourceID, &out.ResourceName, &out.OK, &out.StatusCode, &out.LatencyMS, &out.Summary, &stamp)
	if err != nil {
		return out, err
	}
	row := map[string]any{"created_at": stamp}
	if err = integrationDates(row); err == nil {
		out.CreatedAt = row["created_at"].(string)
	}
	return out, err
}

func projectValidation(ctx context.Context, tx *sql.Tx, table string, fact integrations.ValidationFact, check protocol.IntegrationCheck) error {
	status := "failed"
	if fact.OK {
		status = "healthy"
	}
	stamp := fact.At.UTC().Format("2006-01-02 15:04:05.000000")
	assignments := "status=?,status_message=?,last_checked_at=?,updated_at=?"
	args := []any{status, check.Summary, stamp, stamp}
	if d := fact.Discovery; d != nil {
		assignments += ",server_name=?,server_version=?,protocol_version=?"
		args = append(args, d.ServerName, d.ServerVersion, d.ProtocolVersion)
	}
	args = append(args, "local-owner", fact.ResourceID, fact.ExpectedRevision)
	result, err := tx.ExecContext(ctx, "UPDATE "+table+" SET "+assignments+" WHERE owner_user_id=? AND id=? AND revision=?", args...)
	if err != nil {
		return err
	}
	if err = validationRowWritten(result); err != nil {
		return err
	}
	if d := fact.Discovery; d != nil {
		if _, err = tx.ExecContext(ctx, "DELETE FROM integration_mcp_tools WHERE server_id=?", fact.ResourceID); err != nil {
			return err
		}
		for _, tool := range d.Tools {
			var schema map[string]json.RawMessage
			if json.Unmarshal(tool.InputSchema, &schema) != nil || schema == nil {
				return fault.New(422, "invalid_validation", "已发现工具的 Schema 无效")
			}
			id, err := uuid.NewRandom()
			if err != nil {
				return err
			}
			result, err = tx.ExecContext(ctx, `INSERT INTO integration_mcp_tools(id,server_id,name,description,input_schema,updated_at) VALUES(?,?,?,?,?,?)`, id.String(), fact.ResourceID, tool.Name, tool.Description, string(tool.InputSchema), stamp)
			if err != nil {
				return err
			}
			if err = validationRowWritten(result); err != nil {
				return err
			}
		}
	}
	return nil
}

func validationRowWritten(result sql.Result) error {
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fault.New(409, "validation_conflict", "验证事实未写入，保留原回执待核对")
	}
	return nil
}
