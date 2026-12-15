package storage

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/internal/workspacefiles"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"strings"
)

// CopyOrdinaryAccountDefinitions retains definitions and skill files while
// dropping credentials, checks, execution receipts and automatic activation.
func (s *Store) CopyOrdinaryAccountDefinitions(ctx context.Context, source *WorkspaceSnapshot) error {
	if source == nil {
		return workspaceError()
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	if err := source.check(ctx); err != nil {
		return err
	}
	rows := cloneSourceImportRows(source.rows)
	allowed := map[string]bool{"integration_skills": true, "integration_skill_versions": true, "integration_external_connections": true, "integration_tool_apis": true, "integration_mcp_servers": true}
	if err := workspacefiles.Copy(ctx, source.store.root, s.root, source.files); err != nil {
		return err
	}
	return sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		for _, r := range rows {
			if !allowed[r.Table] {
				continue
			}
			external := r.Table != "integration_skills" && r.Table != "integration_skill_versions"
			columns := make([]string, len(r.Columns))
			marks := make([]string, len(r.Columns))
			values := make([]any, len(r.Columns))
			for i, col := range r.Columns {
				c := r.Values[i]
				switch {
				case col == "owner_user_id":
					if c.Value != "local-owner" {
						return workspaceError()
					}
					c = sourceImportCell{Kind: "text", Value: "local-owner"}
				case workspaceSecret(r.Table, col):
					c = sourceImportCell{Kind: "text", Value: ""}
				case external && col == "enabled":
					c = sourceImportCell{Kind: "integer", Value: "0"}
				case external && col == "status":
					c = sourceImportCell{Kind: "text", Value: "unchecked"}
				case external && col == "status_message":
					c = sourceImportCell{Kind: "text", Value: "账号迁移后需要重新授权"}
				case external && col == "last_checked_at":
					c = sourceImportCell{Kind: "null"}
				case col == "environment_keys" || col == "header_keys":
					c = sourceImportCell{Kind: "text", Value: "[]"}
				}
				var err error
				values[i], err = sourceAccountSQLValue(c)
				if err != nil {
					return err
				}
				columns[i] = sourceImportQuote(col)
				marks[i] = "?"
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO "+sourceImportQuote(r.Table)+"("+strings.Join(columns, ",")+") VALUES("+strings.Join(marks, ",")+")", values...); err != nil {
				return err
			}
		}
		return nil
	})
}
