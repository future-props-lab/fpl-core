// Package assistant owns the shared account assistant's durable records. App
// project facts remain behind provider interfaces, never sibling database reads.
package assistant

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

//go:embed source-schema.json
var schema []byte

// SourceMigrations preserves the original service sequence and exact SQL.
func SourceMigrations() []sqlite.Migration {
	var out []sqlite.Migration
	if err := json.Unmarshal(schema, &out); err != nil {
		panic(err)
	}
	return out
}
func Migrations() []sqlite.Migration {
	return append(SourceMigrations(), sqlite.Migration{ID: "amadeus-go-workspace-deletions-v1", SQL: `CREATE TABLE amadeus_go_workspace_deletions(conversation_id TEXT PRIMARY KEY,owner_user_id TEXT NOT NULL,user_id TEXT NOT NULL,deleted_revision INTEGER NOT NULL,status TEXT NOT NULL CHECK(status IN ('pending','complete')),created_at TEXT NOT NULL,updated_at TEXT NOT NULL);`}, sqlite.Migration{ID: "amadeus-go-run-ownership-v1", SQL: `CREATE TABLE amadeus_go_run_ownership(run_id TEXT PRIMARY KEY REFERENCES amadeus_runs(id) ON DELETE CASCADE,owner_user_id TEXT NOT NULL,user_id TEXT NOT NULL,lease_digest TEXT NOT NULL,boot_id TEXT NOT NULL,created_at TEXT NOT NULL,retired_at TEXT);`}, sqlite.Migration{ID: "amadeus-go-action-ownership-v1", SQL: `CREATE TABLE amadeus_go_action_ownership(action_id TEXT PRIMARY KEY REFERENCES amadeus_actions(id) ON DELETE CASCADE,owner_user_id TEXT NOT NULL,user_id TEXT NOT NULL,lease_digest TEXT NOT NULL,boot_id TEXT NOT NULL,created_at TEXT NOT NULL,retired_at TEXT);`})
}
func Initialize(ctx context.Context, db *sql.DB) error {
	return sqlite.Apply(ctx, db, "amadeus", Migrations())
}
func Check(ctx context.Context, db *sql.DB) error {
	return sqlite.Check(ctx, db, "amadeus", Migrations())
}
