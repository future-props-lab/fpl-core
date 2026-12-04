// Package assistant owns the shared account assistant's durable records. App
// project facts remain behind provider interfaces, never sibling database reads.
package assistant

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"

	"github.com/future-props-lab/fpl-kit/sqlite"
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
	return append(SourceMigrations(), sqlite.Migration{ID: "amadeus-go-workspace-deletions-v1", SQL: `CREATE TABLE amadeus_go_workspace_deletions(conversation_id TEXT PRIMARY KEY,owner_user_id TEXT NOT NULL,user_id TEXT NOT NULL,deleted_revision INTEGER NOT NULL,status TEXT NOT NULL CHECK(status IN ('pending','complete')),created_at TEXT NOT NULL,updated_at TEXT NOT NULL);`})
}
func Initialize(ctx context.Context, db *sql.DB) error {
	return sqlite.Apply(ctx, db, "amadeus", Migrations())
}
func Check(ctx context.Context, db *sql.DB) error {
	return sqlite.Check(ctx, db, "amadeus", Migrations())
}
